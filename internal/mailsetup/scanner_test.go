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
	"time"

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

// AV-17: Organization, Mail, "Virus scanning" (spec, section 11, "The admin
// card"): GET /api/mail/virus-scanning answers what the monitor last saw and
// the counts of the last 30 days, to holders of mail.manage, on a server with
// TeamUp Mail or without it.

type cardWorld struct {
	t       *testing.T
	pool    *pgxpool.Pool
	org     *testsupport.Org
	mia     uuid.UUID
	sam     uuid.UUID
	miaMail string
}

func newCardWorld(t *testing.T) *cardWorld {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := &cardWorld{t: t, pool: testsupport.DB(t)}
	if _, err := w.pool.Exec(context.Background(), `DELETE FROM virus_scanner_state`); err != nil {
		t.Fatal(err)
	}
	w.org = testsupport.SeedOrg(t, w.pool)
	w.miaMail = "mia-" + uuid.NewString()[:8] + "@example.test"
	w.mia = testsupport.SeedUser(t, w.pool, w.org, w.miaMail, "admin")
	w.sam = testsupport.SeedUser(t, w.pool, w.org, "sam-"+uuid.NewString()[:8]+"@example.test", "member")
	return w
}

// card asks for the card as who, holding perms, on a server set up as cfg
// says, without the mail engine: the card is there with Mail not installed.
func (w *cardWorld) card(cfg mailsetup.Config, who uuid.UUID, perms ...string) (int, []byte) {
	w.t.Helper()
	setup, err := mailsetup.NewService(w.pool, nil, cfg, scanSecret)
	if err != nil {
		w.t.Fatal(err)
	}
	if perms == nil {
		perms = []string{}
	}
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", w.org.ID.String())
		c.Set("user_id", who.String())
		c.Set("user_roles", []string{"member"})
		c.Set("user_permissions", perms)
		c.Next()
	})
	mailsetup.RegisterRoutes(api, setup)
	req := httptest.NewRequest(http.MethodGet, "/api/mail/virus-scanning", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

type cardAnswer struct {
	State           string         `json:"state"`
	Since           *time.Time     `json:"since"`
	EngineVersion   string         `json:"engineVersion"`
	DatabaseVersion string         `json:"databaseVersion"`
	DatabaseDate    *time.Time     `json:"databaseDate"`
	MailScanned     bool           `json:"mailScanned"`
	CheckedAt       *time.Time     `json:"checkedAt"`
	NotChecked      bool           `json:"notChecked"`
	TimeZone        string         `json:"timeZone"`
	Blocked         map[string]int `json:"blocked"`
}

func (w *cardWorld) answer(cfg mailsetup.Config) cardAnswer {
	w.t.Helper()
	code, body := w.card(cfg, w.mia, "mail.manage")
	if code != http.StatusOK {
		w.t.Fatalf("the card answers 200 to a holder of mail.manage, got %d %s", code, body)
	}
	var a cardAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		w.t.Fatal(err)
	}
	return a
}

// look writes the monitor's last look, made at checked.
func (w *cardWorld) look(clamd, milter bool, downSince *time.Time, engine, database *string, date *time.Time, checked time.Time) {
	w.t.Helper()
	if _, err := w.pool.Exec(context.Background(), `
		INSERT INTO virus_scanner_state (id, checked_at, answering, milter_answering, down_since, engine_version, database_version, database_date)
		VALUES (TRUE, $1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (id) DO UPDATE SET checked_at = $1, answering = $2, milter_answering = $3, down_since = $4,
		  engine_version = $5, database_version = $6, database_date = $7`,
		checked, clamd, milter, downSince, engine, database, date); err != nil {
		w.t.Fatal(err)
	}
}

func (w *cardWorld) block(org uuid.UUID, source string, signature *string, age time.Duration) {
	w.t.Helper()
	if _, err := w.pool.Exec(context.Background(), `
		INSERT INTO virus_blocks (org_id, source, signature, created_at) VALUES ($1, $2, $3, NOW() - make_interval(secs => $4))`,
		org, source, signature, age.Seconds()); err != nil {
		w.t.Fatal(err)
	}
}

var cardConfig = mailsetup.Config{Milter: "clamav:7357", ScannerOn: true}

func TestVirusScanningCard(t *testing.T) {
	w := newCardWorld(t)
	engine, database := "1.4.7", "28210"
	date := time.Date(2026, 12, 30, 6, 26, 32, 0, time.UTC)
	w.look(true, true, nil, &engine, &database, &date, time.Now())
	sig := "TeamUp.Test.EICAR.UNOFFICIAL"
	for _, source := range []string{"mail_in", "mail_out", "mail_import", "compose", "chat", "tasks", "meeting", "drive", "picture"} {
		w.block(w.org.ID, source, &sig, time.Hour)
	}
	w.block(w.org.ID, "chat", &sig, 29*24*time.Hour)
	// Mail the milter refused has no signature (V-28).
	w.block(w.org.ID, "mail_in", nil, time.Minute)
	// A block 31 days old is not counted, nor another organization's.
	w.block(w.org.ID, "drive", &sig, 31*24*time.Hour)
	other := testsupport.SeedOrg(t, w.pool)
	w.block(other.ID, "drive", &sig, time.Hour)

	a := w.answer(cardConfig)
	if a.State != "working" || a.Since != nil {
		t.Errorf("both answering a moment ago is working: %q %v", a.State, a.Since)
	}
	if a.EngineVersion != "1.4.7" || a.DatabaseVersion != "28210" || a.DatabaseDate == nil || !a.DatabaseDate.Equal(date) {
		t.Errorf("the versions and the date are what the monitor saw: %q %q %v", a.EngineVersion, a.DatabaseVersion, a.DatabaseDate)
	}
	if !a.MailScanned {
		t.Errorf("a server with the milter scans mail")
	}
	want := map[string]int{"mail_in": 2, "mail_out": 1, "mail_import": 1, "compose": 1, "chat": 2, "tasks": 1, "meeting": 1, "drive": 1, "picture": 1}
	for source, n := range want {
		if a.Blocked[source] != n {
			t.Errorf("blocked from %s in 30 days: %d, want %d", source, a.Blocked[source], n)
		}
	}
	if len(a.Blocked) != len(want) {
		t.Errorf("one count per source, the nine of them: %v", a.Blocked)
	}

	// Nothing personal: no file name, subject, address or person; not even
	// the signature of what was blocked.
	_, body := w.card(cardConfig, w.mia, "mail.manage")
	for _, secret := range []string{w.mia.String(), w.sam.String(), w.org.OwnerID.String(), w.org.ID.String(), w.miaMail, "@", sig} {
		if strings.Contains(string(body), secret) {
			t.Errorf("the card holds %q: %s", secret, body)
		}
	}
}

func TestVirusScanningCardNeedsManage(t *testing.T) {
	w := newCardWorld(t)
	w.look(true, true, nil, nil, nil, nil, time.Now())
	if code, body := w.card(cardConfig, w.sam); code != http.StatusForbidden {
		t.Errorf("a member without mail.manage gets 403, got %d %s", code, body)
	}
	if code, body := w.card(cardConfig, w.sam, "mail.access"); code != http.StatusForbidden {
		t.Errorf("reading mailboxes is not managing mail: 403, got %d %s", code, body)
	}
	// "*" holds everything; and the card is there with Mail not installed,
	// since the scanner also covers chat and Drive.
	if code, body := w.card(cardConfig, w.org.OwnerID, "*"); code != http.StatusOK {
		t.Errorf("the owner, holding *, gets the card, got %d %s", code, body)
	}
}

func TestVirusScanningCardStates(t *testing.T) {
	w := newCardWorld(t)
	engine := "1.4.7"
	if a := w.answer(cardConfig); a.State != "down" || a.Since != nil || !a.NotChecked || a.CheckedAt != nil {
		t.Errorf("before the monitor has looked, the scanner is not seen answering, and not checked: %+v", a)
	}
	// Times are shown in the organization's time zone, its owner's.
	if _, err := w.pool.Exec(context.Background(), `UPDATE users SET timezone = 'Asia/Kolkata' WHERE id = $1`, w.org.OwnerID); err != nil {
		t.Fatal(err)
	}
	if a := w.answer(cardConfig); a.TimeZone != "Asia/Kolkata" {
		t.Errorf("the card names the organization's time zone: %q", a.TimeZone)
	}
	// The test database: the engine alone, no signature version or date.
	w.look(true, true, nil, &engine, nil, nil, time.Now())
	if a := w.answer(cardConfig); a.State != "working" || a.EngineVersion != "1.4.7" || a.DatabaseVersion != "" || a.DatabaseDate != nil {
		t.Errorf("working, with the engine's version alone: %+v", a)
	}
	since := time.Now().Add(-20 * time.Minute).UTC().Truncate(time.Second)
	w.look(false, true, &since, &engine, nil, nil, time.Now())
	if a := w.answer(cardConfig); a.State != "down" || a.Since == nil || !a.Since.Equal(since) || a.NotChecked {
		t.Errorf("clamd not answering is down, since the monitor first saw it so, at a look a moment ago: %+v", a)
	}
	w.look(true, false, &since, &engine, nil, nil, time.Now())
	if a := w.answer(cardConfig); a.State != "down" {
		t.Errorf("the milter not answering is down: %q", a.State)
	}
	// Without a milter on this server only clamd counts, and mail is not scanned.
	if a := w.answer(mailsetup.Config{ScannerOn: true}); a.State != "working" || a.MailScanned {
		t.Errorf("a server without the milter: clamd answering is working, and mail is not scanned: %+v", a)
	}
	// A monitor that stopped looking says nothing of now.
	old := time.Now().Add(-3 * time.Minute).UTC().Truncate(time.Second)
	w.look(true, true, nil, &engine, nil, nil, old)
	if a := w.answer(cardConfig); a.State != "down" || !a.NotChecked || a.CheckedAt == nil || !a.CheckedAt.Equal(old) {
		t.Errorf("the monitor's last look 3 minutes old is not working, and says when it was: %+v", a)
	}
	// A server without clamd.
	if a := w.answer(mailsetup.Config{}); a.State != "off" || a.EngineVersion != "" {
		t.Errorf("without TEAMUP_CLAMD_ADDR the card says off: %+v", a)
	}
}
