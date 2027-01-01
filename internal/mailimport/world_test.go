package mailimport

// The world the import tests run in: stage 2's world (the test Postgres, the
// real mail engine, a proved primary domain made green through an
// in-process DNS server, mailboxes turned on), the import routes under /api
// behind a stand-in for the session middleware, and a fake IMAP server over
// TLS that only the importer's test hook trusts. From .scratch/mail/spec.md
// section 10 and .scratch/mail/stage-10-test-contract.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailimport/imaptest"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/mailsetup/dnstest"
	"github.com/teamup/teamup/internal/notifications"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/safedial"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/pkg/protocol"
)

func init() { gin.SetMode(gin.TestMode) }

const (
	ownHost      = "teamup.example.test"
	mailHostname = "mail.example.test"
	publicIP     = "192.0.2.10"
	authSecret   = "mailimport-tests-secret-0123456789abcdef"
)

// oldDay is when the old mail was received, so imported mail is old.
var oldDay = time.Date(2021, 6, 7, 8, 0, 0, 0, time.UTC)

type recordingHub struct {
	mu   sync.Mutex
	sent []string
}

func (h *recordingHub) BroadcastToUser(userID string, msg *protocol.Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sent = append(h.sent, userID+" "+msg.Type)
}

func (h *recordingHub) types() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.sent...)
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
	org    *testsupport.Org
	now    time.Time
	imap   *imaptest.Server
	store  *fakeStore
	// Mia holds mail.manage; Asha and Ravi have mailboxes.
	mia, asha, ravi uuid.UUID
	domainID        uuid.UUID
	domainName      string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	t.Setenv(safedial.EnvAllow, "127.0.0.1")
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
	svc, err := NewService(w.pool, w.boxes, w.engine, authSecret)
	if err != nil {
		t.Fatal(err)
	}
	w.now = time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	svc.Now = func() time.Time { return w.now }
	svc.SetBroadcaster(w.hub)
	svc.SetNotifier(notifications.NewService(w.pool, nil, notifications.Config{}))
	w.svc = svc
	w.store = newFakeStore()
	svc.SetExportStore(w.store)
	w.org = testsupport.SeedOrg(t, w.pool)
	w.mia = w.person("Mia Mailadmin", "admin")
	w.asha = w.person("Asha Patel", "member")
	w.ravi = w.person("Ravi Kumar", "member")
	w.domain()
	if _, err := w.boxes.TurnOn(w.ctx(), w.org.ID, w.mia, nil); err != nil {
		t.Fatalf("turn mailboxes on: %v", err)
	}
	w.jobs()
	w.imap = imaptest.Start(t)
	svc.Endpoints = Endpoints{RootCAs: w.imap.RootCAs}
	return w
}

func (w *world) ctx() context.Context { return context.Background() }

func (w *world) person(name, role string) uuid.UUID {
	w.t.Helper()
	id := testsupport.SeedUser(w.t, w.pool, w.org, strings.ToLower(strings.ReplaceAll(name, " ", "."))+"-"+uuid.NewString()[:6]+"@example.test", role)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET name = $2 WHERE id = $1`, id, name); err != nil {
		w.t.Fatal(err)
	}
	return id
}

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

func (w *world) box(user uuid.UUID) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `SELECT id FROM mailboxes WHERE user_id = $1 AND kind = 'personal' AND state = 'active'`, user).Scan(&id); err != nil {
		w.t.Fatalf("the mailbox of %s: %v", user, err)
	}
	return id
}

func (w *world) accountID(user uuid.UUID) string {
	w.t.Helper()
	var id string
	if err := w.pool.QueryRow(w.ctx(), `SELECT engine_id FROM mailboxes WHERE user_id = $1 AND kind = 'personal' AND state = 'active'`, user).Scan(&id); err != nil {
		w.t.Fatalf("the account of %s: %v", user, err)
	}
	return id
}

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

// router mounts the import routes as user, with mail.manage when manage.
func (w *world) router(user uuid.UUID, manage bool) *gin.Engine {
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", w.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{"member"})
		perms := []string{}
		if manage {
			perms = append(perms, "mail.manage")
		}
		c.Set("user_permissions", perms)
		c.Next()
	})
	RegisterRoutes(api, w.svc)
	return r
}

func (w *world) raw(user uuid.UUID, manage bool, method, path string, body any) *httptest.ResponseRecorder {
	w.t.Helper()
	var buf io.Reader = http.NoBody
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.router(user, manage).ServeHTTP(rec, req)
	return rec
}

func (w *world) must(want int, user uuid.UUID, manage bool, method, path string, body, out any) {
	w.t.Helper()
	rec := w.raw(user, manage, method, path, body)
	if rec.Code != want {
		w.t.Fatalf("%s %s answered %d, want %d: %s", method, path, rec.Code, want, rec.Body)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			w.t.Fatalf("read the answer of %s %s: %v", method, path, err)
		}
	}
}

// startIMAP starts an import from the fake into user's mailbox, as user.
func (w *world) startIMAP(user uuid.UUID, opts Options) Import {
	w.t.Helper()
	var im Import
	w.must(http.StatusCreated, user, false, http.MethodPost, "/api/mail/imports", w.imapRequest(w.box(user), opts), &im)
	return im
}

func (w *world) imapRequest(box uuid.UUID, opts Options) StartRequest {
	return StartRequest{MailboxID: box, Source: SourceIMAP, Address: imaptest.User, Host: w.imap.Host, Port: w.imap.Port,
		Password: imaptest.Password, Options: opts}
}

// drain runs the worker until nothing is due.
func (w *world) drain() {
	w.t.Helper()
	for range 50 {
		did, err := w.svc.RunOnce(w.ctx())
		if err != nil {
			w.t.Fatalf("run the worker: %v", err)
		}
		if !did {
			return
		}
	}
	w.t.Fatal("the worker never ran out of work")
}

// row reads an import as the database has it.
func (w *world) row(id uuid.UUID) Import {
	w.t.Helper()
	im, err := w.svc.Get(w.ctx(), w.org.ID, w.mia, true, id)
	if err != nil {
		w.t.Fatalf("read the import: %v", err)
	}
	return *im
}

// engineEmails is every message of the person's account, as the engine has
// them, never TeamUp's own counts.
func (w *world) engineEmails(user uuid.UUID) []mailhost.Email {
	w.t.Helper()
	ids, err := w.engine.EmailIDs(w.ctx(), w.accountID(user), map[string]any{}, 5000)
	if err != nil {
		w.t.Fatal(err)
	}
	list, err := w.engine.EmailHeads(w.ctx(), w.accountID(user), ids)
	if err != nil {
		w.t.Fatal(err)
	}
	return list
}

// folders is the person's folders by role, and the rest by path.
func (w *world) folders(user uuid.UUID) map[string]string {
	w.t.Helper()
	list, err := w.engine.Folders(w.ctx(), w.accountID(user))
	if err != nil {
		w.t.Fatal(err)
	}
	byID := map[string]mailhost.Folder{}
	for _, f := range list {
		byID[f.ID] = f
	}
	out := map[string]string{}
	for _, f := range list {
		if f.Role != "" {
			out[f.Role] = f.ID
			continue
		}
		name := f.Name
		for p, ok := byID[f.ParentID]; ok; p, ok = byID[p.ParentID] {
			name = p.Name + "/" + name
		}
		out[name] = f.ID
	}
	return out
}

// bySubject finds the person's message with that subject.
func (w *world) bySubject(user uuid.UUID, subject string) []mailhost.Email {
	w.t.Helper()
	var out []mailhost.Email
	for _, e := range w.engineEmails(user) {
		if e.Subject == subject {
			out = append(out, e)
		}
	}
	return out
}

// oldMessage is a message from the old mailbox.
func oldMessage(subject string, n int) []byte {
	return []byte(fmt.Sprintf("From: Old Friend <friend@elsewhere.test>\r\nTo: old@old.test\r\nSubject: %s\r\n"+
		"Date: Mon, 07 Jun 2021 08:%02d:00 +0000\r\nMessage-ID: <%s-%d@elsewhere.test>\r\nContent-Type: text/plain\r\n\r\nOld mail number %d.\r\n",
		subject, n%60, strings.ReplaceAll(strings.ToLower(subject), " ", "-"), n, n))
}

// fill puts n old messages in a folder of the fake, an hour apart.
func (w *world) fill(folder, subject string, n int, flags ...imap.Flag) {
	w.t.Helper()
	for i := range n {
		w.imap.Add(w.t, folder, oldMessage(fmt.Sprintf("%s %d", subject, i), i), oldDay.Add(time.Duration(i)*time.Hour), flags...)
	}
}

func (w *world) count(query string, args ...any) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx(), query, args...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}
