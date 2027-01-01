package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

type foundTasks struct {
	Tasks []TaskHit `json:"tasks"`
}

func findTasks(t *testing.T, r http.Handler, query string) (int, foundTasks) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/tasks/find?"+query, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out foundTasks
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode: %v\n%s", err, w.Body.String())
		}
	}
	return w.Code, out
}

// The search box in the top bar asked for tasks with the board's own query,
// which numbers every matching task within its column, ranks each by whose it
// is, and then loads labels and abilities for what it keeps: 7.4 ms of
// PostgreSQL a call at 750 users, for five titles (load test, 28 Dec 2026).
// Finding tasks by title is one statement that reads what a result row shows.
func TestFindingTasksMatchesEveryWordAndAsksOnce(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	open := createTask(t, svc, org, "Deploy the API gateway")
	done := createTask(t, svc, org, "API deploy rehearsal")
	if _, err := pool.Exec(ctx, `UPDATE tasks SET status = 'done' WHERE id = $1`, done.ID); err != nil {
		t.Fatalf("finish task: %v", err)
	}
	createTask(t, svc, org, "Deploy the website")      // one word only
	gone := createTask(t, svc, org, "Deploy API docs") // deleted
	if _, err := pool.Exec(ctx, `UPDATE tasks SET deleted_at = NOW() WHERE id = $1`, gone.ID); err != nil {
		t.Fatalf("delete task: %v", err)
	}
	other := testsupport.SeedOrg(t, pool)
	createTask(t, svc, other, "Deploy API elsewhere")

	tracer := &countingTracer{}
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = tracer
	traced, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("traced pool: %v", err)
	}
	defer traced.Close()
	r := asOwner(t, NewService(traced), org)

	code, got := findTasks(t, r, "q="+url.QueryEscape("api deploy")+"&limit=10")
	if code != http.StatusOK {
		t.Fatalf("find: %d", code)
	}
	if len(got.Tasks) != 2 || got.Tasks[0].ID != open.ID || got.Tasks[1].ID != done.ID {
		t.Fatalf("want the open task then the finished one, got %+v", got.Tasks)
	}
	if got.Tasks[0].Title != "Deploy the API gateway" || got.Tasks[0].Status == "" || got.Tasks[0].Key == "" {
		t.Errorf("a hit carries its title, key and status: %+v", got.Tasks[0])
	}
	if n := tracer.count(); n != 1 {
		t.Errorf("finding tasks cost %d statements, want 1", n)
	}

	// The limit holds, and is capped.
	if _, got := findTasks(t, r, "q=deploy&limit=1"); len(got.Tasks) != 1 {
		t.Errorf("limit=1 gave %d", len(got.Tasks))
	}
	if code, _ := findTasks(t, r, "q=deploy&limit=500"); code != http.StatusOK {
		t.Errorf("a large limit is capped, not refused: %d", code)
	}
	// Nothing typed finds nothing, without asking.
	if code, got := findTasks(t, r, "q=++"); code != http.StatusOK || len(got.Tasks) != 0 {
		t.Errorf("an empty search: %d %+v", code, got.Tasks)
	}
	if code, _ := findTasks(t, r, "q=deploy&limit=nope"); code != http.StatusBadRequest {
		t.Errorf("a bad limit: %d", code)
	}
}

// The same matching rule as the board: "%" is a percent sign.
func TestFindingTasksTreatsWildcardsAsPlainCharacters(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	createTask(t, svc, org, "Raise coverage to 90%")
	createTask(t, svc, org, "Plain task")
	_, got := findTasks(t, asOwner(t, svc, org), "q="+url.QueryEscape("%"))
	if len(got.Tasks) != 1 || got.Tasks[0].Title != "Raise coverage to 90%" {
		t.Errorf("want only the 90%% task, got %+v", got.Tasks)
	}
}
