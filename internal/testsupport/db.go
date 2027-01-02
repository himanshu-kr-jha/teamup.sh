// Package testsupport provides the shared harness for tests that need a real
// PostgreSQL database.
//
// It exists because every package used to carry its own copy of the same
// connect-and-skip helper, and all of those copies shared one database. Tests
// in different packages then interfered with each other - seeding an
// organization in one package broke another package's assertion that only one
// organization existed - and the suite had to be pinned to serial execution to
// hide it.
//
// Sharing one database and truncating between tests does not fix that: with
// packages running in parallel, two test binaries truncating the same tables
// deadlock against each other and wipe each other's fixtures mid-test. So each
// test binary gets its own database, cloned from the migrated one named by
// TEAMUP_TEST_DATABASE_URL, and truncates only within itself.
package testsupport

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/pgtypes"
)

// EnvDatabaseURL names the environment variable holding the DSN of a migrated
// database used as the template. Tests skip when it is unset, so
// `go test ./...` still works on a machine with no PostgreSQL.
const EnvDatabaseURL = "TEAMUP_TEST_DATABASE_URL"

// tablesToClean lists every table carrying test-visible state. TRUNCATE
// CASCADE handles ordering itself, but naming them explicitly keeps schema
// migrations honest: a new table holding state has to be added here.
var tablesToClean = []string{
	"health_failures", "health_report_sends", "org_health_settings", "virus_scanner_state", "virus_blocks", "attendance_reviews", "recovery_email_changes", "previous_sign_in_emails", "sign_in_notices", "field_checkins", "password_resets", "standing_rings", "leave_changes", "leave_periods", "org_holidays",
	"mail_access_sessions", "mail_calendar_invites", "mail_list_people", "mail_lists", "mail_inbox_watchers", "mail_handled", "mail_inbox_grants", "mail_out_of_office",
	"mail_sends", "mail_usage", "mail_app_passwords", "mail_addresses", "mailboxes", "mail_trusted_senders", "mail_notify_prefs",
	"mail_engine_jobs", "mail_dns_checks", "mail_domains", "org_mail_settings",
	"org_storage_settings", "storage_quotas", "drive_grants", "drive_uploads", "drive_items",
	"audit_logs", "linked_identities", "refresh_tokens", "signing_keys", "org_call_pictures", "org_configs",
	"notifications", "push_subscriptions", "user_presence",
	"call_message_files", "call_recordings", "recording_settings", "call_notes_changes", "call_events", "call_sessions", "call_knock_requests", "call_participants", "calls",
	"meeting_series_guest_invites", "meeting_series_invitees", "meeting_series", "meeting_series_guest_links", "standing_meeting_schedules", "standing_meeting_teams", "standing_meeting_people", "standing_meetings", "backup_runs", "calendar_blocks",
	"scrum_people_orders", "scrum_task_orders", "scrum_entries", "scrum_participants", "scrums",
	"sprint_tasks", "task_mail_sources", "task_branches", "task_key_aliases", "task_activities", "task_watchers", "task_attachments",
	"task_comments", "task_labels", "labels", "tasks", "sprints", "projects",
	"feed_inboxes", "feed_events", "feeds", "api_key_settings", "api_keys",
	"multipart_uploads", "attachments", "message_reactions", "messages",
	"channel_members", "channels", "team_members", "teams",
	"user_roles", "roles", "users", "organizations",
}

var (
	poolOnce sync.Once
	pool     *pgxpool.Pool
	poolErr  error
)

var unsafeDBChars = regexp.MustCompile(`[^a-z0-9_]`)

// callerPackage names the package under test, so each test binary gets its own
// database. Derived from the calling test file's directory.
func callerPackage() string {
	for skip := 2; skip < 12; skip++ {
		_, file, _, ok := runtime.Caller(skip)
		if !ok {
			break
		}
		if strings.Contains(file, "/internal/testsupport/") {
			continue
		}
		name := filepath.Base(filepath.Dir(file))
		return unsafeDBChars.ReplaceAllString(strings.ToLower(name), "_")
	}
	return "unknown"
}

// DB returns a pool against this package's own database, emptied first, or
// skips when no test database is configured.
//
// Isolation comes from the per-package clone plus the truncation; tests inside
// one package therefore must not call t.Parallel().
func DB(t *testing.T) *pgxpool.Pool {
	t.Helper()

	templateDSN := os.Getenv(EnvDatabaseURL)
	if templateDSN == "" {
		t.Skipf("set %s to run database tests (see `make test-db`)", EnvDatabaseURL)
	}

	pkg := callerPackage()
	poolOnce.Do(func() {
		pool, poolErr = openPackageDB(templateDSN, pkg)
	})
	if poolErr != nil {
		t.Fatalf("prepare test database for package %q: %v", pkg, poolErr)
	}

	Truncate(t, pool)
	return pool
}

// openPackageDB clones the migrated template into a database dedicated to this
// package and connects to it.
func openPackageDB(templateDSN, pkg string) (*pgxpool.Pool, error) {
	cfg, err := pgx.ParseConfig(templateDSN)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", EnvDatabaseURL, err)
	}
	template := cfg.Database
	clone := template + "_" + pkg

	// The template cannot be cloned while anything is connected to it, so the
	// administrative work happens on the maintenance database instead.
	adminCfg := cfg.Copy()
	adminCfg.Database = "postgres"
	admin, err := pgx.ConnectConfig(context.Background(), adminCfg)
	if err != nil {
		return nil, fmt.Errorf("connect maintenance database: %w", err)
	}
	defer func() { _ = admin.Close(context.Background()) }() // a test helper at the end of its life

	ctx := context.Background()
	// FORCE drops any connection left behind by an interrupted run.
	if _, err := admin.Exec(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE)`, clone)); err != nil {
		return nil, fmt.Errorf("drop %s: %w", clone, err)
	}
	if _, err := admin.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %q TEMPLATE %q`, clone, template)); err != nil {
		return nil, fmt.Errorf("clone %s from %s (is it migrated?): %w", clone, template, err)
	}

	// Build the pool from a parsed config rather than a connection string:
	// pgx's ConnString() returns the DSN it was parsed from, so overriding
	// .Database on a copy and handing back ConnString() silently reconnects to
	// the template - which is exactly the shared-database collision this
	// harness exists to prevent.
	poolCfg, err := pgxpool.ParseConfig(templateDSN)
	if err != nil {
		return nil, fmt.Errorf("parse pool config: %w", err)
	}
	poolCfg.ConnConfig.Database = clone
	// `go test ./...` runs a package per core at once, each with its own
	// pool, and pgx's default is a connection per core: on a 12-core machine
	// that is more than the test server's 100, and a package that connected
	// last failed with "too many clients". Six each is plenty for any test.
	poolCfg.MaxConns = 6
	// Tests send values exactly as the server does.
	poolCfg.AfterConnect = pgtypes.AfterConnect(poolCfg.AfterConnect)
	// And plan queries as the server does, which turns JIT off on every
	// connection (cmd/teamup/pool.go).
	poolCfg.ConnConfig.RuntimeParams["jit"] = "off"

	p, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", clone, err)
	}
	var connected string
	if err := p.QueryRow(ctx, `SELECT current_database()`).Scan(&connected); err != nil {
		p.Close()
		return nil, fmt.Errorf("ping %s: %w", clone, err)
	}
	if connected != clone {
		p.Close()
		return nil, fmt.Errorf("expected to be connected to %s but reached %s", clone, connected)
	}
	return p, nil
}

// Truncate empties every stateful table, returning the database to the state a
// freshly migrated instance is in.
//
// Work a previous test started in the background (a notification being
// written, a call event being recorded) can still be finishing when the next
// test empties the tables, and Postgres may then pick the TRUNCATE as the
// victim of a deadlock: main's CI failed on exactly that on 17 November 2026.
// The other side finishes in milliseconds, so a deadlock is tried again.
func Truncate(t *testing.T, p *pgxpool.Pool) {
	t.Helper()

	stmt := "TRUNCATE TABLE " + strings.Join(tablesToClean, ", ") + " RESTART IDENTITY CASCADE"
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		if _, err = p.Exec(context.Background(), stmt); err == nil || !isDeadlock(err) {
			break
		}
		time.Sleep(time.Duration(50*(attempt+1)) * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("truncate test database: %v", err)
	}
}

// isDeadlock says whether Postgres gave up on a statement to break a deadlock.
func isDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}
