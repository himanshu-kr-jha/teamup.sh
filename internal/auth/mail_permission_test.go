package auth

// The new permission for TeamUp Mail stage 1 (.scratch/mail/spec.md, section
// 1, MD-1; .scratch/mail/stage-1-test-contract.md). Written before the build.

import (
	"context"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

func TestMailManageIsOnTheRolesScreen(t *testing.T) {
	if PermMail != "mail.manage" {
		t.Fatalf("PermMail is mail.manage, got %q", PermMail)
	}
	i := slices.IndexFunc(Catalog, func(p Permission) bool { return p.Key == PermMail })
	if i < 0 {
		t.Fatalf("a custom role can be given mail.manage on the Roles screen")
	}
	p := Catalog[i]
	// In the Mail area, beside Read somebody else's mail (stage 8's review).
	if p.Area != "Mail" || p.Label != "Manage mail" {
		t.Errorf("in the Mail area, labelled Manage mail: %+v", p)
	}
	if j := slices.IndexFunc(Catalog, func(p Permission) bool { return p.Key == PermMailAccess }); j != i+1 {
		t.Errorf("Read somebody else's mail comes right after Manage mail: %d %d", i, j)
	}
	want := "Mail domains and their DNS, the relay, turning TeamUp Mail on, addresses, shared inboxes and the mail limits. Does not let anybody read somebody else's mail."
	if p.Description != want {
		t.Errorf("the description:\n got %q\nwant %q", p.Description, want)
	}
	for role, want := range map[string]bool{"owner": true, "admin": true, "manager": false, "member": false} {
		if got := (&UserContext{Roles: []string{role}}).Can(PermMail); got != want {
			t.Errorf("a session with only the %s role: Can(mail.manage) = %v", role, got)
		}
	}
}

// migrationGrant is the statement of 0080 that hands mail.manage to the
// existing admin roles, read from the migration itself so the test runs what
// production runs.
func migrationGrant(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../migrations/0080_mail_domains.up.sql")
	if err != nil {
		t.Fatalf("read migration 0080: %v", err)
	}
	stmt := regexp.MustCompile(`(?s)UPDATE roles SET permissions = permissions \|\| '\["mail\.manage"\]'::jsonb.*?;`).Find(raw)
	if stmt == nil {
		t.Fatalf("migration 0080 has no UPDATE that gives admin roles mail.manage")
	}
	return string(stmt)
}

// MD-1.
func TestMigrationGivesMailManageToSystemAdminsOnly(t *testing.T) {
	pool := testsupport.DB(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	// The organization as it was before 0080: its admin role without the key.
	if _, err := pool.Exec(ctx, `UPDATE roles SET permissions = permissions - 'mail.manage' WHERE org_id = $1`, org.ID); err != nil {
		t.Fatal(err)
	}
	plain, ticked := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO roles (id, org_id, name, permissions, is_system)
		VALUES ($1, $3, 'HR', '["leave.approve"]'::jsonb, false),
		       ($2, $3, 'Postmaster', '["mail.manage"]'::jsonb, false)`, plain, ticked, org.ID); err != nil {
		t.Fatal(err)
	}

	grant := migrationGrant(t)
	for range 2 { // a second run changes nothing
		if _, err := pool.Exec(ctx, grant); err != nil {
			t.Fatalf("run the migration's grant: %v", err)
		}
	}

	holds := func(id uuid.UUID) (bool, int) {
		var has bool
		var n int
		if err := pool.QueryRow(ctx, `
			SELECT permissions ? 'mail.manage',
			       (SELECT count(*) FROM jsonb_array_elements_text(permissions) p WHERE p = 'mail.manage')
			FROM roles WHERE id = $1`, id).Scan(&has, &n); err != nil {
			t.Fatal(err)
		}
		return has, n
	}
	if has, n := holds(org.RoleIDs["admin"]); !has || n != 1 {
		t.Errorf("MD-1: the system admin role gets mail.manage once (has %v, %d times)", has, n)
	}
	for _, name := range []string{"manager", "member"} {
		if has, _ := holds(org.RoleIDs[name]); has {
			t.Errorf("MD-1: the %s role does not get mail.manage", name)
		}
	}
	if has, _ := holds(plain); has {
		t.Errorf("MD-1: a custom role gets mail.manage only when it is ticked")
	}
	if has, n := holds(ticked); !has || n != 1 {
		t.Errorf("MD-1: a custom role with mail.manage ticked keeps it, once (has %v, %d times)", has, n)
	}
}
