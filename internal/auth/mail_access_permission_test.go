package auth

// The permission for TeamUp Mail stage 8, audited access (.scratch/mail/spec.md
// section 8, ML-10; .scratch/mail/stage-8-test-contract.md). Written before
// the build.

import (
	"context"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// ML-10: migration 0086 gives mail.access to no role; the built-in admin
// role does not start with it, so only the owner (who holds "*") has it until
// somebody ticks it for a role.
func TestMigrationGivesMailAccessToNoAdmin(t *testing.T) {
	if PermMailAccess != "mail.access" {
		t.Fatalf("PermMailAccess is mail.access, got %q", PermMailAccess)
	}
	i := slices.IndexFunc(Catalog, func(p Permission) bool { return p.Key == PermMailAccess })
	if i < 0 {
		t.Fatalf("a role can be given mail.access on the Roles screen")
	}
	p := Catalog[i]
	if p.Label != "Read somebody else's mail" ||
		p.Description != "Open another person's mailbox read-only, for a legal hold or an investigation. Every opening is recorded and cannot be deleted." {
		t.Errorf("the spec's label and description: %+v", p)
	}
	if !IsPermission(PermMailAccess) {
		t.Errorf("mail.access can be ticked for a role")
	}

	// The migration itself writes no role.
	raw, err := os.ReadFile("../../migrations/0086_mail_access.up.sql")
	if err != nil {
		t.Fatalf("read migration 0086: %v", err)
	}
	if regexp.MustCompile(`(?i)(UPDATE|INSERT\s+INTO)\s+roles\b`).Match(raw) {
		t.Errorf("migration 0086 changes no role")
	}

	// The built-in roles: only the owner has it, through "*".
	for _, d := range DefaultRolePermissions() {
		has := slices.Contains(d.Permissions, PermMailAccess)
		if has {
			t.Errorf("the built-in %s role does not start with mail.access", d.Name)
		}
	}
	for role, want := range map[string]bool{"owner": true, "admin": false, "manager": false, "member": false} {
		if got := (&UserContext{Roles: []string{role}}).Can(PermMailAccess); got != want {
			t.Errorf("a session with only the %s role: Can(mail.access) = %v", role, got)
		}
	}
	// mail.manage is not mail.access.
	if (&UserContext{Permissions: []string{PermMail}}).Can(PermMailAccess) {
		t.Errorf("mail.manage does not give mail.access")
	}
	// Only somebody who holds it may hand it on.
	if Grants(adminPermissions(), PermMailAccess) {
		t.Errorf("an admin with the default permissions cannot give mail.access")
	}
	if !Grants([]string{Every}, PermMailAccess) {
		t.Errorf("the owner can give mail.access")
	}

	// Every role in a migrated database, and those an organization starts
	// with, are without it.
	pool := testsupport.DB(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM roles WHERE permissions ? 'mail.access'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("no role holds mail.access: %d do", n)
	}
	// A role it is ticked for holds it, and its holders can use it.
	ticked := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO roles (id, org_id, name, permissions, is_system)
		VALUES ($1, $2, 'Legal', '["mail.access"]'::jsonb, false)`, ticked, org.ID); err != nil {
		t.Fatal(err)
	}
	lena := testsupport.SeedUser(t, pool, org, "lena-"+uuid.NewString()[:6]+"@example.test", "member")
	if _, err := pool.Exec(ctx, `INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)`, lena, ticked); err != nil {
		t.Fatal(err)
	}
	s := &Service{db: pool}
	perms, err := s.PermissionsOf(ctx, lena)
	if err != nil {
		t.Fatal(err)
	}
	if !(&UserContext{Permissions: perms}).Can(PermMailAccess) {
		t.Errorf("a person given the ticked role can read somebody else's mail: %v", perms)
	}
	admin := testsupport.SeedUser(t, pool, org, "admin-"+uuid.NewString()[:6]+"@example.test", "admin")
	perms, err = s.PermissionsOf(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if (&UserContext{Permissions: perms}).Can(PermMailAccess) {
		t.Errorf("an admin cannot: %v", perms)
	}
}
