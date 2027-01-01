package mailbox

// MB-1, MB-3, MB-15, MB-16: turning mailboxes on, a member added afterwards,
// the engine stopped while turning on, and who may use which route.

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MB-1: turning on is refused without a verified primary domain whose checks
// other than MX are green, naming what is missing.
func TestTurnOnNeedsGreenChecks(t *testing.T) {
	w := newWorld(t)
	code, out := w.call(w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{})
	if code != http.StatusBadRequest || out["error"] != "Needs: a proved domain" {
		t.Fatalf("with no domain: %d %v", code, out)
	}
	code, out = w.call(w.mia, http.MethodPost, "/api/mail/admin/mailboxes/preview", nil)
	if code != http.StatusBadRequest || out["error"] != SentenceNoDomain {
		t.Fatalf("no preview without a domain: %d %v", code, out)
	}

	// Proved, but only the ownership record is published.
	name := mailtest.Name()
	mailtest.CleanupDomain(t, w.engine, name)
	d, err := w.setup.AddDomain(w.ctx(), w.org.ID, w.mia, name)
	if err != nil {
		t.Fatal(err)
	}
	w.dns.SetTXT(mailsetup.VerifyName(name), d.VerifyValue)
	if _, err := w.setup.Verify(w.ctx(), w.org.ID, w.mia, d.ID); err != nil {
		t.Fatal(err)
	}
	w.domainID, w.domainName = d.ID, name
	code, out = w.call(w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{})
	msg, _ := out["error"].(string)
	if code != http.StatusBadRequest || !strings.HasPrefix(msg, "Needs: ") || !strings.Contains(msg, "SPF") || !strings.Contains(msg, "DKIM") {
		t.Fatalf("with SPF and DKIM missing: %d %v", code, out)
	}
	if strings.Contains(msg, "MX") || strings.Contains(msg, "Ownership") {
		t.Errorf("MX is not needed, and ownership is proved: %s", msg)
	}
	preview := w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/mailboxes/preview", nil)
	if needs, _ := preview["needs"].([]any); len(needs) == 0 {
		t.Errorf("the preview names what is missing too: %v", preview)
	}
	var on bool
	if err := w.pool.QueryRow(w.ctx(), `SELECT COALESCE((SELECT mailboxes_on FROM org_mail_settings WHERE org_id = $1), FALSE)`, w.org.ID).Scan(&on); err != nil || on {
		t.Fatalf("nothing turned on: %v %v", on, err)
	}

	// Every record green: it turns on.
	w.publish()
	w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{})
	if err := w.pool.QueryRow(w.ctx(), `SELECT mailboxes_on FROM org_mail_settings WHERE org_id = $1`, w.org.ID).Scan(&on); err != nil || !on {
		t.Fatalf("on once every check but MX is green: %v %v", on, err)
	}
	// Turning on twice is refused.
	if code, _ := w.call(w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{}); code != http.StatusConflict {
		t.Errorf("turning on again answered %d", code)
	}
}

// MB-3: turning on makes one mailbox and one main address per active member,
// and their accounts in the engine with those addresses (read back); the
// administrator's own edits and the clashes the preview settles hold.
func TestTurnOnMakesAMailboxForEveryone(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	asha2 := w.person("Asha Patel")
	ravi := w.person("Ravi Kumar")
	zoe := w.person("Zoë Ñúñez")
	gone := w.person("Gone Person")
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET is_active = FALSE, deleted_at = NOW() WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	w.domain()

	preview := w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/mailboxes/preview", nil)
	people, _ := preview["people"].([]any)
	got := map[string]string{}
	for _, p := range people {
		m := p.(map[string]any)
		got[m["userId"].(string)] = m["localPart"].(string)
	}
	if len(got) != 7 {
		t.Fatalf("every active member is previewed, the deactivated one not: %v", got)
	}
	if got[asha.String()] != "asha.patel" || got[asha2.String()] != "asha.patel2" || got[zoe.String()] != "zoe.nunez" {
		t.Errorf("the pattern, folding and numbering: %v", got)
	}

	// The administrator changes Ravi's address in the preview; a clash or a
	// role name there is refused against that person.
	code, out := w.call(w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{
		"overrides": []map[string]string{{"userId": zoe.String(), "localPart": "asha.patel"}},
	})
	fields, _ := out["fields"].(map[string]any)
	if code != http.StatusConflict || fields[zoe.String()] != SentenceTaken("asha.patel@"+w.domainName, "Asha Patel") {
		t.Fatalf("a clash within the list: %d %v", code, out)
	}
	code, out = w.call(w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{
		"overrides": []map[string]string{{"userId": ravi.String(), "localPart": "abuse"}},
	})
	if fields, _ := out["fields"].(map[string]any); code != http.StatusBadRequest || fields[ravi.String()] == nil {
		t.Fatalf("a role name: %d %v", code, out)
	}
	out = w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{
		"overrides": []map[string]string{{"userId": ravi.String(), "localPart": " Ravi "}},
	})
	if out["mailboxes"] != float64(7) {
		t.Errorf("seven mailboxes: %v", out)
	}
	w.jobs()

	var boxes, mains int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mailboxes WHERE org_id = $1 AND kind = 'personal' AND state = 'active'`, w.org.ID).Scan(&boxes); err != nil {
		t.Fatal(err)
	}
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_addresses WHERE org_id = $1 AND kind = 'main'`, w.org.ID).Scan(&mains); err != nil {
		t.Fatal(err)
	}
	if boxes != 7 || mains != 7 {
		t.Errorf("one mailbox and one main address each: %d, %d", boxes, mains)
	}
	for user, want := range map[uuid.UUID]string{asha: "asha.patel", asha2: "asha.patel2", ravi: "ravi", zoe: "zoe.nunez"} {
		acc := w.account(user)
		if acc.Email != want+"@"+w.domainName {
			t.Errorf("the account is named after the address: %s, want %s@%s", acc.Email, want, w.domainName)
		}
		if len(acc.Aliases) != 0 {
			t.Errorf("and has no other address: %+v", acc.Aliases)
		}
	}
	var gotBox int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mailboxes WHERE user_id = $1`, gone).Scan(&gotBox); err != nil || gotBox != 0 {
		t.Errorf("nobody deactivated gets a mailbox: %d %v", gotBox, err)
	}
	var audits int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.mailboxes_on' AND user_id = $2`, w.org.ID, w.mia).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("one audit row with the actor: %d %v", audits, err)
	}
	list := w.must(http.StatusOK, w.mia, http.MethodGet, "/api/mail/admin/mailboxes?q=asha", nil)
	if rows, _ := list["mailboxes"].([]any); len(rows) != 2 {
		t.Errorf("the people list is searchable: %v", list)
	}
	// The MX row is live now.
	domains, err := w.setup.Domains(w.ctx(), w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range domains[0].Checks {
		if c.Record == "mx" && c.State == mailsetup.StateNotYet {
			t.Errorf("the MX row is live once mailboxes are on: %+v", c)
		}
	}
	// A domain with addresses on it cannot be removed.
	if err := w.setup.RemoveDomain(w.ctx(), w.org.ID, w.mia, w.domainID); err == nil || !strings.Contains(err.Error(), mailsetup.SentenceDomainHasAddresses(w.domainName)) {
		t.Errorf("removing a domain with addresses: %v", err)
	}
}

// MB-3: a member added after turning on gets a mailbox with their account.
func TestNewMemberGetsAMailbox(t *testing.T) {
	w := newWorld(t)
	w.domain()
	w.turnOn()
	// AddMember's transaction calls ProvisionTx, as internal/org does.
	tx, err := w.pool.Begin(w.ctx())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(w.ctx()) }()
	nina := uuid.New()
	if _, err := tx.Exec(w.ctx(), `INSERT INTO users (id, org_id, name, email, role) VALUES ($1, $2, 'Nina Shah', $3, 'member')`,
		nina, w.org.ID, "nina-"+uuid.NewString()[:6]+"@example.test"); err != nil {
		t.Fatal(err)
	}
	after, err := w.svc.ProvisionTx(w.ctx(), tx, w.org.ID, nina)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(w.ctx()); err != nil {
		t.Fatal(err)
	}
	if after == nil {
		t.Fatal("a member added while mailboxes are on gets a mailbox")
	}
	after(w.ctx())
	w.jobs()
	if got := w.address(nina); got != "nina.shah@"+w.domainName {
		t.Errorf("the pattern gives the new member %s", got)
	}
	if acc := w.account(nina); acc.Email != "nina.shah@"+w.domainName {
		t.Errorf("and the engine has the account: %+v", acc)
	}
}

// MB-16: with the engine stopped while turning on, TeamUp's rows commit, the
// jobs wait, and the accounts appear when it is back.
func TestTurnOnWhileEngineIsDown(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	// Seen keeping mail in the bucket while it was up.
	if needs, err := w.setup.MailboxesNeeds(w.ctx(), w.org.ID, true); err != nil || len(needs) != 0 {
		t.Fatalf("ready to turn on: %v %v", needs, err)
	}
	w.setup.SetEngine(downEngine())
	w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{})
	var waiting int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_engine_jobs WHERE org_id = $1 AND done_at IS NULL AND kind LIKE 'mailbox.%'`, w.org.ID).Scan(&waiting); err != nil {
		t.Fatal(err)
	}
	if waiting == 0 {
		t.Fatal("the jobs wait for the engine")
	}
	var engineID *string
	if err := w.pool.QueryRow(w.ctx(), `SELECT engine_id FROM mailboxes WHERE user_id = $1`, asha).Scan(&engineID); err != nil || engineID != nil {
		t.Fatalf("the rows committed, with no account yet: %v %v", engineID, err)
	}
	settings := w.must(http.StatusOK, w.mia, http.MethodGet, "/api/mail/me", nil)
	if settings["on"] != true {
		t.Errorf("Mia has her mailbox in TeamUp already: %v", settings)
	}

	w.setup.SetEngine(w.engine)
	mailtest.Eventually(t, 30*time.Second, "the waiting jobs are applied once the engine is back", func() bool {
		_, _ = w.setup.RunJobs(w.ctx())
		var left int
		_ = w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_engine_jobs WHERE org_id = $1 AND done_at IS NULL`, w.org.ID).Scan(&left)
		return left == 0
	})
	if acc := w.account(asha); acc.Email != "asha.patel@"+w.domainName {
		t.Errorf("the account appears: %+v", acc)
	}
}

// MB-15: /api/mail/me for a member without a mailbox answers {on: false}.
func TestMeWithoutMailbox(t *testing.T) {
	w := newWorld(t)
	out := w.must(http.StatusOK, w.sam, http.MethodGet, "/api/mail/me", nil)
	if len(out) != 1 || out["on"] != false {
		t.Errorf("without a mailbox: %v", out)
	}
	w.domain()
	w.turnOn()
	out = w.must(http.StatusOK, w.sam, http.MethodGet, "/api/mail/me", nil)
	if out["on"] != true {
		t.Fatalf("with one: %v", out)
	}
	for _, k := range []string{"addresses", "mailbox", "appPasswords", "connect"} {
		if _, ok := out[k]; !ok {
			t.Errorf("it carries %s: %v", k, out)
		}
	}
	connect, _ := out["connect"].(map[string]any)
	if connect["imapHost"] != mailHostname || connect["imapPort"] != float64(993) || connect["smtpPort"] != float64(465) ||
		connect["smtpStartTlsPort"] != float64(587) || connect["username"] != "sam.staff@"+w.domainName {
		t.Errorf("what a mail app needs: %v", connect)
	}
	// A server without the engine answers 404 to every mail route.
	w.svc.setup.SetEngine(nil)
	if code, _ := w.call(w.sam, http.MethodGet, "/api/mail/me", nil); code != http.StatusNotFound {
		t.Errorf("not installed: %d", code)
	}
	w.svc.setup.SetEngine(w.engine)
}

// MB-15: without mail.manage every admin route answers 403.
func TestAdminRoutesNeedMailManage(t *testing.T) {
	w := newWorld(t)
	id := uuid.NewString()
	for _, r := range []struct{ method, path string }{
		{http.MethodPost, "/api/mail/admin/mailboxes/preview"},
		{http.MethodPost, "/api/mail/admin/mailboxes/turn-on"},
		{http.MethodPost, "/api/mail/admin/mailboxes/turn-off"},
		{http.MethodGet, "/api/mail/admin/mailboxes"},
		{http.MethodGet, "/api/mail/admin/addresses"},
		{http.MethodPut, "/api/mail/admin/people/" + id + "/address"},
		{http.MethodPost, "/api/mail/admin/addresses/" + id + "/release"},
	} {
		if code, _ := w.call(w.sam, r.method, r.path, map[string]any{}); code != http.StatusForbidden {
			t.Errorf("%s %s without mail.manage answered %d", r.method, r.path, code)
		}
		if code, _ := w.call(w.mia, r.method, r.path, map[string]any{}); code == http.StatusForbidden {
			t.Errorf("%s %s with mail.manage answered 403", r.method, r.path)
		}
	}
	// Every member may read their own mail settings.
	if code, _ := w.call(w.sam, http.MethodGet, "/api/mail/me", nil); code != http.StatusOK {
		t.Errorf("/api/mail/me for a member: %d", code)
	}
}
