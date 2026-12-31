package mailsetup_test

// AV-16: "Turn on mailboxes" waits for virus scanning (.scratch/mail/spec.md,
// section 11, "Mail on needs the scanner"; .scratch/mail/stage-11-test-contract.md).
// The route is the mailboxes' (internal/mailbox), so this file is a package
// of its own that can mount it; what it reads of the scanner is what its
// monitor last saw (virus_scanner_state), written here as the monitor would.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/mailsetup/dnstest"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

const (
	scanOwnHost      = "teamup.example.test"
	scanMailHostname = "mail.example.test"
	scanPublicIP     = "192.0.2.10"
	scanSecret       = "mailsetup-scanner-secret-0123456789ab"
)

type scanWorld struct {
	t      *testing.T
	pool   *pgxpool.Pool
	dns    *dnstest.Server
	engine *mailhost.Client
	org    *testsupport.Org
	mia    uuid.UUID
}

// newScanWorld is an organization with a proved, green primary domain, ready
// for mailboxes but for the virus scanner.
func newScanWorld(t *testing.T) *scanWorld {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := &scanWorld{t: t, pool: testsupport.DB(t), dns: dnstest.Start(t), engine: mailtest.Engine(t)}
	w.org = testsupport.SeedOrg(t, w.pool)
	w.mia = testsupport.SeedUser(t, w.pool, w.org, "mia-"+uuid.NewString()[:8]+"@example.test", "admin")
	if _, err := w.pool.Exec(context.Background(), `UPDATE users SET name = 'Mia Mailadmin' WHERE id = $1`, w.mia); err != nil {
		t.Fatal(err)
	}
	setup, _ := w.services(func(*mailsetup.Config) {})
	ctx := context.Background()
	name := mailtest.Name()
	mailtest.CleanupDomain(t, w.engine, name)
	d, err := setup.AddDomain(ctx, w.org.ID, w.mia, name)
	if err != nil {
		t.Fatal(err)
	}
	w.dns.SetTXT(mailsetup.VerifyName(name), d.VerifyValue)
	if d, err = setup.Verify(ctx, w.org.ID, w.mia, d.ID); err != nil || !d.Verified {
		t.Fatalf("prove the domain: %v %+v", err, d)
	}
	w.dns.SetA(scanMailHostname, scanPublicIP)
	w.dns.SetPTR(scanPublicIP, scanMailHostname)
	w.dns.SetTXT(name, "v=spf1 ip4:"+scanPublicIP+" ~all")
	w.dns.SetTXT(mailsetup.DMARCName(name), "v=DMARC1; p=quarantine")
	var raw []byte
	if err := w.pool.QueryRow(ctx, `SELECT dkim_keys FROM mail_domains WHERE id = $1`, d.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var keys []mailsetup.DKIMKey
	if err := json.Unmarshal(raw, &keys); err != nil || len(keys) == 0 {
		t.Fatalf("the domain has no DKIM keys yet: %s", raw)
	}
	for _, k := range keys {
		kind := "rsa"
		if strings.Contains(strings.ToLower(k.Algorithm), "ed25519") {
			kind = "ed25519"
		}
		w.dns.SetTXT(mailsetup.DKIMName(k.Selector, name), "v=DKIM1; k="+kind+"; p="+k.PublicKey)
	}
	return w
}

// services is mail setup and the mailboxes as cmd/teamup builds them, with
// the scanner's settings as change leaves them.
func (w *scanWorld) services(change func(*mailsetup.Config)) (*mailsetup.Service, *mailbox.Service) {
	w.t.Helper()
	e := mailtest.Environment(w.t)
	cfg := mailsetup.Config{
		OwnHost: scanOwnHost, MailHostname: scanMailHostname, PublicIP: scanPublicIP,
		DNSServers: []string{w.dns.Addr()}, DefaultRoute: e.Route, Submission: e.Submission,
	}
	change(&cfg)
	setup, err := mailsetup.NewService(w.pool, w.engine, cfg, scanSecret)
	if err != nil {
		w.t.Fatal(err)
	}
	return setup, mailbox.NewService(w.pool, setup, quota.NewService(w.pool))
}

// turnOn asks to turn mailboxes on through the route, as Mia, and answers
// the status and the error's words.
func (w *scanWorld) turnOn(boxes *mailbox.Service) (int, string) {
	w.t.Helper()
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", w.org.ID.String())
		c.Set("user_id", w.mia.String())
		c.Set("user_roles", []string{"member"})
		c.Set("user_permissions", []string{"mail.manage"})
		c.Next()
	})
	mailbox.RegisterRoutes(api, boxes)
	body, _ := json.Marshal(map[string]any{"overrides": []any{}})
	req := httptest.NewRequest(http.MethodPost, "/api/mail/admin/mailboxes/turn-on", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	var out struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Error
}

// saw writes what the scanner's monitor last saw of clamd and the milter.
func (w *scanWorld) saw(clamd, milter bool) {
	w.t.Helper()
	if _, err := w.pool.Exec(context.Background(), `
		INSERT INTO virus_scanner_state (id, checked_at, answering, milter_answering) VALUES (TRUE, NOW(), $1, $2)
		ON CONFLICT (id) DO UPDATE SET checked_at = NOW(), answering = $1, milter_answering = $2`, clamd, milter); err != nil {
		w.t.Fatal(err)
	}
}

func (w *scanWorld) mailboxesOn() bool {
	w.t.Helper()
	var on bool
	err := w.pool.QueryRow(context.Background(), `SELECT COALESCE((SELECT mailboxes_on FROM org_mail_settings WHERE org_id = $1), FALSE)`, w.org.ID).Scan(&on)
	if err != nil {
		w.t.Fatal(err)
	}
	return on
}

func TestTurnOnNeedsScanner(t *testing.T) {
	w := newScanWorld(t)
	required := func(clamd bool, milter string) func(*mailsetup.Config) {
		return func(c *mailsetup.Config) {
			c.RequireScanner, c.ScannerOn, c.Milter = true, clamd, milter
		}
	}
	refused := []struct {
		what          string
		clamd         bool
		milter        string
		saw           bool
		clamdAnswered bool
		milterAnswer  bool
	}{
		{"without TEAMUP_CLAMD_ADDR", false, "clamav:7357", true, true, true},
		{"without TEAMUP_CLAMAV_MILTER", true, "", true, true, true},
		{"before the monitor has looked", true, "clamav:7357", false, false, false},
		{"while clamd did not answer", true, "clamav:7357", true, false, true},
		{"while the milter did not answer", true, "clamav:7357", true, true, false},
	}
	for _, c := range refused {
		if c.saw {
			w.saw(c.clamdAnswered, c.milterAnswer)
		} else if _, err := w.pool.Exec(context.Background(), `DELETE FROM virus_scanner_state`); err != nil {
			t.Fatal(err)
		}
		setup, boxes := w.services(required(c.clamd, c.milter))
		code, words := w.turnOn(boxes)
		if code != http.StatusConflict || words != mailsetup.SentenceScannerNeeded {
			t.Errorf("%s: turning on answers 409 %q, got %d %q", c.what, mailsetup.SentenceScannerNeeded, code, words)
		}
		// The card says so before anybody presses it.
		needs, err := setup.MailboxesNeeds(context.Background(), w.org.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		if len(needs) == 0 || needs[len(needs)-1] != mailsetup.SentenceScannerNeeded {
			t.Errorf("%s: the needs end with the scanner's sentence: %q", c.what, needs)
		}
		if w.mailboxesOn() {
			t.Fatalf("%s: mailboxes were turned on", c.what)
		}
	}

	// Both answered, but the monitor last looked three minutes ago: it says
	// nothing of now, so still refused.
	w.saw(true, true)
	if _, err := w.pool.Exec(context.Background(), `UPDATE virus_scanner_state SET checked_at = NOW() - interval '3 minutes'`); err != nil {
		t.Fatal(err)
	}
	_, stale := w.services(required(true, "clamav:7357"))
	if code, words := w.turnOn(stale); code != http.StatusConflict || words != mailsetup.SentenceScannerNeeded {
		t.Errorf("with the monitor's last look 3 minutes old, turning on answers 409 %q, got %d %q", mailsetup.SentenceScannerNeeded, code, words)
	}

	// Both answered when the monitor last looked, a moment ago: mailboxes go on.
	w.saw(true, true)
	setup, boxes := w.services(required(true, "clamav:7357"))
	needs, err := setup.MailboxesNeeds(context.Background(), w.org.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range needs {
		if n == mailsetup.SentenceScannerNeeded {
			t.Errorf("with the scanner working, it is not a need: %q", needs)
		}
	}
	if code, words := w.turnOn(boxes); code != http.StatusOK {
		t.Fatalf("with clamd and the milter answering, turning on succeeds, got %d %q", code, words)
	}
	if !w.mailboxesOn() {
		t.Errorf("mailboxes are on")
	}
}

func TestTurnOnWithoutScannerWhenAllowed(t *testing.T) {
	w := newScanWorld(t)
	// TEAMUP_MAIL_REQUIRE_SCANNER=false, no scanner and no milter, and the
	// monitor never looked.
	_, boxes := w.services(func(c *mailsetup.Config) { c.RequireScanner = false })
	if code, words := w.turnOn(boxes); code != http.StatusOK {
		t.Fatalf("with the requirement off, turning on succeeds without a scanner, got %d %q", code, words)
	}
	if !w.mailboxesOn() {
		t.Errorf("mailboxes are on")
	}
}
