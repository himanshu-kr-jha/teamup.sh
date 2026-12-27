package org_test

// ML-6 to ML-9: what happens to a leaver's mail, chosen in the deactivate
// dialog (.scratch/mail/spec.md section 8, "Leavers";
// .scratch/mail/stage-8-test-contract.md). Written before the build.
//
// The real mailbox service is wired into deactivation as cmd/teamup wires
// it, against the real mail engine; people are deactivated through
// DELETE /api/users/:id, and the receiver reads the leaver's mailbox through
// the mail screens' routes. The leaver's automatic reply is read from
// Mailpit, where everything the engine sends out lands.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/mailsetup/dnstest"
	"github.com/teamup/teamup/internal/org"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/internal/webmail"
)

// leaverMailWorld: Asha is on Sales, which Ravi manages; Sam is another
// member; the owner deactivates people. Everybody has a mailbox.
type leaverMailWorld struct {
	t      *testing.T
	pool   *pgxpool.Pool
	dns    *dnstest.Server
	engine *mailhost.Client
	setup  *mailsetup.Service
	boxes  *mailbox.Service
	quota  *quota.Service
	orgs   *org.Service
	mail   *webmail.Service
	org    *testsupport.Org

	asha, ravi, sam uuid.UUID
	domain          string
}

func newLeaverMailWorld(t *testing.T) *leaverMailWorld {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := &leaverMailWorld{t: t, pool: testsupport.DB(t), dns: dnstest.Start(t)}
	w.engine = mailtest.Engine(t)
	env := mailtest.Environment(t)
	const mailHost, ip = "mail.example.test", "192.0.2.10"
	setup, err := mailsetup.NewService(w.pool, w.engine, mailsetup.Config{
		OwnHost: "teamup.example.test", MailHostname: mailHost, PublicIP: ip,
		DNSServers: []string{w.dns.Addr()}, DefaultRoute: env.Route, Submission: env.Submission,
	}, "org-leaver-choice-tests-secret-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	w.setup = setup
	w.quota = quota.NewService(w.pool)
	w.boxes = mailbox.NewService(w.pool, setup, w.quota)
	w.orgs = org.NewService(w.pool)
	w.orgs.SetMemberMail(w.boxes)
	w.mail = webmail.NewService(w.pool, w.boxes, w.engine)

	w.org = testsupport.SeedOrg(t, w.pool)
	w.exec(`UPDATE organizations SET name = 'Cognecto' WHERE id = $1`, w.org.ID)
	w.exec(`UPDATE users SET name = 'Olivia Owner' WHERE id = $1`, w.org.OwnerID)
	w.asha = w.person("Asha Patel")
	w.ravi = w.person("Ravi Kumar")
	w.sam = w.person("Sam Staff")
	testsupport.SeedTeam(t, w.pool, w.org, "Sales", &w.ravi, nil, w.asha)

	// A proved primary domain, every check green, and mailboxes on.
	ctx := context.Background()
	name := mailtest.Name()
	mailtest.CleanupDomain(t, w.engine, name)
	d, err := setup.AddDomain(ctx, w.org.ID, w.org.OwnerID, name)
	if err != nil {
		t.Fatal(err)
	}
	w.dns.SetTXT(mailsetup.VerifyName(name), d.VerifyValue)
	if d, err = setup.Verify(ctx, w.org.ID, w.org.OwnerID, d.ID); err != nil || !d.Verified {
		t.Fatalf("prove the domain: %v", err)
	}
	w.dns.SetA(mailHost, ip)
	w.dns.SetPTR(ip, mailHost)
	w.dns.SetTXT(name, "v=spf1 ip4:"+ip+" ~all")
	w.dns.SetTXT(mailsetup.DMARCName(name), "v=DMARC1; p=quarantine")
	var raw []byte
	if err := w.pool.QueryRow(ctx, `SELECT dkim_keys FROM mail_domains WHERE id = $1`, d.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var keys []mailsetup.DKIMKey
	if err := json.Unmarshal(raw, &keys); err != nil || len(keys) == 0 {
		t.Fatalf("DKIM keys: %s", raw)
	}
	for _, k := range keys {
		kind := "rsa"
		if strings.Contains(strings.ToLower(k.Algorithm), "ed25519") {
			kind = "ed25519"
		}
		w.dns.SetTXT(mailsetup.DKIMName(k.Selector, name), "v=DKIM1; k="+kind+"; p="+k.PublicKey)
	}
	w.domain = name
	if _, err := w.boxes.TurnOn(ctx, w.org.ID, w.org.OwnerID, nil); err != nil {
		t.Fatalf("turn mailboxes on: %v", err)
	}
	w.jobs()
	return w
}

func (w *leaverMailWorld) ctx() context.Context { return context.Background() }

func (w *leaverMailWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func (w *leaverMailWorld) person(name string) uuid.UUID {
	w.t.Helper()
	id := testsupport.SeedUser(w.t, w.pool, w.org, strings.ToLower(strings.ReplaceAll(name, " ", "."))+"-"+uuid.NewString()[:6]+"@example.test", "member")
	w.exec(`UPDATE users SET name = $1 WHERE id = $2`, name, id)
	return id
}

func (w *leaverMailWorld) jobs() {
	w.t.Helper()
	for range 20 {
		n, err := w.setup.RunJobs(w.ctx())
		if err != nil {
			w.t.Fatalf("apply the outbox: %v", err)
		}
		if n == 0 {
			return
		}
	}
}

func (w *leaverMailWorld) router(user uuid.UUID) *gin.Engine {
	roles, perms := []string{"member"}, []string{}
	if user == w.org.OwnerID {
		roles, perms = []string{"owner"}, []string{"*"}
	}
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", w.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", roles)
		c.Set("user_permissions", perms)
		c.Next()
	})
	org.RegisterRoutes(api, w.orgs)
	mailbox.RegisterRoutes(api, w.boxes)
	webmail.RegisterRoutes(api, w.mail)
	return r
}

func (w *leaverMailWorld) call(user uuid.UUID, method, path string, body any) (int, []byte) {
	w.t.Helper()
	var buf io.Reader = http.NoBody
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.router(user).ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func (w *leaverMailWorld) must(want int, user uuid.UUID, method, path string, body, out any) {
	w.t.Helper()
	code, raw := w.call(user, method, path, body)
	if code != want {
		w.t.Fatalf("%s %s answered %d, want %d: %s", method, path, code, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			w.t.Fatalf("read the answer of %s %s: %v", method, path, err)
		}
	}
}

// leave deactivates somebody as the owner, with the query given ("" for
// the default).
func (w *leaverMailWorld) leave(user uuid.UUID, query string) {
	w.t.Helper()
	path := "/api/users/" + user.String()
	if query != "" {
		path += "?" + query
	}
	w.must(http.StatusOK, w.org.OwnerID, http.MethodDelete, path, nil, nil)
	w.jobs()
}

func (w *leaverMailWorld) mailboxOf(user uuid.UUID) (id uuid.UUID, engineID string) {
	w.t.Helper()
	if err := w.pool.QueryRow(w.ctx(), `SELECT id, engine_id FROM mailboxes WHERE user_id = $1 AND kind = 'personal' AND state <> 'closed'`, user).Scan(&id, &engineID); err != nil {
		w.t.Fatalf("the mailbox of %s: %v", user, err)
	}
	return id, engineID
}

func (w *leaverMailWorld) address(user uuid.UUID) string {
	w.t.Helper()
	var a string
	if err := w.pool.QueryRow(w.ctx(), `
		SELECT a.address FROM mail_addresses a JOIN mailboxes mb ON mb.id = a.mailbox_id
		WHERE mb.user_id = $1 AND a.kind = 'main' AND a.removed_at IS NULL AND a.released_at IS NULL`, user).Scan(&a); err != nil {
		w.t.Fatalf("the address of %s: %v", user, err)
	}
	return a
}

// arrivedIn waits for a message with subject in an account.
func (w *leaverMailWorld) arrivedIn(engineID, subject string) {
	w.t.Helper()
	mailtest.Eventually(w.t, 30*time.Second, "a message with "+subject+" arrives", func() bool {
		list, err := w.engine.Emails(w.ctx(), engineID, 50)
		if err != nil {
			w.t.Fatal(err)
		}
		for _, e := range list {
			if e.Subject == subject {
				return true
			}
		}
		return false
	})
}

// listedBox is a box as GET /api/mail/boxes lists it.
type listedBox struct {
	ID   uuid.UUID `json:"id"`
	Kind string    `json:"kind"`
	Name string    `json:"name"`
	Role string    `json:"role"`
}

func (w *leaverMailWorld) listed(user uuid.UUID) []listedBox {
	w.t.Helper()
	var out struct {
		Boxes []listedBox `json:"boxes"`
	}
	w.must(http.StatusOK, user, http.MethodGet, "/api/mail/boxes", nil, &out)
	return out.Boxes
}

// subjectsIn is the subjects of a mailbox's Inbox through the routes.
func (w *leaverMailWorld) subjectsIn(user, box uuid.UUID) []string {
	w.t.Helper()
	var page webmail.ThreadPage
	w.must(http.StatusOK, user, http.MethodGet, "/api/mail/boxes/"+box.String()+"/threads", nil, &page)
	out := []string{}
	for _, r := range page.Threads {
		out = append(out, r.Subject)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var spaces = regexp.MustCompile(`\s+`)

// plain is a caught message's text, its soft line breaks undone and its
// spaces collapsed, enough to find a sentence in.
func plain(raw []byte) string {
	s := strings.ReplaceAll(string(raw), "=\r\n", "")
	s = strings.ReplaceAll(s, "=\n", "")
	return spaces.ReplaceAllString(s, " ")
}

func leaverSubject(what string) string {
	return what + " " + strings.TrimSuffix(mailtest.Name(), ".test")
}

// readsLeaverBox checks that user sees the leaver's mailbox as "(left)",
// reads what is in it, and cannot write in it or delete from it for good.
func (w *leaverMailWorld) readsLeaverBox(user, leaver uuid.UUID, name, subject string) {
	w.t.Helper()
	box, _ := w.mailboxOf(leaver)
	var found *listedBox
	for _, b := range w.listed(user) {
		if b.ID == box {
			b := b
			found = &b
		}
	}
	if found == nil {
		w.t.Fatalf("%s's mailbox is listed for the receiver", name)
	}
	if found.Kind != "left" || found.Name != name || found.Role != "read" {
		w.t.Errorf("listed as a leaver's, read-only: %+v", found)
	}
	if !contains(w.subjectsIn(user, box), subject) {
		w.t.Errorf("the receiver reads %q in %s's mailbox", subject, name)
	}
	if code, raw := w.call(user, http.MethodPost, "/api/mail/boxes/"+box.String()+"/drafts",
		webmail.DraftBody{To: webmail.Recipients{"carol@outside.test"}, Subject: "Hello", HTML: "<p>Hi</p>"}); code != http.StatusForbidden {
		w.t.Errorf("the receiver cannot write from %s's mailbox: %d %s", name, code, raw)
	}
	if code, raw := w.call(user, http.MethodPost, "/api/mail/boxes/"+box.String()+"/trash/empty", nil); code != http.StatusForbidden {
		w.t.Errorf("the receiver cannot delete from %s's mailbox for good: %d %s", name, code, raw)
	}
}

func (w *leaverMailWorld) leaverRow(user uuid.UUID) (mode string, receiver *uuid.UUID, until *time.Time) {
	w.t.Helper()
	var m *string
	if err := w.pool.QueryRow(w.ctx(), `SELECT leaver_mode, leaver_receiver, leaver_forward_until FROM mailboxes WHERE user_id = $1 AND kind = 'personal'`, user).
		Scan(&m, &receiver, &until); err != nil {
		w.t.Fatal(err)
	}
	if m != nil {
		mode = *m
	}
	return mode, receiver, until
}

func (w *leaverMailWorld) modeAudits() []map[string]any {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx(), `SELECT new_value FROM audit_logs WHERE org_id = $1 AND action = 'mail.leaver_mode' AND resource_type = 'mail' ORDER BY created_at`, w.org.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			w.t.Fatal(err)
		}
		v := map[string]any{}
		_ = json.Unmarshal(raw, &v)
		out = append(out, v)
	}
	return out
}

const ashaReply = "Asha Patel no longer works at Cognecto. Your message has been passed to Ravi Kumar."

// ML-6: deactivating with the default forwards each new message to the
// manager, answers each sender once with the leaver's automatic reply, and
// lets the manager read the mailbox read-only.
func TestLeaverDefaultForwardsAndReplies(t *testing.T) {
	w := newLeaverMailWorld(t)
	pit := mailtest.Mailpit(t)
	ashaBox, ashaEngine := w.mailboxOf(w.asha)
	raviBox, _ := w.mailboxOf(w.ravi)
	before := leaverSubject("Before she left")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.address(w.asha), Subject: before, Verdict: mailtest.Ham})
	w.arrivedIn(ashaEngine, before)

	start := time.Now()
	w.leave(w.asha, "")
	mode, receiver, until := w.leaverRow(w.asha)
	if mode != "forward" || receiver == nil || *receiver != w.ravi {
		t.Fatalf("the default forwards to her manager: %q %v", mode, receiver)
	}
	if until == nil || until.Sub(start) < 30*24*time.Hour-time.Minute || until.Sub(start) > 30*24*time.Hour+time.Hour {
		t.Errorf("for 30 days: %v", until)
	}
	audits := w.modeAudits()
	if len(audits) != 1 || audits[0]["mode"] != "forward" || audits[0]["receiverId"] != w.ravi.String() {
		t.Errorf("the choice is recorded as mail.leaver_mode: %+v", audits)
	}

	sender := "carol-" + uuid.NewString()[:8] + "@outside.test"
	first, second := leaverSubject("Order 1"), leaverSubject("Order 2")
	mailtest.DeliverMsg(t, mailtest.Msg{From: sender, To: w.address(w.asha), Subject: first, Verdict: mailtest.Ham})
	// The sender gets the automatic reply, from Asha's address, before the
	// second message is sent: the engine records that it answered a sender
	// only once the message is delivered, so two messages taken in at the
	// same moment can both be answered (the same race that failed
	// TestNoreplyAnswersOnce on CI run 52094773867). A person writing twice
	// is never that quick.
	raw := pit.RawTo(sender, "")
	mailtest.DeliverMsg(t, mailtest.Msg{From: sender, To: w.address(w.asha), Subject: second, Verdict: mailtest.Ham})
	// Asha's mailbox keeps receiving.
	w.arrivedIn(ashaEngine, first)
	w.arrivedIn(ashaEngine, second)
	// Ravi gets a copy of each in his own Inbox.
	mailtest.Eventually(t, 30*time.Second, "both are forwarded to Ravi's Inbox", func() bool {
		got := w.subjectsIn(w.ravi, raviBox)
		return contains(got, first) && contains(got, second)
	})
	if !strings.Contains(plain(raw), ashaReply) {
		t.Errorf("the reply says %q:\n%s", ashaReply, raw)
	}
	if !strings.Contains(strings.ToLower(string(raw)), strings.ToLower(w.address(w.asha))) {
		t.Errorf("the reply comes from Asha's address")
	}
	// A later message from somebody else is answered, so the engine has
	// handled the second message from the first sender by then.
	control := "frank-" + uuid.NewString()[:8] + "@outside.test"
	mailtest.DeliverMsg(t, mailtest.Msg{From: control, To: w.address(w.asha), Subject: leaverSubject("Control"), Verdict: mailtest.Ham})
	pit.RawTo(control, "")
	time.Sleep(3 * time.Second)
	if n := pit.Count(sender, ""); n != 1 {
		t.Errorf("one reply per sender, not %d", n)
	}
	// Spam is neither passed on nor answered.
	spammer := "spam-" + uuid.NewString()[:8] + "@outside.test"
	junk := leaverSubject("Cheap watches")
	mailtest.DeliverMsg(t, mailtest.Msg{From: spammer, To: w.address(w.asha), Subject: junk, Verdict: mailtest.Spam})
	w.arrivedIn(ashaEngine, junk)
	// A message after the spam is forwarded and answered, so the spam has
	// been handled by then.
	after := "grace-" + uuid.NewString()[:8] + "@outside.test"
	afterSubject := leaverSubject("After the spam")
	mailtest.DeliverMsg(t, mailtest.Msg{From: after, To: w.address(w.asha), Subject: afterSubject, Verdict: mailtest.Ham})
	pit.RawTo(after, "")
	mailtest.Eventually(t, 30*time.Second, "the message after the spam is forwarded", func() bool {
		return contains(w.subjectsIn(w.ravi, raviBox), afterSubject)
	})
	time.Sleep(3 * time.Second)
	if contains(w.subjectsIn(w.ravi, raviBox), junk) || pit.Count(spammer, "") != 0 {
		t.Errorf("spam is not forwarded nor answered")
	}

	// Ravi reads her mailbox read-only, as "(left)": what came before too.
	w.readsLeaverBox(w.ravi, w.asha, "Asha Patel", before)
	// Sam does not.
	for _, b := range w.listed(w.sam) {
		if b.ID == ashaBox {
			t.Errorf("Sam does not see Asha's mailbox: %+v", b)
		}
	}
	// Reading as the receiver is not audited access (no opening, no red
	// band), but what Ravi read is in the trail, marked as a leaver's
	// mailbox (owner's decision, 26 December 2026).
	var opened, theirs, others int
	if err := w.pool.QueryRow(w.ctx(), `
		SELECT count(*) FILTER (WHERE action = 'mail_access.opened'),
		       count(*) FILTER (WHERE action <> 'mail_access.opened' AND new_value->>'left' = 'true' AND user_id = $1),
		       count(*) FILTER (WHERE action <> 'mail_access.opened' AND (new_value->>'left' IS DISTINCT FROM 'true' OR user_id <> $1))
		FROM audit_logs WHERE resource_type = 'mail_access'`, w.ravi).Scan(&opened, &theirs, &others); err != nil {
		t.Fatal(err)
	}
	if opened != 0 || theirs == 0 || others != 0 {
		t.Errorf("no opening, and Ravi's reading recorded as a leaver's mailbox: %d %d %d", opened, theirs, others)
	}
}

// ML-7: after 30 days (the clock moved 31) the sweep stops the forward and
// the automatic reply, sets the mode to keep, and the manager can still read.
func TestLeaverForwardStopsAfter30Days(t *testing.T) {
	w := newLeaverMailWorld(t)
	pit := mailtest.Mailpit(t)
	_, ashaEngine := w.mailboxOf(w.asha)
	raviBox, _ := w.mailboxOf(w.ravi)
	w.leave(w.asha, "mail=forward")
	if active, err := w.engine.LeaverForwardActive(w.ctx(), ashaEngine); err != nil || !active {
		t.Fatalf("the forward is on in the engine: %v %v", active, err)
	}

	// The sweep before the 30 days are over changes nothing.
	if err := w.boxes.SweepLeaversIn(w.ctx(), &w.org.ID); err != nil {
		t.Fatal(err)
	}
	if mode, _, _ := w.leaverRow(w.asha); mode != "forward" {
		t.Fatalf("still forwarding on day 0: %q", mode)
	}

	later := time.Now().Add(31 * 24 * time.Hour)
	w.boxes.Now = func() time.Time { return later }
	if err := w.boxes.SweepLeaversIn(w.ctx(), &w.org.ID); err != nil {
		t.Fatal(err)
	}
	w.jobs()
	mode, receiver, until := w.leaverRow(w.asha)
	if mode != "keep" || receiver == nil || *receiver != w.ravi || until != nil {
		t.Errorf("kept, read-only for Ravi: %q %v %v", mode, receiver, until)
	}
	if active, err := w.engine.LeaverForwardActive(w.ctx(), ashaEngine); err != nil || active {
		t.Errorf("the forward is gone from the engine: %v %v", active, err)
	}
	audits := w.modeAudits()
	if len(audits) != 2 || audits[1]["mode"] != "keep" || audits[1]["receiverId"] != w.ravi.String() {
		t.Errorf("the sweep's change is recorded: %+v", audits)
	}

	sender := "dave-" + uuid.NewString()[:8] + "@outside.test"
	subj := leaverSubject("After a month")
	mailtest.DeliverMsg(t, mailtest.Msg{From: sender, To: w.address(w.asha), Subject: subj, Verdict: mailtest.Ham})
	w.arrivedIn(ashaEngine, subj)
	// A message to Ravi sent after it arrives, so a forward would have too.
	direct := leaverSubject("Straight to Ravi")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.address(w.ravi), Subject: direct, Verdict: mailtest.Ham})
	mailtest.Eventually(t, 30*time.Second, "the message to Ravi arrives", func() bool {
		return contains(w.subjectsIn(w.ravi, raviBox), direct)
	})
	time.Sleep(5 * time.Second)
	if contains(w.subjectsIn(w.ravi, raviBox), subj) {
		t.Errorf("nothing is forwarded after 30 days")
	}
	if n := pit.Count(sender, ""); n != 0 {
		t.Errorf("no automatic reply after 30 days: %d", n)
	}
	w.readsLeaverBox(w.ravi, w.asha, "Asha Patel", subj)
}

// ML-8: "Stop receiving" makes the engine refuse new mail to the address
// with the sentence; the address stays reserved, and nobody reads the
// mailbox.
func TestLeaverStopReceivingRefuses(t *testing.T) {
	w := newLeaverMailWorld(t)
	address := w.address(w.asha)
	ashaBox, _ := w.mailboxOf(w.asha)
	w.leave(w.asha, "mail=close")
	if mode, _, _ := w.leaverRow(w.asha); mode != "close" {
		t.Fatalf("the mailbox is closed to new mail: %q", mode)
	}
	mailtest.Eventually(t, 30*time.Second, "the engine refuses mail to the address", func() bool {
		w.jobs()
		err := mailtest.Send(t, mailtest.Msg{To: address, Subject: leaverSubject("Anyone there"), Verdict: mailtest.Ham})
		return err != nil && strings.Contains(err.Error(), "This address is no longer in use.")
	})
	var reserved bool
	if err := w.pool.QueryRow(w.ctx(), `SELECT reserved AND released_at IS NULL FROM mail_addresses WHERE address = $1`, address).Scan(&reserved); err != nil || !reserved {
		t.Errorf("the address stays reserved: %v %v", reserved, err)
	}
	for _, who := range []uuid.UUID{w.ravi, w.sam} {
		for _, b := range w.listed(who) {
			if b.ID == ashaBox {
				t.Errorf("nobody reads a closed leaver's mailbox: %+v", b)
			}
		}
	}
	// Mail to everybody else still arrives.
	_, raviEngine := w.mailboxOf(w.ravi)
	subj := leaverSubject("For Ravi")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.address(w.ravi), Subject: subj, Verdict: mailtest.Ham})
	w.arrivedIn(raviEngine, subj)
}

// ML-9: the leaver's mail counts in the organization's total, not in the
// receiver's usage.
func TestLeaverMailCountsInOrganizationOnly(t *testing.T) {
	w := newLeaverMailWorld(t)
	ashaBox, ashaEngine := w.mailboxOf(w.asha)
	w.leave(w.asha, "mail=keep")
	raviBefore, err := w.quota.Me(w.ctx(), w.org.ID, w.ravi)
	if err != nil {
		t.Fatal(err)
	}
	orgBefore, err := w.quota.OrgUsed(w.ctx(), w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	subj := leaverSubject("Big file")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.address(w.asha), Subject: subj, Verdict: mailtest.Ham, Size: 300 << 10})
	w.arrivedIn(ashaEngine, subj)
	if err := w.boxes.RefreshUsage(w.ctx(), []uuid.UUID{ashaBox}); err != nil {
		t.Fatal(err)
	}
	orgAfter, err := w.quota.OrgUsed(w.ctx(), w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if orgAfter-orgBefore < 300<<10 {
		t.Errorf("the organization's total grows by what Asha's mailbox holds: %d to %d", orgBefore, orgAfter)
	}
	raviAfter, err := w.quota.Me(w.ctx(), w.org.ID, w.ravi)
	if err != nil {
		t.Fatal(err)
	}
	if raviAfter.Breakdown.Mail != raviBefore.Breakdown.Mail {
		t.Errorf("Ravi's mail usage does not grow: %d to %d", raviBefore.Breakdown.Mail, raviAfter.Breakdown.Mail)
	}
	// Nor does the engine hold the leaver's mailbox to her old quota.
	limit, err := w.engine.AccountQuota(w.ctx(), ashaEngine)
	if err != nil {
		t.Fatal(err)
	}
	if limit != nil {
		t.Errorf("a leaver's mailbox has no per-person limit: %v", *limit)
	}
}

// The receiver chosen in the dialog, rather than the manager, reads the
// mailbox; nobody else does; a receiver who is not an active member is
// refused before anything changes.
func TestReceiverReadsLeaverMailbox(t *testing.T) {
	w := newLeaverMailWorld(t)
	ashaBox, ashaEngine := w.mailboxOf(w.asha)
	subj := leaverSubject("Handover notes")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.address(w.asha), Subject: subj, Verdict: mailtest.Ham})
	w.arrivedIn(ashaEngine, subj)

	for _, bad := range []string{"mail=keep&mailTo=" + uuid.NewString(), "mail=keep&mailTo=" + w.asha.String(), "mail=keep&mailTo=nobody", "mail=later"} {
		code, raw := w.call(w.org.OwnerID, http.MethodDelete, "/api/users/"+w.asha.String()+"?"+bad, nil)
		if code != http.StatusBadRequest {
			t.Errorf("?%s answers 400, not %d: %s", bad, code, raw)
		}
	}
	var active bool
	if err := w.pool.QueryRow(w.ctx(), `SELECT COALESCE(is_active, true) AND deleted_at IS NULL FROM users WHERE id = $1`, w.asha).Scan(&active); err != nil || !active {
		t.Fatalf("a refused choice leaves her active: %v %v", active, err)
	}

	w.leave(w.asha, "mail=keep&mailTo="+w.sam.String())
	mode, receiver, until := w.leaverRow(w.asha)
	if mode != "keep" || receiver == nil || *receiver != w.sam || until != nil {
		t.Errorf("kept, read-only for Sam: %q %v %v", mode, receiver, until)
	}
	audits := w.modeAudits()
	if len(audits) != 1 || audits[0]["mode"] != "keep" || audits[0]["receiverId"] != w.sam.String() {
		t.Errorf("the choice is recorded: %+v", audits)
	}
	if active, err := w.engine.LeaverForwardActive(w.ctx(), ashaEngine); err != nil || active {
		t.Errorf("keep forwards nothing: %v %v", active, err)
	}
	w.readsLeaverBox(w.sam, w.asha, "Asha Patel", subj)
	for _, b := range w.listed(w.ravi) {
		if b.ID == ashaBox {
			t.Errorf("Ravi, not chosen, does not see Asha's mailbox: %+v", b)
		}
	}
	// It keeps receiving.
	later := leaverSubject("Still arriving")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.address(w.asha), Subject: later, Verdict: mailtest.Ham})
	w.arrivedIn(ashaEngine, later)
}

// auditRows is the org's audit rows of an action.
func (w *leaverMailWorld) auditRows(action string) []struct {
	actor *uuid.UUID
	kind  string
	id    *uuid.UUID
	value map[string]any
} {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx(), `
		SELECT user_id, COALESCE(resource_type, ''), resource_id, COALESCE(new_value, '{}'::jsonb)
		FROM audit_logs WHERE org_id = $1 AND action = $2 ORDER BY created_at`, w.org.ID, action)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []struct {
		actor *uuid.UUID
		kind  string
		id    *uuid.UUID
		value map[string]any
	}
	for rows.Next() {
		var r struct {
			actor *uuid.UUID
			kind  string
			id    *uuid.UUID
			value map[string]any
		}
		var raw []byte
		if err := rows.Scan(&r.actor, &r.kind, &r.id, &raw); err != nil {
			w.t.Fatal(err)
		}
		_ = json.Unmarshal(raw, &r.value)
		out = append(out, r)
	}
	return out
}

// Fixes 6 and 21 (owner's decision, 26 December 2026): what a receiver reads,
// lists, searches, downloads and changes in a leaver's mailbox goes into the
// same permanent trail as audited access, marked as a leaver's mailbox, with
// no red band; the rows cannot be deleted, and the log shows them.
func TestReceiverReadsAreRecorded(t *testing.T) {
	w := newLeaverMailWorld(t)
	ashaBox, ashaEngine := w.mailboxOf(w.asha)
	subj := leaverSubject("Customer complaint")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.address(w.asha), Subject: subj, Verdict: mailtest.Ham})
	w.arrivedIn(ashaEngine, subj)
	w.leave(w.asha, "mail=keep&mailTo="+w.sam.String())

	var page webmail.ThreadPage
	w.must(http.StatusOK, w.sam, http.MethodGet, "/api/mail/boxes/"+ashaBox.String()+"/threads", nil, &page)
	if len(page.Threads) == 0 {
		t.Fatalf("Sam lists Asha's mailbox: %+v", page)
	}
	thread := page.Threads[0]
	w.must(http.StatusOK, w.sam, http.MethodGet, "/api/mail/boxes/"+ashaBox.String()+"/threads?q=complaint", nil, nil)
	w.must(http.StatusOK, w.sam, http.MethodGet, "/api/mail/boxes/"+ashaBox.String()+"/threads/"+thread.ID, nil, nil)
	w.must(http.StatusOK, w.sam, http.MethodGet, "/api/mail/boxes/"+ashaBox.String()+"/messages/"+thread.MessageIDs[0]+"/raw", nil, nil)
	w.must(http.StatusOK, w.sam, http.MethodPost, "/api/mail/boxes/"+ashaBox.String()+"/messages/move",
		map[string]any{"ids": thread.MessageIDs, "to": "archive"}, nil)

	for _, action := range []string{"mail_access.listed", "mail_access.searched", "mail_access.read", "mail_access.downloaded", "mail_access.changed"} {
		rows := w.auditRows(action)
		if len(rows) == 0 {
			t.Errorf("%s is recorded for the receiver", action)
			continue
		}
		r := rows[len(rows)-1]
		if r.actor == nil || *r.actor != w.sam || r.kind != "mail_access" || r.value["left"] != true || r.value["mailboxId"] != ashaBox.String() {
			t.Errorf("%s as Sam's, of type mail_access, marked left, with the mailbox: %+v", action, r)
		}
	}
	changed := w.auditRows("mail_access.changed")
	if len(changed) != 1 || changed[0].value["change"] != "move:archive" {
		t.Errorf("what was changed: %+v", changed)
	}
	// The rows cannot be deleted.
	if _, err := w.pool.Exec(w.ctx(), `DELETE FROM audit_logs WHERE action = 'mail_access.read' AND org_id = $1`, w.org.ID); err == nil ||
		!strings.Contains(err.Error(), "cannot be changed or deleted") {
		t.Errorf("the receiver's rows cannot be deleted: %v", err)
	}
	// The log shows them, as the receiver reading the leaver's mail.
	var log struct {
		Entries []struct {
			Kind        string `json:"kind"`
			ActorName   string `json:"actorName"`
			MailboxName string `json:"mailboxName"`
			Actions     []struct {
				Kind string `json:"kind"`
				What string `json:"what"`
			} `json:"actions"`
		} `json:"entries"`
	}
	w.must(http.StatusOK, w.org.OwnerID, http.MethodGet, "/api/mail/access/log", nil, &log)
	found := false
	for _, e := range log.Entries {
		if e.Kind == "left" && e.ActorName == "Sam Staff" && e.MailboxName == "Asha Patel" {
			found = true
			read := false
			for _, a := range e.Actions {
				if a.Kind == "read" && a.What == subj {
					read = true
				}
			}
			if !read {
				t.Errorf("the entry shows the conversation read: %+v", e.Actions)
			}
		}
	}
	if !found {
		t.Errorf("the log shows Sam reading Asha's mail (left): %+v", log.Entries)
	}
}

// Fix 5: when the receiver of a leaver's mail leaves too, the mailbox goes on
// to whoever receives theirs: forwarding keeps its days left, and the new
// receiver gets the copies and reads it.
func TestReceiverWhoLeavesPassesTheMailOn(t *testing.T) {
	w := newLeaverMailWorld(t)
	mona := w.person("Mona Manager")
	testsupport.SeedTeam(t, w.pool, w.org, "Leads", &mona, nil, w.ravi)
	tx, err := w.pool.Begin(w.ctx())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.boxes.ProvisionTx(w.ctx(), tx, w.org.ID, mona); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(w.ctx()); err != nil {
		t.Fatal(err)
	}
	w.jobs()
	ashaBox, ashaEngine := w.mailboxOf(w.asha)
	monaBox, _ := w.mailboxOf(mona)
	w.leave(w.asha, "")
	_, _, until := w.leaverRow(w.asha)
	w.leave(w.ravi, "")
	mode, receiver, until2 := w.leaverRow(w.asha)
	if mode != "forward" || receiver == nil || *receiver != mona {
		t.Fatalf("Asha's mail now goes to Mona: %q %v", mode, receiver)
	}
	if until == nil || until2 == nil || !until.Equal(*until2) {
		t.Errorf("with the days it had left: %v %v", until, until2)
	}
	moved := w.modeAudits()
	if len(moved) != 3 {
		t.Errorf("the move is recorded as mail.leaver_mode: %+v", moved)
	}
	subj := leaverSubject("For whoever has it now")
	mailtest.DeliverMsg(t, mailtest.Msg{To: w.address(w.asha), Subject: subj, Verdict: mailtest.Ham})
	w.arrivedIn(ashaEngine, subj)
	mailtest.Eventually(t, 30*time.Second, "the copy reaches Mona", func() bool {
		return contains(w.subjectsIn(mona, monaBox), subj)
	})
	found := false
	for _, b := range w.listed(mona) {
		if b.ID == ashaBox && b.Kind == "left" {
			found = true
		}
	}
	if !found {
		t.Errorf("Mona reads Asha's mailbox")
	}
}

// Fix 5: when the receiver leaves with their mail stopped, the mailboxes left
// to them are kept, read by nobody, and nothing is forwarded to them.
func TestReceiverWhoStopsLeavesTheMailKept(t *testing.T) {
	w := newLeaverMailWorld(t)
	_, ashaEngine := w.mailboxOf(w.asha)
	w.leave(w.asha, "")
	w.leave(w.ravi, "mail=close")
	mode, receiver, until := w.leaverRow(w.asha)
	if mode != "keep" || receiver != nil || until != nil {
		t.Errorf("kept, read by nobody: %q %v %v", mode, receiver, until)
	}
	if active, err := w.engine.LeaverForwardActive(w.ctx(), ashaEngine); err != nil || active {
		t.Errorf("no longer forwarded to Ravi: %v %v", active, err)
	}
}
