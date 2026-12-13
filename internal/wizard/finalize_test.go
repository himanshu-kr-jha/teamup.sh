package wizard

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/teamup/teamup/internal/testsupport"
)

// FinalizeSetup must reject bad data before it opens a transaction, so a
// Service with no database is enough to prove nothing gets written.
func TestFinalizeSetupRejectsIncompleteDataBeforeTouchingDB(t *testing.T) {
	svc := &Service{} // nil db: any DB access would panic

	err := svc.FinalizeSetup(context.Background(), Data{})
	if err == nil {
		t.Fatal("finalizing empty data must fail instead of creating a blank organization")
	}
	if !strings.Contains(err.Error(), "orgName") {
		t.Errorf("error should explain what is missing, got: %v", err)
	}
}

func TestFinalizeSetupRejectsShortPasswordBeforeTouchingDB(t *testing.T) {
	svc := &Service{}
	d := completeData()
	d.AdminPassword = "tooshort"

	if err := svc.FinalizeSetup(context.Background(), d); err == nil {
		t.Fatal("short admin password must be rejected")
	}
}

// testDB hands back a pool against an empty database. FinalizeSetup enforces
// a single organization per instance, so these tests genuinely need the clean
// slate the shared harness provides.
func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return testsupport.DB(t)
}

// serviceWithFakeStorage backs a Service with pool and a stand-in object
// store. FinalizeSetup provisions the bucket, and there is no MinIO in the
// test environment; the fake is what makes that step observable.
func serviceWithFakeStorage(pool *pgxpool.Pool) (*Service, *fakeObjectStore) {
	store := newFakeObjectStore()
	return &Service{db: pool, newStore: store.factory()}, store
}

func TestFinalizeSetupCreatesOrgAdminAndRoles(t *testing.T) {
	pool := testDB(t)
	svc, _ := serviceWithFakeStorage(pool)
	ctx := context.Background()

	data := completeData()
	data.OrgSubdomain = "finalize-creates"

	if err := svc.FinalizeSetup(ctx, data); err != nil {
		t.Fatalf("finalize: %v", err)
	}

	var orgID string
	var orgName string
	if err := pool.QueryRow(ctx,
		`SELECT id, name FROM organizations WHERE subdomain = $1`, data.OrgSubdomain,
	).Scan(&orgID, &orgName); err != nil {
		t.Fatalf("organization not created: %v", err)
	}
	if orgName != data.OrgName {
		t.Errorf("org name: got %q want %q", orgName, data.OrgName)
	}

	var adminName, adminEmail, adminRole, passwordHash string
	var isAdmin bool
	if err := pool.QueryRow(ctx,
		`SELECT name, email, role, is_admin, password_hash FROM users WHERE org_id = $1`, orgID,
	).Scan(&adminName, &adminEmail, &adminRole, &isAdmin, &passwordHash); err != nil {
		t.Fatalf("admin user not created: %v", err)
	}
	if adminName != data.AdminName || adminEmail != data.AdminEmail {
		t.Errorf("admin identity: got %q/%q want %q/%q", adminName, adminEmail, data.AdminName, data.AdminEmail)
	}
	if !isAdmin || adminRole != "owner" {
		t.Errorf("admin should be owner: role=%q is_admin=%v", adminRole, isAdmin)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(data.AdminPassword)); err != nil {
		t.Errorf("admin password hash does not verify: %v", err)
	}

	var roleCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM roles WHERE org_id = $1`, orgID).Scan(&roleCount); err != nil {
		t.Fatalf("count roles: %v", err)
	}
	if roleCount != 4 {
		t.Errorf("expected 4 default roles, got %d", roleCount)
	}

	// The admin must actually hold the owner role, or RBAC-gated features
	// are unreachable for the only account that exists.
	var linked int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM user_roles ur
		JOIN roles r ON r.id = ur.role_id
		WHERE r.org_id = $1 AND r.name = 'owner'
	`, orgID).Scan(&linked); err != nil {
		t.Fatalf("count user_roles: %v", err)
	}
	if linked != 1 {
		t.Errorf("admin should be assigned the owner role, got %d assignments", linked)
	}

	// No "oidc" row: section 6 of the December hardening stopped writing it.
	for _, key := range []string{"minio", "livekit", "vapid", "setup_complete"} {
		var n int
		if err := pool.QueryRow(ctx,
			`SELECT COUNT(*) FROM org_configs WHERE org_id = $1 AND key = $2`, orgID, key,
		).Scan(&n); err != nil {
			t.Fatalf("count config %s: %v", key, err)
		}
		if n != 1 {
			t.Errorf("config %q: got %d rows want 1", key, n)
		}
	}
}

// Spec 09 §7: setup must be re-runnable without exploding on unique constraints.
func TestFinalizeSetupIsIdempotent(t *testing.T) {
	pool := testDB(t)
	svc, _ := serviceWithFakeStorage(pool)
	ctx := context.Background()

	data := completeData()
	data.OrgSubdomain = "finalize-idempotent"

	if err := svc.FinalizeSetup(ctx, data); err != nil {
		t.Fatalf("first finalize: %v", err)
	}

	data.OrgName = "Acme Renamed"
	if err := svc.FinalizeSetup(ctx, data); err != nil {
		t.Fatalf("second finalize should succeed, got: %v", err)
	}

	var orgs int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM organizations WHERE subdomain = $1`, data.OrgSubdomain,
	).Scan(&orgs); err != nil {
		t.Fatalf("count orgs: %v", err)
	}
	if orgs != 1 {
		t.Errorf("re-running setup must not duplicate the org, got %d", orgs)
	}

	var orgID, name string
	if err := pool.QueryRow(ctx,
		`SELECT id, name FROM organizations WHERE subdomain = $1`, data.OrgSubdomain,
	).Scan(&orgID, &name); err != nil {
		t.Fatalf("load org: %v", err)
	}
	if name != "Acme Renamed" {
		t.Errorf("re-running setup should update the org name, got %q", name)
	}

	var users, roles int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE org_id = $1`, orgID).Scan(&users); err != nil {
		t.Fatalf("count users: %v", err)
	}
	if users != 1 {
		t.Errorf("re-running setup must not duplicate the admin, got %d", users)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM roles WHERE org_id = $1`, orgID).Scan(&roles); err != nil {
		t.Fatalf("count roles: %v", err)
	}
	if roles != 4 {
		t.Errorf("re-running setup must not duplicate roles, got %d", roles)
	}
}

// SetupGuardMiddleware checks completion outside the transaction, so two
// finalizes can race past it. A second, different organization must still be
// refused inside the transaction — otherwise an unauthenticated caller racing
// the operator lands a permanent owner account.
func TestFinalizeSetupRefusesASecondOrganization(t *testing.T) {
	pool := testDB(t)
	svc, _ := serviceWithFakeStorage(pool)
	ctx := context.Background()

	first := completeData()
	first.OrgSubdomain = "race-first"

	second := completeData()
	second.OrgSubdomain = "race-second"
	second.AdminEmail = "intruder@evil.test"

	if err := svc.FinalizeSetup(ctx, first); err != nil {
		t.Fatalf("first finalize: %v", err)
	}
	if err := svc.FinalizeSetup(ctx, second); err == nil {
		t.Fatal("a second organization must be refused on a provisioned instance")
	}

	var orgs int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM organizations`).Scan(&orgs); err != nil {
		t.Fatalf("count orgs: %v", err)
	}
	if orgs != 1 {
		t.Errorf("expected exactly one organization, got %d", orgs)
	}
}

// Nothing in the product creates the object storage bucket. The wizard's
// "Test connection" button does it as a side effect, so an instance nobody
// clicked that button on — every TEAMUP_AUTO_SETUP install — came up with
// /readyz reporting a missing bucket and every upload failing.
func TestFinalizeSetupCreatesTheObjectStorageBucket(t *testing.T) {
	pool := testDB(t)
	svc, store := serviceWithFakeStorage(pool)
	ctx := context.Background()

	data := completeData()
	data.OrgSubdomain = "finalize-bucket"

	if err := svc.FinalizeSetup(ctx, data); err != nil {
		t.Fatalf("finalize: %v", err)
	}

	if !store.hasBucket(data.MinIOBucket) {
		t.Fatalf("finalizing setup must create the bucket %q, buckets created: %v", data.MinIOBucket, store.made)
	}
}

// Storage that cannot be provisioned stops setup with a message saying so,
// rather than leaving an organization pointing at a bucket that is not there.
// The check runs before the transaction opens, so a Service with no database
// is enough to prove nothing was written.
func TestFinalizeSetupStopsWhenTheBucketCannotBeCreated(t *testing.T) {
	store := newFakeObjectStore()
	store.makeErr = errors.New("dial tcp 127.0.0.1:9000: connection refused")
	svc := &Service{newStore: store.factory()} // nil db: any DB access would panic

	data := completeData()
	err := svc.FinalizeSetup(context.Background(), data)
	if err == nil {
		t.Fatal("setup must not complete when the object storage bucket cannot be created")
	}
	if !strings.Contains(err.Error(), data.MinIOBucket) {
		t.Errorf("error should name the bucket %q, got: %v", data.MinIOBucket, err)
	}
}

func TestIsSetupCompleteReflectsOrganizations(t *testing.T) {
	pool := testDB(t)
	svc, _ := serviceWithFakeStorage(pool)
	ctx := context.Background()

	data := completeData()
	data.OrgSubdomain = "setup-complete-check"

	if err := svc.FinalizeSetup(ctx, data); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	complete, err := svc.IsSetupComplete(ctx)
	if err != nil {
		t.Fatalf("IsSetupComplete: %v", err)
	}
	if !complete {
		t.Error("setup should report complete once an organization exists")
	}
}
