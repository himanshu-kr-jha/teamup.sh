package mailsetup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/virusscan"
)

// Watching the virus scanner (spec, section 11, stage 11d): the notices the
// scanner's monitor sends to mail administrators, the admin card, and the
// counting of mail the milter refused.

// VirusNotificationKind is the kind of the scanner's notifications.
const VirusNotificationKind = "mail.virus_scanning"

// VirusScanningMessage is a notice's title and body, its times in loc.
func VirusScanningMessage(n virusscan.Notice, loc *time.Location) (title, body string) {
	clock := func(t time.Time) string { return t.In(loc).Format("15:04") }
	switch n.Kind {
	case virusscan.NoticeStopped:
		return "Virus scanning has stopped",
			"Mail from outside is waiting at the senders' servers and uploads are refused until it answers again. Down since " + clock(n.Since) + "."
	case virusscan.NoticeBack:
		return "Virus scanning is working again",
			"Mail from outside is delivered and uploads are taken again. It was down from " + clock(n.Since) + " to " + clock(n.At) + "."
	default:
		return "Virus signatures are out of date",
			"The newest signatures are from " + n.Published.In(loc).Format("2 January 2006") +
				", so new viruses can get through. This server could not fetch newer ones; check that it can reach ClamAV's mirror."
	}
}

// TellVirusScanning tells every holder of mail.manage, in every organization
// on the server, what the scanner's monitor found; the scanner is the
// server's, so it is every organization's.
func (s *Service) TellVirusScanning(ctx context.Context, n virusscan.Notice) error {
	if s.notifier == nil {
		return nil
	}
	rows, err := s.db.Query(ctx, `SELECT id FROM organizations WHERE deleted_at IS NULL`)
	if err != nil {
		return err
	}
	orgs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, org := range orgs {
		admins, err := s.mailAdmins(ctx, org)
		if err != nil {
			return err
		}
		if len(admins) == 0 {
			continue
		}
		title, body := VirusScanningMessage(n, s.orgZone(ctx, org))
		if err := s.notifier.NotifyMany(ctx, org, admins, VirusNotificationKind, title, body,
			map[string]any{"url": "/admin?tab=mail"}); err != nil {
			return err
		}
	}
	return nil
}

// The card's states.
const (
	ScannerWorking = "working"
	ScannerDown    = "down"
	ScannerOff     = "off"
)

// VirusScanning is Organization, Mail, "Virus scanning": what the monitor
// last saw and how much was blocked in the last 30 days, by source. It
// holds counts only, never what was blocked or whose it was.
type VirusScanning struct {
	State string `json:"state"`
	// Since is when the scanner stopped answering, when the monitor saw it.
	Since           *time.Time `json:"since"`
	EngineVersion   string     `json:"engineVersion"`
	DatabaseVersion string     `json:"databaseVersion"`
	DatabaseDate    *time.Time `json:"databaseDate"`
	// MailScanned says the milter is in front of the mail engine
	// (TEAMUP_CLAMAV_MILTER), so mail from outside and mail sent are
	// scanned and counted.
	MailScanned bool           `json:"mailScanned"`
	Blocked     map[string]int `json:"blocked"`
}

// BlockedWindow is how far back the card counts.
const BlockedWindow = 30 * 24 * time.Hour

var blockSources = []string{
	virusscan.SourceMailIn, virusscan.SourceMailOut, virusscan.SourceMailImport, virusscan.SourceCompose,
	virusscan.SourceChat, virusscan.SourceTasks, virusscan.SourceMeeting, virusscan.SourceDrive, virusscan.SourcePicture,
}

// VirusScanningCard is the card for orgID.
func (s *Service) VirusScanningCard(ctx context.Context, orgID uuid.UUID) (*VirusScanning, error) {
	out := &VirusScanning{State: ScannerOff, MailScanned: s.cfg.Milter != "", Blocked: map[string]int{}}
	for _, src := range blockSources {
		out.Blocked[src] = 0
	}
	rows, err := s.db.Query(ctx, `
		SELECT source, count(*) FROM virus_blocks
		WHERE org_id = $1 AND created_at > NOW() - make_interval(secs => $2)
		GROUP BY source`, orgID, BlockedWindow.Seconds())
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var src string
		var n int
		if err := rows.Scan(&src, &n); err != nil {
			rows.Close()
			return nil, err
		}
		out.Blocked[src] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !s.cfg.ScannerOn {
		return out, nil
	}
	out.State = ScannerDown
	var (
		working          bool
		engine, database *string
	)
	// Working is what "Turn on mailboxes" asks for, less the milter on a
	// server without one: both answering at a look under 2 minutes old.
	err = s.db.QueryRow(ctx, `
		SELECT answering AND (milter_answering OR NOT $1) AND COALESCE(checked_at > NOW() - make_interval(secs => $2), FALSE),
		       down_since, engine_version, database_version, database_date
		FROM virus_scanner_state`, out.MailScanned, ScannerSeenWithin.Seconds()).
		Scan(&working, &out.Since, &engine, &database, &out.DatabaseDate)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return out, nil
	case err != nil:
		return nil, err
	}
	if working {
		out.State, out.Since = ScannerWorking, nil
	}
	if engine != nil {
		out.EngineVersion = *engine
	}
	if database != nil {
		out.DatabaseVersion = *database
	}
	return out, nil
}

func (h *handler) virusScanning(c *gin.Context) {
	if !auth.GetUserFromContext(c).Can(auth.PermMail) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only people who manage mail can see virus scanning."})
		return
	}
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.VirusScanningCard(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not load virus scanning.")
		return
	}
	c.JSON(http.StatusOK, out)
}

// Counting what the milter refused. The engine's event for a refusal names
// only its span (V-28); the span's smtp.mail-from and smtp.rcpt-to, posted
// for every session while the milter is on (mailhost.MilterEvents), are kept
// in memory for as long as a session can last, and nothing of them is
// written but the count. A sender on an organization's proved domain makes
// the refusal that organization's mail_out (a mail app over 587 or 465,
// TeamUp's screens, TeamUp's own messages); otherwise each organization
// with a recipient counts one mail_in. A message from outside that only
// claims an organization's domain as its sender is counted as that
// organization's mail_out, since the event does not say which listener
// took it.

const (
	// spanKept is how long a session's addresses are kept: longer than the
	// engine's DATA timeout and the webhook's batching together.
	spanKept = 15 * time.Minute
	// spansKept bounds the memory a flood of sessions can take; past it the
	// oldest go first.
	spansKept = 20000
)

type mailSpan struct {
	from    string
	to      []string
	seen    time.Time
	counted bool // this transaction's refusal is counted
}

type milterSpans struct {
	mu    sync.Mutex
	spans map[string]*mailSpan
	// early are refusals posted before their span's addresses.
	early map[string]time.Time
}

func (m *milterSpans) prune(now time.Time) {
	for id, sp := range m.spans {
		if now.Sub(sp.seen) > spanKept {
			delete(m.spans, id)
		}
	}
	for id, at := range m.early {
		if now.Sub(at) > spanKept {
			delete(m.early, id)
		}
	}
	for len(m.spans) > spansKept {
		var oldest string
		for id, sp := range m.spans {
			if oldest == "" || sp.seen.Before(m.spans[oldest].seen) {
				oldest = id
			}
		}
		delete(m.spans, oldest)
	}
}

// eventFields is an event's top-level data as strings, numbers kept exact (a
// span id is past float64's precision).
func eventFields(e mailhost.Event) map[string]string {
	dec := json.NewDecoder(bytes.NewReader(e.Data))
	dec.UseNumber()
	var m map[string]any
	if dec.Decode(&m) != nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range m {
		switch v := v.(type) {
		case string:
			out[k] = v
		case json.Number:
			out[k] = v.String()
		}
	}
	return out
}

// countMilterRefusals counts each refusal among events for its organization.
func (s *Service) countMilterRefusals(ctx context.Context, events []mailhost.Event) {
	if s.cfg.Milter == "" {
		return
	}
	now := s.Now()
	var due []mailSpan
	m := &s.refusals
	m.mu.Lock()
	if m.spans == nil {
		m.spans, m.early = map[string]*mailSpan{}, map[string]time.Time{}
	}
	m.prune(now)
	touched := map[string]bool{}
	for _, e := range events {
		switch e.Type {
		case "smtp.mail-from", "smtp.rcpt-to", "milter.action-reply-code":
		default:
			continue
		}
		f := eventFields(e)
		id := f["spanId"]
		if id == "" {
			continue
		}
		sp := m.spans[id]
		switch e.Type {
		case "smtp.mail-from":
			// A new transaction of the session.
			sp = &mailSpan{from: f["from"], seen: now}
			m.spans[id] = sp
			touched[id] = true
		case "smtp.rcpt-to":
			if sp == nil {
				sp = &mailSpan{}
				m.spans[id] = sp
			}
			sp.to, sp.seen = append(sp.to, f["to"]), now
			touched[id] = true
		case "milter.action-reply-code":
			if sp == nil || (sp.from == "" && len(sp.to) == 0) {
				m.early[id] = now
				continue
			}
			if !sp.counted {
				sp.counted = true
				due = append(due, *sp)
			}
		}
	}
	for id := range touched {
		if _, ok := m.early[id]; ok {
			delete(m.early, id)
			if sp := m.spans[id]; !sp.counted {
				sp.counted = true
				due = append(due, *sp)
			}
		}
	}
	m.mu.Unlock()
	for _, sp := range due {
		if err := s.countRefusal(ctx, sp); err != nil {
			s.logger.Warn().Err(err).Msg("mail: could not count a message the virus scanner refused")
		}
	}
}

func (s *Service) countRefusal(ctx context.Context, sp mailSpan) error {
	ctx = context.WithoutCancel(ctx)
	if org, ok, err := s.orgOfAddress(ctx, sp.from); err != nil {
		return err
	} else if ok {
		return virusscan.RecordBlock(ctx, s.db, org, virusscan.SourceMailOut, "")
	}
	seen := map[uuid.UUID]bool{}
	for _, to := range sp.to {
		org, ok, err := s.orgOfAddress(ctx, to)
		if err != nil {
			return err
		}
		if !ok || seen[org] {
			continue
		}
		seen[org] = true
		if err := virusscan.RecordBlock(ctx, s.db, org, virusscan.SourceMailIn, ""); err != nil {
			return err
		}
	}
	return nil
}

// orgOfAddress is the organization whose proved domain address is on.
func (s *Service) orgOfAddress(ctx context.Context, address string) (uuid.UUID, bool, error) {
	address = strings.Trim(strings.TrimSpace(address), "<>")
	at := strings.LastIndex(address, "@")
	if at < 0 || at == len(address)-1 {
		return uuid.Nil, false, nil
	}
	domain := strings.TrimSuffix(strings.ToLower(address[at+1:]), ".")
	var org uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT org_id FROM mail_domains WHERE name = $1 AND verified_at IS NOT NULL AND removed_at IS NULL`, domain).Scan(&org)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	return org, err == nil, err
}
