package mailbox

// The world the mailbox tests run in: the test Postgres, the real mail
// engine (Stalwart), a proved primary domain whose checks are forced green
// through an in-process DNS server (dnstest), the storage quota, and the
// routes mounted under /api behind a stand-in for the session middleware, as
// cmd/teamup mounts them. From .scratch/mail/spec.md section 2 and
// .scratch/mail/stage-2-test-contract.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/mailsetup/dnstest"
	"github.com/teamup/teamup/internal/org"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

func init() { gin.SetMode(gin.TestMode) }

const (
	ownHost      = "teamup.example.test"
	mailHostname = "mail.example.test"
	publicIP     = "192.0.2.10"
	authSecret   = "mailbox-tests-secret-0123456789abcdef"
)

type world struct {
	t      *testing.T
	pool   *pgxpool.Pool
	dns    *dnstest.Server
	engine *mailhost.Client
	setup  *mailsetup.Service
	quota  *quota.Service
	svc    *Service
	// orgs is the real organization service, told when a team's members or
	// manager change, as cmd/teamup wires it.
	orgs *org.Service
	org  *testsupport.Org
	// Mia manages mail (the admin role); Sam holds no permission.
	mia, sam uuid.UUID
	// The proved primary domain, once domain() has made it.
	domainID   uuid.UUID
	domainName string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, pool: testsupport.DB(t), dns: dnstest.Start(t)}
	w.engine = mailtest.Engine(t)
	e := mailtest.Environment(t)
	setup, err := mailsetup.NewService(w.pool, w.engine, mailsetup.Config{
		OwnHost: ownHost, MailHostname: mailHostname, PublicIP: publicIP,
		DNSServers: []string{w.dns.Addr()}, DefaultRoute: e.Route, Submission: e.Submission,
		Port25Probe: greeter(t),
	}, authSecret)
	if err != nil {
		t.Fatal(err)
	}
	w.setup = setup
	w.quota = quota.NewService(w.pool)
	w.svc = NewService(w.pool, setup, w.quota)
	w.orgs = org.NewService(w.pool)
	w.orgs.SetMemberMail(w.svc)
	w.orgs.SetTeamMail(w.svc)
	w.org = testsupport.SeedOrg(t, w.pool)
	w.mia = testsupport.SeedUser(t, w.pool, w.org, "mia-"+uuid.NewString()[:8]+"@example.test", "admin")
	w.sam = testsupport.SeedUser(t, w.pool, w.org, "sam-"+uuid.NewString()[:8]+"@example.test", "member")
	w.rename(w.org.OwnerID, "Olivia Owner")
	w.rename(w.mia, "Mia Mailadmin")
	w.rename(w.sam, "Sam Staff")
	return w
}

func (w *world) ctx() context.Context { return context.Background() }

// rename gives a seeded person a real name, from which their address is made.
func (w *world) rename(id uuid.UUID, name string) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET name = $2 WHERE id = $1`, id, name); err != nil {
		w.t.Fatal(err)
	}
}

// person seeds a member with a name.
func (w *world) person(name string) uuid.UUID {
	w.t.Helper()
	id := testsupport.SeedUser(w.t, w.pool, w.org, strings.ToLower(strings.ReplaceAll(name, " ", "."))+"-"+uuid.NewString()[:6]+"@example.test", "member")
	w.rename(id, name)
	return id
}

// domain lists, proves and makes green a fresh primary domain: its TXT
// proof, the mail host, PTR, SPF, the DKIM keys the engine made, and DMARC.
// The engine forgets it, and everything on it, when the test ends.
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
	w.publish()
}

// publish puts every record the checks expect for the domain in DNS.
func (w *world) publish() {
	w.t.Helper()
	w.dns.SetA(mailHostname, publicIP)
	w.dns.SetPTR(publicIP, mailHostname)
	w.dns.SetTXT(w.domainName, "v=spf1 ip4:"+publicIP+" ~all")
	w.dns.SetTXT(mailsetup.DMARCName(w.domainName), "v=DMARC1; p=quarantine")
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
		w.dns.SetTXT(mailsetup.DKIMName(k.Selector, w.domainName), "v=DKIM1; k="+kind+"; p="+k.PublicKey)
	}
}

// turnOn turns mailboxes on for everybody, through the route.
func (w *world) turnOn() {
	w.t.Helper()
	w.must(http.StatusOK, w.mia, http.MethodPost, "/api/mail/admin/mailboxes/turn-on", map[string]any{"overrides": []any{}})
	w.jobs()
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

// account is a person's account in the engine.
func (w *world) account(user uuid.UUID) *mailhost.Account {
	w.t.Helper()
	var id *string
	if err := w.pool.QueryRow(w.ctx(), `SELECT engine_id FROM mailboxes WHERE user_id = $1 AND kind = 'personal' AND state <> 'closed'`, user).Scan(&id); err != nil {
		w.t.Fatalf("the mailbox of %s: %v", user, err)
	}
	if id == nil {
		w.t.Fatalf("the mailbox of %s has no account in the engine yet", user)
	}
	a, err := w.engine.Account(w.ctx(), *id)
	if err != nil {
		w.t.Fatalf("read the account of %s: %v", user, err)
	}
	return a
}

// appPassword makes an app password for a person through the route and
// answers its secret.
func (w *world) appPassword(user uuid.UUID, label string) (string, string) {
	w.t.Helper()
	out := w.must(http.StatusCreated, user, http.MethodPost, "/api/mail/me/app-passwords", map[string]string{"label": label})
	return out["id"].(string), out["secret"].(string)
}

// inbox waits for a message whose subject contains subject in a person's
// mailbox, and answers the role of the folder it is in.
func (w *world) waitFor(user uuid.UUID, subject string) string {
	w.t.Helper()
	acc := w.account(user)
	var folder string
	mailtest.Eventually(w.t, 30*time.Second, "a message with "+subject+" reaches the mailbox", func() bool {
		list, err := w.engine.Emails(w.ctx(), acc.ID, 50)
		if err != nil {
			w.t.Fatal(err)
		}
		for _, e := range list {
			if strings.Contains(e.Subject, subject) {
				folder = e.Mailbox
				return true
			}
		}
		return false
	})
	return folder
}

// session is what the auth middleware leaves on a request.
func (w *world) session(user uuid.UUID) (perms []string) {
	switch user {
	case w.mia:
		return []string{"mail.manage"}
	case w.org.OwnerID:
		return []string{"*"}
	}
	return []string{}
}

func (w *world) router(user uuid.UUID) *gin.Engine {
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", w.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{"member"})
		c.Set("user_permissions", w.session(user))
		c.Next()
	})
	RegisterRoutes(api, w.svc)
	return r
}

// call sends a request as user and answers the status and the JSON body.
func (w *world) call(user uuid.UUID, method, path string, body any) (int, map[string]any) {
	w.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.router(user).ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// must is call that has to answer want.
func (w *world) must(want int, user uuid.UUID, method, path string, body any) map[string]any {
	w.t.Helper()
	code, out := w.call(user, method, path, body)
	if code != want {
		w.t.Fatalf("%s %s answered %d, want %d: %v", method, path, code, want, out)
	}
	return out
}

// greeter is a listener that answers every connection with an SMTP greeting,
// so the port-25 test finds sending open.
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
			_, _ = c.Write([]byte("220 mx.example.org ESMTP\r\n"))
			_ = c.Close()
		}
	}()
	return ln.Addr().String()
}

// downEngine is an engine that is never there.
func downEngine() *mailhost.Client { return mailhost.New("http://127.0.0.1:1", "nobody") }
