package mailbox_test

// Shared inboxes against the real engine: MS-1, MS-2, MS-5, MS-10 and MS-11
// (.scratch/mail/spec.md section 5, .scratch/mail/stage-5-test-contract.md).
//
// These tests sit outside package mailbox because they drive the mail
// screens' routes (internal/webmail, which imports mailbox) beside the
// administrator's: a shared inbox is made and granted through
// /api/mail/admin, and then listed, read and replied from through /api/mail,
// as the screens do.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"slices"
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

const (
	sharedOwnHost  = "teamup.example.test"
	sharedMailHost = "mail.example.test"
	sharedIP       = "192.0.2.10"
	sharedSecret   = "shared-tests-secret-0123456789abcdef"
)

// sharedWorld is the test Postgres, the real engine, a proved primary
// domain made green through an in-process DNS server, mailboxes on for
// everybody, and both the administrator's and the screens' routes.
type sharedWorld struct {
	t      *testing.T
	pool   *pgxpool.Pool
	dns    *dnstest.Server
	engine *mailhost.Client
	setup  *mailsetup.Service
	quota  *quota.Service
	boxes  *mailbox.Service
	mail   *webmail.Service
	org    *testsupport.Org
	teams  *org.Service
	// Mia manages mail; Asha and Ravi are in Sales; Sam is not.
	mia, asha, ravi, sam uuid.UUID
	domainID             uuid.UUID
	domainName           string
}

func newSharedWorld(t *testing.T) *sharedWorld {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := &sharedWorld{t: t, pool: testsupport.DB(t), dns: dnstest.Start(t)}
	w.engine = mailtest.Engine(t)
	e := mailtest.Environment(t)
	setup, err := mailsetup.NewService(w.pool, w.engine, mailsetup.Config{
		OwnHost: sharedOwnHost, MailHostname: sharedMailHost, PublicIP: sharedIP,
		DNSServers: []string{w.dns.Addr()}, DefaultRoute: e.Route, Submission: e.Submission,
	}, sharedSecret)
	if err != nil {
		t.Fatal(err)
	}
	w.setup = setup
	w.quota = quota.NewService(w.pool)
	w.boxes = mailbox.NewService(w.pool, setup, w.quota)
	w.mail = webmail.NewService(w.pool, w.boxes, w.engine)
	w.teams = org.NewService(w.pool)
	w.org = testsupport.SeedOrg(t, w.pool)
	w.mia = w.person("Mia Mailadmin", "admin")
	w.asha = w.person("Asha Patel", "member")
	w.ravi = w.person("Ravi Kumar", "member")
	w.sam = w.person("Sam Staff", "member")
	w.domain()
	if _, err := w.boxes.TurnOn(w.ctx(), w.org.ID, w.mia, nil); err != nil {
		t.Fatalf("turn mailboxes on: %v", err)
	}
	w.jobs()
	return w
}

func (w *sharedWorld) ctx() context.Context { return context.Background() }

func (w *sharedWorld) person(name, role string) uuid.UUID {
	w.t.Helper()
	id := testsupport.SeedUser(w.t, w.pool, w.org, strings.ToLower(strings.ReplaceAll(name, " ", "."))+"-"+uuid.NewString()[:6]+"@example.test", role)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET name = $2 WHERE id = $1`, id, name); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *sharedWorld) domain() {
	w.t.Helper()
	name := mailtest.Name()
	mailtest.CleanupDomain(w.t, w.engine, name)
	d, err := w.setup.AddDomain(w.ctx(), w.org.ID, w.mia, name)
	if err != nil {
		w.t.Fatal(err)
	}
	w.dns.SetTXT(mailsetup.VerifyName(name), d.VerifyValue)
	if d, err = w.setup.Verify(w.ctx(), w.org.ID, w.mia, d.ID); err != nil || !d.Verified {
		w.t.Fatalf("prove the domain: %v %+v", err, d)
	}
	w.domainID, w.domainName = d.ID, name
	w.dns.SetA(sharedMailHost, sharedIP)
	w.dns.SetPTR(sharedIP, sharedMailHost)
	w.dns.SetTXT(name, "v=spf1 ip4:"+sharedIP+" ~all")
	w.dns.SetTXT(mailsetup.DMARCName(name), "v=DMARC1; p=quarantine")
	var raw []byte
	if err := w.pool.QueryRow(w.ctx(), `SELECT dkim_keys FROM mail_domains WHERE id = $1`, w.domainID).Scan(&raw); err != nil {
		w.t.Fatal(err)
	}
	var keys []mailsetup.DKIMKey
	if err := json.Unmarshal(raw, &keys); err != nil || len(keys) == 0 {
		w.t.Fatalf("the domain has no DKIM keys yet: %s", raw)
	}
	for _, k := range keys {
		kind := "rsa"
		if strings.Contains(strings.ToLower(k.Algorithm), "ed25519") {
			kind = "ed25519"
		}
		w.dns.SetTXT(mailsetup.DKIMName(k.Selector, name), "v=DKIM1; k="+kind+"; p="+k.PublicKey)
	}
}

func (w *sharedWorld) jobs() {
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

func (w *sharedWorld) router(user uuid.UUID) *gin.Engine {
	perms := []string{}
	if user == w.mia {
		perms = []string{"mail.manage"}
	}
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", w.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{"member"})
		c.Set("user_permissions", perms)
		c.Next()
	})
	mailbox.RegisterRoutes(api, w.boxes)
	webmail.RegisterRoutes(api, w.mail)
	return r
}

func (w *sharedWorld) raw(user uuid.UUID, method, path string, body any) *httptest.ResponseRecorder {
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
	return rec
}

func (w *sharedWorld) must(want int, user uuid.UUID, method, path string, body, out any) {
	w.t.Helper()
	rec := w.raw(user, method, path, body)
	if rec.Code != want {
		w.t.Fatalf("%s %s answered %d, want %d: %s", method, path, rec.Code, want, rec.Body)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			w.t.Fatalf("read the answer of %s %s: %v", method, path, err)
		}
	}
}

// makeShared makes a shared inbox through the administrator's route, lets
// the outbox make its account, and answers it.
func (w *sharedWorld) makeShared(name, local string) mailbox.SharedInbox {
	w.t.Helper()
	var s mailbox.SharedInbox
	w.must(http.StatusCreated, w.mia, http.MethodPost, "/api/mail/admin/shared",
		map[string]any{"name": name, "localPart": local, "domainId": w.domainID}, &s)
	w.jobs()
	if s.Address != local+"@"+w.domainName || s.Name != name {
		w.t.Fatalf("the shared inbox made: %+v", s)
	}
	return s
}

// grant replaces who may use a shared inbox, through the route.
func (w *sharedWorld) grant(id uuid.UUID, grants []map[string]any) mailbox.SharedInbox {
	w.t.Helper()
	var s mailbox.SharedInbox
	w.must(http.StatusOK, w.mia, http.MethodPut, "/api/mail/admin/shared/"+id.String()+"/grants", grants, &s)
	return s
}

// listedBox is a box as GET /api/mail/boxes lists it.
type listedBox struct {
	ID       uuid.UUID `json:"id"`
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	Address  string    `json:"address"`
	Role     string    `json:"role"`
	Watching *bool     `json:"watching"`
	Unread   int       `json:"unread"`
	Folders  []struct {
		Role   string `json:"role"`
		Unread int    `json:"unread"`
	} `json:"folders"`
}

func (w *sharedWorld) listed(user uuid.UUID) []listedBox {
	w.t.Helper()
	var out struct {
		Boxes []listedBox `json:"boxes"`
	}
	w.must(http.StatusOK, user, http.MethodGet, "/api/mail/boxes", nil, &out)
	return out.Boxes
}

// engineID is a mailbox's account in the engine.
func (w *sharedWorld) engineID(box uuid.UUID) string {
	w.t.Helper()
	var id *string
	if err := w.pool.QueryRow(w.ctx(), `SELECT engine_id FROM mailboxes WHERE id = $1`, box).Scan(&id); err != nil || id == nil {
		w.t.Fatalf("the account of mailbox %s: %v", box, err)
	}
	return *id
}

// arrived waits for a message with subject in a mailbox's account.
func (w *sharedWorld) arrived(box uuid.UUID, subject string) mailhost.Email {
	w.t.Helper()
	acc := w.engineID(box)
	var found mailhost.Email
	mailtest.Eventually(w.t, 30*time.Second, "a message with "+subject+" reaches the mailbox", func() bool {
		ids, err := w.engine.EmailIDs(w.ctx(), acc, nil, 50)
		if err != nil || len(ids) == 0 {
			return false
		}
		heads, err := w.engine.EmailHeads(w.ctx(), acc, ids)
		if err != nil {
			w.t.Fatal(err)
		}
		for _, e := range heads {
			if e.Subject == subject {
				found = e
				return true
			}
		}
		return false
	})
	return found
}

// inRole is the messages in the folder with role of a mailbox's account.
func (w *sharedWorld) inRole(box uuid.UUID, role string) []mailhost.Email {
	w.t.Helper()
	acc := w.engineID(box)
	folders, err := w.engine.Folders(w.ctx(), acc)
	if err != nil {
		w.t.Fatal(err)
	}
	id := ""
	for _, f := range folders {
		if f.Role == role {
			id = f.ID
		}
	}
	if id == "" {
		w.t.Fatalf("the mailbox has no %s", role)
	}
	ids, err := w.engine.EmailIDs(w.ctx(), acc, map[string]any{"inMailbox": id}, 200)
	if err != nil {
		w.t.Fatal(err)
	}
	heads, err := w.engine.EmailHeads(w.ctx(), acc, ids)
	if err != nil {
		w.t.Fatal(err)
	}
	return heads
}

func sharedSubject(what string) string {
	return what + " " + strings.TrimSuffix(mailtest.Name(), ".test")
}

func boxIDs(list []listedBox) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(list))
	for _, b := range list {
		out = append(out, b.ID)
	}
	return out
}

// MS-1: a shared inbox granted to team Sales as read is listed for every
// Sales member, after their own mailbox, and opens; a member who leaves
// Sales loses it at once; a non-member gets 404. The team's manager has it
// too, as Drive's team folders give theirs.
func TestTeamGrantFollowsMembers(t *testing.T) {
	w := newSharedWorld(t)
	// Leena joined after mailboxes were turned on: she has no mailbox of
	// her own, and still uses the inbox her team was given.
	lead := w.person("Leena Lead", "member")
	sales := testsupport.SeedTeam(t, w.pool, w.org, "Sales "+uuid.NewString()[:6], &lead, nil, w.asha, w.ravi)
	orders := w.makeShared("Orders", "orders")
	got := w.grant(orders.ID, []map[string]any{{"teamId": sales, "role": "read"}})
	if len(got.Grants) != 1 || got.Grants[0].TeamID == nil || *got.Grants[0].TeamID != sales || got.Grants[0].Role != "read" {
		t.Fatalf("the grant is kept: %+v", got.Grants)
	}

	subj := sharedSubject("New order")
	mailtest.DeliverMsg(t, mailtest.Msg{To: orders.Address, Subject: subj, Verdict: mailtest.Ham})
	w.arrived(orders.ID, subj)

	for _, who := range []uuid.UUID{w.asha, w.ravi, lead} {
		boxes := w.listed(who)
		i := slices.Index(boxIDs(boxes), orders.ID)
		if i < 0 {
			t.Fatalf("Orders is listed for %s: %+v", who, boxes)
		}
		if who != lead && (i == 0 || boxes[0].Kind != "personal") {
			t.Errorf("their own mailbox comes first: %+v", boxes)
		}
		b := boxes[i]
		if b.Kind != "shared" || b.Name != "Orders" || b.Address != orders.Address || b.Role != "read" || b.Watching == nil || *b.Watching {
			t.Errorf("Orders as listed: %+v", b)
		}
		if b.Unread != 1 {
			t.Errorf("with its unread count: %+v", b)
		}
		var page webmail.ThreadPage
		w.must(http.StatusOK, who, http.MethodGet, "/api/mail/boxes/"+orders.ID.String()+"/threads", nil, &page)
		if len(page.Threads) != 1 || page.Threads[0].Subject != subj {
			t.Errorf("Orders opens for %s: %+v", who, page.Threads)
		}
	}

	// Sam is not in Sales: not listed, and every route answers 404.
	if slices.Contains(boxIDs(w.listed(w.sam)), orders.ID) {
		t.Error("Orders is not listed for Sam")
	}
	if rec := w.raw(w.sam, http.MethodGet, "/api/mail/boxes/"+orders.ID.String()+"/threads", nil); rec.Code != http.StatusNotFound {
		t.Errorf("Sam gets 404, not %d", rec.Code)
	}

	// Ravi leaves Sales, through the organization's own service: gone at once.
	if err := w.teams.RemoveTeamMember(w.ctx(), w.org.ID, sales, w.ravi); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(boxIDs(w.listed(w.ravi)), orders.ID) {
		t.Error("Orders is no longer listed for Ravi")
	}
	if rec := w.raw(w.ravi, http.MethodGet, "/api/mail/boxes/"+orders.ID.String()+"/threads", nil); rec.Code != http.StatusNotFound {
		t.Errorf("Ravi gets 404 once he left Sales, not %d", rec.Code)
	}
	if !slices.Contains(boxIDs(w.listed(w.asha)), orders.ID) {
		t.Error("Asha still has it")
	}

	// A deleted team gives nothing.
	if err := w.teams.DeleteTeam(w.ctx(), w.org.ID, sales); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(boxIDs(w.listed(w.asha)), orders.ID) {
		t.Error("a deleted team's grant gives Asha nothing")
	}
}

// replyFrom saves and sends a reply from a shared inbox as the composer does,
// answering the recorder of the send.
func (w *sharedWorld) replyFrom(user, box uuid.UUID, original string, to string) (*httptest.ResponseRecorder, webmail.ComposeStart) {
	w.t.Helper()
	var start webmail.ComposeStart
	rec := w.raw(user, http.MethodGet, "/api/mail/boxes/"+box.String()+"/compose?reply="+original+"&mode=reply", nil)
	if rec.Code != http.StatusOK {
		return rec, start
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &start); err != nil {
		w.t.Fatal(err)
	}
	rec = w.raw(user, http.MethodPost, "/api/mail/boxes/"+box.String()+"/drafts", webmail.DraftBody{
		To: webmail.Recipients{to}, Subject: start.Subject, HTML: "<p>It ships today.</p>" + start.HTML, InReplyTo: start.InReplyTo,
	})
	if rec.Code != http.StatusCreated {
		return rec, start
	}
	var d webmail.Draft
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		w.t.Fatal(err)
	}
	return w.raw(user, http.MethodPost, "/api/mail/boxes/"+box.String()+"/drafts/"+d.ID+"/send", nil), start
}

// MS-2: a read grant cannot send as the shared address (403), from the
// shared inbox or from the person's own mailbox.
func TestReadGrantCannotSendAs(t *testing.T) {
	w := newSharedWorld(t)
	orders := w.makeShared("Orders", "orders")
	w.grant(orders.ID, []map[string]any{{"userId": w.asha, "role": "read"}})
	customer := "carol-" + uuid.NewString()[:8] + "@outside.test"
	subj := sharedSubject("Where is my order")
	mailtest.DeliverMsg(t, mailtest.Msg{From: customer, To: orders.Address, Subject: subj, Verdict: mailtest.Ham})
	original := w.arrived(orders.ID, subj)

	// Writing from Orders is refused outright.
	for _, path := range []string{"/compose?reply=" + original.ID + "&mode=reply", "/drafts"} {
		method := http.MethodGet
		var body any
		if path == "/drafts" {
			method, body = http.MethodPost, webmail.DraftBody{To: webmail.Recipients{customer}, Subject: "Re: " + subj, HTML: "<p>Hi</p>"}
		}
		if rec := w.raw(w.asha, method, "/api/mail/boxes/"+orders.ID.String()+path, body); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with a read grant answers 403, not %d: %s", method, path, rec.Code, rec.Body)
		}
	}
	// Nor can her own mailbox send as orders@.
	var own uuid.UUID
	for _, b := range w.listed(w.asha) {
		if b.Kind == "personal" {
			own = b.ID
		}
	}
	rec := w.raw(w.asha, http.MethodPost, "/api/mail/boxes/"+own.String()+"/drafts", webmail.DraftBody{
		From: orders.Address, To: webmail.Recipients{customer}, Subject: "Re: " + subj, HTML: "<p>Hi</p>",
	})
	if rec.Code != http.StatusForbidden {
		t.Errorf("her own mailbox cannot send as %s: %d %s", orders.Address, rec.Code, rec.Body)
	}
	// Sam, with no grant at all, cannot either: Orders is not there for him,
	// and his own mailbox cannot send as its address.
	if rec := w.raw(w.sam, http.MethodPost, "/api/mail/boxes/"+orders.ID.String()+"/drafts",
		webmail.DraftBody{To: webmail.Recipients{customer}, Subject: "Hello", HTML: "<p>Hi</p>"}); rec.Code != http.StatusNotFound {
		t.Errorf("Sam writing in Orders answers 404, not %d", rec.Code)
	}
	var samBox uuid.UUID
	for _, b := range w.listed(w.sam) {
		if b.Kind == "personal" {
			samBox = b.ID
		}
	}
	if rec := w.raw(w.sam, http.MethodPost, "/api/mail/boxes/"+samBox.String()+"/drafts", webmail.DraftBody{
		From: orders.Address, To: webmail.Recipients{customer}, Subject: "Hello", HTML: "<p>Hi</p>",
	}); rec.Code != http.StatusForbidden {
		t.Errorf("Sam's own mailbox cannot send as %s: %d %s", orders.Address, rec.Code, rec.Body)
	}
	// Even a reply grant does not let her own mailbox send as Orders: a
	// message from orders@ is written in Orders, into its Drafts and Sent.
	w.grant(orders.ID, []map[string]any{{"userId": w.asha, "role": "reply"}})
	if rec := w.raw(w.asha, http.MethodPost, "/api/mail/boxes/"+own.String()+"/drafts", webmail.DraftBody{
		From: orders.Address, To: webmail.Recipients{customer}, Subject: "Re: " + subj, HTML: "<p>Hi</p>",
	}); rec.Code != http.StatusForbidden {
		t.Errorf("her own mailbox never sends as %s: %d %s", orders.Address, rec.Code, rec.Body)
	}
	w.grant(orders.ID, []map[string]any{{"userId": w.asha, "role": "read"}})
	if got := w.inRole(orders.ID, "sent"); len(got) != 0 {
		t.Errorf("nothing went from Orders: %+v", got)
	}
	// Reading and tidying still work.
	w.must(http.StatusOK, w.asha, http.MethodPost, "/api/mail/boxes/"+orders.ID.String()+"/messages/flags",
		map[string]any{"ids": []string{original.ID}, "read": true}, nil)
	w.must(http.StatusOK, w.asha, http.MethodPost, "/api/mail/boxes/"+orders.ID.String()+"/messages/move",
		map[string]any{"ids": []string{original.ID}, "to": "archive"}, nil)
}

// MS-2: a reply grant can send as the shared address; the reply goes from
// orders@, is in the shared inbox's Sent, and is recorded as replied by that
// person, which the conversation shows.
func TestReplyGrantSendsAsAndRecordsReplied(t *testing.T) {
	w := newSharedWorld(t)
	pit := mailtest.Mailpit(t)
	sales := testsupport.SeedTeam(t, w.pool, w.org, "Sales "+uuid.NewString()[:6], nil, nil, w.asha)
	orders := w.makeShared("Orders", "orders")
	w.grant(orders.ID, []map[string]any{{"teamId": sales, "role": "reply"}, {"userId": w.ravi, "role": "read"}})
	if b := w.listed(w.asha); b[len(b)-1].ID != orders.ID || b[len(b)-1].Role != "reply" {
		t.Fatalf("Asha may reply from Orders: %+v", b)
	}
	customer := "carol-" + uuid.NewString()[:8] + "@outside.test"
	subj := sharedSubject("Where is my order")
	mailtest.DeliverMsg(t, mailtest.Msg{From: customer, To: orders.Address, Subject: subj, Verdict: mailtest.Ham})
	original := w.arrived(orders.ID, subj)

	rec, start := w.replyFrom(w.asha, orders.ID, original.ID, customer)
	if rec.Code != http.StatusOK {
		t.Fatalf("Asha replies from Orders: %d %s", rec.Code, rec.Body)
	}
	if start.From != orders.Address {
		t.Errorf("the reply starts from %s, not %s", orders.Address, start.From)
	}
	var sent webmail.Sent
	if err := json.Unmarshal(rec.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	raw := pit.RawTo(customer, start.Subject)
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	from, err := mail.ParseAddress(msg.Header.Get("From"))
	if err != nil || !strings.EqualFold(from.Address, orders.Address) {
		t.Errorf("the reply is from %s: %q", orders.Address, msg.Header.Get("From"))
	}
	if !mailtest.HasDKIMSignature(t, raw, w.domainName) {
		t.Error("and signed for the domain")
	}
	if got := withSubjectOf(w.inRole(orders.ID, "sent"), start.Subject); len(got) != 1 || got[0].ThreadID != original.ThreadID {
		t.Errorf("the reply is in Orders' Sent, in the conversation: %+v", got)
	}

	var by uuid.UUID
	var state string
	if err := w.pool.QueryRow(w.ctx(), `SELECT state, by_user FROM mail_handled WHERE mailbox_id = $1 AND thread_id = $2`,
		orders.ID, original.ThreadID).Scan(&state, &by); err != nil {
		t.Fatalf("the reply is recorded: %v", err)
	}
	if state != "replied" || by != w.asha {
		t.Errorf("recorded as replied by Asha: %s %s", state, by)
	}
	// Ravi, who may only read, sees who replied.
	var conv webmail.Conversation
	w.must(http.StatusOK, w.ravi, http.MethodGet, "/api/mail/boxes/"+orders.ID.String()+"/threads/"+original.ThreadID+"?peek=1", nil, &conv)
	if conv.Handled == nil || conv.Handled.State != "replied" || !strings.HasPrefix(conv.Handled.Line, "Replied by Asha Patel, ") {
		t.Errorf("the conversation says who replied: %+v", conv.Handled)
	}
}

func withSubjectOf(list []mailhost.Email, subject string) []mailhost.Email {
	var out []mailhost.Email
	for _, e := range list {
		if e.Subject == subject {
			out = append(out, e)
		}
	}
	return out
}

// MS-5: mail in a shared inbox adds to nobody's usage, and to the
// organization's total.
func TestSharedMailCountsAgainstNobody(t *testing.T) {
	w := newSharedWorld(t)
	orders := w.makeShared("Orders", "orders")
	w.grant(orders.ID, []map[string]any{{"userId": w.asha, "role": "reply"}})
	before, err := w.quota.OrgUsed(w.ctx(), w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	subj := sharedSubject("Big order")
	mailtest.DeliverMsg(t, mailtest.Msg{To: orders.Address, Subject: subj, Verdict: mailtest.Ham, Size: 300 << 10})
	w.arrived(orders.ID, subj)
	if err := w.boxes.RefreshAddresses(w.ctx(), []string{orders.Address}); err != nil {
		t.Fatal(err)
	}
	var stored int64
	if err := w.pool.QueryRow(w.ctx(), `SELECT bytes FROM mail_usage WHERE mailbox_id = $1`, orders.ID).Scan(&stored); err != nil {
		t.Fatalf("Orders is measured: %v", err)
	}
	if stored < 300<<10 {
		t.Fatalf("Orders holds the message: %d", stored)
	}
	after, err := w.quota.OrgUsed(w.ctx(), w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after-before < 300<<10 {
		t.Errorf("the organization's total grew by what Orders holds: %d to %d", before, after)
	}
	for _, who := range []uuid.UUID{w.asha, w.mia, w.ravi} {
		me, err := w.quota.Me(w.ctx(), w.org.ID, who)
		if err != nil {
			t.Fatal(err)
		}
		if me.Breakdown.Mail != 0 {
			t.Errorf("nobody's mail usage grows: %s has %d", who, me.Breakdown.Mail)
		}
	}
	// And the engine puts no quota on the shared inbox's account.
	var limit *int64
	if err := w.pool.QueryRow(w.ctx(), `SELECT engine_quota_bytes FROM mail_usage WHERE mailbox_id = $1`, orders.ID).Scan(&limit); err != nil || limit != nil {
		t.Errorf("no per-person quota on Orders: %v %v", limit, err)
	}
}

// MS-10: IMAP for a person with a shared inbox grant does not show the
// shared inbox: it is not shared in the engine, and has no password of its
// own to sign in with.
func TestSharedInboxNotInIMAP(t *testing.T) {
	w := newSharedWorld(t)
	orders := w.makeShared("Orders", "orders")
	w.grant(orders.ID, []map[string]any{{"userId": w.asha, "role": "reply"}})
	subj := sharedSubject("New order")
	mailtest.DeliverMsg(t, mailtest.Msg{To: orders.Address, Subject: subj, Verdict: mailtest.Ham})
	w.arrived(orders.ID, subj)

	p, err := w.boxes.MakeAppPassword(w.ctx(), w.org.ID, w.asha, "Phone")
	if err != nil {
		t.Fatal(err)
	}
	var address string
	for _, b := range w.listed(w.asha) {
		if b.Kind == "personal" {
			address = b.Address
		}
	}
	folders := mailtest.IMAPFolders(t, address, p.Secret)
	if len(folders) == 0 {
		t.Fatal("her own folders are listed")
	}
	for _, f := range folders {
		lower := strings.ToLower(f)
		if strings.Contains(lower, "shared") || strings.Contains(lower, "orders") || strings.Contains(lower, strings.ToLower(orders.Address)) {
			t.Errorf("the shared inbox is not in her mail app: %q in %v", f, folders)
		}
	}
	for _, f := range []string{"INBOX"} {
		if !slices.ContainsFunc(folders, func(s string) bool { return strings.EqualFold(s, f) }) {
			t.Errorf("her own %s is: %v", f, folders)
		}
	}
	// The subject of Orders' mail is nowhere in her own Inbox either.
	if got, err := mailtest.IMAP(t, address, p.Secret, "INBOX"); err != nil || slices.Contains(got, subj) {
		t.Errorf("Orders' mail is not in her Inbox over IMAP: %v %v", got, err)
	}
	// Nobody signs in as Orders: its account has no password and no app
	// password (those are made only for one's own mailbox). A failed
	// sign-in is not tried here, since the engine bans an address that
	// fails too often, which would reach other tests.
	acc, err := w.engine.Account(w.ctx(), w.engineID(orders.ID))
	if err != nil {
		t.Fatal(err)
	}
	if pw, err := w.engine.AppPasswords(w.ctx(), acc.ID); err != nil || len(pw) != 0 {
		t.Errorf("Orders has no app password: %+v %v", pw, err)
	}
}

// MS-11: without mail.manage, every administrator route of stage 5 answers
// 403; with it, the shared inbox routes work and leave audit rows.
func TestSharedAdminRoutesNeedMailManage(t *testing.T) {
	w := newSharedWorld(t)
	id := uuid.NewString()
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/mail/admin/shared"},
		{http.MethodPost, "/api/mail/admin/shared"},
		{http.MethodPatch, "/api/mail/admin/shared/" + id},
		{http.MethodDelete, "/api/mail/admin/shared/" + id},
		{http.MethodPut, "/api/mail/admin/shared/" + id + "/grants"},
		{http.MethodGet, "/api/mail/admin/aliases"},
		{http.MethodPost, "/api/mail/admin/aliases"},
		{http.MethodPut, "/api/mail/admin/aliases/" + id},
		{http.MethodDelete, "/api/mail/admin/aliases/" + id},
		{http.MethodGet, "/api/mail/admin/team-addresses"},
		{http.MethodPost, "/api/mail/admin/team-addresses"},
		{http.MethodDelete, "/api/mail/admin/team-addresses/" + id},
	}
	for _, r := range routes {
		if rec := w.raw(w.asha, r.method, r.path, map[string]any{}); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s without mail.manage answers 403, not %d", r.method, r.path, rec.Code)
		}
	}

	orders := w.makeShared("Orders", "orders")
	w.grant(orders.ID, []map[string]any{{"userId": w.asha, "role": "read"}})
	var renamed mailbox.SharedInbox
	w.must(http.StatusOK, w.mia, http.MethodPatch, "/api/mail/admin/shared/"+orders.ID.String(), map[string]any{"name": "Customer orders"}, &renamed)
	if renamed.Name != "Customer orders" {
		t.Errorf("renamed: %+v", renamed)
	}
	// The engine's account is described by the new name too.
	if acc, err := w.engine.Account(w.ctx(), w.engineID(orders.ID)); err != nil || acc.Description != "Customer orders" {
		t.Errorf("the account's description follows the name: %+v %v", acc, err)
	}
	var list struct {
		Shared []mailbox.SharedInbox `json:"shared"`
	}
	w.must(http.StatusOK, w.mia, http.MethodGet, "/api/mail/admin/shared", nil, &list)
	if len(list.Shared) != 1 || list.Shared[0].ID != orders.ID || len(list.Shared[0].Grants) != 1 || list.Shared[0].Grants[0].Name != "Asha Patel" {
		t.Errorf("the list: %+v", list.Shared)
	}
	// The address is somebody's from now on: nobody else may take it.
	if rec := w.raw(w.mia, http.MethodPost, "/api/mail/admin/shared",
		map[string]any{"name": "Again", "localPart": "orders", "domainId": w.domainID}); rec.Code != http.StatusConflict {
		t.Errorf("orders@ is taken: %d %s", rec.Code, rec.Body)
	}
	for _, action := range []string{"mail.shared_made", "mail.shared_grants_changed"} {
		var n int
		if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = $2`, w.org.ID, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			t.Errorf("an audit row %s", action)
		}
	}
	w.must(http.StatusNoContent, w.mia, http.MethodDelete, "/api/mail/admin/shared/"+orders.ID.String(), nil, nil)
	if slices.Contains(boxIDs(w.listed(w.asha)), orders.ID) {
		t.Error("a removed shared inbox is listed for nobody")
	}
}

// A read grant tidies a shared inbox (moves to Trash included) but never
// deletes for good: emptying its Trash needs the reply grant (owner's
// decision, 24 December 2026).
func TestReadGrantCannotDeleteForGood(t *testing.T) {
	w := newSharedWorld(t)
	orders := w.makeShared("Orders", "orders")
	w.grant(orders.ID, []map[string]any{{"userId": w.asha, "role": "read"}, {"userId": w.ravi, "role": "reply"}})
	subj := sharedSubject("Old order")
	mailtest.DeliverMsg(t, mailtest.Msg{To: orders.Address, Subject: subj, Verdict: mailtest.Ham})
	original := w.arrived(orders.ID, subj)
	base := "/api/mail/boxes/" + orders.ID.String()

	w.must(http.StatusOK, w.asha, http.MethodPost, base+"/messages/move", map[string]any{"ids": []string{original.ID}, "to": "trash"}, nil)
	rec := w.raw(w.asha, http.MethodPost, base+"/trash/empty", nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "You can read Orders but not delete from it.") {
		t.Fatalf("a read grant cannot empty the Trash: %d %s", rec.Code, rec.Body)
	}
	if got := w.inRole(orders.ID, "trash"); len(got) != 1 {
		t.Fatalf("the message is still in the Trash: %+v", got)
	}
	var out struct {
		Deleted int `json:"deleted"`
	}
	w.must(http.StatusOK, w.ravi, http.MethodPost, base+"/trash/empty", nil, &out)
	if out.Deleted != 1 || len(w.inRole(orders.ID, "trash")) != 0 {
		t.Errorf("a reply grant empties it: %+v", out)
	}
}

// One shared inbox the engine cannot read (its account gone behind
// TeamUp's back) does not take the person's other mailboxes down with it:
// the list of boxes and the unread count still answer, without it.
func TestBrokenSharedInboxLeavesTheRest(t *testing.T) {
	w := newSharedWorld(t)
	orders := w.makeShared("Orders", "orders")
	help := w.makeShared("Help desk", "helpdesk")
	for _, s := range []mailbox.SharedInbox{orders, help} {
		w.grant(s.ID, []map[string]any{{"userId": w.asha, "role": "read"}})
	}
	// The engine's account ids are numbers in base 32: a made-up id of
	// letters and digits can be a number it answers for, so a hyphen, which
	// none has, makes one that is never an account.
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mailboxes SET engine_id = $2 WHERE id = $1`, orders.ID, "gone-"+uuid.NewString()[:8]); err != nil {
		t.Fatal(err)
	}
	listed := boxIDs(w.listed(w.asha))
	if len(listed) != 2 || slices.Contains(listed, orders.ID) || !slices.Contains(listed, help.ID) {
		t.Errorf("her own mailbox and Help desk are listed, without Orders: %v", listed)
	}
	var unread struct {
		Boxes []struct {
			ID uuid.UUID `json:"id"`
		} `json:"boxes"`
	}
	w.must(http.StatusOK, w.asha, http.MethodGet, "/api/mail/unread", nil, &unread)
	if len(unread.Boxes) != 2 {
		t.Errorf("the unread count answers for the other two: %+v", unread.Boxes)
	}
}
