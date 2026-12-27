package mailsetup

// The world the mail setup tests run in: the test Postgres, the real mail
// engine (Stalwart) where a test needs it, an in-process DNS server the test
// fills (dnstest), and the routes mounted under /api behind a stand-in for
// the session middleware, as cmd/teamup mounts them. Written before the
// build, from .scratch/mail/spec.md section 1 and
// .scratch/mail/stage-1-test-contract.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup/dnstest"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

func init() { gin.SetMode(gin.TestMode) }

const (
	ownHost      = "teamup.example.test"
	mailHostname = "mail.example.test"
	publicIP     = "192.0.2.10"
	authSecret   = "mail-setup-tests-secret-0123456789abcdef"
)

// notified is one notification the recheck raised.
type notified struct {
	org         uuid.UUID
	users       []uuid.UUID
	title, body string
}

type fakeNotifier struct {
	mu   sync.Mutex
	sent []notified
}

func (f *fakeNotifier) NotifyMany(_ context.Context, org uuid.UUID, users []uuid.UUID, _, title, body string, _ map[string]any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, notified{org, users, title, body})
	return nil
}

func (f *fakeNotifier) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.sent)
}

type world struct {
	t      *testing.T
	pool   *pgxpool.Pool
	dns    *dnstest.Server
	engine *mailhost.Client // nil without one
	svc    *Service
	notes  *fakeNotifier
	org    *testsupport.Org
	// Mia manages mail; Sam holds no permission.
	mia, sam uuid.UUID
	miaMail  string
	now      time.Time
}

// downEngine is an engine that is never there: for tests that need mail to
// count as installed but never reach it.
func downEngine() *mailhost.Client { return mailhost.New("http://127.0.0.1:1", "nobody") }

// newWorld builds the world; with real true it needs the test engine.
func newWorld(t *testing.T, real bool) *world {
	t.Helper()
	w := &world{t: t, pool: testsupport.DB(t), dns: dnstest.Start(t), notes: &fakeNotifier{}}
	cfg := Config{
		OwnHost: ownHost, MailHostname: mailHostname, PublicIP: publicIP,
		// TeamUp's own address, where the BIMI logo is served.
		SiteURL:    "https://" + ownHost,
		DNSServers: []string{w.dns.Addr()},
		// Nothing greets here: "blocked" until a test points it elsewhere.
		Port25Probe: closedPort(t),
	}
	engine := downEngine()
	if real {
		engine = mailtest.Engine(t)
		e := mailtest.Environment(t)
		cfg.DefaultRoute = e.Route
		cfg.Submission = e.Submission
		w.engine = engine
	}
	svc, err := NewService(w.pool, engine, cfg, authSecret)
	if err != nil {
		t.Fatal(err)
	}
	svc.resolver.Timeout = 500 * time.Millisecond
	svc.SetNotifier(w.notes)
	w.now = time.Date(2026, 12, 21, 5, 0, 0, 0, time.UTC)
	svc.Now = func() time.Time { return w.now }
	w.svc = svc
	w.org = testsupport.SeedOrg(t, w.pool)
	w.miaMail = "mia-" + uuid.NewString()[:8] + "@example.test"
	w.mia = testsupport.SeedUser(t, w.pool, w.org, w.miaMail, "admin")
	w.sam = testsupport.SeedUser(t, w.pool, w.org, "sam-"+uuid.NewString()[:8]+"@example.test", "member")
	return w
}

func (w *world) ctx() context.Context { return context.Background() }

func closedPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// greeter is a listener that greets as a mail server does.
func greeter(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Write([]byte("220 mx.example.org ESMTP ready\r\n"))
			buf := make([]byte, 64)
			_, _ = c.Read(buf)
			_ = c.Close()
		}
	}()
	return ln.Addr().String()
}

// session is what the auth middleware leaves on a request.
type session struct {
	org   uuid.UUID
	user  uuid.UUID
	email string
	perms []string
}

func (w *world) as(user uuid.UUID) session {
	switch user {
	case w.mia:
		return session{org: w.org.ID, user: user, email: w.miaMail, perms: []string{"mail.manage"}}
	case w.org.OwnerID:
		return session{org: w.org.ID, user: user, email: w.org.OwnerMail, perms: []string{"*"}}
	}
	return session{org: w.org.ID, user: user, perms: []string{}}
}

func router(svc *Service, s session) *gin.Engine {
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", s.org.String())
		c.Set("user_id", s.user.String())
		c.Set("user_email", s.email)
		c.Set("user_roles", []string{"member"})
		c.Set("user_permissions", s.perms)
		c.Next()
	})
	RegisterRoutes(api, svc)
	return r
}

// call sends a request as s and answers the status and the JSON body.
func (w *world) call(s session, method, path string, body any) (int, map[string]any) {
	w.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, "/api/mail/admin"+path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router(w.svc, s).ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// must is call that has to answer want.
func (w *world) must(want int, s session, method, path string, body any) map[string]any {
	w.t.Helper()
	code, out := w.call(s, method, path, body)
	if code != want {
		w.t.Fatalf("%s %s answered %d, want %d: %v", method, path, code, want, out)
	}
	return out
}

// addDomain lists a fresh domain for the organization and answers its id
// and name; the engine forgets it when the test ends.
func (w *world) addDomain() (string, string) {
	w.t.Helper()
	name := mailtest.Name()
	if w.engine != nil {
		mailtest.CleanupDomain(w.t, w.engine, name)
	}
	d := w.must(http.StatusCreated, w.as(w.mia), http.MethodPost, "/domains", map[string]string{"name": name})
	return d["id"].(string), name
}

func (w *world) token(id string) string {
	var tok string
	if err := w.pool.QueryRow(w.ctx(), `SELECT verify_token FROM mail_domains WHERE id = $1`, id).Scan(&tok); err != nil {
		w.t.Fatal(err)
	}
	return tok
}

// prove publishes the domain's TXT record and verifies it.
func (w *world) prove(id, name string) map[string]any {
	w.t.Helper()
	w.dns.SetTXT(VerifyName(name), VerifyValue(w.token(id)))
	d := w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/domains/"+id+"/verify", nil)
	if d["verified"] != true {
		w.t.Fatalf("the domain is proved: %v", d)
	}
	return d
}

// storedKeys is the DKIM keys stored for a domain.
func (w *world) storedKeys(id string) []DKIMKey {
	var keys []DKIMKey
	if err := w.pool.QueryRow(w.ctx(), `SELECT dkim_keys FROM mail_domains WHERE id = $1`, id).Scan(&keys); err != nil {
		w.t.Fatal(err)
	}
	return keys
}

// publishAll publishes every record a proved domain needs, all green.
func (w *world) publishAll(id, name string) {
	w.t.Helper()
	w.dns.SetA(mailHostname, publicIP)
	w.dns.SetPTR(publicIP, mailHostname)
	w.dns.SetTXT(name, "v=spf1 ip4:"+publicIP+" ~all")
	w.dns.SetTXT(DMARCName(name), "v=DMARC1; p=quarantine")
	keys := w.storedKeys(id)
	if len(keys) == 0 {
		w.t.Fatalf("the domain has no DKIM keys yet")
	}
	for _, k := range keys {
		kind := "rsa"
		if strings.Contains(strings.ToLower(k.Algorithm), "ed25519") {
			kind = "ed25519"
		}
		w.dns.SetTXT(DKIMName(k.Selector, name), "v=DKIM1; k="+kind+"; p="+k.PublicKey)
	}
}

// checks answers a domain's checks by record, as the routes give them.
func checksOf(d map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	list, _ := d["checks"].([]any)
	for _, c := range list {
		m := c.(map[string]any)
		out[m["record"].(string)] = m
	}
	return out
}

// domainRow inserts a verified domain straight into the database, for tests
// that need no engine: its DKIM key is the one given.
func (w *world) domainRow(name string, primary bool, keys []DKIMKey) uuid.UUID {
	w.t.Helper()
	raw, _ := json.Marshal(keys)
	var id uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO mail_domains (org_id, name, is_primary, verify_token, verified_at, dkim_keys)
		VALUES ($1, $2, $3, $4, NOW(), $5) RETURNING id`, w.org.ID, name, primary, "tok"+uuid.NewString()[:8], raw).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}
