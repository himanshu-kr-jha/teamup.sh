package main

import (
	"bytes"
	"context"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The migrations directory, relative to this package. Tests run with their own
// package directory as the working directory, so the command's own
// `file://migrations` default does not resolve here.
const testMigrationsSource = "file://../../migrations"

const testMigrationsDir = "../../migrations"

// EnvTestDatabaseURL names the DSN whose *server* these tests borrow. They do
// not touch the database it names: every test creates and drops an empty one
// of its own, because `migrate` has to be exercised from nothing.
const envTestDatabaseURL = "TEAMUP_TEST_DATABASE_URL"

// noVersion is what golang-migrate records when no migration is applied. It is
// -1, not 0: version 0 is a version that has never existed, and reporting it is
// how the old `migrate version` hid a half-rolled-back database.
const noVersion = int64(-1)

// --- harness -----------------------------------------------------------

// migrateFixture is a throwaway database plus the wiring to run the command
// against it.
type migrateFixture struct {
	t   *testing.T
	dsn string
	// name of the database, which down-all asks the operator to type back.
	dbName string
}

var unsafeDBName = regexp.MustCompile(`[^a-z0-9_]`)

// newMigrateFixture creates an empty database named after the test. Empty is
// the point: testsupport.DB hands out a *migrated* clone, which is the one
// starting state a migration test cannot use.
func newMigrateFixture(t *testing.T) *migrateFixture {
	t.Helper()
	// Each test migrates a database of its own, about ten seconds for every
	// migration there is, so they run side by side. One after another they came
	// near go test's ten minutes for the package when make check runs every
	// package at once, and the test running at the deadline was blamed for it.
	t.Parallel()

	templateDSN := os.Getenv(envTestDatabaseURL)
	if templateDSN == "" {
		t.Skipf("set %s to run migration tests", envTestDatabaseURL)
	}

	cfg, err := pgx.ParseConfig(templateDSN)
	if err != nil {
		t.Fatalf("parse %s: %v", envTestDatabaseURL, err)
	}

	// Cut short for Postgres, with a hash of the whole name so that two tests
	// whose names begin alike, running at once, never share a database.
	name := "migratefix_" + unsafeDBName.ReplaceAllString(strings.ToLower(t.Name()), "_")
	if len(name) > 50 {
		name = name[:50]
	}
	sum := fnv.New32a()
	_, _ = sum.Write([]byte(t.Name()))
	name = fmt.Sprintf("%s_%08x", name, sum.Sum32())

	adminCfg := cfg.Copy()
	adminCfg.Database = "postgres"
	ctx := context.Background()
	admin, err := pgx.ConnectConfig(ctx, adminCfg)
	if err != nil {
		t.Fatalf("connect maintenance database: %v", err)
	}
	defer admin.Close(ctx)

	if _, err := admin.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE)`, name)); err != nil {
		t.Fatalf("drop %s: %v", name, err)
	}
	if _, err := admin.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %q`, name)); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	t.Cleanup(func() {
		cleanupCfg := cfg.Copy()
		cleanupCfg.Database = "postgres"
		conn, err := pgx.ConnectConfig(context.Background(), cleanupCfg)
		if err != nil {
			t.Logf("cleanup: connect: %v", err)
			return
		}
		defer conn.Close(context.Background())
		if _, err := conn.Exec(context.Background(), fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE)`, name)); err != nil {
			t.Logf("cleanup: drop %s: %v", name, err)
		}
	})

	dsnCfg := cfg.Copy()
	dsnCfg.Database = name
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=disable",
		dsnCfg.User, dsnCfg.Password, dsnCfg.Host, dsnCfg.Port, name)

	return &migrateFixture{t: t, dsn: dsn, dbName: name}
}

// run drives the command exactly as main() does, capturing what the operator
// would have seen.
func (f *migrateFixture) run(args ...string) (string, error) {
	f.t.Helper()
	return f.runWith(migrateEnv{}, args...)
}

// runWith is run() with parts of the environment overridden — TEAMUP_ENV, or
// what the operator types at a prompt.
func (f *migrateFixture) runWith(e migrateEnv, args ...string) (string, error) {
	f.t.Helper()
	var out bytes.Buffer
	e.DatabaseURL = f.dsn
	e.Out = &out
	if e.MigrationsPath == "" {
		e.MigrationsPath = testMigrationsSource
	}
	if e.In == nil {
		e.In = strings.NewReader("")
	}
	err := executeMigrate(e, args)
	return out.String(), err
}

// mustRun fails the test if the command did not succeed.
func (f *migrateFixture) mustRun(args ...string) string {
	f.t.Helper()
	out, err := f.run(args...)
	if err != nil {
		f.t.Fatalf("teamup migrate %s: %v\noutput:\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (f *migrateFixture) conn() *pgx.Conn {
	f.t.Helper()
	c, err := pgx.Connect(context.Background(), f.dsn)
	if err != nil {
		f.t.Fatalf("connect %s: %v", f.dbName, err)
	}
	f.t.Cleanup(func() { c.Close(context.Background()) })
	return c
}

// recorded reads golang-migrate's own bookkeeping. Assertions go against this
// rather than against what the command printed, so a command that lies about
// where it left the database still fails.
//
// The driver stores "no migrations applied" as an empty table rather than as a
// -1 row — it only writes the -1 row when that state is also dirty, which is
// the state the bug report ended in. Both read back here as version -1.
// present is false only when the table itself is absent, i.e. nothing has ever
// migrated this database.
func (f *migrateFixture) recorded() (version int64, dirty bool, present bool) {
	f.t.Helper()
	ctx := context.Background()
	// Its own connection, closed straight away: downTo asks once a step, and a
	// connection kept for the whole test each time held dozens open per test.
	c, err := pgx.Connect(ctx, f.dsn)
	if err != nil {
		f.t.Fatalf("connect %s: %v", f.dbName, err)
	}
	defer c.Close(ctx)

	var exists bool
	if err := c.QueryRow(ctx, `SELECT to_regclass('public.schema_migrations') IS NOT NULL`).Scan(&exists); err != nil {
		f.t.Fatalf("look for schema_migrations: %v", err)
	}
	if !exists {
		return noVersion, false, false
	}
	rows, err := c.Query(ctx, `SELECT version, dirty FROM schema_migrations`)
	if err != nil {
		f.t.Fatalf("read schema_migrations: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return noVersion, false, true
	}
	if err := rows.Scan(&version, &dirty); err != nil {
		f.t.Fatalf("scan schema_migrations: %v", err)
	}
	return version, dirty, true
}

// assertAt fails unless the database is recorded at exactly this version and
// clean.
// downTo rolls back one migration at a time until the database is at this version,
// however many later ones exist.
func (f *migrateFixture) downTo(want int64) {
	f.t.Helper()
	for i := 0; i < 100; i++ {
		version, _, _ := f.recorded()
		if version <= want {
			f.assertAt(want)
			return
		}
		f.mustRun("down")
	}
	f.t.Fatalf("never reached version %d", want)
}

func (f *migrateFixture) assertAt(want int64) {
	f.t.Helper()
	got, dirty, present := f.recorded()
	if !present {
		f.t.Fatalf("no version recorded, want %d", want)
	}
	if got != want {
		f.t.Fatalf("recorded version: got %d, want %d", got, want)
	}
	if dirty {
		f.t.Fatalf("database left dirty at version %d", got)
	}
}

// applicationTables lists the tables the migrations own — everything in the
// public schema except golang-migrate's own bookkeeping.
func (f *migrateFixture) applicationTables() []string {
	f.t.Helper()
	rows, err := f.conn().Query(context.Background(),
		`SELECT tablename FROM pg_tables
		  WHERE schemaname = 'public' AND tablename <> 'schema_migrations'
		  ORDER BY tablename`)
	if err != nil {
		f.t.Fatalf("list tables: %v", err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			f.t.Fatalf("scan table name: %v", err)
		}
		names = append(names, n)
	}
	return names
}

// schemaSnapshot is a stable text rendering of everything the migrations
// build: columns, indexes, constraints and extensions. Two snapshots comparing
// equal is what "the schema came back" means.
func (f *migrateFixture) schemaSnapshot() string {
	f.t.Helper()
	queries := []struct {
		label string
		sql   string
	}{
		{"column", `SELECT c.table_name || '.' || c.column_name || ' ' || c.data_type ||
		                   ' null=' || c.is_nullable || ' default=' || coalesce(c.column_default, '-')
		            FROM information_schema.columns c
		            JOIN information_schema.tables t
		              ON t.table_schema = c.table_schema AND t.table_name = c.table_name
		            WHERE c.table_schema = 'public' AND t.table_type = 'BASE TABLE'
		              AND c.table_name <> 'schema_migrations'`},
		{"index", `SELECT indexname || ' = ' || indexdef FROM pg_indexes
		           WHERE schemaname = 'public' AND tablename <> 'schema_migrations'`},
		{"constraint", `SELECT conrelid::regclass::text || ' ' || conname || ' ' || pg_get_constraintdef(oid)
		                FROM pg_constraint
		                WHERE connamespace = 'public'::regnamespace
		                  AND conrelid::regclass::text <> 'schema_migrations'`},
		{"extension", `SELECT extname FROM pg_extension`},
	}

	c := f.conn()
	var lines []string
	for _, q := range queries {
		rows, err := c.Query(context.Background(), q.sql)
		if err != nil {
			f.t.Fatalf("snapshot %s: %v", q.label, err)
		}
		var got []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				rows.Close()
				f.t.Fatalf("snapshot %s scan: %v", q.label, err)
			}
			got = append(got, q.label+" "+s)
		}
		rows.Close()
		sort.Strings(got)
		lines = append(lines, got...)
	}
	return strings.Join(lines, "\n")
}

// versionsOnDisk is every migration's version, lowest first, read from the
// directory. Numbers may skip one: a branch that merges after another took its
// numbers keeps its own higher ones, and every step down is to the version
// before it on disk, not to one less.
func versionsOnDisk(t *testing.T) []int64 {
	t.Helper()
	entries, err := os.ReadDir(testMigrationsDir)
	if err != nil {
		t.Fatalf("read %s: %v", testMigrationsDir, err)
	}
	var versions []int64
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".up.sql") {
			continue
		}
		digits := name[:strings.IndexByte(name, '_')]
		v, err := strconv.ParseInt(digits, 10, 64)
		if err != nil {
			t.Fatalf("migration %q has no numeric version prefix", name)
		}
		versions = append(versions, v)
	}
	if len(versions) == 0 {
		t.Fatalf("no migrations found in %s", testMigrationsDir)
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] < versions[j] })
	return versions
}

// headVersion is the highest migration on disk, read from the directory rather
// than hardcoded so adding a migration does not silently stop being covered.
func headVersion(t *testing.T) int64 {
	t.Helper()
	versions := versionsOnDisk(t)
	return versions[len(versions)-1]
}

// versionBefore is the migration one step down from v leaves the database at,
// or noVersion below the first.
func versionBefore(t *testing.T, v int64) int64 {
	t.Helper()
	before := noVersion
	for _, w := range versionsOnDisk(t) {
		if w >= v {
			break
		}
		before = w
	}
	return before
}

func requireContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

// --- one step down ------------------------------------------------------

// `migrate down` is named after one migration and the Makefile calls it
// "Rollback last migration", but it called m.Down(), which unwinds the entire
// schema. On this repository it did not even manage that: it failed partway
// through 0001 and left the database recorded at -1 and dirty, at which point
// every later command refused and the database had to be dropped.
func TestMigrateDownStepsBackExactlyOneMigration(t *testing.T) {
	f := newMigrateFixture(t)
	head := headVersion(t)

	f.mustRun("up")
	f.assertAt(head)
	atHead := f.schemaSnapshot()

	out := f.mustRun("down")
	before := versionBefore(t, head)
	f.assertAt(before)

	// Silence here is how somebody runs it twice by accident.
	requireContains(t, out, strconv.FormatInt(head, 10), strconv.FormatInt(before, 10))

	if tables := f.applicationTables(); len(tables) == 0 {
		t.Fatalf("one step down emptied the schema; it rolled back everything")
	}

	f.mustRun("up")
	f.assertAt(head)
	if got := f.schemaSnapshot(); got != atHead {
		t.Errorf("schema did not return to head after down+up")
	}
}

// Somebody who left and came back has two rows with one address, which the
// constraint 0016 replaced cannot hold. Rolling back has to cope with that
// rather than leave the operator stuck on a failed migration.
func TestEmailMigrationRollsBackPastARejoinedMember(t *testing.T) {
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(16)

	ctx := context.Background()
	conn := f.conn()
	if _, err := conn.Exec(ctx, `
		WITH o AS (
			INSERT INTO organizations (name, subdomain) VALUES ('Rejoin', 'rejoin') RETURNING id
		)
		INSERT INTO users (org_id, email, password_hash, name, deleted_at)
		SELECT id, 'a@example.test', 'x', v.name, v.deleted_at::timestamptz
		FROM o, (VALUES ('left', '2024-03-01T00:00:00Z'), ('left again', '2024-04-01T00:00:00Z'), ('back', NULL)) AS v(name, deleted_at)
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	f.mustRun("down")
	f.assertAt(15)

	var email string
	if err := conn.QueryRow(ctx, `SELECT email FROM users WHERE name = 'back'`).Scan(&email); err != nil {
		t.Fatalf("read: %v", err)
	}
	if email != "a@example.test" {
		t.Errorf("the person still here lost their address: %q", email)
	}
}

// Tracking counts a task by completed_at, which tasks finished before it was
// kept reliably do not have. 0015 backfills them, and rolling back must not undo
// that: the value is true either way, and nothing else could restore it.
func TestScrumsMigrationBackfillsCompletedAtOnFinishedTasks(t *testing.T) {
	const scrumsVersion = 15

	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(scrumsVersion - 1)

	ctx := context.Background()
	conn := f.conn()

	if _, err := conn.Exec(ctx, `
		WITH o AS (
			INSERT INTO organizations (name, subdomain) VALUES ('Backfill', 'backfill') RETURNING id
		), u AS (
			INSERT INTO users (org_id, email, password_hash, name)
			SELECT id, 'a@example.test', 'x', 'A' FROM o RETURNING id, org_id
		)
		INSERT INTO tasks (org_id, reporter_id, title, status, updated_at, completed_at)
		SELECT org_id, id, v.title, v.status, v.updated_at::timestamptz, v.completed_at::timestamptz
		FROM u, (VALUES
			('finished long ago', 'done', '2024-03-01T00:00:00Z', NULL),
			('finished and tracked', 'done', '2024-03-01T00:00:00Z', '2024-02-01T00:00:00Z'),
			('still open', 'todo', '2024-03-01T00:00:00Z', NULL)
		) AS v(title, status, updated_at, completed_at)
	`); err != nil {
		t.Fatalf("seed tasks: %v", err)
	}

	check := func(when string) {
		t.Helper()
		for title, want := range map[string]string{
			"finished long ago":    "2024-03-01",
			"finished and tracked": "2024-02-01",
			"still open":           "",
		} {
			var got string
			if err := conn.QueryRow(ctx,
				`SELECT COALESCE(to_char(completed_at AT TIME ZONE 'UTC', 'YYYY-MM-DD'), '') FROM tasks WHERE title = $1`,
				title).Scan(&got); err != nil {
				t.Fatalf("load %q: %v", title, err)
			}
			if got != want {
				t.Errorf("%s: %q has completed_at %q, want %q", when, title, got, want)
			}
		}
	}

	f.mustRun("up")
	check("after up")
	f.mustRun("down")
	check("after down")
}

// Scrums already saved on the live database have to read the same after the Added
// to columns arrive, and rolling back must not leave an added-to task looking like
// somebody's own work.
func TestScrumAddedToMigrationKeepsSavedScrumsReadable(t *testing.T) {
	const addedToVersion = 21

	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(addedToVersion - 1)

	ctx := context.Background()
	conn := f.conn()
	if _, err := conn.Exec(ctx, `
		WITH o AS (
			INSERT INTO organizations (name, subdomain) VALUES ('Saved', 'saved') RETURNING id
		), s AS (
			INSERT INTO scrums (org_id, scope, held_by_name, done_since)
			SELECT id, 'org', 'Holder', NOW() FROM o RETURNING id
		), p AS (
			INSERT INTO scrum_participants (scrum_id, user_id, name, pending, ongoing, blocked, overdue, completed)
			SELECT id, '00000000-0000-0000-0000-000000000001', 'Alice', 1, 2, 3, 4, 5 FROM s
		)
		INSERT INTO scrum_entries (scrum_id, user_id, task_id, title, status, priority, overdue)
		SELECT id, '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000002', 'Kept', 'todo', 'high', false FROM s
	`); err != nil {
		t.Fatalf("seed scrum: %v", err)
	}

	f.mustRun("up")
	var pending, addedTo int
	var title string
	var flagged bool
	if err := conn.QueryRow(ctx, `
		SELECT p.pending, p.added_to, e.title, e.added_to
		FROM scrum_participants p JOIN scrum_entries e USING (scrum_id, user_id)
	`).Scan(&pending, &addedTo, &title, &flagged); err != nil {
		t.Fatalf("read old scrum after up: %v", err)
	}
	if pending != 1 || addedTo != 0 || title != "Kept" || flagged {
		t.Errorf("an old scrum reads as saved, with nothing added to, got %d %d %q %v", pending, addedTo, title, flagged)
	}

	// Now one that does record an added-to task.
	if _, err := conn.Exec(ctx, `
		INSERT INTO scrum_entries (scrum_id, user_id, task_id, title, status, priority, overdue, added_to)
		SELECT scrum_id, user_id, '00000000-0000-0000-0000-000000000003', 'Followed', 'todo', 'high', false, true
		FROM scrum_participants
	`); err != nil {
		t.Fatalf("seed added-to entry: %v", err)
	}
	f.downTo(addedToVersion - 1)
	var entries int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM scrum_entries WHERE title = 'Kept'`).Scan(&entries); err != nil {
		t.Fatalf("read after down: %v", err)
	}
	if entries != 1 {
		t.Errorf("the saved work survives rolling back, got %d", entries)
	}
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM scrum_entries WHERE title = 'Followed'`).Scan(&entries); err != nil {
		t.Fatalf("read after down: %v", err)
	}
	if entries != 0 {
		t.Error("without the column an added-to row would read as their own work")
	}
}

// A meeting nobody has held means nothing without its columns, while calls that
// really happened are history and stay.
func TestRollingBackStandingMeetingsDropsMeetingsNeverHeldAndKeepsCalls(t *testing.T) {
	const standingVersion = 19

	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(standingVersion)

	ctx := context.Background()
	conn := f.conn()
	if _, err := conn.Exec(ctx, `
		WITH o AS (
			INSERT INTO organizations (name, subdomain) VALUES ('Calls', 'calls') RETURNING id
		), u AS (
			INSERT INTO users (org_id, email, password_hash, name)
			SELECT id, 'a@example.test', 'x', 'A' FROM o RETURNING id, org_id
		)
		INSERT INTO calls (org_id, room_name, title, status, created_by, scheduled_start, scheduled_end)
		SELECT org_id, v.title, v.title, v.status, id, v.at::timestamptz, v.at::timestamptz
		FROM u, (VALUES
			('never held', 'scheduled', '2026-01-01T00:00:00Z'),
			('called off', 'cancelled', '2026-01-01T00:00:00Z'),
			('held', 'ended', '2026-01-01T00:00:00Z'),
			('plain call', 'ended', NULL)
		) AS v(title, status, at)
	`); err != nil {
		t.Fatalf("seed calls: %v", err)
	}

	f.mustRun("down")
	f.assertAt(standingVersion - 1)

	rows, err := conn.Query(ctx, `SELECT title FROM calls ORDER BY title`)
	if err != nil {
		t.Fatalf("read calls: %v", err)
	}
	titles, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("read calls: %v", err)
	}
	if strings.Join(titles, ",") != "held,plain call" {
		t.Errorf("want held,plain call, got %v", titles)
	}
}

// A second `down` has to move one more step, not become a full teardown once
// the first one has run.
func TestMigrateDownTwiceStepsBackTwice(t *testing.T) {
	f := newMigrateFixture(t)
	head := headVersion(t)

	f.mustRun("up")
	f.mustRun("down")
	once := versionBefore(t, head)
	f.assertAt(once)
	f.mustRun("down")
	f.assertAt(versionBefore(t, once))
}

// --- every migration in the chain --------------------------------------

// A broken down migration anywhere in the chain is the same trap as a broken
// 0001: it is only found by the operator who steps onto it. This walks the
// whole chain down one migration at a time, requiring each step to move the
// version by exactly one and to leave the database clean, and then builds it
// all back up and requires the schema to be the one it started from.
func TestEveryDownMigrationStepsBackCleanly(t *testing.T) {
	f := newMigrateFixture(t)
	head := headVersion(t)

	f.mustRun("up")
	f.assertAt(head)
	atHead := f.schemaSnapshot()

	versions := versionsOnDisk(t)
	for i := len(versions) - 1; i >= 0; i-- {
		v := versions[i]
		out, err := f.run("down")
		if err != nil {
			t.Fatalf("down from version %d: %v\noutput:\n%s", v, err, out)
		}
		if i > 0 {
			f.assertAt(versions[i-1])
			continue
		}
		got, dirty, present := f.recorded()
		if !present || got != noVersion || dirty {
			t.Fatalf("after rolling back 0001: recorded (%d, dirty=%v, present=%v), want (-1, false, true)", got, dirty, present)
		}
	}

	// The proof that 0001's down actually works: nothing of the schema is left.
	if tables := f.applicationTables(); len(tables) != 0 {
		t.Fatalf("rolling back every migration left tables behind: %v", tables)
	}

	f.mustRun("up")
	f.assertAt(head)
	if got := f.schemaSnapshot(); got != atHead {
		t.Errorf("schema differs after a full round trip through every migration")
	}
}

// --- down-all -----------------------------------------------------------

// Rolling everything back is still wanted sometimes, so it keeps a command —
// under a name nobody types by accident, and behind a confirmation.
func TestDownAllRollsBackEverythingAndUpRestoresIt(t *testing.T) {
	f := newMigrateFixture(t)
	head := headVersion(t)

	f.mustRun("up")
	atHead := f.schemaSnapshot()

	out, err := f.runWith(migrateEnv{In: strings.NewReader(f.dbName + "\n")}, "down-all")
	if err != nil {
		t.Fatalf("down-all: %v\noutput:\n%s", err, out)
	}

	// It has to say what is about to be lost before it does it.
	requireContains(t, out, f.dbName, strconv.FormatInt(head, 10))

	got, dirty, present := f.recorded()
	if !present || got != noVersion || dirty {
		t.Fatalf("after down-all: recorded (%d, dirty=%v, present=%v), want (-1, false, true)", got, dirty, present)
	}
	if tables := f.applicationTables(); len(tables) != 0 {
		t.Fatalf("down-all left tables behind: %v", tables)
	}

	f.mustRun("up")
	f.assertAt(head)
	if now := f.schemaSnapshot(); now != atHead {
		t.Errorf("schema did not come back after down-all + up")
	}
}

// The whole point of the rename is that the destructive one cannot be reached
// by a script, a habit or a typo.
func TestDownAllRefusesWithoutTheRightConfirmation(t *testing.T) {
	tests := []struct {
		name    string
		typed   string
		wantErr string
	}{
		{"nothing typed", "", "not confirmed"},
		{"a cheerful yes", "yes\n", "not confirmed"},
		{"someone else's database", "teamup_production\n", "not confirmed"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newMigrateFixture(t)
			head := headVersion(t)
			f.mustRun("up")

			out, err := f.runWith(migrateEnv{In: strings.NewReader(tc.typed)}, "down-all")
			if err == nil {
				t.Fatalf("down-all went ahead unconfirmed\noutput:\n%s", out)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error = %v, want it to mention %q", err, tc.wantErr)
			}
			f.assertAt(head)
			if len(f.applicationTables()) == 0 {
				t.Fatalf("an unconfirmed down-all dropped the schema anyway")
			}
		})
	}
}

// TEAMUP_ENV exists; a command that drops every table in the database is the
// one place it has to be consulted.
func TestDownAllRefusesInProductionEvenWhenConfirmed(t *testing.T) {
	f := newMigrateFixture(t)
	head := headVersion(t)
	f.mustRun("up")

	out, err := f.runWith(migrateEnv{
		Environment: "production",
		In:          strings.NewReader(f.dbName + "\n"),
	}, "down-all")
	if err == nil {
		t.Fatalf("down-all ran in production\noutput:\n%s", out)
	}
	requireContains(t, err.Error(), "production", "TEAMUP_ENV")

	f.assertAt(head)
	if len(f.applicationTables()) == 0 {
		t.Fatalf("down-all dropped the schema in production")
	}
}

// --- dirty state --------------------------------------------------------

// A migration that fails partway leaves golang-migrate marked dirty, and every
// later command refuses with "Dirty database version N. Fix and force
// version." — which does not say what to fix, or what to force it to. An
// operator meeting this for the first time drops the database.
func TestCommandsExplainADirtyDatabaseInsteadOfRepeatingTheLibrary(t *testing.T) {
	head := headVersion(t)

	for _, action := range []string{"up", "down", "down-all"} {
		t.Run(action, func(t *testing.T) {
			f := newMigrateFixture(t)
			f.mustRun("up")
			if _, err := f.conn().Exec(context.Background(),
				`UPDATE schema_migrations SET dirty = true`); err != nil {
				t.Fatalf("mark dirty: %v", err)
			}

			_, err := f.run(action)
			if err == nil {
				t.Fatalf("%s ran against a dirty database", action)
			}
			msg := err.Error()
			requireContains(t, msg,
				"dirty",                     // what happened
				strconv.FormatInt(head, 10), // which migration
				"teamup migrate force",      // how to get out
			)
		})
	}
}

// `version` and `force` are the two commands an operator reaches for when the
// database is dirty, so they are the two that must still work.
func TestVersionAndForceStillWorkOnADirtyDatabase(t *testing.T) {
	f := newMigrateFixture(t)
	head := headVersion(t)
	f.mustRun("up")
	if _, err := f.conn().Exec(context.Background(), `UPDATE schema_migrations SET dirty = true`); err != nil {
		t.Fatalf("mark dirty: %v", err)
	}

	out := f.mustRun("version")
	requireContains(t, out, strconv.FormatInt(head, 10), "dirty")

	f.mustRun("force", strconv.FormatInt(head, 10))
	f.assertAt(head)
}

// The reported failure left the database at version -1 and dirty, and
// `migrate version` printed "Version: 0, Dirty: false" — a version that has
// never existed, and the opposite of the truth about the dirty flag. That
// reading is what sends an operator to `DROP DATABASE`.
func TestVersionTellsTheTruthAtTheBottomOfTheChain(t *testing.T) {
	f := newMigrateFixture(t)
	f.mustRun("up")
	if _, err := f.conn().Exec(context.Background(),
		`UPDATE schema_migrations SET version = -1, dirty = true`); err != nil {
		t.Fatalf("plant the reported state: %v", err)
	}

	out := f.mustRun("version")
	if strings.Contains(out, "Version: 0") {
		t.Errorf("reported version 0 for a database at -1:\n%s", out)
	}
	requireContains(t, out, "dirty")
}

// A database with no migrations applied is not "version 0" either.
func TestVersionOnAnUntouchedDatabase(t *testing.T) {
	f := newMigrateFixture(t)
	out := f.mustRun("version")
	if strings.Contains(out, "Version: 0") {
		t.Errorf("reported version 0 for a database with no migrations:\n%s", out)
	}
	requireContains(t, out, "no migrations")
}

// `migrate force -1` is the documented escape hatch out of the state this
// ticket is about, and it could not be reached: `fmt.Sscanf` into a uint left
// the value at zero and its error was discarded, so both `force -- -1` and
// `force banana` reported "Forced version to 0" and recorded version 0 — a
// version with no migration file, which wedges `up` completely.
func TestForceRefusesAVersionItCannotParse(t *testing.T) {
	// "0" is the value the old parser fell back to on every one of these, and
	// the worst of them: version 0 has no migration file, so `up` afterwards
	// fails with "no migration found for version 0" and the database is stuck
	// harder than the dirty state it was supposed to escape.
	for _, arg := range []string{"banana", "3.5", "-2", "0", ""} {
		t.Run("force_"+arg, func(t *testing.T) {
			f := newMigrateFixture(t)
			head := headVersion(t)
			f.mustRun("up")

			if _, err := f.run("force", arg); err == nil {
				t.Fatalf("force %q was accepted", arg)
			}
			f.assertAt(head)
		})
	}
}

// Forcing back to "no migrations applied" is the way out of a failed 0001, so
// it has to be expressible without fighting the flag parser over a leading
// minus sign.
func TestForceCanRecordThatNoMigrationIsApplied(t *testing.T) {
	f := newMigrateFixture(t)
	f.mustRun("up")

	f.mustRun("force", "nil")
	got, dirty, present := f.recorded()
	if !present || got != noVersion || dirty {
		t.Fatalf("force nil: recorded (%d, dirty=%v, present=%v), want (-1, false, true)", got, dirty, present)
	}
}

// --- up -----------------------------------------------------------------

// `up` printed "Migrations applied successfully" whether it applied fourteen
// migrations or none, and never said what version it arrived at.
func TestUpReportsWhereItStartedAndWhereItArrived(t *testing.T) {
	f := newMigrateFixture(t)
	head := headVersion(t)

	out := f.mustRun("up")
	requireContains(t, out, strconv.FormatInt(head, 10))

	again := f.mustRun("up")
	if !strings.Contains(again, "no migrations to apply") && !strings.Contains(again, "already at") {
		t.Errorf("a second up claimed to have done something:\n%s", again)
	}
	f.assertAt(head)
}

// --- create -------------------------------------------------------------

// `migrate create` stamped a timestamp version onto a repository numbered
// 0001..0014, wrote into whatever `./migrations` meant from the caller's
// working directory, and accepted a name that cannot be a migration.
func TestCreateContinuesTheSequentialNumbering(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"0001_initial_schema", "0002_must_change_password"} {
		for _, suffix := range []string{".up.sql", ".down.sql"} {
			if err := os.WriteFile(filepath.Join(dir, name+suffix), []byte("SELECT 1;\n"), 0o644); err != nil {
				t.Fatalf("seed %s: %v", name, err)
			}
		}
	}

	var out bytes.Buffer
	err := executeMigrate(migrateEnv{
		MigrationsPath: "file://" + dir,
		Out:            &out,
		In:             strings.NewReader(""),
	}, []string{"create", "add", "widgets"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	for _, want := range []string{"0003_add_widgets.up.sql", "0003_add_widgets.down.sql"} {
		if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
			t.Errorf("expected %s: %v", want, err)
		}
	}
	requireContains(t, out.String(), "0003_add_widgets")
}

func TestCreateRejectsNamesThatCannotBeMigrations(t *testing.T) {
	for _, name := range []string{"../escape", "Has Spaces And Caps!", ""} {
		t.Run(fmt.Sprintf("%q", name), func(t *testing.T) {
			dir := t.TempDir()
			args := []string{"create"}
			if name != "" {
				args = append(args, name)
			}
			var out bytes.Buffer
			err := executeMigrate(migrateEnv{
				MigrationsPath: "file://" + dir,
				Out:            &out,
				In:             strings.NewReader(""),
			}, args)
			if err == nil {
				t.Fatalf("create %q was accepted", name)
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != 0 {
				t.Errorf("rejected name still wrote files: %v", entries)
			}
		})
	}
}

// Calls whose last person closed a laptop stayed active for ever, and everybody ever
// rung for one was busy on the calendar up to this minute.
func TestClosingStaleCallsLeavesLiveOnesMeetingsAndADownAlone(t *testing.T) {
	const closingVersion = 22
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(closingVersion - 1)
	conn := f.conn()
	ctx := context.Background()

	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (name, subdomain) VALUES ('Stale', 'stale') RETURNING id),
		u AS (INSERT INTO users (id, org_id, name, email, role, is_active)
		      SELECT '00000000-0000-0000-0000-0000000000a1', id, 'Ann', 'ann@stale.test', 'member', true FROM o RETURNING id, org_id)
		INSERT INTO calls (id, org_id, room_name, call_type, status, created_by, started_at, scheduled_start, scheduled_end)
		SELECT v.id, u.org_id, v.room, 'video', 'active', u.id, v.started, v.sched_start, v.sched_end FROM u, (VALUES
			('00000000-0000-0000-0000-0000000000c1'::uuid, 'old',     NOW() - interval '40 days', NULL::timestamptz, NULL::timestamptz),
			('00000000-0000-0000-0000-0000000000c2'::uuid, 'never',   NOW() - interval '40 days', NULL, NULL),
			('00000000-0000-0000-0000-0000000000c3'::uuid, 'today',   NOW() - interval '1 hour', NULL, NULL),
			('00000000-0000-0000-0000-0000000000c4'::uuid, 'meeting', NOW() - interval '40 days', NOW() - interval '40 days', NOW() - interval '39 days')
		) AS v(id, room, started, sched_start, sched_end)
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, err := conn.Exec(ctx, `
		WITH j AS (SELECT NOW() - interval '39 days' AS at)
		INSERT INTO call_sessions (call_id, user_id, participant_sid, joined_at)
		SELECT '00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000a1', 'PA_1', at FROM j
	`); err != nil {
		t.Fatalf("seed session: %v", err)
	}

	f.mustRun("up")

	statusOf := func(id string) (status string, ended *time.Time) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT status, ended_at FROM calls WHERE id = $1`, id).Scan(&status, &ended); err != nil {
			t.Fatal(err)
		}
		return status, ended
	}
	status, ended := statusOf("00000000-0000-0000-0000-0000000000c1")
	if status != "ended" || ended == nil || time.Since(*ended) < 38*24*time.Hour {
		t.Errorf("over as of the last thing known about it, got %s %v", status, ended)
	}
	if status, ended = statusOf("00000000-0000-0000-0000-0000000000c2"); status != "ended" || ended == nil {
		t.Errorf("nobody ever came, got %s %v", status, ended)
	}
	if status, _ = statusOf("00000000-0000-0000-0000-0000000000c3"); status != "active" {
		t.Errorf("a call today may be going on, got %s", status)
	}
	if status, _ = statusOf("00000000-0000-0000-0000-0000000000c4"); status != "active" {
		t.Errorf("a meeting is the sweep's to decide, got %s", status)
	}
	var open int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM call_sessions WHERE left_at IS NULL`).Scan(&open); err != nil {
		t.Fatal(err)
	}
	if open != 0 {
		t.Errorf("the session closed with the call, %d still open", open)
	}
	var trail int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM call_events WHERE type = 'left'`).Scan(&trail); err != nil {
		t.Fatal(err)
	}
	if trail != 1 {
		t.Errorf("the trail says they left, got %d", trail)
	}
	f.downTo(closingVersion - 1)
	if status, _ = statusOf("00000000-0000-0000-0000-0000000000c1"); status != "ended" {
		t.Errorf("rolling back does not resurrect a call, got %s", status)
	}
}

// Who added whom, and what schedule ran when, are extra knowledge. Rolling them back
// keeps the watchers and the meetings.
func TestRollingBackAddedByAndSchedulesKeepsTheRows(t *testing.T) {
	const addedByVersion = 23
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(addedByVersion - 1)
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (name, subdomain) VALUES ('Keep', 'keep') RETURNING id),
		u AS (INSERT INTO users (id, org_id, name, email, role, is_active)
		      SELECT '00000000-0000-0000-0000-0000000000a2', id, 'Ann', 'ann@keep.test', 'member', true FROM o RETURNING id, org_id),
		t AS (INSERT INTO tasks (id, org_id, title, reporter_id)
		      SELECT '00000000-0000-0000-0000-0000000000d1', org_id, 'Old', id FROM u RETURNING id),
		w AS (INSERT INTO task_watchers (task_id, user_id) SELECT t.id, u.id FROM t, u)
		INSERT INTO standing_meetings (org_id, name, time_of_day, time_zone, weekdays)
		SELECT org_id, 'Scrum', '09:00', 'UTC', '{1,2}' FROM u
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	f.mustRun("up")
	// Up goes to the newest migration, whichever that is by now.
	f.assertAt(headVersion(t))
	var addedBy *string
	if err := conn.QueryRow(ctx, `SELECT added_by::text FROM task_watchers`).Scan(&addedBy); err != nil {
		t.Fatal(err)
	}
	if addedBy == nil || *addedBy != "00000000-0000-0000-0000-0000000000a2" {
		t.Errorf("no notification was ever raised for it, so they followed it themself, got %v", addedBy)
	}
	var versions int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM standing_meeting_schedules`).Scan(&versions); err != nil {
		t.Fatal(err)
	}
	if versions != 1 {
		t.Errorf("an existing meeting starts with the schedule it has, got %d", versions)
	}

	f.downTo(addedByVersion - 1)
	var watchers, meetings int
	if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM task_watchers), (SELECT COUNT(*) FROM standing_meetings)`).Scan(&watchers, &meetings); err != nil {
		t.Fatal(err)
	}
	if watchers != 1 || meetings != 1 {
		t.Errorf("both are kept, got %d watchers and %d meetings", watchers, meetings)
	}
}

// Forwarded messages and profile pictures arrive in one migration. Going up
// leaves every message unforwarded; going back keeps the messages and puts
// anybody with an uploaded picture back to initials, because what pointed at
// the picture is gone.
func TestForwardedAndAvatarsMigrationIsReversible(t *testing.T) {
	const version = 25
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(version - 1)
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (name, subdomain) VALUES ('Fwd', 'fwd') RETURNING id),
		u AS (INSERT INTO users (id, org_id, name, email, role, is_active)
		      SELECT '00000000-0000-0000-0000-0000000000b1', id, 'Bea', 'bea@fwd.test', 'member', true FROM o RETURNING id, org_id),
		c AS (INSERT INTO channels (id, org_id, name, type, created_by)
		      SELECT '00000000-0000-0000-0000-0000000000c1', org_id, 'general', 'public', id FROM u RETURNING id)
		INSERT INTO messages (org_id, channel_id, user_id, content)
		SELECT u.org_id, c.id, u.id, 'before' FROM u, c
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	f.mustRun("up")
	var forwarded bool
	if err := conn.QueryRow(ctx, `SELECT forwarded FROM messages`).Scan(&forwarded); err != nil || forwarded {
		t.Fatalf("an existing message is not forwarded: %v %v", forwarded, err)
	}
	if _, err := conn.Exec(ctx, `
		INSERT INTO user_avatars (user_id, content_type, data) VALUES ('00000000-0000-0000-0000-0000000000b1', 'image/png', '\x89');
		UPDATE users SET avatar_url = '/api/users/00000000-0000-0000-0000-0000000000b1/avatar?v=1';
	`); err != nil {
		t.Fatal(err)
	}

	f.downTo(version - 1)
	var messages int
	var avatar *string
	if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM messages), (SELECT avatar_url FROM users)`).Scan(&messages, &avatar); err != nil {
		t.Fatal(err)
	}
	if messages != 1 || avatar != nil {
		t.Errorf("messages kept, picture back to initials: %d %v", messages, avatar)
	}
}

// Guest links go up empty beside existing calls, and going back takes the
// links and the record of guests with them, and leaves the calls.
func TestMeetingGuestsMigrationIsReversible(t *testing.T) {
	const version = 27
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(version - 1)
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (name, subdomain) VALUES ('Gst', 'gst') RETURNING id),
		u AS (INSERT INTO users (id, org_id, name, email, role, is_active)
		      SELECT '00000000-0000-0000-0000-0000000000b2', id, 'Gil', 'gil@gst.test', 'member', true FROM o RETURNING id, org_id)
		INSERT INTO calls (id, org_id, room_name, title, call_type, status, created_by)
		SELECT '00000000-0000-0000-0000-0000000000d1', org_id, 'room-g', 'Review', 'video', 'scheduled', id FROM u
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	f.mustRun("up")
	if _, err := conn.Exec(ctx, `
		INSERT INTO call_guest_links (call_id, org_id, token, passcode)
		SELECT id, org_id, 'tok', '123456' FROM calls;
		INSERT INTO call_guests (id, call_id, name) VALUES ('00000000-0000-0000-0000-0000000000e1', '00000000-0000-0000-0000-0000000000d1', 'Pat');
		INSERT INTO call_guest_attempts (call_id, ip) VALUES ('00000000-0000-0000-0000-0000000000d1', '203.0.113.9');
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO call_guest_links (call_id, org_id, token) SELECT id, org_id, 'tok' FROM calls`); err == nil {
		t.Errorf("one link per meeting, and tokens are unique")
	}

	f.downTo(version - 1)
	var calls int
	var linksLeft bool
	if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM calls), to_regclass('call_guest_links') IS NOT NULL`).Scan(&calls, &linksLeft); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || linksLeft {
		t.Errorf("calls kept, guest tables gone: %d %v", calls, linksLeft)
	}
}

// Direct links, rejoin keys and email invitations arrive beside existing guest
// links, which keep working; going back keeps the links and the guests.
func TestGuestInvitesMigrationIsReversible(t *testing.T) {
	const version = 28
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(version - 1)
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (name, subdomain) VALUES ('Inv', 'inv') RETURNING id),
		u AS (INSERT INTO users (id, org_id, name, email, role, is_active)
		      SELECT '00000000-0000-0000-0000-0000000000b3', id, 'Ivy', 'ivy@inv.test', 'member', true FROM o RETURNING id, org_id),
		c AS (INSERT INTO calls (id, org_id, room_name, title, call_type, status, created_by)
		      SELECT '00000000-0000-0000-0000-0000000000d2', org_id, 'room-i', 'Pitch', 'video', 'scheduled', id FROM u RETURNING id, org_id)
		INSERT INTO call_guest_links (call_id, org_id, token, passcode) SELECT id, org_id, 'tok-i', '123456' FROM c;
		INSERT INTO call_guests (id, call_id, name) VALUES ('00000000-0000-0000-0000-0000000000e2', '00000000-0000-0000-0000-0000000000d2', 'Pat');
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	f.mustRun("up")
	var direct *string
	if err := conn.QueryRow(ctx, `SELECT direct_token FROM call_guest_links`).Scan(&direct); err != nil || direct != nil {
		t.Fatalf("an existing link has no direct address yet: %v %v", direct, err)
	}
	if _, err := conn.Exec(ctx, `
		UPDATE call_guest_links SET direct_token = 'dir-i';
		UPDATE call_guests SET rejoin_hash = 'abc';
		INSERT INTO call_guest_invites (call_id, email, time_zone) VALUES ('00000000-0000-0000-0000-0000000000d2', 'pat@client.test', 'Asia/Kolkata');
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO call_guest_invites (call_id, email) VALUES ('00000000-0000-0000-0000-0000000000d2', 'pat@client.test')`); err == nil {
		t.Errorf("one invitation per address per meeting")
	}

	f.downTo(version - 1)
	var links, guests int
	if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM call_guest_links), (SELECT COUNT(*) FROM call_guests)`).Scan(&links, &guests); err != nil {
		t.Fatal(err)
	}
	if links != 1 || guests != 1 {
		t.Errorf("links and guests kept: %d %d", links, guests)
	}
}

// The built-in roles take the new list's defaults, and a role an organization
// made keeps what its old permissions meant; going back restores old names.
func TestRolePermissionsMigrationTranslatesOldNames(t *testing.T) {
	const version = 29
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(version - 1)
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (name, subdomain) VALUES ('Perm', 'perm') RETURNING id)
		INSERT INTO roles (id, org_id, name, permissions, is_system)
		SELECT gen_random_uuid(), id, n, p::jsonb, s FROM o, (VALUES
		    ('admin', '["org:manage","users:manage"]', true),
		    ('member', '["channels:read"]', true),
		    ('Scheduler', '["calls:manage","channels:read","nonsense"]', false)) AS v(n, p, s)
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	f.mustRun("up")
	perms := func(name string) string {
		var out string
		if err := conn.QueryRow(ctx, `SELECT COALESCE((SELECT string_agg(p, ',' ORDER BY p) FROM jsonb_array_elements_text(permissions) p), '') FROM roles WHERE name = $1`, name).Scan(&out); err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return out
	}
	// Every migration runs, so the admin also has what later ones gave it
	// (0050: attendance.review and attendance.view; 0051: notes.read_own;
	// 0060: leave.approve; 0069: storage.manage; 0079: api_keys.manage;
	// 0085: mail.manage).
	if got := perms("admin"); got != "api_keys.manage,attendance.review,attendance.view,calls.record,channels.all,leave.approve,mail.manage,meetings.all,members.manage,notes.read_all,notes.read_own,notes.settings,org.settings,roles.manage,storage.manage,tasks.all,teams.manage" {
		t.Errorf("admin: %s", got)
	}
	if got := perms("member"); got != "" {
		t.Errorf("member holds nothing extra: %q", got)
	}
	if got := perms("Scheduler"); got != "calls.record,meetings.all" {
		t.Errorf("a made-up role keeps its meaning and loses what meant nothing: %s", got)
	}
	f.downTo(version - 1)
	if got := perms("Scheduler"); got != "calls:manage" {
		t.Errorf("back to the old name: %s", got)
	}
}

// The tour column starts empty for everybody, so each person sees the tour once,
// and going back drops it without touching anybody.
func TestWelcomeTourMigrationIsReversible(t *testing.T) {
	const version = 30
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(version - 1)
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (name, subdomain) VALUES ('Tour', 'tour') RETURNING id)
		INSERT INTO users (org_id, email, name) SELECT id, 'already@tour.test', 'Already Here' FROM o
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	f.mustRun("up")
	var unseen int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE email = 'already@tour.test' AND tour_completed_at IS NULL`).Scan(&unseen); err != nil {
		t.Fatal(err)
	}
	if unseen != 1 {
		t.Errorf("somebody already here still sees the tour once: %d", unseen)
	}
	f.downTo(version - 1)
	var users int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE email = 'already@tour.test'`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if users != 1 {
		t.Errorf("going back keeps the people: %d", users)
	}
}

// Going back from recurring meetings keeps every occurrence made as an
// ordinary meeting, with the series' guests invited to the ones to come.
func TestMeetingSeriesMigrationIsReversible(t *testing.T) {
	const version = 63
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(version)
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (name, subdomain) VALUES ('Rec', 'rec') RETURNING id),
		u AS (INSERT INTO users (id, org_id, name, email, role, is_active)
		      SELECT '00000000-0000-0000-0000-0000000000c1', id, 'Rita', 'rita@rec.test', 'member', true FROM o RETURNING id, org_id),
		l AS (INSERT INTO meeting_series_guest_links (id, org_id, token, direct_token, passcode)
		      SELECT '00000000-0000-0000-0000-0000000000c9', org_id, 'tok-r', 'dir-r', '123456' FROM u RETURNING id),
		s AS (INSERT INTO meeting_series (id, org_id, created_by, title, time_zone, first_date, time_of_day, duration_minutes,
		          freq, weekdays, generated_from, generated_until, guest_link_id)
		      SELECT '00000000-0000-0000-0000-0000000000c2', u.org_id, u.id, 'Weekly', 'Asia/Kolkata', CURRENT_DATE, '16:00', 30,
		          'weekly', '{2}', NOW(), NOW() + interval '1 year', l.id FROM u, l RETURNING id, org_id, created_by)
		INSERT INTO calls (id, org_id, room_name, title, call_type, status, created_by, scheduled_start, scheduled_end, series_id, recurrence_id)
		SELECT gen_random_uuid(), org_id, 'room-' || n, 'Weekly', 'video', CASE WHEN n = 0 THEN 'ended' ELSE 'scheduled' END, created_by,
		       NOW() + (n * interval '7 days'), NOW() + (n * interval '7 days') + interval '30 minutes', id, NOW() + (n * interval '7 days')
		FROM s, generate_series(0, 2) AS n;
		INSERT INTO meeting_series_guest_invites (series_id, email, time_zone) VALUES ('00000000-0000-0000-0000-0000000000c2', 'pat@client.test', 'Asia/Kolkata');
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	var dup error
	_, dup = conn.Exec(ctx, `
		INSERT INTO calls (org_id, room_name, call_type, status, created_by, series_id, recurrence_id)
		SELECT org_id, 'room-dup', 'video', 'scheduled', created_by, series_id, recurrence_id FROM calls WHERE room_name = 'room-1'`)
	if dup == nil {
		t.Error("one row per occurrence")
	}

	f.downTo(version - 1)
	var calls, invited int
	if err := conn.QueryRow(ctx, `
		SELECT (SELECT COUNT(*) FROM calls WHERE title = 'Weekly'),
		       (SELECT COUNT(*) FROM call_guest_invites WHERE email = 'pat@client.test')`).Scan(&calls, &invited); err != nil {
		t.Fatal(err)
	}
	if calls != 3 || invited != 2 {
		t.Errorf("the occurrences stay as meetings, the guest invited to the two to come: %d %d", calls, invited)
	}
	f.mustRun("up")
	var series int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM meeting_series`).Scan(&series); err != nil || series != 0 {
		t.Errorf("up again from there: %d %v", series, err)
	}
}

// Calls from a conversation lose the conversation's name as their title, and
// only those: a typed title, a meeting's, and a title that is not exactly the
// name stay. Going back puts each one back as it was.
func TestCallNamesMigrationClearsOnlyConversationNames(t *testing.T) {
	const version = 64
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(version - 1)
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (name, subdomain) VALUES ('Names', 'names') RETURNING id)
		INSERT INTO users (id, org_id, name, email, role, is_active)
		SELECT x.id::uuid, o.id, x.name, x.email, 'member', true FROM o,
		(VALUES ('00000000-0000-0000-0000-0000000000d1', 'Olivia Owner', 'olivia@names.test'),
		        ('00000000-0000-0000-0000-0000000000d2', 'Bob Builder', 'bob@names.test')) AS x(id, name, email);
		INSERT INTO channels (id, org_id, name, type, created_by)
		SELECT x.id::uuid, o.id, x.name, x.type, '00000000-0000-0000-0000-0000000000d1'
		FROM organizations o,
		(VALUES ('00000000-0000-0000-0000-0000000000e1', NULL, 'dm'),
		        ('00000000-0000-0000-0000-0000000000e2', 'design', 'group')) AS x(id, name, type)
		WHERE o.subdomain = 'names';
		INSERT INTO channel_members (channel_id, user_id, role) VALUES
		('00000000-0000-0000-0000-0000000000e1', '00000000-0000-0000-0000-0000000000d1', 'owner'),
		('00000000-0000-0000-0000-0000000000e1', '00000000-0000-0000-0000-0000000000d2', 'owner'),
		('00000000-0000-0000-0000-0000000000e2', '00000000-0000-0000-0000-0000000000d1', 'member');
		INSERT INTO calls (id, org_id, channel_id, room_name, title, call_type, status, created_by, scheduled_start, scheduled_end)
		SELECT x.id::uuid, o.id, x.ch::uuid, 'room-' || x.id, x.title, 'audio', 'ended', '00000000-0000-0000-0000-0000000000d1',
		       CASE WHEN x.meeting THEN NOW() END, CASE WHEN x.meeting THEN NOW() + interval '1 hour' END
		FROM organizations o,
		(VALUES ('00000000-0000-0000-0000-0000000000f1', '00000000-0000-0000-0000-0000000000e1', 'Bob Builder', false),
		        ('00000000-0000-0000-0000-0000000000f2', '00000000-0000-0000-0000-0000000000e1', 'Olivia Owner', false),
		        ('00000000-0000-0000-0000-0000000000f3', '00000000-0000-0000-0000-0000000000e1', 'Planning with Bob', false),
		        ('00000000-0000-0000-0000-0000000000f4', '00000000-0000-0000-0000-0000000000e2', 'design', false),
		        ('00000000-0000-0000-0000-0000000000f5', '00000000-0000-0000-0000-0000000000e2', 'Design review', false),
		        ('00000000-0000-0000-0000-0000000000f6', '00000000-0000-0000-0000-0000000000e1', 'Bob Builder', true),
		        ('00000000-0000-0000-0000-0000000000f7', NULL, 'Bob Builder', false)) AS x(id, ch, title, meeting)
		WHERE o.subdomain = 'names';
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	titles := func() map[string]string {
		t.Helper()
		rows, err := conn.Query(ctx, `SELECT RIGHT(id::text, 2), COALESCE(title, '<none>') FROM calls ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]string{}
		for rows.Next() {
			var id, title string
			if err := rows.Scan(&id, &title); err != nil {
				t.Fatal(err)
			}
			out[id] = title
		}
		return out
	}
	before := titles()

	f.mustRun("up")
	after := titles()
	want := map[string]string{
		"f1": "<none>", // the other person, as the caller saw the conversation
		"f2": "<none>", // the caller, as a page on the other side would have saved it
		"f3": "Planning with Bob",
		"f4": "<none>", // the bare channel name
		"f5": "Design review",
		"f6": "Bob Builder", // a meeting's name is always typed
		"f7": "Bob Builder", // not from a conversation at all
	}
	for id, title := range want {
		if after[id] != title {
			t.Errorf("call %s after up: %q, want %q", id, after[id], title)
		}
	}
	if _, err := conn.Exec(ctx, `
		INSERT INTO call_events (call_id, type, user_id, at, detail)
		VALUES ('00000000-0000-0000-0000-0000000000f1', 'renamed', '00000000-0000-0000-0000-0000000000d1', NOW(), 'Kick-off');
		UPDATE calls SET title = 'Kick-off' WHERE id = '00000000-0000-0000-0000-0000000000f1'`); err != nil {
		t.Fatalf("a rename is on the log: %v", err)
	}

	f.downTo(version - 1)
	back := titles()
	for id, title := range before {
		if id != "f1" && back[id] != title {
			t.Errorf("call %s after down: %q, want %q", id, back[id], title)
		}
	}
	if back["f1"] != "Kick-off" {
		t.Errorf("a call renamed since keeps its new name: %q", back["f1"])
	}
	var renamed int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM call_events WHERE call_id = '00000000-0000-0000-0000-0000000000f1'`).Scan(&renamed); err != nil || renamed != 0 {
		t.Errorf("renaming goes off the log: %d %v", renamed, err)
	}
	f.mustRun("up")
	if got := titles()["f4"]; got != "<none>" {
		t.Errorf("up again from there: %q", got)
	}
}

// Migration 0100 (mail stage 11) keeps what the virus scanner said: the
// sources a block can come from, the marks a stored file can carry, and the
// reason infected for an import's problem. A block names nobody and nothing.
// Going back drops it all, and the problems listed as infected with it.
func TestVirusScanningMigrationIsReversible(t *testing.T) {
	const version = 100
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(version)
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (id, name, subdomain) VALUES ('00000000-0000-0000-0000-0000000000a1', 'Virus', 'virus') RETURNING id),
		m AS (INSERT INTO mailboxes (org_id, kind, name) SELECT id, 'shared', 'Sales' FROM o RETURNING id, org_id),
		i AS (INSERT INTO mail_imports (id, org_id, mailbox_id, source) SELECT '00000000-0000-0000-0000-0000000000a2', org_id, id, 'imap' FROM m RETURNING id)
		INSERT INTO mail_import_problems (import_id, reason, folder, signature) SELECT id, 'infected', 'INBOX', 'Win.Test.EICAR_HDB-1' FROM i;
		INSERT INTO virus_blocks (org_id, source, signature) VALUES ('00000000-0000-0000-0000-0000000000a1', 'drive', 'Win.Test.EICAR_HDB-1');
		INSERT INTO virus_blocks (org_id, source) VALUES ('00000000-0000-0000-0000-0000000000a1', 'mail_in');
		INSERT INTO virus_scanner_state (answering) VALUES (true);
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	refused := func(what, sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err == nil {
			t.Errorf("%s is refused", what)
		}
	}
	refused("a source not in the list", `INSERT INTO virus_blocks (source, signature) VALUES ('email', 'x')`)
	refused("a second scanner state", `INSERT INTO virus_scanner_state (id) VALUES (false)`)
	refused("an import problem of no known reason", `INSERT INTO mail_import_problems (import_id, reason, folder) VALUES ('00000000-0000-0000-0000-0000000000a2', 'sick', 'INBOX')`)
	var infected int
	if err := conn.QueryRow(ctx, `SELECT infected FROM mail_imports WHERE id = '00000000-0000-0000-0000-0000000000a2'`).Scan(&infected); err != nil || infected != 0 {
		t.Errorf("an import counts no infected message to start with: %d %v", infected, err)
	}
	var columns []string
	rows, err := conn.Query(ctx, `SELECT column_name FROM information_schema.columns WHERE table_name = 'virus_blocks' ORDER BY ordinal_position`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, c)
	}
	rows.Close()
	if got := strings.Join(columns, ","); got != "id,org_id,source,signature,created_at" {
		t.Errorf("a block is a count, naming nobody and nothing: %s", got)
	}
	for _, table := range []string{"attachments", "drive_items", "call_message_files"} {
		var def string
		if err := conn.QueryRow(ctx, `
			SELECT pg_get_constraintdef(c.oid) FROM pg_constraint c
			JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
			WHERE c.conrelid = $1::regclass AND c.contype = 'c' AND a.attname = 'scan'`, table).Scan(&def); err != nil {
			t.Errorf("%s.scan has a check: %v", table, err)
			continue
		}
		for _, mark := range []string{"clean", "too_large", "off"} {
			if !strings.Contains(def, "'"+mark+"'") {
				t.Errorf("%s.scan may be %s: %s", table, mark, def)
			}
		}
	}

	f.downTo(version - 1)
	var problems, tables, scanColumns int
	if err := conn.QueryRow(ctx, `
		SELECT (SELECT COUNT(*) FROM mail_import_problems),
		       (SELECT COUNT(*) FROM information_schema.tables WHERE table_name IN ('virus_blocks', 'virus_scanner_state')),
		       (SELECT COUNT(*) FROM information_schema.columns WHERE column_name = 'scan'
		            AND table_name IN ('attachments', 'drive_items', 'call_message_files'))`).Scan(&problems, &tables, &scanColumns); err != nil {
		t.Fatal(err)
	}
	if problems != 0 || tables != 0 || scanColumns != 0 {
		t.Errorf("going back drops the infected problem, the tables and the marks: %d %d %d", problems, tables, scanColumns)
	}
	refused("an infected problem after going back", `INSERT INTO mail_import_problems (import_id, reason, folder) VALUES ('00000000-0000-0000-0000-0000000000a2', 'infected', 'INBOX')`)
	f.mustRun("up")
	f.assertAt(versionsOnDisk(t)[len(versionsOnDisk(t))-1])
}

// Every command closes what it opened. The database driver held a connection
// of its own that nothing closed, so each command left one open until the
// process ended; the migration tests, running side by side, ran Postgres out of
// connections with them.
func TestCommandsLeaveNoConnectionOpen(t *testing.T) {
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.mustRun("version")
	f.mustRun("down")
	f.mustRun("up")

	c := f.conn()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var open int
		if err := c.QueryRow(context.Background(),
			`SELECT COUNT(*) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, f.dbName).Scan(&open); err != nil {
			t.Fatalf("count connections: %v", err)
		}
		if open == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d connections to %s are still open after the commands finished", open, f.dbName)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
