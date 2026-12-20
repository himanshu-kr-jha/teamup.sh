package mailbox

// MB-5 to MB-7: role addresses, a changed address that keeps delivering, and
// an address used before that moves only with the administrator's agreement.

import (
	"net/http"
	"testing"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MB-5: a role name such as postmaster@ is refused as a person's address and
// delivers to the holders of mail.manage.
func TestRoleAddressDeliversToMailAdmins(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()

	code, out := w.call(w.mia, http.MethodPut, "/api/mail/admin/people/"+asha.String()+"/address",
		map[string]any{"localPart": "postmaster", "domainId": w.domainID})
	if fields, _ := out["fields"].(map[string]any); code != http.StatusBadRequest || fields["localPart"] == nil {
		t.Fatalf("postmaster as a person's address: %d %v", code, out)
	}

	subject := "for the postmaster " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "postmaster@" + w.domainName, Subject: subject, Verdict: mailtest.Ham})
	// Mia (admin) and Olivia (owner) manage mail; Asha and Sam do not.
	if folder := w.waitFor(w.mia, subject); folder != "inbox" {
		t.Errorf("postmaster@ reaches Mia's Inbox, not %q", folder)
	}
	w.waitFor(w.org.OwnerID, subject)
	abuse := "for abuse " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "abuse@" + w.domainName, Subject: abuse, Verdict: mailtest.Ham})
	w.waitFor(w.mia, abuse)
	list, err := w.engine.Emails(w.ctx(), w.account(asha).ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		if e.Subject == subject || e.Subject == abuse {
			t.Errorf("a person who does not manage mail got the role address's mail")
		}
	}
}

// MB-6: changing a main address keeps the old one delivering into the same
// mailbox, listed as old.
func TestChangedAddressKeepsDelivering(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	_, secret := w.appPassword(asha, "Thunderbird")

	out := w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/people/"+asha.String()+"/address",
		map[string]any{"localPart": "A.Patel", "domainId": w.domainID})
	if out["address"] != "a.patel@"+w.domainName || out["old"] != "asha.patel@"+w.domainName {
		t.Fatalf("the change: %v", out)
	}
	w.jobs()

	acc := w.account(asha)
	if acc.Email != "a.patel@"+w.domainName {
		t.Errorf("the account is renamed after the new address: %s", acc.Email)
	}
	if len(acc.Aliases) != 1 || acc.Aliases[0].Name != "asha.patel" {
		t.Errorf("the old address is an alias on the same account: %+v", acc.Aliases)
	}
	subject := "to the old address " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "asha.patel@" + w.domainName, Subject: subject, Verdict: mailtest.Ham})
	if folder := w.waitFor(asha, subject); folder != "inbox" {
		t.Errorf("mail to the old address arrives in the same Inbox, not %q", folder)
	}
	// Her mail app signs in by the new address with the same app password.
	if err := mailtest.IMAPLogin(t, "a.patel@"+w.domainName, secret); err != nil {
		t.Errorf("signing in by the new address: %v", err)
	}

	me := w.must(http.StatusOK, asha, http.MethodGet, "/api/mail/me", nil)
	addrs, _ := me["addresses"].([]any)
	kinds := map[string]string{}
	for _, a := range addrs {
		m := a.(map[string]any)
		kinds[m["address"].(string)] = m["kind"].(string)
	}
	if kinds["a.patel@"+w.domainName] != "main" || kinds["asha.patel@"+w.domainName] != "old" {
		t.Errorf("the person sees both, the old one as old: %v", kinds)
	}
	list := w.must(http.StatusOK, w.mia, http.MethodGet, "/api/mail/admin/addresses?q=asha", nil)
	found := false
	for _, a := range list["addresses"].([]any) {
		m := a.(map[string]any)
		if m["address"] == "asha.patel@"+w.domainName && m["kind"] == "old" && m["reserved"] == true {
			found = true
		}
	}
	if !found {
		t.Errorf("the administrator's list shows the old address as old and reserved: %v", list)
	}
	// The person cannot change it themselves.
	if code, _ := w.call(asha, http.MethodPut, "/api/mail/admin/people/"+asha.String()+"/address",
		map[string]any{"localPart": "queen", "domainId": w.domainID}); code != http.StatusForbidden {
		t.Errorf("a person changing their own address answered %d", code)
	}
	var audits int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.address_changed' AND user_id = $2`, w.org.ID, w.mia).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("one audit row: %d %v", audits, err)
	}
}

// MB-7: an address used before cannot be given to somebody else without
// confirm; with it, it moves and an audit row is written.
func TestUsedAddressNeedsConfirmToRelease(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	ravi := w.person("Ravi Kumar")
	w.domain()
	w.turnOn()
	path := "/api/mail/admin/people/" + ravi.String() + "/address"

	// A live main address is somebody's: refused, and never given away.
	code, out := w.call(w.mia, http.MethodPut, path, map[string]any{"localPart": "asha.patel", "domainId": w.domainID, "confirm": true})
	if code != http.StatusConflict || out["error"] != SentenceTaken("asha.patel@"+w.domainName, "Asha Patel") || out["reserved"] == true {
		t.Fatalf("Asha's address: %d %v", code, out)
	}

	// Asha moves to a new address; her old one is reserved.
	w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/people/"+asha.String()+"/address", map[string]any{"localPart": "asha", "domainId": w.domainID})
	code, out = w.call(w.mia, http.MethodPut, path, map[string]any{"localPart": "asha.patel", "domainId": w.domainID})
	if code != http.StatusConflict || out["error"] != SentenceReserved("asha.patel@"+w.domainName) || out["reserved"] != true {
		t.Fatalf("without confirm: %d %v", code, out)
	}
	if got := w.address(ravi); got != "ravi.kumar@"+w.domainName {
		t.Fatalf("nothing changed: %s", got)
	}

	w.must(http.StatusOK, w.mia, http.MethodPut, path, map[string]any{"localPart": "asha.patel", "domainId": w.domainID, "confirm": true})
	w.jobs()
	if got := w.address(ravi); got != "asha.patel@"+w.domainName {
		t.Errorf("with confirm it moves: %s", got)
	}
	if acc := w.account(ravi); acc.Email != "asha.patel@"+w.domainName {
		t.Errorf("the engine delivers it to Ravi: %+v", acc)
	}
	if acc := w.account(asha); len(acc.Aliases) != 0 {
		t.Errorf("and no longer to Asha: %+v", acc.Aliases)
	}
	subject := "to the moved address " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "asha.patel@" + w.domainName, Subject: subject, Verdict: mailtest.Ham})
	w.waitFor(ravi, subject)
	var audits int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.address_released' AND user_id = $2`, w.org.ID, w.mia).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("the release is audited with the actor: %d %v", audits, err)
	}

	// The release route does the same for a reserved address on its own.
	var oldID string
	if err := w.pool.QueryRow(w.ctx(), `SELECT id FROM mail_addresses WHERE address = $1 AND released_at IS NULL`, "ravi.kumar@"+w.domainName).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	if code, _ := w.call(w.mia, http.MethodPost, "/api/mail/admin/addresses/"+oldID+"/release", map[string]any{}); code != http.StatusBadRequest {
		t.Errorf("releasing without confirm answered %d", code)
	}
	w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/addresses/"+oldID+"/release", map[string]any{"confirm": true})
	w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/people/"+asha.String()+"/address", map[string]any{"localPart": "ravi.kumar", "domainId": w.domainID})
}
