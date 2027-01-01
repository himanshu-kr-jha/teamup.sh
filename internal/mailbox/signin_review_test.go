package mailbox

// Mail stage 9, after review (27 December 2026): no address of any kind is
// anybody's email, everybody whose email is on TeamUp Mail gives an outside
// one before turning on, the administrator sees who could not be told, and
// an address used before is refused on the Add member dialog in words it
// can show. See .scratch/mail/stage-9-test-contract.md.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mail"
)

// A shared inbox, an alias and a team address are never anybody's email:
// that person's reset links would reach them.
func TestNoMailAddressIsAPersonsEmail(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	w.turnOn()
	// Ravi, in this organization, has an email on the domain (written
	// straight in: no screen gives one now).
	ravi := w.person("Ravi Kumar")
	w.setEmail(ravi, "orders@"+w.domainName)

	taken := "orders@" + w.domainName + " is taken by Ravi Kumar."
	code, out := w.call(w.mia, http.MethodPost, "/api/mail/admin/shared", map[string]any{"name": "Orders", "localPart": "orders", "domainId": w.domainID})
	if code != http.StatusConflict || fieldOf(out, "localPart") != taken {
		t.Errorf("a shared inbox: %d %v", code, out)
	}
	code, out = w.call(w.mia, http.MethodPost, "/api/mail/admin/aliases", map[string]any{"localPart": "orders", "domainId": w.domainID, "userIds": []uuid.UUID{w.sam}})
	if code != http.StatusConflict || fieldOf(out, "localPart") != taken {
		t.Errorf("an alias: %d %v", code, out)
	}
}

// An address used before and given away with the administrator's say-so is
// still never somebody's email.
func TestAReservedAddressGoesToNobodysEmail(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	w.turnOn()
	old := w.address(w.sam)
	w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/people/"+w.sam.String()+"/address",
		map[string]any{"localPart": "s.staff", "domainId": w.domainID})
	nina := w.person("Nina Nash")
	w.setEmail(nina, old)
	code, out := w.call(w.mia, http.MethodPut, "/api/mail/admin/people/"+w.org.OwnerID.String()+"/address",
		map[string]any{"localPart": strings.Split(old, "@")[0], "domainId": w.domainID, "confirm": true})
	if code != http.StatusConflict || fieldOf(out, "localPart") != old+" is taken by Nina Nash." {
		t.Errorf("giving Sam's old address to the owner while it is Nina's email: %d %v", code, out)
	}
}

// Turning on waits for an outside recovery email from everybody whose email
// is on TeamUp Mail (owner decision, 27 December 2026), naming each.
func TestTurningOnWaitsForEveryOutsideRecoveryEmail(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	ravi := w.person("Ravi Kumar")
	w.setEmail(ravi, "ravi@"+w.domainName)
	preview := w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/mailboxes/preview", nil)
	needs, _ := preview["needs"].([]any)
	named := 0
	for _, n := range needs {
		if strings.Contains(n.(string), "recovery email") || strings.Contains(n.(string), "personal email") {
			named++
			if n != NeedRecovery("Ravi Kumar") {
				t.Errorf("only Ravi is named: %v", needs)
			}
		}
	}
	if named != 1 {
		t.Errorf("the preview names Ravi once: %v", needs)
	}
	for _, raw := range preview["people"].([]any) {
		p := raw.(map[string]any)
		if (p["userId"] == ravi.String()) != (p["needsRecovery"] == true) {
			t.Errorf("only Ravi's row is marked: %v", p)
		}
	}
	code, out := w.call(w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{"overrides": []any{}})
	if code != http.StatusBadRequest || !strings.Contains(out["error"].(string), NeedRecovery("Ravi Kumar")) {
		t.Fatalf("turning on is refused: %d %v", code, out)
	}
	w.setEmail(ravi, "ravi-"+uuid.NewString()[:6]+"@personal.test")
	w.turnOn()
}

// failingNotices is TeamUp's own mail with the mail server refusing.
type failingNotices struct{ *recordingMailer }

func (f failingNotices) Send(context.Context, uuid.UUID, mail.Message) error {
	return errors.New("connection refused")
}

// The administrator sees who could not be told where they sign in now
// (owner decision, 27 December 2026).
func TestTurningOnShowsWhoCouldNotBeTold(t *testing.T) {
	w := newSignInWorld(t)
	w.svc.SetNotices(failingNotices{w.mailer})
	w.domain()
	w.turnOn()
	var notTold []any
	for range 100 {
		out := w.must(http.StatusOK, w.mia, http.MethodGet, "/api/mail/admin/mailboxes", nil)
		notTold, _ = out["notTold"].([]any)
		if len(notTold) == 3 {
			break
		}
		waitABit()
	}
	if len(notTold) != 3 {
		t.Fatalf("all three could not be told: %v", notTold)
	}
	first := notTold[0].(map[string]any)
	if first["name"] != "Mia Mailadmin" || first["email"] == "" || !strings.HasSuffix(first["address"].(string), "@"+w.domainName) {
		t.Errorf("each says who, their email and the address they were to be told: %v", first)
	}
	// Told after all (a new address, the mail server back): no longer listed.
	w.svc.SetNotices(w.mailer)
	w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/people/"+w.sam.String()+"/address",
		map[string]any{"localPart": "s.staff", "domainId": w.domainID})
	for range 100 {
		out := w.must(http.StatusOK, w.mia, http.MethodGet, "/api/mail/admin/mailboxes", nil)
		notTold, _ = out["notTold"].([]any)
		if len(notTold) == 2 {
			return
		}
		waitABit()
	}
	t.Errorf("Sam, told of his new address, is no longer listed: %v", notTold)
}

// An address used before is refused on the Add member dialog in words it
// shows under the field, with no box to tick there.
func TestNewMemberUsedAddressSaysChooseAnother(t *testing.T) {
	w := newSignInWorld(t)
	w.domain()
	w.turnOn()
	old := w.address(w.sam)
	w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/people/"+w.sam.String()+"/address",
		map[string]any{"localPart": "s.staff", "domainId": w.domainID})
	code, out := w.as(w.org.OwnerID, http.MethodPost, "/api/users",
		map[string]string{"name": "Nina Nash", "email": "nina-" + uuid.NewString()[:6] + "@personal.test", "workLocalPart": strings.Split(old, "@")[0]})
	if code != http.StatusConflict || fieldOf(out, "workLocalPart") != old+" was used before; choose another." {
		t.Errorf("an address used before: %d %v", code, out)
	}
}

func waitABit() { time.Sleep(100 * time.Millisecond) }
