package audit

// The one function that writes to audit_logs, which has existed since
// migration 0001 with nothing writing to it. Written before the build, from
// .scratch/drive/spec.md ("internal/audit (new, small)") and Q-23; the names
// are in .scratch/drive/stage-1-test-contract.md.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

func TestQ23WriteRecordsWhoDidWhatFromWhatToWhat(t *testing.T) {
	pool := testsupport.DB(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	person := testsupport.SeedUser(t, pool, org, "ann-"+uuid.NewString()[:6]+"@example.test", "member")

	err := Write(ctx, pool, Entry{
		OrgID:        org.ID,
		ActorID:      org.OwnerID,
		Action:       "storage.person_quota_changed",
		ResourceType: "storage",
		ResourceID:   &person,
		Old:          map[string]any{"mode": "default", "quotaBytes": int64(5368709120)},
		New:          map[string]any{"mode": "custom", "quotaBytes": int64(21474836480)},
	})
	if err != nil {
		t.Fatalf("write: %v", err)
	}

	var (
		actor, resource *uuid.UUID
		action, kind    string
		oldRaw, newRaw  []byte
	)
	if err := pool.QueryRow(ctx, `
		SELECT user_id, action, resource_type, resource_id, old_value, new_value
		FROM audit_logs WHERE org_id = $1`, org.ID).Scan(&actor, &action, &kind, &resource, &oldRaw, &newRaw); err != nil {
		t.Fatalf("Q-23: one row was written: %v", err)
	}
	if actor == nil || *actor != org.OwnerID || action != "storage.person_quota_changed" || kind != "storage" || resource == nil || *resource != person {
		t.Errorf("Q-23: actor %v action %q type %q resource %v", actor, action, kind, resource)
	}
	var oldV, newV map[string]any
	_ = json.Unmarshal(oldRaw, &oldV)
	_ = json.Unmarshal(newRaw, &newV)
	if oldV["mode"] != "default" || oldV["quotaBytes"] != float64(5368709120) || newV["mode"] != "custom" || newV["quotaBytes"] != float64(21474836480) {
		t.Errorf("Q-23: old %v new %v", oldV, newV)
	}
}

// A change with no resource, no actor and no old value writes NULLs, and the
// writer works inside a caller's transaction, so an audit row commits or rolls
// back with the change it records.
func TestWriteTakesNullsAndATransaction(t *testing.T) {
	pool := testsupport.DB(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(ctx, tx, Entry{OrgID: org.ID, Action: "storage.org_quota_changed", ResourceType: "storage", New: map[string]any{"quotaBytes": nil}}); err != nil {
		t.Fatalf("write in a transaction: %v", err)
	}
	_ = tx.Rollback(ctx)
	var n int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE org_id = $1`, org.ID).Scan(&n)
	if n != 0 {
		t.Errorf("a rolled back change leaves no audit row: %d", n)
	}

	if err := Write(ctx, pool, Entry{OrgID: org.ID, Action: "storage.org_quota_changed", ResourceType: "storage", New: map[string]any{"quotaBytes": nil}}); err != nil {
		t.Fatal(err)
	}
	var actor, resource *uuid.UUID
	var oldRaw, newRaw []byte
	if err := pool.QueryRow(ctx, `SELECT user_id, resource_id, old_value, new_value FROM audit_logs WHERE org_id = $1`, org.ID).
		Scan(&actor, &resource, &oldRaw, &newRaw); err != nil {
		t.Fatal(err)
	}
	var newV map[string]any
	_ = json.Unmarshal(newRaw, &newV)
	if actor != nil || resource != nil || oldRaw != nil {
		t.Errorf("NULL actor, resource and old value: %v %v %q", actor, resource, oldRaw)
	}
	if v, ok := newV["quotaBytes"]; !ok || v != nil {
		t.Errorf("the new value as JSON, null kept: %q", newRaw)
	}
}
