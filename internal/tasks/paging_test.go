package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

// The board used to fetch every task of the organization (up to 1,000, about
// 1 MB) on every focus and every task notification, then search, filter and
// count them in the browser. It now asks for one page per column, with every
// column's total in the same answer, and the server does the searching and
// filtering so the totals and the search cover every task, not only the page.

// boardReply is what GET /api/tasks answers when it is paged.
type boardReply struct {
	Tasks   []Task         `json:"tasks"`
	Totals  map[string]int `json:"totals"`
	Updated map[string]int `json:"updated"`
}

func board(t *testing.T, r *gin.Engine, query string) boardReply {
	t.Helper()
	w := getJSON(t, r, "/api/tasks?"+query)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/tasks?%s: %d %s", query, w.Code, w.Body.String())
	}
	var got boardReply
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return got
}

// pagingTask makes a task with the given status, made at a given moment so the
// order newest first is certain rather than left to the clock.
type pagingTask struct {
	title    string
	status   string
	priority string
	reporter uuid.UUID
	assignee *uuid.UUID
	due      *time.Time
	made     time.Time
}

func makePaged(t *testing.T, svc *Service, pool *pgxpool.Pool, org *testsupport.Org, p pagingTask) *Task {
	t.Helper()
	ctx := context.Background()
	reporter := p.reporter
	if reporter == uuid.Nil {
		reporter = org.OwnerID
	}
	task, err := svc.CreateTask(ctx, org.ID, reporter, p.title, "", p.status, p.priority, "", nil, p.assignee, p.due, nil, nil, true)
	if err != nil {
		t.Fatalf("create %q: %v", p.title, err)
	}
	if !p.made.IsZero() {
		if _, err := pool.Exec(ctx, `UPDATE tasks SET created_at = $2 WHERE id = $1`, task.ID, p.made); err != nil {
			t.Fatalf("date %q: %v", p.title, err)
		}
	}
	return task
}

func titlesIn(tasks []Task, status string) []string {
	out := []string{}
	for _, task := range tasks {
		if status == "" || task.Status == status {
			out = append(out, task.Title)
		}
	}
	return out
}

func TestPagedBoardGivesEachColumnOnePageAndEveryTotal(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	start := time.Now().Add(-time.Hour)
	for i := range 7 {
		makePaged(t, svc, pool, org, pagingTask{title: "todo " + string(rune('a'+i)), status: "todo", made: start.Add(time.Duration(i) * time.Minute)})
	}
	for i := range 3 {
		makePaged(t, svc, pool, org, pagingTask{title: "done " + string(rune('a'+i)), status: "done", made: start.Add(time.Duration(i) * time.Minute)})
	}
	makePaged(t, svc, pool, org, pagingTask{title: "going", status: "in_progress"})
	r := asOwner(t, svc, org)

	got := board(t, r, "limit=2")

	want := map[string]int{"todo": 7, "in_progress": 1, "in_review": 0, "blocked": 0, "done": 3}
	if len(got.Totals) != len(want) {
		t.Errorf("want a total for every column, got %v", got.Totals)
	}
	for status, n := range want {
		if got.Totals[status] != n {
			t.Errorf("total of %s: want %d, got %d (%v)", status, n, got.Totals[status], got.Totals)
		}
	}
	// Newest first in each column, two of each at most.
	if todo := titlesIn(got.Tasks, "todo"); !slices.Equal(todo, []string{"todo g", "todo f"}) {
		t.Errorf("first page of To Do: %v", todo)
	}
	if done := titlesIn(got.Tasks, "done"); !slices.Equal(done, []string{"done c", "done b"}) {
		t.Errorf("first page of Done: %v", done)
	}
	if going := titlesIn(got.Tasks, "in_progress"); !slices.Equal(going, []string{"going"}) {
		t.Errorf("In Progress: %v", going)
	}
	// Column by column in the board's order, so a picker that lists the
	// answer as it comes shows open work before finished work.
	statuses := []string{}
	for _, task := range got.Tasks {
		if len(statuses) == 0 || statuses[len(statuses)-1] != task.Status {
			statuses = append(statuses, task.Status)
		}
	}
	if !slices.Equal(statuses, []string{"todo", "in_progress", "done"}) {
		t.Errorf("columns in the board's order: %v", statuses)
	}

	// Showing more of one column leaves the others as they were, and the longer
	// page starts with the shorter one, in the same order.
	more := board(t, r, "limit=2&limit.todo=5")
	if todo := titlesIn(more.Tasks, "todo"); !slices.Equal(todo, []string{"todo g", "todo f", "todo e", "todo d", "todo c"}) {
		t.Errorf("To Do, shown more: %v", todo)
	}
	if done := titlesIn(more.Tasks, "done"); !slices.Equal(done, []string{"done c", "done b"}) {
		t.Errorf("Done should be unchanged: %v", done)
	}
	if more.Totals["todo"] != 7 {
		t.Errorf("the total does not change with the page: %v", more.Totals)
	}
}

// A client that asks for no page gets exactly what it always got: every task
// (up to the old cap) and no totals. Scripts and API keys use this.
func TestUnpagedListIsUnchanged(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	for i := range 60 {
		makePaged(t, svc, pool, org, pagingTask{title: "task " + string(rune('A'+i%26)) + string(rune('a'+i/26)), status: "todo"})
	}
	r := asOwner(t, svc, org)
	w := getJSON(t, r, "/api/tasks")
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["totals"]; ok {
		t.Errorf("an unpaged list grew totals: %s", w.Body.String()[:200])
	}
	var tasks []Task
	if err := json.Unmarshal(raw["tasks"], &tasks); err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 60 {
		t.Errorf("want all 60 tasks, got %d", len(tasks))
	}
}

// On a board of everybody's work the viewer's own come first in each column
// (assigned to them, then followed), so a page holds theirs before anybody
// else's however old theirs are: the browser could not put first what it
// was never sent.
func TestAPagePutsTheViewersOwnFirst(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	me := testsupport.SeedUser(t, pool, org, "pager@example.test", "member")
	other := testsupport.SeedUser(t, pool, org, "other-pager@example.test", "member")
	old := time.Now().Add(-48 * time.Hour)

	followed := makePaged(t, svc, pool, org, pagingTask{title: "followed, old", status: "todo", assignee: &other, made: old})
	if _, err := svc.AddWatcher(ctx, org.ID, followed.ID, me, org.OwnerID); err != nil {
		t.Fatal(err)
	}
	makePaged(t, svc, pool, org, pagingTask{title: "mine, oldest", status: "todo", assignee: &me, made: old.Add(-time.Hour)})
	makePaged(t, svc, pool, org, pagingTask{title: "raised by me, nobody on it", status: "todo", reporter: me, made: old.Add(-2 * time.Hour)})
	for i := range 3 {
		makePaged(t, svc, pool, org, pagingTask{title: "theirs " + string(rune('a'+i)), status: "todo", assignee: &other})
	}
	r := asUser(t, svc, org.ID, me, "member")

	got := board(t, r, "limit=3")
	if todo := titlesIn(got.Tasks, "todo"); !slices.Equal(todo, []string{"mine, oldest", "raised by me, nobody on it", "followed, old"}) {
		t.Errorf("want the viewer's own first, assigned before followed: %v", todo)
	}
	// The next page carries on where this one stopped.
	next := board(t, r, "limit=5")
	if todo := titlesIn(next.Tasks, "todo"); !slices.Equal(todo[:3], []string{"mine, oldest", "raised by me, nobody on it", "followed, old"}) || len(todo) != 5 {
		t.Errorf("a longer page must start with the shorter one: %v", todo)
	}

	// On My tasks every card is theirs: plain newest first.
	mine := board(t, r, "limit=5&scope=mine&as=all")
	if todo := titlesIn(mine.Tasks, "todo"); !slices.Equal(todo, []string{"followed, old", "mine, oldest", "raised by me, nobody on it"}) {
		t.Errorf("My tasks, newest first: %v", todo)
	}
}

// A card dropped on a column whose other cards are not all loaded would sort
// below the page and vanish the moment the board refreshed. The board names
// the cards it moved, and those come back wherever they fall.
func TestIncludedTasksComeBackBeyondThePage(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	old := makePaged(t, svc, pool, org, pagingTask{title: "an old one", status: "done", made: time.Now().Add(-72 * time.Hour)})
	for i := range 3 {
		makePaged(t, svc, pool, org, pagingTask{title: "recent " + string(rune('a'+i)), status: "done"})
	}
	elsewhere := makePaged(t, svc, pool, org, pagingTask{title: "in to do", status: "todo"})
	r := asOwner(t, svc, org)

	got := board(t, r, "limit=2&include="+old.ID.String())
	done := titlesIn(got.Tasks, "done")
	if len(done) != 3 || done[2] != "an old one" {
		t.Errorf("want the page and then the included task: %v", done)
	}
	if got.Totals["done"] != 4 {
		t.Errorf("an included task is not counted twice: %v", got.Totals)
	}

	// Already on the page: listed once.
	once := board(t, r, "limit=2&include="+elsewhere.ID.String())
	if todo := titlesIn(once.Tasks, "todo"); len(todo) != 1 {
		t.Errorf("listed twice: %v", todo)
	}

	// Included is not a way round the filters.
	filtered := board(t, r, "limit=2&search=recent&include="+old.ID.String())
	if slices.Contains(titlesIn(filtered.Tasks, ""), "an old one") {
		t.Errorf("an included task that does not match the search came back")
	}
}

func TestPagingParametersAreChecked(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	createTask(t, svc, org, "a task")
	r := asOwner(t, svc, org)
	many := make([]string, 101)
	for i := range many {
		many[i] = uuid.NewString()
	}
	for _, query := range []string{
		"limit=0", "limit=-1", "limit=abc", "limit=1001",
		"limit=10&limit.nope=5", "limit=10&limit.todo=0", "limit=10&limit.todo=x", "limit.todo=5",
		"limit=10&include=junk", "limit=10&include=" + strings.Join(many, ","), "include=" + uuid.NewString(),
		"priority=extreme", "due=someday", "due=week", "due=week&dueBy=tomorrow",
	} {
		t.Run(query, func(t *testing.T) {
			if w := getJSON(t, r, "/api/tasks?"+query); w.Code != http.StatusBadRequest {
				t.Errorf("want 400, got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

// The board's search rule: every word typed, in any order, in the title or the key.
func TestSearchFindsEveryWordInTheTitleOrKey(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	fix := createTask(t, svc, org, "Fix the login page")
	createTask(t, svc, org, "Login is slow")
	createTask(t, svc, org, "Unrelated")
	r := asOwner(t, svc, org)

	for search, want := range map[string][]string{
		"login fix":  {"Fix the login page"},
		"LOGIN":      {"Fix the login page", "Login is slow"},
		"  fix   ":   {"Fix the login page"},
		fix.Key:      {"Fix the login page"},
		"nothing at": {},
	} {
		got := board(t, r, "limit=50&search="+url.QueryEscape(search))
		titles := titlesIn(got.Tasks, "")
		slices.Sort(titles)
		if !slices.Equal(titles, want) {
			t.Errorf("search %q: want %v, got %v", search, want, titles)
		}
		if got.Totals["todo"] != len(want) {
			t.Errorf("search %q: the total counts every match: %v", search, got.Totals)
		}
	}
}

func TestPriorityAndDueFilters(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	now := time.Now()
	past, soon, later := now.Add(-48*time.Hour), now.Add(48*time.Hour), now.Add(30*24*time.Hour)
	makePaged(t, svc, pool, org, pagingTask{title: "late", status: "todo", priority: "urgent", due: &past})
	makePaged(t, svc, pool, org, pagingTask{title: "late but done", status: "done", priority: "low", due: &past})
	makePaged(t, svc, pool, org, pagingTask{title: "this week", status: "in_progress", priority: "high", due: &soon})
	makePaged(t, svc, pool, org, pagingTask{title: "next month", status: "todo", priority: "high", due: &later})
	makePaged(t, svc, pool, org, pagingTask{title: "whenever", status: "todo", priority: "low"})
	makePaged(t, svc, pool, org, pagingTask{title: "whenever, done", status: "done", priority: "low"})
	r := asOwner(t, svc, org)
	weekEnd := url.QueryEscape(now.Add(7 * 24 * time.Hour).Format(time.RFC3339))

	for query, want := range map[string][]string{
		"priority=high":               {"next month", "this week"},
		"priority=low":                {"late but done", "whenever", "whenever, done"},
		"due=overdue":                 {"late"},
		"due=week&dueBy=" + weekEnd:   {"this week"},
		"due=none":                    {"whenever", "whenever, done"},
		"due=none&priority=low":       {"whenever", "whenever, done"},
		"due=overdue&priority=urgent": {"late"},
		"due=overdue&priority=low":    {},
	} {
		got := board(t, r, "limit=50&"+query)
		titles := titlesIn(got.Tasks, "")
		slices.Sort(titles)
		if !slices.Equal(titles, want) {
			t.Errorf("%s: want %v, got %v", query, want, titles)
		}
		total := 0
		for _, n := range got.Totals {
			total += n
		}
		if total != len(want) {
			t.Errorf("%s: totals should count the matches: %v", query, got.Totals)
		}
	}

	// The filters work unpaged too, for a script.
	w := getJSON(t, r, "/api/tasks?due=overdue")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"late"`) || strings.Contains(w.Body.String(), "late but done") {
		t.Errorf("unpaged overdue: %d %s", w.Code, w.Body.String())
	}
}

// tellAbout leaves somebody an unread notification about a task, as a comment
// on it would.
func tellAbout(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, who uuid.UUID, task uuid.UUID) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO notifications (id, org_id, user_id, type, title, body, data, created_at)
		VALUES (gen_random_uuid(), $1, $2, 'task.comment', 't', 'b', jsonb_build_object('taskId', $3::text), NOW())
	`, org.ID, who, task.String()); err != nil {
		t.Fatalf("notify: %v", err)
	}
}

// Reported: Tasks showed "1" but the task it counted was nowhere to be found,
// beyond "Show more" in Done. News now comes first in its column on any page,
// each column says how much of it it holds, and updated=1 lists only that,
// whatever the scope or filters would otherwise show.
func TestNewsComesFirstInItsColumnAndUpdatedListsOnlyIt(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	me := testsupport.SeedUser(t, pool, org, "news@example.test", "member")
	other := testsupport.SeedUser(t, pool, org, "news-other@example.test", "member")
	old := time.Now().Add(-72 * time.Hour)
	buried := makePaged(t, svc, pool, org, pagingTask{title: "old and done", status: "done", assignee: &other, made: old})
	for i := range 4 {
		makePaged(t, svc, pool, org, pagingTask{title: "done " + string(rune('a'+i)), status: "done", assignee: &other})
	}
	mine := makePaged(t, svc, pool, org, pagingTask{title: "mine", status: "todo", assignee: &me})
	makePaged(t, svc, pool, org, pagingTask{title: "quiet", status: "todo", assignee: &other})
	tellAbout(t, pool, org, me, buried.ID)
	tellAbout(t, pool, org, me, buried.ID)
	tellAbout(t, pool, org, me, mine.ID)
	// Somebody else's news is not mine.
	tellAbout(t, pool, org, other, mine.ID)
	r := asUser(t, svc, org.ID, me, "member")

	got := board(t, r, "limit=2")
	if done := titlesIn(got.Tasks, "done"); len(done) != 2 || done[0] != "old and done" {
		t.Errorf("the updated task should lead Done even though it is the oldest: %v", done)
	}
	if got.Updated["done"] != 1 || got.Updated["todo"] != 1 || got.Updated["in_progress"] != 0 {
		t.Errorf("updated per column: %v", got.Updated)
	}
	if got.Totals["done"] != 5 {
		t.Errorf("totals unchanged: %v", got.Totals)
	}

	// My tasks would never show the done one, which is somebody else's.
	scoped := board(t, r, "limit=2&scope=mine")
	if scoped.Updated["done"] != 0 || scoped.Updated["todo"] != 1 {
		t.Errorf("a narrower view counts only its own news: %v", scoped.Updated)
	}

	only := board(t, r, "limit=50&updated=1")
	if all := titlesIn(only.Tasks, ""); len(all) != 2 || !slices.Contains(all, "old and done") || !slices.Contains(all, "mine") {
		t.Errorf("updated=1 lists only the two with news: %v", all)
	}
	if only.Totals["done"] != 1 || only.Totals["todo"] != 1 {
		t.Errorf("updated=1 totals: %v", only.Totals)
	}

	// Read, and it is ordinary again.
	if _, err := pool.Exec(context.Background(), `UPDATE notifications SET read_at = NOW() WHERE user_id = $1 AND data->>'taskId' = $2`, me, buried.ID.String()); err != nil {
		t.Fatal(err)
	}
	after := board(t, r, "limit=2")
	if done := titlesIn(after.Tasks, "done"); slices.Contains(done, "old and done") {
		t.Errorf("read news no longer lifts it: %v", done)
	}
	if left := titlesIn(board(t, r, "limit=50&updated=1").Tasks, ""); !slices.Equal(left, []string{"mine"}) {
		t.Errorf("after reading one: %v", left)
	}

	// Another organization's board knows nothing of it.
	elsewhere := testsupport.SeedOrg(t, pool)
	if theirs := titlesIn(board(t, asOwner(t, svc, elsewhere), "limit=50&updated=1").Tasks, ""); len(theirs) != 0 {
		t.Errorf("another organization sees %v", theirs)
	}

	if w := getJSON(t, r, "/api/tasks?limit=2&updated=yes"); w.Code != http.StatusBadRequest {
		t.Errorf("updated=yes: want 400, got %d", w.Code)
	}
}
