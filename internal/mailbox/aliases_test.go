package mailbox

// MS-6 (and the part of MS-11 that is about aliases): an alias to one person
// is an extra address on their account; to several people it is a mailing
// list of their main addresses, kept in step when a main address changes.

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// listRecipients is who the engine's mailing list behind an address
// delivers to, read back from the engine.
func (w *world) listRecipients(addressID string) []string {
	w.t.Helper()
	var engineID *string
	if err := w.pool.QueryRow(w.ctx(), `SELECT engine_id FROM mail_lists WHERE address_id = $1`, addressID).Scan(&engineID); err != nil {
		w.t.Fatalf("the list of address %s: %v", addressID, err)
	}
	if engineID == nil {
		w.t.Fatalf("the list of address %s is not in the engine yet", addressID)
	}
	l, err := w.engine.MailingList(w.ctx(), *engineID)
	if err != nil {
		w.t.Fatalf("read the list from the engine: %v", err)
	}
	out := append([]string{}, l.Recipients...)
	slices.Sort(out)
	return out
}

// copies is how many messages with subject a person's mailbox holds.
func (w *world) copies(user uuid.UUID, subject string) int {
	w.t.Helper()
	list, err := w.engine.Emails(w.ctx(), w.account(user).ID, 100)
	if err != nil {
		w.t.Fatal(err)
	}
	n := 0
	for _, e := range list {
		if e.Subject == subject {
			n++
		}
	}
	return n
}

func (w *world) makeAlias(local string, people ...uuid.UUID) string {
	w.t.Helper()
	ids := make([]string, 0, len(people))
	for _, p := range people {
		ids = append(ids, p.String())
	}
	out := w.must(http.StatusCreated, w.mia, http.MethodPost, "/api/mail/admin/aliases",
		map[string]any{"localPart": local, "domainId": w.domainID, "userIds": ids})
	if out["address"] != local+"@"+w.domainName {
		w.t.Fatalf("the alias: %v", out)
	}
	w.jobs()
	return out["id"].(string)
}

// MS-6: an alias to two people delivers one copy to each Inbox; an alias to
// one person is an extra address on their account.
func TestAliasToTwoPeople(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	ravi := w.person("Ravi Kumar")
	w.domain()
	w.turnOn()

	// Without mail.manage every alias route answers 403.
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/mail/admin/aliases"},
		{http.MethodPost, "/api/mail/admin/aliases"},
		{http.MethodPut, "/api/mail/admin/aliases/" + uuid.NewString()},
		{http.MethodDelete, "/api/mail/admin/aliases/" + uuid.NewString()},
	} {
		if code, _ := w.call(w.sam, c.method, c.path, map[string]any{}); code != http.StatusForbidden {
			t.Errorf("%s %s without mail.manage answered %d", c.method, c.path, code)
		}
	}

	id := w.makeAlias("orders", asha, ravi)
	want := []string{w.address(asha), w.address(ravi)}
	slices.Sort(want)
	if got := w.listRecipients(id); !slices.Equal(got, want) {
		t.Fatalf("the list delivers to %v, want %v", got, want)
	}
	subject := "for the alias " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "orders@" + w.domainName, Subject: subject, Verdict: mailtest.Ham})
	if folder := w.waitFor(asha, subject); folder != "inbox" {
		t.Errorf("Asha's copy is in %q", folder)
	}
	if folder := w.waitFor(ravi, subject); folder != "inbox" {
		t.Errorf("Ravi's copy is in %q", folder)
	}
	if n := w.copies(asha, subject) + w.copies(ravi, subject); n != 2 {
		t.Errorf("one copy each, %d in all", n)
	}

	// To one person it is an extra address on their account, no list.
	one := w.makeAlias("billing", asha)
	var lists int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_lists WHERE address_id = $1`, one).Scan(&lists); err != nil || lists != 0 {
		t.Errorf("an alias to one person makes no list: %d %v", lists, err)
	}
	found := false
	for _, a := range w.account(asha).Aliases {
		found = found || a.Name == "billing"
	}
	if !found {
		t.Errorf("billing@ is an alias on Asha's account: %+v", w.account(asha).Aliases)
	}
	billing := "for billing " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "billing@" + w.domainName, Subject: billing, Verdict: mailtest.Ham})
	w.waitFor(asha, billing)

	// The administrator's list shows both, with the people.
	list := w.must(http.StatusOK, w.mia, http.MethodGet, "/api/mail/admin/aliases", nil)
	seen := map[string]int{}
	for _, a := range list["aliases"].([]any) {
		m := a.(map[string]any)
		seen[m["address"].(string)] = len(m["people"].([]any))
	}
	if seen["orders@"+w.domainName] != 2 || seen["billing@"+w.domainName] != 1 {
		t.Errorf("the aliases listed: %v", seen)
	}

	// An address somebody has is refused, and a role name too.
	if code, out := w.call(w.mia, http.MethodPost, "/api/mail/admin/aliases", map[string]any{
		"localPart": "asha.patel", "domainId": w.domainID, "userIds": []string{ravi.String()}}); code != http.StatusConflict {
		t.Errorf("an alias on Asha's own address answered %d %v", code, out)
	}
	if code, _ := w.call(w.mia, http.MethodPost, "/api/mail/admin/aliases", map[string]any{
		"localPart": "postmaster", "domainId": w.domainID, "userIds": []string{ravi.String()}}); code != http.StatusBadRequest {
		t.Errorf("an alias named postmaster answered %d", code)
	}

	// Changing who it goes to changes the list; one person turns it back
	// into an extra address; deleting it keeps the address reserved.
	w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/aliases/"+id, map[string]any{"userIds": []string{ravi.String()}})
	w.jobs()
	later := "after the change " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "orders@" + w.domainName, Subject: later, Verdict: mailtest.Ham})
	w.waitFor(ravi, later)
	if n := w.copies(asha, later); n != 0 {
		t.Errorf("Asha is off the alias but got %d copies", n)
	}
	w.must(http.StatusOK, w.mia, http.MethodDelete, "/api/mail/admin/aliases/"+id, nil)
	w.jobs()
	if code, out := w.call(w.mia, http.MethodPost, "/api/mail/admin/aliases", map[string]any{
		"localPart": "orders", "domainId": w.domainID, "userIds": []string{asha.String()}}); code != http.StatusConflict ||
		!strings.Contains(out["error"].(string), "was used before") {
		t.Errorf("a deleted alias is reserved: %d %v", code, out)
	}
	var audits int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.alias_changed' AND user_id = $2`, w.org.ID, w.mia).Scan(&audits); err != nil || audits < 4 {
		t.Errorf("each alias change is audited: %d %v", audits, err)
	}
}

// MS-6: changing one person's main address keeps the alias delivering to
// them, and the list names their new main address.
func TestAliasFollowsMainAddressChange(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	ravi := w.person("Ravi Kumar")
	w.domain()
	w.turnOn()
	id := w.makeAlias("support", asha, ravi)

	w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/people/"+ravi.String()+"/address",
		map[string]any{"localPart": "r.kumar", "domainId": w.domainID})
	w.jobs()

	want := []string{"asha.patel@" + w.domainName, "r.kumar@" + w.domainName}
	if got := w.listRecipients(id); !slices.Equal(got, want) {
		t.Fatalf("the list names %v, want %v", got, want)
	}
	subject := "after the move " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "support@" + w.domainName, Subject: subject, Verdict: mailtest.Ham})
	w.waitFor(asha, subject)
	w.waitFor(ravi, subject)
	if n := w.copies(ravi, subject); n != 1 {
		t.Errorf("Ravi gets one copy, not %d", n)
	}
}

// An alias whose list the engine made but whose id TeamUp never kept (the
// job stopped between the two) leaves no list behind when it goes to one
// person: the engine would otherwise keep the list, and refuse the address
// on the person's account as already taken.
func TestAliasLeavesNoListBehindWhenItsIDWasLost(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	ravi := w.person("Ravi Kumar")
	w.domain()
	w.turnOn()
	id := w.makeAlias("help", asha, ravi)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_lists SET engine_id = NULL WHERE address_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/aliases/"+id, map[string]any{"userIds": []string{asha.String()}})
	w.jobs()

	var domainEngine string
	if err := w.pool.QueryRow(w.ctx(), `SELECT engine_id FROM mail_domains WHERE id = $1`, w.domainID).Scan(&domainEngine); err != nil {
		t.Fatal(err)
	}
	lists, err := w.engine.MailingLists(w.ctx())
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range lists {
		if l.Name == "help" && l.DomainID == domainEngine {
			t.Errorf("the list behind help@ is gone from the engine: %+v", l)
		}
	}
	found := false
	for _, a := range w.account(asha).Aliases {
		found = found || a.Name == "help"
	}
	if !found {
		t.Fatalf("help@ is an alias on Asha's account: %+v", w.account(asha).Aliases)
	}
	subject := "help after the change " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "help@" + w.domainName, Subject: subject, Verdict: mailtest.Ham})
	w.waitFor(asha, subject)
	if n := w.copies(ravi, subject); n != 0 {
		t.Errorf("Ravi is off the alias but got %d copies", n)
	}
}
