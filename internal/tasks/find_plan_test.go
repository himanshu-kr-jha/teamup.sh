package tasks

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

// Task search matched every typed word with ILIKE '%word%' and no index could
// answer that, so the Blocked-on picker, the top-bar search and the board's
// search box each read every task of the organization: about 0.27 s at
// 700,000 tasks on two cores. Migration 0084 adds trigram indexes on title and key.
//
// Each search below is asked under both of Postgres's plan choices, the one
// worked out for this word and the cached generic one, because pgx prepares
// its statements and a search may run on a plan made for any word.

// 20,000 tasks, the word in 10 of them, and the word also in another
// organization's tasks. Reading the organization and testing each title
// looks at all 20,000.
func TestTaskSearchReadsOnlyItsMatches(t *testing.T) {
	_, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedOrg(t, pool)
	seedSearchTasks(t, pool, org, 20000, 10)
	seedSearchTasks(t, pool, other, 2000, 500)

	for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
		// Generous: an index lookup may hand back a few candidates its recheck
		// then drops. What it must not do is look at the organization's tasks.
		if read, _ := tasksReadByFind(t, pool, org, mode, "vestibulum"); read > 100 {
			t.Errorf("%s: finding a title word looked at %d tasks to find 10", mode, read)
		}
		// The key, typed whole: SRCH-1234 and the ten SRCH-1234x.
		if read, _ := tasksReadByFind(t, pool, org, mode, "srch-1234"); read > 100 {
			t.Errorf("%s: finding a key looked at %d tasks to find 11", mode, read)
		}
		// Two words, one too short for an index, are still one lookup.
		if read, _ := tasksReadByFind(t, pool, org, mode, "ve vestibulum"); read > 100 {
			t.Errorf("%s: finding two words looked at %d tasks to find 10", mode, read)
		}
	}
}

// A word under three letters holds no trigram, so a trigram index can only
// hand back every task it holds. A plan made for another word took the index
// for "de" anyway: 1.2 s instead of 0.3 s on 1,000,000 tasks. A short word must
// never be looked up in one.
func TestAShortSearchWordNeverReadsTheTrigramIndexes(t *testing.T) {
	_, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	seedSearchTasks(t, pool, org, 20000, 10)

	for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
		for _, word := range []string{"de", "c++", "a-b"} {
			if _, plan := tasksReadByFind(t, pool, org, mode, word); strings.Contains(plan, "_trgm") {
				t.Errorf("%s: %q was looked up in a trigram index:\n%s", mode, word, plan)
			}
		}
	}
}

// A short word is matched without ILIKE, and means the same: anywhere in the
// title or the key, ignoring case, with "%" and "_" plain characters.
func TestAShortSearchWordMatchesAsALongOneDoes(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	title := createTask(t, svc, org, "Fix the DEmo page")
	key := createTask(t, svc, org, "Unrelated")
	createTask(t, svc, org, "Plain task")
	percent := createTask(t, svc, org, "Raise it 5% more")
	if _, err := pool.Exec(ctx, `UPDATE tasks SET task_key = 'QX-7' WHERE id = $1`, key.ID); err != nil {
		t.Fatalf("set key: %v", err)
	}
	r := asOwner(t, svc, org)

	for q, want := range map[string][]string{
		"dE": {title.Title},
		"qx": {key.Title},
		"5%": {percent.Title},
		"_":  {},
	} {
		_, got := findTasks(t, r, "q="+url.QueryEscape(q))
		titles := []string{}
		for _, h := range got.Tasks {
			titles = append(titles, h.Title)
		}
		if strings.Join(titles, "|") != strings.Join(want, "|") {
			t.Errorf("q=%q: got %v, want %v", q, titles, want)
		}
	}
}

// seedSearchTasks files n tasks in the organization, the word "vestibulum" in
// the titles of rare of them, with keys SRCH-1 to SRCH-n.
func seedSearchTasks(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, n, rare int) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		INSERT INTO tasks (org_id, reporter_id, title, status, priority, task_type, task_key, updated_at)
		SELECT $1, $2,
		       CASE WHEN i % ($3 / $4) = 0 THEN 'the vestibulum migration ran on shard ' || i
		            ELSE 'standup notes for the release train, deploy item ' || i END,
		       (ARRAY['todo', 'in_progress', 'in_review', 'done'])[1 + i % 4], 'medium', 'task',
		       'SRCH-' || i, NOW() - (i || ' seconds')::interval
		FROM generate_series(1, $3) i`, org.ID, org.OwnerID, n, rare); err != nil {
		t.Fatalf("seed tasks: %v", err)
	}
	if _, err := pool.Exec(ctx, `ANALYZE tasks`); err != nil {
		t.Fatalf("analyze: %v", err)
	}
}

// tasksReadByFind runs FindTasks's statement under the given plan_cache_mode
// and counts the tasks Postgres looked at: rows each scan of tasks returned or
// dropped, and entries each bitmap scan of a task index handed back. It also
// returns the plan.
func tasksReadByFind(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, mode, text string) (int, string) {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode = "+mode); err != nil {
		t.Fatalf("set plan_cache_mode: %v", err)
	}
	query, args := findTasksQuery(org.ID, uuid.New(), text, defaultFoundTasks)
	var raw []byte
	if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+query, args...).Scan(&raw); err != nil {
		t.Fatalf("explain find %q: %v", text, err)
	}
	var out []struct {
		Plan taskPlanNode `json:"Plan"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out) != 1 {
		t.Fatalf("read plan: %v\n%s", err, raw)
	}
	return out[0].Plan.tasksRead(), string(raw)
}

type taskPlanNode struct {
	Relation         string         `json:"Relation Name"`
	Index            string         `json:"Index Name"`
	Rows             float64        `json:"Actual Rows"`
	Loops            float64        `json:"Actual Loops"`
	RemovedByFilter  float64        `json:"Rows Removed by Filter"`
	RemovedByRecheck float64        `json:"Rows Removed by Index Recheck"`
	Plans            []taskPlanNode `json:"Plans"`
}

// tasksRead adds up every scan of tasks and of its indexes in the plan, each
// multiplied back by its loops, since EXPLAIN gives rows per loop.
func (n taskPlanNode) tasksRead() int {
	total := 0.0
	switch {
	case n.Relation == "tasks":
		total += (n.Rows + n.RemovedByFilter + n.RemovedByRecheck) * n.Loops
	case n.Relation == "" && strings.HasPrefix(n.Index, "idx_tasks_"):
		// A bitmap index scan names no table: the entries it handed back are
		// work done before the table is touched.
		total += n.Rows * n.Loops
	}
	for _, child := range n.Plans {
		total += float64(child.tasksRead())
	}
	return int(total + 0.5)
}
