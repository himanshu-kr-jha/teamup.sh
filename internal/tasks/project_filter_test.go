package tasks

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

// The board, the dashboard and the contribution report can be narrowed to some
// projects, to tasks in no project, or both (the owner's decisions of 29 Dec
// 2026). Every id must be a project of the caller's organization.

type projectSeed struct {
	org        *testsupport.Org
	pho, bil   uuid.UUID
	member     uuid.UUID
	foreignPrj uuid.UUID
}

func seedProjects(t *testing.T, svc *Service, pool *pgxpool.Pool) projectSeed {
	t.Helper()
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	mk := func(o *testsupport.Org, name, key string) uuid.UUID {
		p, err := svc.CreateProject(ctx, o.ID, o.OwnerID, name, key, "")
		if err != nil {
			t.Fatalf("create project %s: %v", key, err)
		}
		return p.ID
	}
	s := projectSeed{org: org, pho: mk(org, "Photon", "PHO"), bil: mk(org, "Billing", "BIL")}
	s.member = testsupport.SeedUser(t, pool, org, "member-"+org.Subdomain+"@example.test", "member")
	other := testsupport.SeedOrg(t, pool)
	s.foreignPrj = mk(other, "Elsewhere", "ELS")

	task := func(title, status string, project *uuid.UUID) {
		if _, err := svc.CreateTask(ctx, org.ID, org.OwnerID, title, "", status, "medium", "", project, &s.member, nil, nil, nil, true); err != nil {
			t.Fatalf("create %q: %v", title, err)
		}
	}
	task("pho todo", "todo", &s.pho)
	task("pho done", "done", &s.pho)
	task("bil todo", "todo", &s.bil)
	task("bil blocked", "blocked", &s.bil)
	task("loose todo", "todo", nil)
	return s
}

func projectQuery(values ...string) string {
	q := url.Values{}
	for _, v := range values {
		q.Add("projectId", v)
	}
	return q.Encode()
}

func listTitles(t *testing.T, w interface{ Bytes() []byte }) []string {
	t.Helper()
	var got struct {
		Tasks []Task `json:"tasks"`
	}
	if err := json.Unmarshal(w.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	titles := titlesIn(got.Tasks, "")
	slices.Sort(titles)
	return titles
}

func TestTheBoardNarrowsToSeveralProjectsAndToNone(t *testing.T) {
	svc, pool := newService(t)
	s := seedProjects(t, svc, pool)
	r := asOwner(t, svc, s.org)

	cases := []struct {
		name   string
		values []string
		want   []string
	}{
		{"one project, as scripts send it", []string{s.pho.String()}, []string{"pho done", "pho todo"}},
		{"two projects", []string{s.pho.String(), s.bil.String()}, []string{"bil blocked", "bil todo", "pho done", "pho todo"}},
		{"no project", []string{"none"}, []string{"loose todo"}},
		{"a project and no project", []string{s.bil.String(), "none"}, []string{"bil blocked", "bil todo", "loose todo"}},
		{"nothing ticked", nil, []string{"bil blocked", "bil todo", "loose todo", "pho done", "pho todo"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := getJSON(t, r, "/api/tasks?"+projectQuery(tc.values...))
			if w.Code != http.StatusOK {
				t.Fatalf("list: %d %s", w.Code, w.Body.String())
			}
			if got := listTitles(t, w.Body); !slices.Equal(got, tc.want) {
				t.Errorf("full list: got %v, want %v", got, tc.want)
			}
			paged := board(t, r, projectQuery(tc.values...)+"&limit=50")
			got := titlesIn(paged.Tasks, "")
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("board: got %v, want %v", got, tc.want)
			}
			total := 0
			for _, n := range paged.Totals {
				total += n
			}
			if total != len(tc.want) {
				t.Errorf("column totals %v add to %d, want %d", paged.Totals, total, len(tc.want))
			}
		})
	}

	two := board(t, r, projectQuery(s.bil.String(), "none")+"&limit=50")
	if two.Totals["todo"] != 2 || two.Totals["blocked"] != 1 || two.Totals["done"] != 0 {
		t.Errorf("column totals follow the filter: got %v", two.Totals)
	}
}

func TestTheProjectFilterRefusesWhatItCannotRead(t *testing.T) {
	svc, pool := newService(t)
	s := seedProjects(t, svc, pool)
	r := asOwner(t, svc, s.org)

	many := make([]string, MaxProjectFilter+1)
	for i := range many {
		many[i] = s.pho.String()
	}
	paths := []string{"/api/tasks", "/api/tasks/dashboard", "/api/tasks/contributions", "/api/tasks/contributions/" + s.member.String()}
	cases := []struct {
		name   string
		values []string
		want   string
	}{
		{"another organization's project", []string{s.pho.String(), s.foreignPrj.String()}, "unknown project"},
		{"an invented project", []string{uuid.NewString()}, "unknown project"},
		{"not an id", []string{"PHO"}, "invalid projectId"},
		{"51 values", many, fmt.Sprintf("at most %d projects", MaxProjectFilter)},
	}
	for _, path := range paths {
		for _, tc := range cases {
			t.Run(path+" "+tc.name, func(t *testing.T) {
				w := getJSON(t, r, path+"?"+projectQuery(tc.values...))
				if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.want) {
					t.Errorf("want 400 %q, got %d %s", tc.want, w.Code, w.Body.String())
				}
			})
		}
	}

	// Exactly 50 is allowed.
	fifty := many[:MaxProjectFilter]
	if w := getJSON(t, r, "/api/tasks?"+projectQuery(fifty...)); w.Code != http.StatusOK {
		t.Errorf("50 values: want 200, got %d %s", w.Code, w.Body.String())
	}
}

func TestAnArchivedProjectIsNotAFilter(t *testing.T) {
	svc, pool := newService(t)
	s := seedProjects(t, svc, pool)
	if err := svc.ArchiveProject(context.Background(), s.org.ID, s.bil); err != nil {
		t.Fatal(err)
	}
	w := getJSON(t, asOwner(t, svc, s.org), "/api/tasks?"+projectQuery(s.bil.String()))
	if w.Code != http.StatusBadRequest {
		t.Errorf("archived project: want 400, got %d %s", w.Code, w.Body.String())
	}
}

func TestTheDashboardNarrowsToProjects(t *testing.T) {
	svc, pool := newService(t)
	s := seedProjects(t, svc, pool)
	r := asOwner(t, svc, s.org)

	counts := func(query string) TaskCounts {
		t.Helper()
		w := getJSON(t, r, "/api/tasks/dashboard?"+query)
		if w.Code != http.StatusOK {
			t.Fatalf("dashboard: %d %s", w.Code, w.Body.String())
		}
		var d Dashboard
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		for _, p := range d.People {
			if p.UserID == s.member {
				return p.Counts
			}
		}
		t.Fatalf("member missing from the dashboard")
		return TaskCounts{}
	}
	all := counts("")
	if all.Pending != 3 || all.Blocked != 1 || all.Completed != 1 {
		t.Fatalf("unfiltered: %+v", all)
	}
	if got := counts(projectQuery(s.pho.String())); got.Pending != 1 || got.Blocked != 0 || got.Completed != 1 {
		t.Errorf("PHO: %+v", got)
	}
	if got := counts(projectQuery(s.bil.String(), "none")); got.Pending != 2 || got.Blocked != 1 || got.Completed != 0 {
		t.Errorf("BIL and none: %+v", got)
	}
	if got := counts(projectQuery("none")); got.Pending != 1 || got.Blocked != 0 || got.Completed != 0 {
		t.Errorf("none: %+v", got)
	}

	// Somebody added to a task elsewhere is counted only in its project.
	ctx := context.Background()
	watcher := testsupport.SeedUser(t, pool, s.org, "watcher-"+s.org.Subdomain+"@example.test", "member")
	tasks, err := svc.ListTasks(ctx, s.org.ID, Filters{Search: "pho todo"})
	if err != nil || len(tasks) != 1 {
		t.Fatalf("find pho todo: %v %d", err, len(tasks))
	}
	if _, err := pool.Exec(ctx, `INSERT INTO task_watchers (task_id, user_id, added_by) VALUES ($1, $2, $3)`,
		tasks[0].ID, watcher, s.org.OwnerID); err != nil {
		t.Fatal(err)
	}
	addedTo := func(query string) int {
		w := getJSON(t, r, "/api/tasks/dashboard?"+query)
		var d Dashboard
		_ = json.Unmarshal(w.Body.Bytes(), &d)
		for _, p := range d.People {
			if p.UserID == watcher {
				return p.Counts.AddedTo
			}
		}
		return -1
	}
	if n := addedTo(projectQuery(s.pho.String())); n != 1 {
		t.Errorf("added to in PHO: %d, want 1", n)
	}
	if n := addedTo(projectQuery(s.bil.String())); n != 0 {
		t.Errorf("added to in BIL: %d, want 0", n)
	}
}

func TestContributionsNarrowToProjects(t *testing.T) {
	svc, pool := newService(t)
	s := seedProjects(t, svc, pool)
	r := asOwner(t, svc, s.org)
	window := "&from=" + url.QueryEscape(time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)) +
		"&to=" + url.QueryEscape(time.Now().Add(time.Hour).UTC().Format(time.RFC3339))

	person := func(query string) ContributionPerson {
		t.Helper()
		w := getJSON(t, r, "/api/tasks/contributions?"+query+window)
		if w.Code != http.StatusOK {
			t.Fatalf("contributions: %d %s", w.Code, w.Body.String())
		}
		var out Contributions
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		for _, p := range out.People {
			if p.UserID == s.member {
				return p
			}
		}
		t.Fatal("member missing")
		return ContributionPerson{}
	}
	if p := person(""); p.Completed != 1 || p.Open != 4 || p.Involved != 5 {
		t.Errorf("unfiltered: %+v", p)
	}
	if p := person(projectQuery(s.pho.String())); p.Completed != 1 || p.Open != 1 || p.Involved != 2 {
		t.Errorf("PHO: %+v", p)
	}
	if p := person(projectQuery("none")); p.Completed != 0 || p.Open != 1 || p.Involved != 1 {
		t.Errorf("none: %+v", p)
	}

	w := getJSON(t, r, "/api/tasks/contributions/"+s.member.String()+"?"+projectQuery(s.bil.String(), "none")+window)
	if w.Code != http.StatusOK {
		t.Fatalf("detail: %d %s", w.Code, w.Body.String())
	}
	var d ContributionDetail
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Completed) != 0 || len(d.Open) != 3 || len(d.Involved) != 3 {
		t.Errorf("detail BIL and none: completed %d open %d involved %d", len(d.Completed), len(d.Open), len(d.Involved))
	}
}

// The board sorts each column as asked, after the viewer's own work.
func TestTheBoardSortsColumns(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	r := asOwner(t, svc, org)
	now := time.Now()
	soon, later := now.Add(24*time.Hour), now.Add(72*time.Hour)
	base := now.Add(-time.Hour)
	makePaged(t, svc, pool, org, pagingTask{title: "low later", status: "todo", priority: "low", due: &later, made: base})
	makePaged(t, svc, pool, org, pagingTask{title: "urgent none", status: "todo", priority: "urgent", made: base.Add(time.Minute)})
	makePaged(t, svc, pool, org, pagingTask{title: "medium soon", status: "todo", priority: "medium", due: &soon, made: base.Add(2 * time.Minute)})
	if _, err := pool.Exec(context.Background(), `UPDATE tasks SET updated_at = created_at WHERE org_id = $1`, org.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `UPDATE tasks SET updated_at = NOW() + interval '1 hour' WHERE org_id = $1 AND title = 'low later'`, org.ID); err != nil {
		t.Fatal(err)
	}

	cases := map[string][]string{
		"":         {"medium soon", "urgent none", "low later"},
		"manual":   {"medium soon", "urgent none", "low later"},
		"priority": {"urgent none", "medium soon", "low later"},
		"due":      {"medium soon", "low later", "urgent none"},
		"updated":  {"low later", "medium soon", "urgent none"},
		"created":  {"medium soon", "urgent none", "low later"},
	}
	for sort, want := range cases {
		got := titlesIn(board(t, r, "limit=50&sort="+sort).Tasks, "todo")
		if !slices.Equal(got, want) {
			t.Errorf("sort=%q: got %v, want %v", sort, got, want)
		}
	}
	if w := getJSON(t, r, "/api/tasks?limit=50&sort=sideways"); w.Code != http.StatusBadRequest {
		t.Errorf("unknown sort: want 400, got %d", w.Code)
	}
}

// On a large organization the project filter reads the project's tasks through
// idx_tasks_project rather than the whole organization's.
func TestTheProjectFilterUsesTheProjectIndex(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	s := seedProjects(t, svc, pool)
	if _, err := pool.Exec(ctx, `
		INSERT INTO tasks (org_id, reporter_id, title, status, priority, task_type, project_id)
		SELECT $1, $2, 'bulk ' || i, 'todo', 'medium', 'task', CASE WHEN i % 2 = 0 THEN $3::uuid ELSE NULL END
		FROM generate_series(1, 20000) i`, s.org.ID, s.org.OwnerID, s.pho); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := pool.Exec(ctx, `ANALYZE tasks`); err != nil {
		t.Fatal(err)
	}
	where, args := filterWhere(s.org.ID, Filters{Projects: ProjectFilter{IDs: []uuid.UUID{s.bil}}})
	var plan string
	if err := pool.QueryRow(ctx, `EXPLAIN (FORMAT JSON) SELECT t.id FROM tasks t WHERE `+strings.Join(where, " AND "), args...).Scan(&plan); err != nil {
		t.Fatalf("explain: %v", err)
	}
	if !strings.Contains(plan, "idx_tasks_project") {
		t.Errorf("the project filter does not use idx_tasks_project:\n%s", plan)
	}
}
