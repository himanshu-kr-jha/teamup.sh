package audit

// ML-3: rows about mail access can be added to audit_logs and never changed
// or deleted, even by the table's owner (.scratch/mail/spec.md section 8;
// .scratch/mail/stage-8-test-contract.md). Written before the build.

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

// sentenceAppendOnly is what the database says.
const sentenceAppendOnly = "mail access audit rows cannot be changed or deleted"

// asOwner runs fn in a transaction as the role that owns audit_logs (the
// test's own role when it is the owner, as it is wherever the migrations ran
// as it), and rolls back.
func asOwner(t *testing.T, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	t.Helper()
	ctx := context.Background()
	var owner, me string
	if err := pool.QueryRow(ctx, `SELECT tableowner, current_user FROM pg_tables WHERE tablename = 'audit_logs'`).Scan(&owner, &me); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if owner != me {
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE `+pgx.Identifier{owner}.Sanitize()); err != nil {
			t.Fatalf("act as %s, the owner of audit_logs: %v", owner, err)
		}
	}
	return fn(tx)
}

// mailAccessRow writes one mail_access row as stage 8 does.
func mailAccessRow(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org) uuid.UUID {
	t.Helper()
	return mailAccessRowBy(t, pool, org, org.OwnerID)
}

func mailAccessRowBy(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, actor uuid.UUID) uuid.UUID {
	t.Helper()
	box := uuid.New()
	if err := Write(context.Background(), pool, Entry{
		OrgID: org.ID, ActorID: actor, Action: "mail_access.opened", ResourceType: "mail_access", ResourceID: &box,
		New: map[string]any{"mailboxId": box, "reason": "Legal hold for case 7", "until": "2026-12-27T10:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(), `SELECT id FROM audit_logs WHERE resource_id = $1`, box).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func refused(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s is refused by the database", what)
		return
	}
	if !strings.Contains(err.Error(), sentenceAppendOnly) {
		t.Errorf("%s is refused with %q: %v", what, sentenceAppendOnly, err)
	}
}

func TestMailAccessAuditCannotBeUpdated(t *testing.T) {
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	id := mailAccessRow(t, pool, org)
	ctx := context.Background()
	for _, stmt := range []string{
		`UPDATE audit_logs SET new_value = '{"reason": "nothing to see"}' WHERE id = $1`,
		`UPDATE audit_logs SET resource_type = 'storage' WHERE id = $1`,
		`UPDATE audit_logs SET user_id = NULL WHERE id = $1`,
		`UPDATE audit_logs SET created_at = created_at - INTERVAL '1 year' WHERE id = $1`,
	} {
		refused(t, asOwner(t, pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, stmt, id)
			return err
		}), stmt)
	}
	// The row is as it was written.
	var kind, reason string
	if err := pool.QueryRow(ctx, `SELECT resource_type, new_value->>'reason' FROM audit_logs WHERE id = $1`, id).Scan(&kind, &reason); err != nil {
		t.Fatal(err)
	}
	if kind != "mail_access" || reason != "Legal hold for case 7" {
		t.Errorf("the row is unchanged: %s %q", kind, reason)
	}
	// Deleting the person who acted would clear user_id: refused too, so
	// the actor of an opening is never lost.
	lena := testsupport.SeedUser(t, pool, org, "lena-"+uuid.NewString()[:6]+"@example.test", "member")
	mailAccessRowBy(t, pool, org, lena)
	refused(t, asOwner(t, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, lena)
		return err
	}), "deleting the actor for good")
}

func TestMailAccessAuditCannotBeDeleted(t *testing.T) {
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	id := mailAccessRow(t, pool, org)
	ctx := context.Background()
	refused(t, asOwner(t, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM audit_logs WHERE id = $1`, id)
		return err
	}), "DELETE of the row")
	refused(t, asOwner(t, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM audit_logs WHERE org_id = $1`, org.ID)
		return err
	}), "DELETE of the organization's rows")
	// Deleting the organization cascades to its audit rows, so it fails in
	// the database: closing such an organization is the operator's job.
	refused(t, asOwner(t, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM organizations WHERE id = $1`, org.ID)
		return err
	}), "deleting the organization")
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE id = $1`, id).Scan(&n); err != nil || n != 1 {
		t.Errorf("the row is still there: %d %v", n, err)
	}
	// TRUNCATE, which fires no row trigger and needs the right to empty the
	// whole table, is the only way (the test support empties it so).
	if err := asOwner(t, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `TRUNCATE audit_logs`)
		return err
	}); err != nil {
		t.Errorf("TRUNCATE empties the table: %v", err)
	}
}

func TestOtherAuditRowsUnaffected(t *testing.T) {
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	ctx := context.Background()
	kept := mailAccessRow(t, pool, org)
	for _, kind := range []string{"storage", "mail", ""} {
		target := uuid.New()
		if err := Write(ctx, pool, Entry{OrgID: org.ID, ActorID: org.OwnerID, Action: "something.changed", ResourceType: kind,
			ResourceID: &target, New: map[string]any{"n": 1}}); err != nil {
			t.Fatal(err)
		}
		// An UPDATE really changes the row (the trigger lets it through
		// with its new values, not the old ones).
		tag, err := pool.Exec(ctx, `UPDATE audit_logs SET new_value = '{"n": 2}' WHERE resource_id = $1`, target)
		if err != nil || tag.RowsAffected() != 1 {
			t.Errorf("a %q row can be updated: %v %d", kind, err, tag.RowsAffected())
		}
		var n string
		if err := pool.QueryRow(ctx, `SELECT new_value->>'n' FROM audit_logs WHERE resource_id = $1`, target).Scan(&n); err != nil || n != "2" {
			t.Errorf("the update of a %q row took effect: %q %v", kind, n, err)
		}
		tag, err = pool.Exec(ctx, `DELETE FROM audit_logs WHERE resource_id = $1`, target)
		if err != nil || tag.RowsAffected() != 1 {
			t.Errorf("a %q row can be deleted: %v %d", kind, err, tag.RowsAffected())
		}
	}
	// A user with no mail access rows can still be deleted for good, which
	// clears user_id on their other rows.
	gone := testsupport.SeedUser(t, pool, org, "gone-"+uuid.NewString()[:6]+"@example.test", "member")
	target := uuid.New()
	if err := Write(ctx, pool, Entry{OrgID: org.ID, ActorID: gone, Action: "something.changed", ResourceType: "storage", ResourceID: &target}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, gone); err != nil {
		t.Errorf("a user whose rows are not about mail access can be deleted: %v", err)
	}
	var actor *uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT user_id FROM audit_logs WHERE resource_id = $1`, target).Scan(&actor); err != nil || actor != nil {
		t.Errorf("their row keeps no actor: %v %v", actor, err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE id = $1`, kept).Scan(&n); err != nil || n != 1 {
		t.Errorf("the mail access row is untouched: %d %v", n, err)
	}
}
