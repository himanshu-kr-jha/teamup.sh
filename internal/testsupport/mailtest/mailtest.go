// Package mailtest is the harness for tests that need the real mail engine
// (Stalwart), which `make check` and CI start beside the test Postgres and
// MinIO (.scratch/mail/spec.md, "How the tests run Stalwart").
//
// No fake of Stalwart exists, so a test cannot pass on a JMAP call the engine
// does not accept. Every test makes its own domain (Domain) and cleans it up,
// so packages run in parallel against one engine; settings that belong to the
// whole server change only inside WithServerSettings.
package mailtest

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mailhost"
)

// The environment a test that needs the engine reads. CI and
// scripts/test-services.sh set them; a test skips without them, and CI turns
// a skip into a failure.
const (
	EnvURL        = "TEAMUP_TEST_STALWART_URL"        // its HTTP API, such as http://127.0.0.1:55470
	EnvSecret     = "TEAMUP_TEST_STALWART_SECRET"     // teamup-engine's password
	EnvSMTP       = "TEAMUP_TEST_STALWART_SMTP"       // host:port of its port 25
	EnvSubmission = "TEAMUP_TEST_STALWART_SUBMISSION" // host:port of its submission over TLS (465)
	EnvIMAP       = "TEAMUP_TEST_STALWART_IMAP"       // host:port of its IMAP over TLS (993)
	EnvHookPort   = "TEAMUP_TEST_STALWART_HOOK_PORT"  // the port on this machine its webhook can reach
	EnvMailpit    = "TEAMUP_TEST_MAILPIT_API"         // Mailpit's API, where every message the engine sends out lands
	EnvRoute      = "TEAMUP_TEST_STALWART_ROUTE"      // the engine's outbound route to Mailpit
	EnvHookHost   = "TEAMUP_TEST_STALWART_HOOK_HOST"  // this machine as the engine's container sees it
)

// Env is the engine's addresses, read from the environment.
type Env struct {
	URL, Secret, SMTP, Submission, IMAP, Mailpit, Route, HookHost string
	HookPort                                                      int
}

// Engine is a client for the test engine, or skips when there is none.
func Engine(t testing.TB) *mailhost.Client {
	t.Helper()
	e := Environment(t)
	c := mailhost.New(e.URL, e.Secret)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.Ready(ctx); err != nil {
		t.Fatalf("the test mail engine at %s is not ready: %v", e.URL, err)
	}
	return c
}

// Environment is the engine's addresses, or skips when they are not set.
func Environment(t testing.TB) Env {
	t.Helper()
	e := Env{
		URL:        os.Getenv(EnvURL),
		Secret:     os.Getenv(EnvSecret),
		SMTP:       os.Getenv(EnvSMTP),
		Submission: os.Getenv(EnvSubmission),
		IMAP:       os.Getenv(EnvIMAP),
		Mailpit:    strings.TrimSuffix(os.Getenv(EnvMailpit), "/"),
		Route:      os.Getenv(EnvRoute),
		HookHost:   os.Getenv(EnvHookHost),
	}
	if e.URL == "" || e.Secret == "" {
		t.Skipf("set %s and %s to run the mail engine tests (scripts/test-services.sh up)", EnvURL, EnvSecret)
	}
	_, _ = fmt.Sscan(os.Getenv(EnvHookPort), &e.HookPort)
	if e.Route == "" {
		e.Route = "test-mailpit"
	}
	if e.HookHost == "" {
		e.HookHost = "host.docker.internal"
	}
	return e
}

// Name is a fresh name for a test's own domain: t<random>.test.
func Name() string {
	return fmt.Sprintf("t%08x.test", rand.Uint32())
}

// Domain makes a fresh domain in the engine, removed with everything on it
// when the test ends.
func Domain(t testing.TB, c *mailhost.Client) *mailhost.Domain {
	t.Helper()
	ctx := context.Background()
	d, err := c.CreateDomain(ctx, Name())
	if err != nil {
		t.Fatalf("make a test domain: %v", err)
	}
	CleanupDomain(t, c, d.Name)
	return d
}

// CleanupDomain removes a domain the code under test made, with its accounts
// and lists, when the test ends.
func CleanupDomain(t testing.TB, c *mailhost.Client, name string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		d, err := c.DomainByName(ctx, name)
		if err != nil {
			return
		}
		if ids, err := c.AccountsOnDomain(ctx, d.ID); err == nil {
			for _, id := range ids {
				_ = c.DeleteAccount(ctx, id)
			}
		}
		if ids, err := c.ListsOnDomain(ctx, d.ID); err == nil {
			for _, id := range ids {
				_ = c.DeleteMailingList(ctx, id)
			}
		}
		if err := c.DeleteDomain(ctx, d.ID); err != nil {
			t.Logf("remove test domain %s: %v", name, err)
		}
	})
}

// collections are the engine's objects a server-wide change makes; whatever
// of them a test made is removed afterwards.
var collections = []string{"x:WebHook", "x:MtaInboundThrottle", "x:MtaRoute", "x:Certificate"}

// WithServerSettings runs fn holding the lock on the engine's server-wide
// settings, and puts them back afterwards: the singletons Apply and SetRelay
// change, and any webhook, throttle, route or certificate fn made.
//
// The lock is a Postgres advisory lock on the test server's maintenance
// database, which every test package shares (each package's own database
// would not do: advisory locks are per database).
func WithServerSettings(t testing.TB, c *mailhost.Client, fn func()) {
	t.Helper()
	ctx := context.Background()
	unlock := lock(t)
	defer unlock()

	saved := map[string]map[string]any{}
	for typ, fields := range mailhost.ServerSettingsTouched {
		have, err := c.Singleton(ctx, typ)
		if err != nil {
			t.Fatalf("read %s: %v", typ, err)
		}
		keep := map[string]any{}
		for _, f := range fields {
			keep[f] = have[f]
		}
		saved[typ] = keep
	}
	before := map[string]map[string]bool{}
	for _, typ := range collections {
		ids, err := c.ObjectIDs(ctx, typ)
		if err != nil {
			t.Fatalf("list %s: %v", typ, err)
		}
		before[typ] = map[string]bool{}
		for _, id := range ids {
			before[typ][id] = true
		}
	}

	defer func() {
		// The singletons first: a relay route cannot go while the strategy
		// still sends by it.
		for typ, keep := range saved {
			if err := c.SetSingleton(ctx, typ, keep); err != nil {
				t.Errorf("put %s back: %v", typ, err)
			}
		}
		for _, typ := range collections {
			ids, err := c.ObjectIDs(ctx, typ)
			if err != nil {
				t.Errorf("list %s: %v", typ, err)
				continue
			}
			var made []string
			for _, id := range ids {
				if !before[typ][id] {
					made = append(made, id)
				}
			}
			if err := c.Destroy(ctx, typ, made); err != nil {
				t.Errorf("remove the %s a test made: %v", typ, err)
			}
		}
		if err := c.Reload(ctx); err != nil {
			t.Errorf("reload the engine: %v", err)
		}
	}()
	fn()
}

const lockKey = "stalwart-settings"

func lock(t testing.TB) func() {
	t.Helper()
	dsn := os.Getenv("TEAMUP_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEAMUP_TEST_DATABASE_URL: the engine's server settings are locked through the test Postgres")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse TEAMUP_TEST_DATABASE_URL: %v", err)
	}
	cfg.Database = "postgres"
	ctx := context.Background()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect for the engine settings lock: %v", err)
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtext($1))`, lockKey); err != nil {
		t.Fatalf("take the engine settings lock: %v", err)
	}
	return func() {
		_, _ = conn.Exec(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, lockKey)
		_ = conn.Close(ctx)
	}
}

// TLS is how the tests trust the engine's own certificate, which is
// self-signed: only the test helpers ever skip the check.
func TLS() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12} //nolint:gosec // the test engine's self-signed certificate
}

// ── Mailpit ────────────────────────────────────────────────────────────────

// Message is one message Mailpit caught.
type Message struct {
	ID      string `json:"ID"`
	Subject string `json:"Subject"`
	From    struct {
		Address string `json:"Address"`
	} `json:"From"`
	To []struct {
		Address string `json:"Address"`
	} `json:"To"`
}

// Mailbox reads what the engine sent out, from Mailpit.
type Mailbox struct {
	t   testing.TB
	api string
}

// Mailpit is the Mailpit every outbound message of the test engine lands in.
func Mailpit(t testing.TB) *Mailbox {
	t.Helper()
	e := Environment(t)
	if e.Mailpit == "" {
		t.Skipf("set %s to read what the mail engine sends", EnvMailpit)
	}
	return &Mailbox{t: t, api: e.Mailpit}
}

// API is Mailpit's API address.
func (m *Mailbox) API() string { return m.api }

// SMTPAddr is Mailpit's own SMTP listener, as host:port from this machine,
// worked out from its API address (the SMTP port is the API's minus one in
// every test layout), or the value of TEAMUP_TEST_MAILPIT_SMTP.
func (m *Mailbox) SMTPAddr() string {
	if v := os.Getenv("TEAMUP_TEST_MAILPIT_SMTP"); v != "" {
		return v
	}
	u, err := url.Parse(m.api)
	if err != nil {
		m.t.Fatalf("Mailpit's API address %q: %v", m.api, err)
	}
	var port int
	_, _ = fmt.Sscan(u.Port(), &port)
	return net.JoinHostPort(u.Hostname(), fmt.Sprint(port-1))
}

// To waits up to 30 seconds for a message to an address whose subject
// contains subject, and answers it.
func (m *Mailbox) To(address, subject string) Message {
	m.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		for _, msg := range m.search(address) {
			if strings.Contains(msg.Subject, subject) {
				return msg
			}
		}
		if time.Now().After(deadline) {
			m.t.Fatalf("no message to %s with %q in its subject reached Mailpit within 30 seconds", address, subject)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (m *Mailbox) search(address string) []Message {
	m.t.Helper()
	resp, err := http.Get(m.api + "/api/v1/search?query=" + url.QueryEscape("to:"+address))
	if err != nil {
		m.t.Fatalf("ask Mailpit: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out struct {
		Messages []Message `json:"messages"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		m.t.Fatalf("read Mailpit's answer: %v", err)
	}
	return out.Messages
}

// Raw is a caught message as it was sent, headers and all.
func (m *Mailbox) Raw(id string) []byte {
	m.t.Helper()
	resp, err := http.Get(m.api + "/api/v1/message/" + url.PathEscape(id) + "/raw")
	if err != nil {
		m.t.Fatalf("ask Mailpit for message %s: %v", id, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		m.t.Fatalf("read message %s from Mailpit: %v", id, err)
	}
	return raw
}

// ── talking to the engine as the outside world does ──────────────────────

// Deliver hands a message to the engine's port 25 as a server outside would,
// from bob@example.org, and answers the Message-ID it carried.
func Deliver(t testing.TB, to, subject string) string {
	t.Helper()
	e := Environment(t)
	if e.SMTP == "" {
		t.Skipf("set %s to deliver to the mail engine", EnvSMTP)
	}
	id := fmt.Sprintf("<%08x@example.org>", rand.Uint32())
	c, err := smtp.Dial(e.SMTP)
	if err != nil {
		t.Fatalf("reach the engine's port 25 at %s: %v", e.SMTP, err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello("mx.example.org"); err != nil {
		t.Fatalf("EHLO: %v", err)
	}
	if err := c.Mail("bob@example.org"); err != nil {
		t.Fatalf("MAIL FROM: %v", err)
	}
	if err := c.Rcpt(to); err != nil {
		t.Fatalf("RCPT TO %s: %v", to, err)
	}
	w, err := c.Data()
	if err != nil {
		t.Fatalf("DATA: %v", err)
	}
	msg := "From: Bob <bob@example.org>\r\nTo: " + to + "\r\nSubject: " + subject +
		"\r\nDate: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\nMessage-ID: " + id +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nHello from outside.\r\n"
	if _, err := w.Write([]byte(msg)); err != nil {
		t.Fatalf("write the message: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("the engine did not take the message: %v", err)
	}
	_ = c.Quit()
	return id
}

// IMAPLogin signs in to the engine's IMAP over TLS, as a mail app does, and
// answers the server's refusal, if any.
func IMAPLogin(t testing.TB, user, password string) error {
	t.Helper()
	e := Environment(t)
	if e.IMAP == "" {
		t.Skipf("set %s to sign in to the mail engine over IMAP", EnvIMAP)
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", e.IMAP, TLS())
	if err != nil {
		t.Fatalf("reach the engine's IMAP at %s: %v", e.IMAP, err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	r := bufio.NewReader(conn)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatalf("read the IMAP greeting: %v", err)
	}
	quote := func(s string) string { return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"` }
	if _, err := fmt.Fprintf(conn, "a1 LOGIN %s %s\r\n", quote(user), quote(password)); err != nil {
		t.Fatalf("send LOGIN: %v", err)
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read the answer to LOGIN: %v", err)
		}
		if strings.HasPrefix(line, "a1 ") {
			_, _ = fmt.Fprint(conn, "a2 LOGOUT\r\n")
			if strings.HasPrefix(line, "a1 OK") {
				return nil
			}
			return fmt.Errorf("IMAP refused the sign-in: %s", strings.TrimSpace(line))
		}
	}
}

// SubmissionLogin signs in to the engine's submission over TLS (465), as a
// mail app sending does, and answers the server's refusal, if any.
func SubmissionLogin(t testing.TB, user, password string) error {
	t.Helper()
	e := Environment(t)
	if e.Submission == "" {
		t.Skipf("set %s to sign in to the mail engine's submission", EnvSubmission)
	}
	host, _, _ := net.SplitHostPort(e.Submission)
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", e.Submission, TLS())
	if err != nil {
		t.Fatalf("reach the engine's submission at %s: %v", e.Submission, err)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		t.Fatalf("the engine's submission greeting: %v", err)
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello("teamup.test"); err != nil {
		t.Fatalf("EHLO: %v", err)
	}
	return c.Auth(plainAuth{user: user, password: password})
}

// plainAuth is SASL PLAIN without net/smtp's refusal of a host it does not
// think is local: the connection is TLS already.
type plainAuth struct{ user, password string }

func (a plainAuth) Start(*smtp.ServerInfo) (string, []byte, error) {
	return "PLAIN", []byte("\x00" + a.user + "\x00" + a.password), nil
}

func (a plainAuth) Next([]byte, bool) ([]byte, error) { return nil, nil }

// EnvRelay is Mailpit's SMTP as the engine's container reaches it
// (host:port), for tests that point a relay route at it.
const EnvRelay = "TEAMUP_TEST_STALWART_RELAY"

// Relay is a smarthost address.
type Relay struct {
	Host string
	Port int
}

// RelayAddress is Mailpit as a relay the engine can reach, or skips.
func RelayAddress(t testing.TB) Relay {
	t.Helper()
	v := os.Getenv(EnvRelay)
	host, port, err := net.SplitHostPort(v)
	if v == "" || err != nil {
		t.Skipf("set %s to Mailpit's SMTP as the engine reaches it, such as mailpit:1025", EnvRelay)
	}
	r := Relay{Host: host}
	_, _ = fmt.Sscan(port, &r.Port)
	return r
}
