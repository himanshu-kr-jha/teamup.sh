package org

// Mail stage 9 (.scratch/mail/spec.md, section 9): a person's email is never
// an address on TeamUp Mail, whatever the organization's own mail setting,
// and the owner never gets one by a change of role.

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// An organization without mailboxes adds nobody, by hand or by CSV, whose
// email is a work address in another organization on the server.
func TestAddMemberRefusesATeamUpMailAddressAnywhere(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	mailOrg := testsupport.SeedOrg(t, pool)
	work := "asha@w" + uuid.NewString()[:8] + ".test"
	asha := testsupport.SeedUser(t, pool, mailOrg, "asha-"+uuid.NewString()[:6]+"@personal.test", "member")
	testsupport.GiveWorkAddress(t, pool, mailOrg.ID, asha, work)

	plain := testsupport.SeedOrg(t, pool)
	_, _, err := svc.AddMember(ctx, plain.ID, "Asha Again", strings.ToUpper(work), "member")
	if err == nil || apperrors.GetFields(err)["email"] != SentencePersonalOnMail {
		t.Errorf("adding by hand: %v", err)
	}
	outcomes, err := svc.ImportMembers(ctx, plain.ID, everything, "name,email\nAsha Again,"+work+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Status == ImportCreated || !strings.Contains(outcomes[0].Message, "not an address on TeamUp Mail") {
		t.Errorf("by CSV: %+v", outcomes)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE org_id = $1 AND LOWER(email) = $2`, plain.ID, work).Scan(&n); err != nil || n != 0 {
		t.Errorf("no account is made: %d %v", n, err)
	}
}

// With mailboxes on, nobody whose email is on TeamUp Mail becomes the owner:
// the owner's reset links would go there.
func TestOwnerRoleNeedsAnOutsideEmail(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	o := testsupport.SeedOrg(t, pool)
	domain := "w" + uuid.NewString()[:8] + ".test"
	testsupport.GiveWorkAddress(t, pool, o.ID, o.OwnerID, "olivia@"+domain)
	onMail := testsupport.SeedUser(t, pool, o, "ravi@"+domain, "member")
	outside := testsupport.SeedUser(t, pool, o, "sam-"+uuid.NewString()[:6]+"@personal.test", "member")

	err := svc.AssignRole(ctx, o.ID, onMail, o.RoleIDs["owner"], o.OwnerID, []string{"*"})
	if !apperrors.IsCode(err, apperrors.CodeConflict) || !strings.Contains(apperrors.PublicMessage(err, ""), "outside TeamUp Mail") {
		t.Errorf("an owner whose email is on the mail domain: %v", err)
	}
	if err := svc.AssignRole(ctx, o.ID, outside, o.RoleIDs["owner"], o.OwnerID, []string{"*"}); err != nil {
		t.Errorf("an owner with an outside email: %v", err)
	}
	if err := svc.AssignRole(ctx, o.ID, onMail, o.RoleIDs["admin"], o.OwnerID, []string{"*"}); err != nil {
		t.Errorf("any other role: %v", err)
	}
}
