package mailbox

// MS-7 and MS-8: a team address delivers to the team's direct members and
// manager, follows membership as the real organization service changes it,
// and once its team is deleted refuses mail and stays reserved.

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/org"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// salesTeam is a team with a manager and two members, each with a mailbox,
// and its address sales@ made through the route.
type salesTeam struct {
	team, address       string
	teamID              uuid.UUID
	manager, asha, ravi uuid.UUID
	outsider            uuid.UUID
}

func (w *world) salesTeam() salesTeam {
	w.t.Helper()
	s := salesTeam{manager: w.person("Meera Manager"), asha: w.person("Asha Patel"), ravi: w.person("Ravi Kumar"), outsider: w.person("Olga Outsider")}
	s.teamID = testsupport.SeedTeam(w.t, w.pool, w.org, "Sales "+uuid.NewString()[:6], &s.manager, nil, s.asha, s.ravi)
	w.domain()
	w.turnOn()
	out := w.must(http.StatusCreated, w.mia, http.MethodPost, "/api/mail/admin/team-addresses",
		map[string]any{"localPart": "sales", "domainId": w.domainID, "teamId": s.teamID})
	if out["address"] != "sales@"+w.domainName {
		w.t.Fatalf("the team address: %v", out)
	}
	s.address = out["id"].(string)
	w.jobs()
	return s
}

func (w *world) mainAddresses(users ...uuid.UUID) []string {
	w.t.Helper()
	out := []string{}
	for _, u := range users {
		out = append(out, w.address(u))
	}
	slices.Sort(out)
	return out
}

// MS-7: a team address delivers to the team's direct members and manager,
// and to nobody else.
func TestTeamAddressReachesMembersAndManager(t *testing.T) {
	w := newWorld(t)
	s := w.salesTeam()

	// Without mail.manage the routes answer 403.
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/mail/admin/team-addresses"},
		{http.MethodPost, "/api/mail/admin/team-addresses"},
		{http.MethodDelete, "/api/mail/admin/team-addresses/" + s.address},
	} {
		if code, _ := w.call(w.sam, c.method, c.path, map[string]any{}); code != http.StatusForbidden {
			t.Errorf("%s %s without mail.manage answered %d", c.method, c.path, code)
		}
	}

	if got, want := w.listRecipients(s.address), w.mainAddresses(s.manager, s.asha, s.ravi); !slices.Equal(got, want) {
		t.Fatalf("the list delivers to %v, want %v", got, want)
	}
	subject := "to the team " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "sales@" + w.domainName, Subject: subject, Verdict: mailtest.Ham})
	for _, u := range []uuid.UUID{s.manager, s.asha, s.ravi} {
		if folder := w.waitFor(u, subject); folder != "inbox" {
			t.Errorf("a copy is in %q, not the Inbox", folder)
		}
	}
	if n := w.copies(s.outsider, subject); n != 0 {
		t.Errorf("somebody outside the team got %d copies", n)
	}
	// Each copy says it went to the team address.
	acc := w.account(s.asha).ID
	ids, err := w.engine.EmailIDs(w.ctx(), acc, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	heads, err := w.engine.EmailHeads(w.ctx(), acc, ids)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range heads {
		if e.Subject != subject {
			continue
		}
		if len(e.To) != 1 || !strings.EqualFold(e.To[0].Email, "sales@"+w.domainName) {
			t.Errorf("the copy in Asha's Inbox has the team address in To: %+v", e.To)
		}
	}

	list := w.must(http.StatusOK, w.mia, http.MethodGet, "/api/mail/admin/team-addresses", nil)
	rows, _ := list["teamAddresses"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["address"] != "sales@"+w.domainName || rows[0].(map[string]any)["teamId"] != s.teamID.String() {
		t.Errorf("the team addresses listed: %v", list)
	}
	// One address per team address, and the team must be in the organization.
	if code, _ := w.call(w.mia, http.MethodPost, "/api/mail/admin/team-addresses",
		map[string]any{"localPart": "crew", "domainId": w.domainID, "teamId": uuid.NewString()}); code != http.StatusNotFound {
		t.Errorf("an unknown team answered %d", code)
	}
	var audits int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.team_address_changed' AND user_id = $2`, w.org.ID, w.mia).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("one audit row: %d %v", audits, err)
	}
}

// MS-7: adding a member makes the next message reach them, removing one
// stops it, and so does a new manager.
func TestTeamAddressFollowsMembership(t *testing.T) {
	w := newWorld(t)
	s := w.salesTeam()

	if err := w.orgs.AddTeamMember(w.ctx(), w.org.ID, s.teamID, s.outsider); err != nil {
		t.Fatal(err)
	}
	w.jobs()
	first := "after joining " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "sales@" + w.domainName, Subject: first, Verdict: mailtest.Ham})
	w.waitFor(s.outsider, first)

	if err := w.orgs.RemoveTeamMember(w.ctx(), w.org.ID, s.teamID, s.ravi); err != nil {
		t.Fatal(err)
	}
	w.jobs()
	second := "after leaving " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "sales@" + w.domainName, Subject: second, Verdict: mailtest.Ham})
	w.waitFor(s.asha, second)
	w.waitFor(s.outsider, second)
	if n := w.copies(s.ravi, second); n != 0 {
		t.Errorf("Ravi left the team and got %d copies", n)
	}
	if got, want := w.listRecipients(s.address), w.mainAddresses(s.manager, s.asha, s.outsider); !slices.Equal(got, want) {
		t.Fatalf("the list delivers to %v, want %v", got, want)
	}

	// A new manager replaces the old one.
	newManager := s.ravi
	if _, err := w.orgs.UpdateTeam(w.ctx(), w.org.ID, s.teamID, org.Actor{UserID: w.org.OwnerID, IsAdmin: true}, nil, nil, &newManager, nil); err != nil {
		t.Fatal(err)
	}
	w.jobs()
	if got, want := w.listRecipients(s.address), w.mainAddresses(newManager, s.asha, s.outsider); !slices.Equal(got, want) {
		t.Fatalf("after a new manager the list delivers to %v, want %v", got, want)
	}
	third := "after a new manager " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "sales@" + w.domainName, Subject: third, Verdict: mailtest.Ham})
	w.waitFor(newManager, third)

	// Somebody who leaves the organization stops receiving, and the hourly
	// refresh brings the list to the truth even if an event was missed.
	if _, err := w.pool.Exec(w.ctx(), `DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, s.teamID, s.asha); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.RefreshLists(w.ctx()); err != nil {
		t.Fatal(err)
	}
	w.jobs()
	for _, a := range w.listRecipients(s.address) {
		if a == w.address(s.asha) {
			t.Errorf("the hourly refresh left Asha on the list")
		}
	}
}

// MS-8: deleting a team makes its address refuse mail with a sentence of
// its own, and the address stays reserved.
func TestDeletedTeamAddressRefusesAndStaysReserved(t *testing.T) {
	w := newWorld(t)
	s := w.salesTeam()
	if err := mailtest.Send(t, mailtest.Msg{To: "sales@" + w.domainName, Subject: "before", Verdict: mailtest.Ham}); err != nil {
		t.Fatalf("the address delivers while the team lives: %v", err)
	}

	if err := w.orgs.DeleteTeam(w.ctx(), w.org.ID, s.teamID); err != nil {
		t.Fatal(err)
	}
	w.jobs()
	err := mailtest.Send(t, mailtest.Msg{To: "sales@" + w.domainName, Subject: "after", Verdict: mailtest.Ham})
	if err == nil || !strings.Contains(err.Error(), "This address is no longer in use.") {
		t.Fatalf("the refusal at SMTP: %v", err)
	}

	// Reserved: nobody can be given it without the administrator agreeing.
	if code, out := w.call(w.mia, http.MethodPost, "/api/mail/admin/aliases", map[string]any{
		"localPart": "sales", "domainId": w.domainID, "userIds": []string{s.asha.String()}}); code != http.StatusConflict ||
		out["error"] != SentenceReserved("sales@"+w.domainName) {
		t.Errorf("a deleted team's address is reserved: %d %v", code, out)
	}
	list := w.must(http.StatusOK, w.mia, http.MethodGet, "/api/mail/admin/addresses?q=sales", nil)
	found := false
	for _, a := range list["addresses"].([]any) {
		m := a.(map[string]any)
		found = found || (m["address"] == "sales@"+w.domainName && m["reserved"] == true)
	}
	if !found {
		t.Errorf("the address list shows sales@ as reserved: %v", list)
	}
	// Once the administrator lets it go, it can be used again and delivers.
	var id string
	if err := w.pool.QueryRow(w.ctx(), `SELECT id FROM mail_addresses WHERE address = $1 AND released_at IS NULL`, "sales@"+w.domainName).Scan(&id); err != nil {
		t.Fatal(err)
	}
	w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/addresses/"+id+"/release", map[string]any{"confirm": true})
	w.jobs()
	w.makeAlias("sales", s.asha)
	subject := "reused " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: "sales@" + w.domainName, Subject: subject, Verdict: mailtest.Ham})
	w.waitFor(s.asha, subject)
}
