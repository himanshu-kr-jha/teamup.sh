package mailsetup

import (
	"bytes"
	"container/list"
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
// server's, so it is every organization's. Those told are the holders now,
// including for "working again". It answers nil unless it cannot list the
// organizations: an organization it could not tell is logged.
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
	// One organization that cannot be told is logged and passed over: the
	// notice is sent once, so it is never sent again to everybody else.
	for _, org := range orgs {
		admins, err := s.mailAdmins(ctx, org)
		if err == nil && len(admins) > 0 {
			title, body := VirusScanningMessage(n, s.orgZone(ctx, org))
			err = s.notifier.NotifyMany(ctx, org, admins, VirusNotificationKind, title, body,
				map[string]any{"url": "/admin?tab=mail"})
		}
		if err != nil {
			s.logger.Warn().Err(err).Str("org", org.String()).Str("notice", n.Kind).
				Msg("mail: could not tell an organization's mail administrators about virus scanning")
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
	MailScanned bool `json:"mailScanned"`
	// CheckedAt is the monitor's last look; NotChecked says it is too old to
	// say anything of now (or there is none), so the card says "Not checked
	// since" rather than "Not answering".
	CheckedAt  *time.Time `json:"checkedAt"`
	NotChecked bool       `json:"notChecked"`
	// TimeZone is the organization's, which the card shows times in, as the
	// alerts do.
	TimeZone string         `json:"timeZone"`
	Blocked  map[string]int `json:"blocked"`
}

// BlockedWindow is how far back the card counts.
const BlockedWindow = 30 * 24 * time.Hour

var blockSources = []string{
	virusscan.SourceMailIn, virusscan.SourceMailOut, virusscan.SourceMailImport, virusscan.SourceCompose,
	virusscan.SourceChat, virusscan.SourceTasks, virusscan.SourceMeeting, virusscan.SourceDrive, virusscan.SourcePicture,
}

// VirusScanningCard is the card for orgID.
func (s *Service) VirusScanningCard(ctx context.Context, orgID uuid.UUID) (*VirusScanning, error) {
	out := &VirusScanning{State: ScannerOff, MailScanned: s.cfg.Milter != "", Blocked: map[string]int{},
		TimeZone: s.orgZone(ctx, orgID).String()}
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
	out.State, out.NotChecked = ScannerDown, true
	var (
		working, seen    bool
		engine, database *string
	)
	// Working is what "Turn on mailboxes" asks for, less the milter on a
	// server without one: both answering at a look under 2 minutes old.
	err = s.db.QueryRow(ctx, `
		SELECT answering AND (milter_answering OR NOT $1), COALESCE(checked_at > NOW() - make_interval(secs => $2), FALSE),
		       checked_at, down_since, engine_version, database_version, database_date
		FROM virus_scanner_state`, out.MailScanned, ScannerSeenWithin.Seconds()).
		Scan(&working, &seen, &out.CheckedAt, &out.Since, &engine, &database, &out.DatabaseDate)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return out, nil
	case err != nil:
		return nil, err
	}
	out.NotChecked = !seen
	if working && seen {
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
	// least recently seen go first.
	spansKept = 20000
	// earlyKept bounds the refusals waiting for their session's addresses.
	earlyKept = 2000
	// recipientsKept is the most recipients kept of one message: enough to
	// find every organization in any honest message.
	recipientsKept = 100
	// earlySettle is how long a refusal posted before any recipient of its
	// session waits for one before it is counted by its sender alone.
	earlySettle = time.Minute
)

// The counts assume one server receives the engine's webhook (it posts to
// one address): another server would see only some of a session's events.

type mailSpan struct {
	from    string
	to      []string
	counted bool // this transaction's refusal is counted
}

// lru is a map whose least recently touched entries go first, past its
// size or once older than spanKept; every operation is O(1) but pruning,
// which is O(what it removes).
type lru[V any] struct {
	size  int
	order *list.List // front: most recently touched
	items map[string]*list.Element
}

type lruEntry[V any] struct {
	key string
	val V
	at  time.Time
}

func newLRU[V any](size int) *lru[V] {
	return &lru[V]{size: size, order: list.New(), items: map[string]*list.Element{}}
}

func (l *lru[V]) get(key string) (V, bool) {
	if e, ok := l.items[key]; ok {
		return e.Value.(*lruEntry[V]).val, true
	}
	var zero V
	return zero, false
}

// put sets key, touched at now, and drops the least recently touched past
// the size.
func (l *lru[V]) put(key string, val V, now time.Time) {
	if e, ok := l.items[key]; ok {
		ent := e.Value.(*lruEntry[V])
		ent.val, ent.at = val, now
		l.order.MoveToFront(e)
		return
	}
	l.items[key] = l.order.PushFront(&lruEntry[V]{key: key, val: val, at: now})
	for l.order.Len() > l.size {
		l.remove(l.order.Back().Value.(*lruEntry[V]).key)
	}
}

func (l *lru[V]) remove(key string) {
	if e, ok := l.items[key]; ok {
		l.order.Remove(e)
		delete(l.items, key)
	}
}

// prune drops what was last touched before before.
func (l *lru[V]) prune(before time.Time) {
	for e := l.order.Back(); e != nil && e.Value.(*lruEntry[V]).at.Before(before); e = l.order.Back() {
		l.remove(e.Value.(*lruEntry[V]).key)
	}
}

type milterSpans struct {
	mu    sync.Mutex
	spans *lru[*mailSpan]
	// early are refusals posted before their span's addresses, by when.
	early *lru[time.Time]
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
		m.spans, m.early = newLRU[*mailSpan](spansKept), newLRU[time.Time](earlyKept)
	}
	m.spans.prune(now.Add(-spanKept))
	m.early.prune(now.Add(-spanKept))
	settle := func(id string, sp *mailSpan) {
		if !sp.counted {
			sp.counted = true
			due = append(due, *sp)
		}
	}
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
		sp, _ := m.spans.get(id)
		switch e.Type {
		case "smtp.mail-from":
			// A new transaction of the session.
			m.spans.put(id, &mailSpan{from: f["from"]}, now)
		case "smtp.rcpt-to":
			if sp == nil {
				sp = &mailSpan{}
			}
			if len(sp.to) < recipientsKept {
				sp.to = append(sp.to, f["to"])
			}
			m.spans.put(id, sp, now)
		case "milter.action-reply-code":
			if sp == nil || len(sp.to) == 0 {
				if _, waiting := m.early.get(id); !waiting {
					m.early.put(id, now, now)
				}
				continue
			}
			settle(id, sp)
		}
	}
	// A refusal posted before its session's addresses is counted once a
	// recipient has come, or by its sender alone once it has waited long
	// enough for one.
	var settled []string
	for e := m.early.order.Front(); e != nil; e = e.Next() {
		ent := e.Value.(*lruEntry[time.Time])
		sp, ok := m.spans.get(ent.key)
		if !ok || (len(sp.to) == 0 && (sp.from == "" || now.Sub(ent.val) < earlySettle)) {
			continue
		}
		settle(ent.key, sp)
		settled = append(settled, ent.key)
	}
	for _, id := range settled {
		m.early.remove(id)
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
