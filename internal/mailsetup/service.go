// Package mailsetup is TeamUp Mail's setup: an organization's mail domains,
// the TXT record that proves each one, the live DNS checks and their daily
// recheck, the port-25 test, the relay, and sending TeamUp's own messages
// from noreply@ (.scratch/mail/spec.md, section 1).
//
// TeamUp's tables are the truth; the mail engine (Stalwart, through
// internal/mailhost) is told. Every change for the engine is written to the
// outbox, mail_engine_jobs, in the same transaction as TeamUp's own change,
// and a worker applies the outbox in order, retrying while the engine is
// down. So an engine outage never loses a change, and the screen says
// "Waiting for the mail server" on anything not yet applied.
package mailsetup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/secretbox"
	"github.com/teamup/teamup/internal/virusscan"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Config is the server's side of mail: where the engine is, and the names
// and addresses the checks compare against.
type Config struct {
	// OwnHost is the TeamUp server's own host name, which cannot be a mail
	// domain (from TEAMUP_BASE_URL).
	OwnHost string
	// MailHostname is the mail host name every domain's MX points to
	// (MAIL_HOSTNAME), such as mail.cognecto.com.
	MailHostname string
	// PublicIP is the server's public address (TEAMUP_PUBLIC_IP).
	PublicIP string
	// DNSServers are the resolvers the checks ask (TEAMUP_MAIL_DNS_SERVERS).
	DNSServers []string
	// Port25Probe is where the port-25 test connects (host:port); empty is
	// the first MX of gmail.com on port 25 (TEAMUP_MAIL_PORT25_PROBE).
	Port25Probe string
	// DefaultRoute is the engine's outbound route when there is no relay:
	// "mx", delivering directly (TEAMUP_MAIL_DEFAULT_ROUTE, for tests).
	DefaultRoute string
	// Submission is where TeamUp hands its own messages to the engine, over
	// TLS from the first byte (host:port, such as stalwart:465).
	Submission string
	// Events are where the engine posts its events, and the key it signs
	// them with.
	EventsURL, EventsSecret string
	// CertFile and KeyFile are the mail host's certificate, as paths the
	// engine reads.
	CertFile, KeyFile string
	// Blobs is the bucket the engine keeps message bodies in, as the engine
	// reaches it (TEAMUP_MAIL_BLOB_*); nil leaves the engine's store as it
	// is, as in the tests, whose engine is set up by its own script.
	Blobs *mailhost.BlobStore
	// EngineDNS is the recursive resolver the engine asks, the server's own
	// (TEAMUP_MAIL_ENGINE_DNS); empty leaves the engine's.
	EngineDNS string
	// SiteURL is TeamUp's own address (TEAMUP_BASE_URL), where the BIMI
	// logos are served.
	SiteURL string
	// Milter is clamav-milter's address as the engine reaches it
	// (TEAMUP_CLAMAV_MILTER, clamav:7357 in production): Apply puts it in
	// front of the engine; empty takes it away (spec, section 11).
	Milter string
	// ScannerOn says this server has clamd (TEAMUP_CLAMD_ADDR set).
	ScannerOn bool
	// RequireScanner keeps "Turn on mailboxes" refused until the virus
	// scanner and the milter are set and were last seen answering
	// (TEAMUP_MAIL_REQUIRE_SCANNER, true in production). The zero value
	// asks for nothing, as the tests that are not about the scanner want.
	RequireScanner bool
}

// Notifier tells people something; *notifications.Service satisfies it.
type Notifier interface {
	NotifyMany(ctx context.Context, orgID uuid.UUID, userIDs []uuid.UUID, kind, title, body string, data map[string]any) error
}

// Service is mail setup for every organization on the server.
type Service struct {
	db       *pgxpool.Pool
	engine   *mailhost.Client
	box      *secretbox.Box
	resolver *Resolver
	cfg      Config
	notifier Notifier
	logger   zerolog.Logger
	// Now is the clock; the recheck tests set it.
	Now func() time.Time
	// bimiScanner is the virus scanner an uploaded BIMI logo passes.
	bimiScanner virusscan.Scanner

	// moreNeeds is what the mailboxes add to what turning on needs.
	moreNeeds func(ctx context.Context, orgID uuid.UUID) ([]string, error)

	mu sync.Mutex
	// lastCheck is when each domain's checks last ran, for "at most once
	// every 10 seconds".
	lastCheck map[uuid.UUID]time.Time
	// engineWasDown is set when a job could not reach the engine; the next
	// pass that finds it back takes every waiting job at once.
	engineWasDown bool
	kick          chan struct{}
	// applyKick brings the engine's settings to the declared ones at the
	// worker's next turn, after a change to the limits.
	applyKick chan struct{}
	// blobsInBucket is set once the engine has been seen keeping mail in
	// the bucket (MailboxesNeeds).
	blobsInBucket bool
	// handlers apply the outbox jobs of packages built on this one, by the
	// prefix of their kind (HandleJobs).
	handlers map[string]JobHandler
	// listeners are told the engine's events (OnEvents).
	listeners []func(context.Context, []mailhost.Event)
	// logos are the BIMI logos receivers fetched, kept in memory.
	logos logoCache
	// refusals are the sessions whose milter refusals are counted (virus.go).
	refusals milterSpans
}

// NewService is mail setup with engine (nil when TeamUp Mail is not
// installed on this server). authSecret seals the relay's secret and the
// noreply@ app password.
func NewService(db *pgxpool.Pool, engine *mailhost.Client, cfg Config, authSecret string) (*Service, error) {
	box, err := secretbox.New(authSecret, "teamup mail secrets")
	if err != nil && engine != nil {
		return nil, fmt.Errorf("mail needs TEAMUP_AUTH_SECRET to seal its secrets: %w", err)
	}
	if cfg.DefaultRoute == "" {
		cfg.DefaultRoute = "mx"
	}
	return &Service{
		db: db, engine: engine, box: box, cfg: cfg,
		resolver:  NewResolver(cfg.DNSServers),
		logger:    zerolog.Nop(),
		Now:       time.Now,
		lastCheck: map[uuid.UUID]time.Time{},
		kick:      make(chan struct{}, 1),
		applyKick: make(chan struct{}, 1),
		handlers:  map[string]JobHandler{},
	}, nil
}

// SetNotifier sets who tells administrators about a record that stopped working.
func (s *Service) SetNotifier(n Notifier) { s.notifier = n }

// SetLogger sets the logger.
func (s *Service) SetLogger(l zerolog.Logger) { s.logger = l }

// SetEngine changes the engine client (tests stop and start the engine with it).
func (s *Service) SetEngine(c *mailhost.Client) { s.engine = c }

// Installed says whether this server has a mail engine.
func (s *Service) Installed() bool { return s.engine != nil }

// Engine is the engine client, nil when not installed.
func (s *Service) Engine() *mailhost.Client { return s.engine }

// errNotInstalled is every mail route on a server without the engine.
var errNotInstalled = apperrors.New(apperrors.CodeNotFound, SentenceNotInstalled)

// SentenceNotInstalled is what the screen says on such a server.
const SentenceNotInstalled = "TeamUp Mail is not installed on this server."

// CodeMailOff is the machine-readable code every mail route answers with on a
// server that does not run Mail (TEAMUP_MAIL_ENGINE_URL empty).
const CodeMailOff = "mail_off"

func notFound() error {
	return apperrors.New(apperrors.CodeNotFound, "That mail domain was not found.")
}

// ── settings ───────────────────────────────────────────────────────────────

// RelayView is the relay as the screen shows it: never its secret.
type RelayView struct {
	Kind      string `json:"kind"`
	Region    string `json:"region,omitempty"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Username  string `json:"username"`
	HasSecret bool   `json:"hasSecret"`
}

// Port25View is the last port-25 test.
type Port25View struct {
	State     string     `json:"state"`
	CheckedAt *time.Time `json:"checkedAt"`
}

// EngineView is how the engine stands.
type EngineView struct {
	State          string `json:"state"` // ok | down
	PendingChanges int    `json:"pendingChanges"`
}

// Settings is GET /api/mail/admin/settings.
type Settings struct {
	Installed      bool     `json:"installed"`
	MailboxesOn    bool     `json:"mailboxesOn"`
	NoreplyOn      bool     `json:"noreplyOn"`
	NoreplyAddress string   `json:"noreplyAddress"`
	NoreplyNeeds   []string `json:"noreplyNeeds"`
	// MailboxesNeeds is what turning mailboxes on still waits for; empty
	// when it may, and once they are on.
	MailboxesNeeds     []string   `json:"mailboxesNeeds"`
	AddressPattern     string     `json:"addressPattern"`
	DailySendLimit     int        `json:"dailySendLimit"`
	MaxAttachmentBytes int64      `json:"maxAttachmentBytes"`
	Relay              RelayView  `json:"relay"`
	Port25             Port25View `json:"port25"`
	Engine             EngineView `json:"engine"`
	MailHostname       string     `json:"mailHostname"`
}

// row is org_mail_settings, with the defaults when there is none.
type row struct {
	MailboxesOn        bool
	NoreplyOn          bool
	AddressPattern     string
	DailySendLimit     int
	MaxAttachmentBytes int64
	RelayKind          string
	RelayHost          *string
	RelayPort          *int
	RelayUsername      *string
	RelaySecret        []byte
	Port25State        string
	Port25CheckedAt    *time.Time
	NoreplyAccountID   *string
	NoreplySecret      []byte
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Service) settingsRow(ctx context.Context, q querier, orgID uuid.UUID) (row, error) {
	r := row{AddressPattern: "first.last", DailySendLimit: 500, MaxAttachmentBytes: 26214400, RelayKind: "none", Port25State: "unknown"}
	err := q.QueryRow(ctx, `
		SELECT mailboxes_on, noreply_on, address_pattern, daily_send_limit, max_attachment_bytes,
		       relay_kind, relay_host, relay_port, relay_username, relay_secret,
		       port25_state, port25_checked_at, noreply_account_id, noreply_secret
		FROM org_mail_settings WHERE org_id = $1`, orgID).Scan(
		&r.MailboxesOn, &r.NoreplyOn, &r.AddressPattern, &r.DailySendLimit, &r.MaxAttachmentBytes,
		&r.RelayKind, &r.RelayHost, &r.RelayPort, &r.RelayUsername, &r.RelaySecret,
		&r.Port25State, &r.Port25CheckedAt, &r.NoreplyAccountID, &r.NoreplySecret)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, nil
	}
	return r, err
}

// ensureRow makes the organization's settings row when it has none.
func ensureRow(ctx context.Context, tx pgx.Tx, orgID uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO org_mail_settings (org_id) VALUES ($1) ON CONFLICT (org_id) DO NOTHING`, orgID)
	return err
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// relayRegion reads the SES region back out of its host name.
func relayRegion(kind, host string) string {
	if kind != "ses" {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(host, "email-smtp."), ".amazonaws.com")
}

// GetSettings is the organization's mail settings and how the engine stands.
func (s *Service) GetSettings(ctx context.Context, orgID uuid.UUID) (*Settings, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	r, err := s.settingsRow(ctx, s.db, orgID)
	if err != nil {
		return nil, fmt.Errorf("read mail settings: %w", err)
	}
	out := &Settings{
		Installed: true, MailboxesOn: r.MailboxesOn, NoreplyOn: r.NoreplyOn,
		AddressPattern: r.AddressPattern, DailySendLimit: r.DailySendLimit, MaxAttachmentBytes: r.MaxAttachmentBytes,
		Relay: RelayView{
			Kind: r.RelayKind, Region: relayRegion(r.RelayKind, str(r.RelayHost)), Host: str(r.RelayHost),
			Username: str(r.RelayUsername), HasSecret: len(r.RelaySecret) > 0,
		},
		Port25:       Port25View{State: r.Port25State, CheckedAt: r.Port25CheckedAt},
		MailHostname: s.cfg.MailHostname,
	}
	if r.RelayPort != nil {
		out.Relay.Port = *r.RelayPort
	}
	if r.RelayKind == "postmark" {
		out.Relay.Username = "" // the token, which is the secret
	}
	if d, err := s.primary(ctx, s.db, orgID); err == nil && d != nil {
		out.NoreplyAddress = "noreply@" + d.Name
	}
	out.NoreplyNeeds, err = s.noreplyNeeds(ctx, orgID, r)
	if err != nil {
		return nil, err
	}
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM mail_engine_jobs WHERE org_id = $1 AND done_at IS NULL`, orgID).Scan(&out.Engine.PendingChanges); err != nil {
		return nil, err
	}
	out.Engine.State = "ok"
	pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.engine.Ready(pingCtx); err != nil {
		out.Engine.State = "down"
	}
	out.MailboxesNeeds = []string{}
	if !r.MailboxesOn {
		if out.Engine.State == "down" {
			out.MailboxesNeeds = []string{"the mail server"}
		} else if out.MailboxesNeeds, err = s.MailboxesNeeds(ctx, orgID, false); err != nil {
			return nil, err
		}
		// What the mailboxes add (stage 9: people's recovery emails outside
		// TeamUp Mail), so the card lists them before the preview opens.
		if s.moreNeeds != nil {
			more, err := s.moreNeeds(ctx, orgID)
			if err != nil {
				return nil, err
			}
			out.MailboxesNeeds = append(out.MailboxesNeeds, more...)
		}
	}
	return out, nil
}

// SetMoreNeeds adds what the mailboxes themselves wait for to the settings'
// list of what turning mailboxes on needs.
func (s *Service) SetMoreNeeds(fn func(ctx context.Context, orgID uuid.UUID) ([]string, error)) {
	s.moreNeeds = fn
}

// Limits is PUT /api/mail/admin/settings.
type Limits struct {
	AddressPattern     string `json:"addressPattern"`
	DailySendLimit     int    `json:"dailySendLimit"`
	MaxAttachmentBytes int64  `json:"maxAttachmentBytes"`
}

var addressPatterns = map[string]bool{"first.last": true, "firstinitial.last": true, "first": true, "firstlast": true}

// UpdateLimits changes the limits and the address pattern.
func (s *Service) UpdateLimits(ctx context.Context, orgID, actor uuid.UUID, l Limits) (*Settings, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	switch {
	case !addressPatterns[l.AddressPattern]:
		return nil, refuse("Choose an address pattern from the list.")
	case l.DailySendLimit < 1 || l.DailySendLimit > 10000:
		return nil, refuse("The daily sending cap is a number from 1 to 10,000.")
	case l.MaxAttachmentBytes < 1<<20 || l.MaxAttachmentBytes > 50<<20:
		return nil, refuse("Attachments in one mail can be from 1 MB to 50 MB.")
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := ensureRow(ctx, tx, orgID); err != nil {
			return err
		}
		old, err := s.settingsRow(ctx, tx, orgID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE org_mail_settings SET address_pattern = $2, daily_send_limit = $3, max_attachment_bytes = $4,
			       updated_at = NOW(), updated_by = $5
			WHERE org_id = $1`, orgID, l.AddressPattern, l.DailySendLimit, l.MaxAttachmentBytes, actor); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			OrgID: orgID, ActorID: actor, Action: "mail.limits_changed", ResourceType: "mail",
			Old: Limits{old.AddressPattern, old.DailySendLimit, old.MaxAttachmentBytes}, New: l,
		})
	})
	if err != nil {
		return nil, err
	}
	// The engine's largest message and daily cap follow the limits.
	select {
	case s.applyKick <- struct{}{}:
	default:
	}
	return s.GetSettings(ctx, orgID)
}

func (s *Service) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ── domains ────────────────────────────────────────────────────────────────

// Domain is a mail domain as the screen shows it.
type Domain struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Primary     bool       `json:"primary"`
	Verified    bool       `json:"verified"`
	VerifiedAt  *time.Time `json:"verifiedAt"`
	VerifyName  string     `json:"verifyName"`
	VerifyValue string     `json:"verifyValue"`
	// InEngine is whether the engine has the domain yet; until then the
	// screen says "Waiting for the mail server".
	InEngine bool    `json:"inEngine"`
	Checks   []Check `json:"checks"`
	// BIMI is the domain's logo for recipients' inboxes, nil for none.
	BIMI *BIMIView `json:"bimi"`

	orgID    uuid.UUID
	token    string
	engineID string
	dkim     []DKIMKey
}

const domainColumns = `id, org_id, name, is_primary, verify_token, verified_at, COALESCE(engine_id, ''), dkim_keys`

func scanDomain(r pgx.Row) (*Domain, error) {
	d := &Domain{}
	if err := r.Scan(&d.ID, &d.orgID, &d.Name, &d.Primary, &d.token, &d.VerifiedAt, &d.engineID, &d.dkim); err != nil {
		return nil, err
	}
	d.Verified = d.VerifiedAt != nil
	d.VerifyName = VerifyName(d.Name)
	d.VerifyValue = VerifyValue(d.token)
	d.InEngine = d.engineID != ""
	return d, nil
}

func (s *Service) domain(ctx context.Context, q querier, orgID, id uuid.UUID) (*Domain, error) {
	d, err := scanDomain(q.QueryRow(ctx, `SELECT `+domainColumns+` FROM mail_domains WHERE id = $1 AND org_id = $2 AND removed_at IS NULL`, id, orgID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound()
	}
	return d, err
}

// primary is the organization's primary domain, or nil.
func (s *Service) primary(ctx context.Context, q querier, orgID uuid.UUID) (*Domain, error) {
	d, err := scanDomain(q.QueryRow(ctx, `SELECT `+domainColumns+` FROM mail_domains WHERE org_id = $1 AND is_primary AND removed_at IS NULL`, orgID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return d, err
}

// withChecks fills in a domain's stored checks: only ownership until it is
// verified, every record after.
func (s *Service) withChecks(ctx context.Context, d *Domain) error {
	rows, err := s.db.Query(ctx, `
		SELECT record, state, expected, found, note, checked_at FROM mail_dns_checks WHERE domain_id = $1`, d.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	stored := map[string]Check{}
	for rows.Next() {
		var c Check
		if err := rows.Scan(&c.Record, &c.State, &c.Expected, &c.Found, &c.Note, &c.CheckedAt); err != nil {
			return err
		}
		stored[c.Record] = c
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var on bool
	if err := s.db.QueryRow(ctx, `SELECT COALESCE((SELECT mailboxes_on FROM org_mail_settings WHERE org_id = $1), FALSE)`, d.orgID).Scan(&on); err != nil {
		return err
	}
	t := s.target(d, "none")
	t.MailboxesOn = on
	d.Checks = nil
	for _, rec := range recordOrder {
		if !d.Verified && rec != "verify" {
			continue
		}
		if rec == "ptr" && !d.Primary {
			continue
		}
		if rec == "mx" && !on {
			d.Checks = append(d.Checks, checkMX(t))
			continue
		}
		c, ok := stored[rec]
		if !ok {
			c = Check{Record: rec, State: StateMissing, Found: "", Fix: "Press Check again to look it up."}
			if rec == "verify" {
				c = Check{Record: rec, State: StateMissing, Expected: fmt.Sprintf("TXT %s = %s", d.VerifyName, d.VerifyValue)}
			}
		}
		// The advice is worked out again; the note, which depends on the DNS
		// servers that answered ("still spreading"), is the one stored.
		stored := c.Note
		c.Fix, c.Note = fixFor(c, t)
		if stored != "" && c.State != StateError {
			c.Note = stored
		}
		d.Checks = append(d.Checks, c)
	}
	if !d.Verified {
		return nil
	}
	return s.withBIMI(ctx, d)
}

// fixFor rebuilds a stored check's advice, which is not stored.
func fixFor(c Check, t target) (string, string) {
	if c.State == StateError {
		return "Check again in a minute.", ""
	}
	note := ""
	if c.Record == "dmarc" && c.State == StateOK && strings.Contains(strings.ToLower(strings.ReplaceAll(c.Found, " ", "")), "p=none") {
		note = SentenceDMARCNone
	}
	switch c.Record {
	case "verify":
		if c.State == StateWrong {
			return fmt.Sprintf("The TXT record %s has another value. Change it to %s.", VerifyName(t.Domain), VerifyValue(t.Token)), ""
		}
		return fmt.Sprintf("Add a TXT record named %s with the value %s at your DNS provider.", VerifyName(t.Domain), VerifyValue(t.Token)), ""
	case "host":
		return fmt.Sprintf("Add an A record named %s pointing to %s. It must be an A record, not a CNAME.", t.MailHostname, t.PublicIP), ""
	case "ptr":
		return fmt.Sprintf("Ask whoever hosts this server to set the reverse DNS of %s to %s (on AWS: Update reverse DNS on the Elastic IP).", t.PublicIP, t.MailHostname), ""
	case "spf":
		if len(strings.Split(strings.TrimSpace(c.Found), "\n")) > 1 && c.Found != "" {
			return SentenceOneSPF + " Merge them into one.", ""
		}
		return fmt.Sprintf("Have one TXT record on %s starting v=spf1 that allows this server or your relay, as expected above.", t.Domain), ""
	case "dkim":
		return "Add each TXT record exactly as shown. A long key may be split into several strings by your DNS provider; that is fine, as long as nothing is left out.", ""
	case "dmarc":
		return fmt.Sprintf("Add one TXT record named %s starting v=DMARC1 with a policy, such as p=quarantine.", DMARCName(t.Domain)), note
	case "mx":
		return SentenceMXPoint(t.Domain, t.MailHostname), ""
	}
	return "", note
}

func (s *Service) target(d *Domain, relayKind string) target {
	return target{
		Domain: d.Name, Token: d.token, MailHostname: s.cfg.MailHostname, PublicIP: s.cfg.PublicIP,
		Primary: d.Primary, DKIM: d.dkim, RelayKind: relayKind,
	}
}

// Domains is every domain of the organization with its checks, the primary first.
func (s *Service) Domains(ctx context.Context, orgID uuid.UUID) ([]*Domain, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	rows, err := s.db.Query(ctx, `SELECT `+domainColumns+` FROM mail_domains WHERE org_id = $1 AND removed_at IS NULL
		ORDER BY is_primary DESC, verified_at IS NULL, created_at, name`, orgID)
	if err != nil {
		return nil, err
	}
	var out []*Domain
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, d := range out {
		if err := s.withChecks(ctx, d); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func newToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b) // 32 characters
}

// AddDomain lists a domain for the organization, unproved.
func (s *Service) AddDomain(ctx context.Context, orgID, actor uuid.UUID, raw string) (*Domain, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	name, err := CleanDomain(raw, s.cfg.OwnHost)
	if err != nil {
		return nil, err
	}
	var id uuid.UUID
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO mail_domains (org_id, name, verify_token, created_by) VALUES ($1, $2, $3, $4) RETURNING id`,
			orgID, name, newToken(), actor).Scan(&id)
		if isUnique(err) {
			return apperrors.New(apperrors.CodeConflict, fmt.Sprintf("%s is already listed.", name))
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.domain_added", ResourceType: "mail", ResourceID: &id, New: map[string]string{"domain": name}})
	})
	if err != nil {
		return nil, err
	}
	return s.view(ctx, orgID, id)
}

func (s *Service) view(ctx context.Context, orgID, id uuid.UUID) (*Domain, error) {
	d, err := s.domain(ctx, s.db, orgID, id)
	if err != nil {
		return nil, err
	}
	return d, s.withChecks(ctx, d)
}

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// SentenceDomainTaken refuses a domain another organization has proved.
const SentenceDomainTaken = "This domain is already in use by another organization on this server."

// Verify looks up the domain's TXT record and, when it carries the token,
// proves the domain: it is made in the engine through the outbox, and the
// first proved domain becomes the primary one.
func (s *Service) Verify(ctx context.Context, orgID, actor, id uuid.UUID) (*Domain, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	d, err := s.domain(ctx, s.db, orgID, id)
	if err != nil {
		return nil, err
	}
	if d.Verified {
		return s.view(ctx, orgID, id)
	}
	c := withSpreading(checkVerify)(ctx, s.resolver, s.target(d, "none"))
	c.CheckedAt = s.Now()
	if c.State != StateOK {
		if err := s.storeChecks(ctx, s.db, d.ID, []Check{c}); err != nil {
			return nil, err
		}
		return s.view(ctx, orgID, id)
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mail_domains WHERE name = $1 AND verified_at IS NOT NULL AND removed_at IS NULL AND id <> $2)`, d.Name, d.ID).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return apperrors.New(apperrors.CodeConflict, SentenceDomainTaken)
		}
		var hasPrimary bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mail_domains WHERE org_id = $1 AND is_primary AND removed_at IS NULL)`, orgID).Scan(&hasPrimary); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE mail_domains SET verified_at = $2, is_primary = $3 WHERE id = $1`, d.ID, s.Now(), !hasPrimary)
		if isUnique(err) {
			return apperrors.New(apperrors.CodeConflict, SentenceDomainTaken)
		}
		if err != nil {
			return err
		}
		if err := s.storeChecks(ctx, tx, d.ID, []Check{c}); err != nil {
			return err
		}
		if err := enqueue(ctx, tx, orgID, "domain.create", &d.ID, map[string]any{"domainId": d.ID}); err != nil {
			return err
		}
		if err := s.enqueueNoreplySync(ctx, tx, orgID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.domain_verified", ResourceType: "mail", ResourceID: &d.ID, New: map[string]any{"domain": d.Name, "primary": !hasPrimary}})
	})
	if err != nil {
		return nil, err
	}
	s.runSoon(ctx)
	// Proved: every other check at once, so the screen shows what each
	// record needs rather than empty rows.
	if proved, err := s.domain(ctx, s.db, orgID, id); err == nil {
		if _, err := s.runDomainChecks(ctx, proved); err != nil {
			s.logger.Warn().Err(err).Str("domain", proved.Name).Msg("mail: the first checks of a proved domain failed")
		}
	}
	return s.view(ctx, orgID, id)
}

// SentenceTooSoon slows "Check again" to once every 10 seconds.
const SentenceTooSoon = "Checked a moment ago. Try again in a few seconds."

// CheckDomain runs every check of a verified domain and stores the results.
func (s *Service) CheckDomain(ctx context.Context, orgID, id uuid.UUID) (*Domain, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	d, err := s.domain(ctx, s.db, orgID, id)
	if err != nil {
		return nil, err
	}
	if !d.Verified {
		return nil, refuse("Prove the domain with its TXT record first, with Check now.")
	}
	s.mu.Lock()
	last, ok := s.lastCheck[id]
	if ok && s.Now().Sub(last) < 10*time.Second {
		s.mu.Unlock()
		return nil, apperrors.New(apperrors.CodeRateLimited, SentenceTooSoon)
	}
	s.lastCheck[id] = s.Now()
	s.mu.Unlock()
	if _, err := s.runDomainChecks(ctx, d); err != nil {
		return nil, err
	}
	return s.view(ctx, orgID, id)
}

// runDomainChecks checks a verified domain now, reading its DKIM keys from
// the engine when it can, and stores what it found.
func (s *Service) runDomainChecks(ctx context.Context, d *Domain) ([]Check, error) {
	if d.engineID != "" && s.engine != nil {
		if keys, err := s.engine.DKIMKeys(ctx, d.engineID); err == nil && len(keys) > 0 {
			d.dkim = fromEngine(keys)
			if _, err := s.db.Exec(ctx, `UPDATE mail_domains SET dkim_keys = $2 WHERE id = $1`, d.ID, d.dkim); err != nil {
				return nil, err
			}
		}
	}
	r, err := s.settingsRow(ctx, s.db, d.orgID)
	if err != nil {
		return nil, err
	}
	t := s.target(d, r.RelayKind)
	t.MailboxesOn = r.MailboxesOn
	b, err := s.bimiOf(ctx, s.db, d.ID)
	if err != nil {
		return nil, err
	}
	t.BIMI = s.bimiTarget(d, b)
	checks := runChecks(ctx, s.resolver, t, s.Now())
	if err := s.storeChecks(ctx, s.db, d.ID, checks); err != nil {
		return nil, err
	}
	return checks, nil
}

func fromEngine(keys []mailhost.DKIMKey) []DKIMKey {
	out := make([]DKIMKey, len(keys))
	for i, k := range keys {
		out[i] = DKIMKey{Selector: k.Selector, Algorithm: k.Algorithm, PublicKey: k.PublicKey}
	}
	return out
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// storeChecks keeps each result. A record that goes from OK to failing
// starts a failing run (failing_since); one that is OK again ends it. A
// question DNS did not answer changes neither.
func (s *Service) storeChecks(ctx context.Context, db execer, domainID uuid.UUID, checks []Check) error {
	for _, c := range checks {
		if c.State == StateNotYet {
			continue
		}
		if _, err := db.Exec(ctx, `
			INSERT INTO mail_dns_checks AS m (domain_id, record, state, expected, found, checked_at, advice, note)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (domain_id, record) DO UPDATE SET
			    state = CASE WHEN EXCLUDED.state = 'error' AND m.state <> 'error' THEN m.state ELSE EXCLUDED.state END,
			    expected = EXCLUDED.expected,
			    found = CASE WHEN EXCLUDED.state = 'error' AND m.state <> 'error' THEN m.found ELSE EXCLUDED.found END,
			    advice = CASE WHEN EXCLUDED.state = 'error' AND m.state <> 'error' THEN m.advice ELSE EXCLUDED.advice END,
			    note = CASE WHEN EXCLUDED.state = 'error' AND m.state <> 'error' THEN m.note ELSE EXCLUDED.note END,
			    checked_at = EXCLUDED.checked_at,
			    failing_since = CASE
			        WHEN EXCLUDED.state = 'ok' THEN NULL
			        WHEN EXCLUDED.state = 'error' THEN m.failing_since
			        WHEN m.failing_since IS NULL AND m.state = 'ok' THEN EXCLUDED.checked_at
			        ELSE m.failing_since END,
			    told_admins_at = CASE WHEN EXCLUDED.state = 'ok' THEN NULL ELSE m.told_admins_at END`,
			domainID, c.Record, string(c.State), c.Expected, c.Found, c.CheckedAt, c.Fix, c.Note); err != nil {
			return fmt.Errorf("store the %s check: %w", c.Record, err)
		}
	}
	return nil
}

// MakePrimary makes a verified domain the primary one: where new people's
// addresses are made from stage 2, and the noreply@ TeamUp sends from.
func (s *Service) MakePrimary(ctx context.Context, orgID, actor, id uuid.UUID) (*Domain, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		d, err := s.domain(ctx, tx, orgID, id)
		if err != nil {
			return err
		}
		if !d.Verified {
			return refuse("Only a proved domain can be the primary one.")
		}
		if d.Primary {
			return nil
		}
		old, err := s.primary(ctx, tx, orgID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE mail_domains SET is_primary = FALSE WHERE org_id = $1 AND is_primary`, orgID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE mail_domains SET is_primary = TRUE WHERE id = $1`, id); err != nil {
			return err
		}
		if err := s.enqueueNoreplySync(ctx, tx, orgID); err != nil {
			return err
		}
		from := ""
		if old != nil {
			from = old.Name
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.primary_changed", ResourceType: "mail", ResourceID: &id,
			Old: map[string]string{"domain": from}, New: map[string]string{"domain": d.Name}})
	})
	if err != nil {
		return nil, err
	}
	s.runSoon(ctx)
	return s.view(ctx, orgID, id)
}

// RemoveDomain takes a domain away: from the list now, and from the engine
// through the outbox. The primary domain goes only when it is the last one
// and noreply@ is off.
func (s *Service) RemoveDomain(ctx context.Context, orgID, actor, id uuid.UUID) error {
	if !s.Installed() {
		return errNotInstalled
	}
	removedName := ""
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		d, err := s.domain(ctx, tx, orgID, id)
		if err != nil {
			return err
		}
		removedName = d.Name
		// An address on it, live or reserved, keeps it (stage 2).
		var used bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM mail_addresses WHERE domain_id = $1 AND removed_at IS NULL AND released_at IS NULL)`, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return refuse(SentenceDomainHasAddresses(d.Name))
		}
		if d.Primary {
			var others int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM mail_domains WHERE org_id = $1 AND verified_at IS NOT NULL AND removed_at IS NULL AND id <> $2`, orgID, id).Scan(&others); err != nil {
				return err
			}
			if others > 0 {
				return refuse("Make another domain primary first.")
			}
			r, err := s.settingsRow(ctx, tx, orgID)
			if err != nil {
				return err
			}
			if r.NoreplyOn {
				return refuse(fmt.Sprintf("Switch off sending from noreply@%s first.", d.Name))
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE mail_domains SET removed_at = NOW(), is_primary = FALSE WHERE id = $1`, id); err != nil {
			return err
		}
		if d.Verified {
			// noreply@ leaves the domain before the domain leaves the engine.
			if err := s.enqueueNoreplySync(ctx, tx, orgID); err != nil {
				return err
			}
			if err := enqueue(ctx, tx, orgID, "domain.delete", &d.ID, map[string]any{"domainId": d.ID, "name": d.Name}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.domain_removed", ResourceType: "mail", ResourceID: &id, Old: map[string]string{"domain": d.Name}})
	})
	if err != nil {
		return err
	}
	s.logos.forget(removedName)
	s.runSoon(ctx)
	return nil
}
