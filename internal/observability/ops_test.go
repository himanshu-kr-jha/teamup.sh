package observability

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rs/zerolog"
)

func TestOperationIsOneOfFiveKinds(t *testing.T) {
	cases := map[string]string{
		"SELECT 1":                                  "select",
		"  select id from users where id = $1":      "select",
		"WITH x AS (SELECT 1) SELECT * FROM x":      "select",
		"-- the inbox\nSELECT * FROM messages":      "select",
		"INSERT INTO tasks (title) VALUES ($1)":     "insert",
		"update tasks set title = $1":               "update",
		"DELETE FROM sessions WHERE expires_at < 1": "delete",
		"BEGIN":              "other",
		"":                   "other",
		"-- only a comment":  "other",
		"SELECT(1)":          "select",
		"selectish nonsense": "other",
	}
	for sql, want := range cases {
		if got := Operation(sql); got != want {
			t.Errorf("Operation(%q) = %q, want %q", sql, got, want)
		}
	}
}

// A slow statement is counted and logged with its text, never its arguments.
func TestTheQueryTracerCountsAndLogsSlowStatementsWithoutTheirArguments(t *testing.T) {
	dbQueriesTotal.Reset()
	dbQueryDuration.Reset()
	dbSlowQueries.Reset()

	var logs bytes.Buffer
	clock := time.Unix(1000, 0)
	tr := &QueryTracer{Logger: zerolog.New(&logs), now: func() time.Time { return clock }}

	run := func(sql string, took time.Duration, err error, args ...any) {
		ctx := tr.TraceQueryStart(context.Background(), nil, pgx.TraceQueryStartData{SQL: sql, Args: args})
		clock = clock.Add(took)
		tr.TraceQueryEnd(ctx, nil, pgx.TraceQueryEndData{Err: err})
	}
	run("SELECT * FROM users WHERE email = $1", 3*time.Millisecond, nil, "asha@example.com")
	run("SELECT * FROM users WHERE email = $1", 2*time.Millisecond, pgx.ErrNoRows, "nobody@example.com")
	run("UPDATE tasks   SET\n title = $1", 700*time.Millisecond, nil, "secret plans")
	run("DELETE FROM x", time.Millisecond, errors.New("boom"))

	if got := testutil.ToFloat64(dbQueriesTotal.WithLabelValues("select", "ok")); got != 2 {
		t.Errorf("select ok = %v, want 2 (no rows is not an error)", got)
	}
	if got := testutil.ToFloat64(dbQueriesTotal.WithLabelValues("delete", "error")); got != 1 {
		t.Errorf("delete error = %v, want 1", got)
	}
	if got := testutil.ToFloat64(dbSlowQueries.WithLabelValues("update")); got != 1 {
		t.Errorf("slow updates = %v, want 1", got)
	}
	if got := testutil.CollectAndCount(dbSlowQueries); got != 1 {
		t.Errorf("slow query series = %d, want only the update's", got)
	}
	out := logs.String()
	if strings.Count(out, "slow database query") != 1 {
		t.Fatalf("want one slow query line, got:\n%s", out)
	}
	if !strings.Contains(out, `"sql":"UPDATE tasks SET title = $1"`) {
		t.Errorf("the line should carry the statement, whitespace collapsed:\n%s", out)
	}
	for _, secret := range []string{"secret plans", "asha@example.com", "nobody@example.com"} {
		if strings.Contains(out, secret) {
			t.Errorf("the log carries an argument, %q:\n%s", secret, out)
		}
	}
}

func TestStatementHeadIsCut(t *testing.T) {
	long := "SELECT " + strings.Repeat("a, ", 200) + "b FROM t"
	if got := statementHead(long); len(got) != 203 || !strings.HasSuffix(got, "...") {
		t.Errorf("statementHead gave %d characters: %q", len(got), got)
	}
}

// The pool's numbers are read on scrape, from a pool that never connected.
func TestThePoolCollectorExposesTheConnections(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://nobody@127.0.0.1:1/none?pool_max_conns=7")
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	reg := prometheus.NewRegistry()
	if err := RegisterDBPool(reg, pool); err != nil {
		t.Fatal(err)
	}
	want := `
# HELP teamup_db_pool_max_conns Most connections the pool will open
# TYPE teamup_db_pool_max_conns gauge
teamup_db_pool_max_conns 7
# HELP teamup_db_pool_acquired_conns Connections in use
# TYPE teamup_db_pool_acquired_conns gauge
teamup_db_pool_acquired_conns 0
`
	if err := testutil.GatherAndCompare(reg, strings.NewReader(want), "teamup_db_pool_max_conns", "teamup_db_pool_acquired_conns"); err != nil {
		t.Error(err)
	}
	if n, _ := testutil.GatherAndCount(reg); n != 9 {
		t.Errorf("the pool exposes %d series, want 9", n)
	}
}

func TestBuildInfoNamesOnlyTheRunningVersion(t *testing.T) {
	SetBuildInfo("old")
	SetBuildInfo("abc1234")
	if n := testutil.CollectAndCount(buildInfo); n != 1 {
		t.Fatalf("%d build_info series, want 1", n)
	}
	if v := testutil.ToFloat64(buildInfo.WithLabelValues("abc1234")); v != 1 {
		t.Errorf("build_info{version=abc1234} = %v", v)
	}
}

func TestTheBackupGaugesReadNeverAsZero(t *testing.T) {
	run := time.Unix(1_800_000_000, 0)
	SetBackup(run, time.Time{}, 4096)
	if v := testutil.ToFloat64(backupLastRun); v != 1_800_000_000 {
		t.Errorf("last run = %v", v)
	}
	if v := testutil.ToFloat64(backupLastSuccess); v != 0 {
		t.Errorf("last success = %v, want 0 for never", v)
	}
	if v := testutil.ToFloat64(backupLastSize); v != 4096 {
		t.Errorf("size = %v", v)
	}
}
