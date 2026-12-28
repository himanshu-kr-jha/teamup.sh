package webmail

// The world the reading tests run in: stage 2's world (the test Postgres,
// the real mail engine, a proved primary domain made green through an
// in-process DNS server, mailboxes turned on) plus the webmail routes mounted
// under /api behind a stand-in for the session middleware, a recording
// WebSocket broadcaster, and a recording notifier in front of the real
// notifications service. From .scratch/mail/spec.md section 3 and
// .scratch/mail/stage-3-test-contract.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/mailsetup/dnstest"
	"github.com/teamup/teamup/internal/notifications"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/pkg/protocol"
)

func init() { gin.SetMode(gin.TestMode) }

const (
	ownHost      = "teamup.example.test"
	mailHostname = "mail.example.test"
	publicIP     = "192.0.2.10"
	authSecret   = "webmail-tests-secret-0123456789abcdef"
	eventSecret  = "webmail-tests-events"
)

// frame is one WebSocket frame sent to one person.
type frame struct {
	user string
	msg  *protocol.Message
}

type recordingHub struct {
	mu   sync.Mutex
	sent []frame
}

func (h *recordingHub) BroadcastToUser(userID string, msg *protocol.Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sent = append(h.sent, frame{userID, msg})
}

func (h *recordingHub) frames() []frame {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]frame(nil), h.sent...)
}

// pushed is one notification sent to devices.
type pushed struct {
	users []uuid.UUID
	push  protocol.Push
}

// recordingNotifier records each push and hands it on to the real
// notifications service, which writes nothing to the bell for a push.
type recordingNotifier struct {
	real *notifications.Service
	mu   sync.Mutex
	sent []pushed
}

func (n *recordingNotifier) PushToUsers(ctx context.Context, users []uuid.UUID, push protocol.Push) {
	n.mu.Lock()
	n.sent = append(n.sent, pushed{append([]uuid.UUID(nil), users...), push})
	n.mu.Unlock()
	n.real.PushToUsers(ctx, users, push)
}

func (n *recordingNotifier) pushes() []pushed {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]pushed(nil), n.sent...)
}

type world struct {
	t      *testing.T
	pool   *pgxpool.Pool
	dns    *dnstest.Server
	engine *mailhost.Client
	setup  *mailsetup.Service
	boxes  *mailbox.Service
	svc    *Service
	hub    *recordingHub
	notes  *recordingNotifier
	org    *testsupport.Org
	now    time.Time
	// Mia manages mail; Asha and Ravi have mailboxes; Sam has none until
	// a test gives him one.
	mia, asha, ravi uuid.UUID
	domainID        uuid.UUID
	domainName      string
}

// newWorld builds the world with mailboxes on for Mia, Asha and Ravi.
func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, pool: testsupport.DB(t), dns: dnstest.Start(t), hub: &recordingHub{}}
	w.engine = mailtest.Engine(t)
	e := mailtest.Environment(t)
	setup, err := mailsetup.NewService(w.pool, w.engine, mailsetup.Config{
		OwnHost: ownHost, MailHostname: mailHostname, PublicIP: publicIP,
		DNSServers: []string{w.dns.Addr()}, DefaultRoute: e.Route, Submission: e.Submission,
	}, authSecret)
	if err != nil {
		t.Fatal(err)
	}
	w.setup = setup
	w.boxes = mailbox.NewService(w.pool, setup, quota.NewService(w.pool))
	w.notes = &recordingNotifier{real: notifications.NewService(w.pool, nil, notifications.Config{})}
	w.svc = w.service(w.engine)
	w.svc.Listen(setup)
	w.org = testsupport.SeedOrg(t, w.pool)
	w.mia = w.person("Mia Mailadmin", "admin")
	w.asha = w.person("Asha Patel", "member")
	w.ravi = w.person("Ravi Kumar", "member")
	w.domain()
	if _, err := w.boxes.TurnOn(w.ctx(), w.org.ID, w.mia, nil); err != nil {
		t.Fatalf("turn mailboxes on: %v", err)
	}
	w.jobs()
	return w
}

// service is a webmail service over engine, wired to the world's recorders
// and clock.
func (w *world) service(engine *mailhost.Client) *Service {
	s := NewService(w.pool, w.boxes, engine)
	s.SetBroadcaster(w.hub)
	s.SetNotifier(w.notes)
	w.now = time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return w.now }
	// The engine's Authentication-Results carry the mail host's name.
	s.mailHost = mailHostname
	return s
}

func (w *world) ctx() context.Context { return context.Background() }

// person seeds somebody with a real name, from which their address is made.
func (w *world) person(name, role string) uuid.UUID {
	w.t.Helper()
	id := testsupport.SeedUser(w.t, w.pool, w.org, strings.ToLower(strings.ReplaceAll(name, " ", "."))+"-"+uuid.NewString()[:6]+"@example.test", role)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET name = $2 WHERE id = $1`, id, name); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// domain lists, proves and makes green a fresh primary domain.
func (w *world) domain() {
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
	w.dns.SetA(mailHostname, publicIP)
	w.dns.SetPTR(publicIP, mailHostname)
	w.dns.SetTXT(name, "v=spf1 ip4:"+publicIP+" ~all")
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

// jobs applies the outbox until nothing is left that can be applied.
func (w *world) jobs() {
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

// box is a person's mailbox id in TeamUp.
func (w *world) box(user uuid.UUID) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `SELECT id FROM mailboxes WHERE user_id = $1 AND kind = 'personal' AND state = 'active'`, user).Scan(&id); err != nil {
		w.t.Fatalf("the mailbox of %s: %v", user, err)
	}
	return id
}

// accountID is a person's account in the engine.
func (w *world) accountID(user uuid.UUID) string {
	w.t.Helper()
	var id string
	if err := w.pool.QueryRow(w.ctx(), `SELECT engine_id FROM mailboxes WHERE user_id = $1 AND kind = 'personal' AND state = 'active'`, user).Scan(&id); err != nil {
		w.t.Fatalf("the account of %s: %v", user, err)
	}
	return id
}

// address is a person's main address.
func (w *world) address(user uuid.UUID) string {
	w.t.Helper()
	var a string
	if err := w.pool.QueryRow(w.ctx(), `
		SELECT a.address FROM mail_addresses a JOIN mailboxes mb ON mb.id = a.mailbox_id
		WHERE mb.user_id = $1 AND a.kind = 'main' AND a.removed_at IS NULL AND a.released_at IS NULL`, user).Scan(&a); err != nil {
		w.t.Fatalf("the main address of %s: %v", user, err)
	}
	return a
}

// appPassword makes an app password for a person, for IMAP and submission.
func (w *world) appPassword(user uuid.UUID) string {
	w.t.Helper()
	p, err := w.boxes.MakeAppPassword(w.ctx(), w.org.ID, user, "Tests")
	if err != nil {
		w.t.Fatalf("make an app password: %v", err)
	}
	return p.Secret
}

// subject is a subject no other message of the test run has.
func subject(what string) string {
	return what + " " + strings.TrimSuffix(mailtest.Name(), ".test")
}

// deliver hands a fixture to the engine's port 25 for a person, from outside
// unless o says otherwise, with its own subject, and waits until it is in
// their mailbox; it answers the message as the engine has it.
func (w *world) deliver(user uuid.UUID, fixture string, o mailtest.EML, skip ...string) mailhost.Email {
	w.t.Helper()
	if o.To == "" {
		o.To = w.address(user)
	}
	if o.Verdict == "" {
		o.Verdict = mailtest.Ham
	}
	if o.Subject == "" {
		o.Subject = subject(strings.TrimSuffix(fixture, ".eml"))
		// Its own Message-ID too, unless the test keeps the fixture's to
		// thread it: two copies of one fixture are two conversations.
		if o.MessageID == "" {
			o.MessageID = "<" + uuid.NewString() + "@outside.test>"
		}
	}
	mailtest.DeliverEML(w.t, "testdata/"+fixture, o)
	return w.arrived(user, o.Subject, skip...)
}

// arrived waits for a message whose subject is subject in a person's
// mailbox, other than the messages skip names (earlier ones with the same
// subject).
func (w *world) arrived(user uuid.UUID, subject string, skip ...string) mailhost.Email {
	w.t.Helper()
	acc := w.accountID(user)
	var found mailhost.Email
	mailtest.Eventually(w.t, 30*time.Second, "a message with "+subject+" reaches the mailbox", func() bool {
		// Not a search: the engine indexes a message a moment after it
		// takes it.
		ids, err := w.engine.EmailIDs(w.ctx(), acc, nil, 50)
		if err != nil || len(ids) == 0 {
			return false
		}
		heads, err := w.engine.EmailHeads(w.ctx(), acc, ids)
		if err != nil {
			w.t.Fatal(err)
		}
		for _, e := range heads {
			if e.Subject == subject && !slices.Contains(skip, e.ID) {
				found = e
				return true
			}
		}
		return false
	})
	return found
}

// folderOf is the role of the folder a message is in.
func (w *world) folderOf(user uuid.UUID, id string) string {
	w.t.Helper()
	acc := w.accountID(user)
	heads, err := w.engine.EmailHeads(w.ctx(), acc, []string{id})
	if err != nil || len(heads) != 1 {
		w.t.Fatalf("read message %s: %v", id, err)
	}
	folders, err := w.engine.Folders(w.ctx(), acc)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, f := range folders {
		if heads[0].MailboxIDs[f.ID] {
			return f.Role
		}
	}
	return ""
}

// keywords is the keywords a message carries.
func (w *world) keywords(user uuid.UUID, id string) map[string]bool {
	w.t.Helper()
	heads, err := w.engine.EmailHeads(w.ctx(), w.accountID(user), []string{id})
	if err != nil || len(heads) != 1 {
		w.t.Fatalf("read message %s: %v", id, err)
	}
	return heads[0].Keywords
}

// event posts the engine's event of a message taken for a person to the
// events route, signed as the engine signs it, and waits for it to be
// handled.
func (w *world) event(e mailhost.Email, to string, spam bool) {
	w.t.Helper()
	w.events([]mailhost.Event{ingest(e, to, spam)})
}

// ingest is the engine's event of a message taken for an address.
func ingest(e mailhost.Email, to string, spam bool) mailhost.Event {
	typ := "message-ingest.ham"
	if spam {
		typ = "message-ingest.spam"
	}
	messageID := ""
	if len(e.MessageID) > 0 {
		messageID = e.MessageID[0]
	}
	data, _ := json.Marshal(map[string]any{"accountId": 1, "to": []string{to}, "messageId": messageID, "size": e.Size})
	return mailhost.Event{ID: uuid.NewString(), CreatedAt: time.Now().UTC(), Type: typ, Data: data}
}

// events posts a batch of the engine's events to the events route, signed
// as the engine signs them, and waits for them to be handled.
func (w *world) events(batch []mailhost.Event) {
	w.t.Helper()
	body, _ := json.Marshal(map[string]any{"events": batch})
	r := gin.New()
	mailsetup.RegisterEvents(r, w.setup, eventSecret)
	req := httptest.NewRequest(http.MethodPost, "/internal/mail/events", bytes.NewReader(body))
	req.Header.Set(mailhost.SignatureHeader, mailhost.Sign(eventSecret, body))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		w.t.Fatalf("the events route answered %d: %s", rec.Code, rec.Body)
	}
	w.svc.settle()
}

func (w *world) router(user uuid.UUID, s *Service) *gin.Engine {
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", w.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{"member"})
		c.Set("user_permissions", []string{})
		c.Next()
	})
	RegisterRoutes(api, s)
	return r
}

// raw sends a request as user and answers the recorded response.
func (w *world) raw(user uuid.UUID, method, path string, body any) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.rawWith(w.svc, user, method, path, body)
}

func (w *world) rawWith(s *Service, user uuid.UUID, method, path string, body any) *httptest.ResponseRecorder {
	w.t.Helper()
	var buf io.Reader = http.NoBody
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.router(user, s).ServeHTTP(rec, req)
	return rec
}

// must sends a request that has to answer want, and decodes its JSON into
// out (nil to skip).
func (w *world) must(want int, user uuid.UUID, method, path string, body, out any) {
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

// threads lists a folder of a person's own mailbox.
func (w *world) threads(user uuid.UUID, query string) ThreadPage {
	w.t.Helper()
	var page ThreadPage
	w.must(http.StatusOK, user, http.MethodGet, "/api/mail/boxes/"+w.box(user).String()+"/threads?"+query, nil, &page)
	return page
}

// row finds a conversation's row by its subject.
func row(page ThreadPage, subject string) (ThreadRow, bool) {
	for _, r := range page.Threads {
		if r.Subject == subject {
			return r, true
		}
	}
	return ThreadRow{}, false
}

// downEngine is an engine that is never there.
func downEngine() *mailhost.Client { return mailhost.New("http://127.0.0.1:1", "nobody") }
