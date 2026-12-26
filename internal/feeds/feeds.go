// Package feeds turns events from tools (Tekton, Harbor, deploy scripts, any
// CloudEvents or plain JSON sender) into messages in a channel, in a person's
// own feed conversation, or in each member's of a team.
//
// A request to a feed's hook is read into a Card and queued in feed_events;
// a worker posts it through internal/chat, retrying until it is posted
// everywhere it goes.
package feeds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/chat"
	"github.com/teamup/teamup/internal/ratelimit"
	"github.com/teamup/teamup/internal/secretbox"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Config is where TeamUp is and what it seals signing keys with.
type Config struct {
	// BaseURL is TeamUp's public address, for the URLs shown to people.
	BaseURL string
	// Secret is the server's auth secret, for sealing HMAC keys (secretbox purpose "feeds").
	Secret string
}

// Chat is what feeds needs from internal/chat; *chat.Service satisfies it.
type Chat interface {
	PostBotMessage(ctx context.Context, p chat.BotPost) (msg *chat.Message, created bool, err error)
	// The Tx forms write in the caller's transaction and show nothing until
	// the caller calls announce, after committing.
	PostBotMessageTx(ctx context.Context, tx pgx.Tx, p chat.BotPost) (msg *chat.Message, created bool, announce func(), err error)
	UpdateBotCardTx(ctx context.Context, tx pgx.Tx, messageID uuid.UUID, card json.RawMessage) (changed bool, announce func(), err error)
	OpenFeedInbox(ctx context.Context, orgID, feedID, userID uuid.UUID, name string) (channelID uuid.UUID, err error)
	RenameFeedInboxes(ctx context.Context, feedID uuid.UUID, name string) error
	ArchiveFeedInboxes(ctx context.Context, feedID uuid.UUID) error
	ArchiveFeedInboxesOf(ctx context.Context, feedID uuid.UUID, userIDs []uuid.UUID) error
	IsChannelAdmin(ctx context.Context, channelID, userID uuid.UUID) bool
}

// Limiter is *ratelimit.Limiter.
type Limiter interface {
	Allow(ctx context.Context, name, who string, limit ratelimit.Limit) (bool, time.Duration)
}

// Actor is who is asking. OrgAdmin is auth.PermChannelsAll ("Administer every channel").
type Actor struct {
	OrgID, UserID uuid.UUID
	OrgAdmin      bool
}

// Service is feeds: managing them, receiving their events and delivering them.
type Service struct {
	db      *pgxpool.Pool
	chat    Chat
	cfg     Config
	box     *secretbox.Box
	limiter Limiter
	logger  zerolog.Logger
	kick    chan struct{}
	// now is the clock the worker's retention sweep reads; tests move it.
	now func() time.Time
}

// NewService makes the feeds service. Without a secret of secretbox's length
// it still starts, and refuses only signed feeds, whose keys it cannot seal.
func NewService(db *pgxpool.Pool, c Chat, cfg Config) (*Service, error) {
	if db == nil || c == nil {
		return nil, errors.New("feeds: a database and chat are required")
	}
	s := &Service{db: db, chat: c, cfg: cfg, logger: zerolog.Nop(), kick: make(chan struct{}, 1), now: time.Now}
	if cfg.Secret != "" {
		box, err := secretbox.New(cfg.Secret, "feeds")
		if err != nil {
			return nil, fmt.Errorf("feeds: %w", err)
		}
		s.box = box
	}
	return s, nil
}

// SetLogger sets where the worker and the hook log.
func (s *Service) SetLogger(l zerolog.Logger) { s.logger = l }

// SetLimiter sets the per-feed limits' counter. Without one, nothing is
// limited per feed.
func (s *Service) SetLimiter(l Limiter) { s.limiter = l }

// Destination types.
const (
	DestinationChannel = "channel"
	DestinationPerson  = "person"
	DestinationTeam    = "team"
)

// Verification modes.
const (
	VerifyNone   = "none"
	VerifyHeader = "header"
	VerifyHMAC   = "hmac"
)

// Destination is a feed's first destination, as the API has always shown
// it. Destinations lists them all.
type Destination struct {
	Type string    `json:"type"`
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Verify is what a request must carry besides the token.
type Verify struct {
	Mode   string `json:"mode"`
	Header string `json:"header"`
}

// Person is who made a feed.
type Person struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Feed is one feed, as the management API shows it. It never carries a
// token, a hash or a secret.
type Feed struct {
	ID     uuid.UUID `json:"id"`
	OrgID  uuid.UUID `json:"-"`
	Name   string    `json:"name"`
	Source string    `json:"source"`
	// Destination is the first of Destinations, for callers that know one.
	Destination Destination `json:"destination"`
	// Destinations is everywhere the feed posts, oldest first.
	Destinations []FeedDestination `json:"destinations"`
	// CanManage says whether the asker may edit the feed, test it, read its
	// events, replace its URL, delete it and add destinations.
	CanManage   bool       `json:"canManage"`
	Project     string     `json:"project"`
	Events      []string   `json:"events"`
	Filters     Filters    `json:"filters"`
	Personal    bool       `json:"personal"`
	Verify      Verify     `json:"verify"`
	URLHint     string     `json:"urlHint"`
	CreatedBy   *Person    `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	LastEventAt *time.Time `json:"lastEventAt"`
	FailedCount int        `json:"failedCount"`
	// Repository is what a GitHub or Bitbucket feed reads: null for every
	// repository of the connection, and for feeds of other sources.
	Repository *CodeRepository `json:"repository"`
	// DashboardURL is Tekton Dashboard's address, for links on events that
	// carry none. '' when unset.
	DashboardURL string `json:"dashboardUrl"`
	// NoAccess is true for a GitHub or Bitbucket feed to a member (their own,
	// or one an admin made for them) who can no longer see its repository:
	// its events are skipped there until they can again. Each destination
	// says the same of its own person.
	NoAccess bool `json:"noAccess"`

	connectionID *uuid.UUID
	headerHash   []byte
	hmacSealed   []byte
}

// hasAddress says whether a feed has a hook of its own: the universal hook
// and GitLab do; GitHub and Bitbucket send through their connection.
func (f *Feed) hasAddress() bool { return f.Source == SourceWebhook || f.Source == SourceGitLab }

// Secrets is what is shown once: the URL with its token, and the header's
// value or the signing key the feed's verification needs.
type Secrets struct {
	Token  string
	URL    string
	Secret string
}

// DestinationInput is a place a feed is to post, with filters of its own on
// top of the feed's.
type DestinationInput struct {
	Type    string   `json:"type"`
	ID      string   `json:"id"`
	Filters *Filters `json:"filters"`
}

// VerifyInput is the verification asked for.
type VerifyInput struct {
	Mode   string  `json:"mode"`
	Header *string `json:"header"`
}

// CreateInput is POST /api/feeds.
type CreateInput struct {
	Name string `json:"name"`
	// Destination is one place to post; Destinations several. Send one of them.
	Destination  DestinationInput   `json:"destination"`
	Destinations []DestinationInput `json:"destinations"`
	Project      *string            `json:"project"`
	Events       []string           `json:"events"`
	Filters      *Filters           `json:"filters"`
	Verify       *VerifyInput       `json:"verify"`
	// Source is webhook (the default), gitlab, github or bitbucket.
	Source string `json:"source"`
	// RepositoryID is a GitHub or Bitbucket feed's repository; '' for every one.
	RepositoryID string `json:"repositoryId"`
	// DashboardURL is a webhook feed's Tekton Dashboard address.
	DashboardURL *string `json:"dashboardUrl"`
}

// UpdateInput is PATCH /api/feeds/:id. A nil member is left as it is.
type UpdateInput struct {
	Name         *string      `json:"name"`
	Project      *string      `json:"project"`
	Events       []string     `json:"events"`
	Filters      *Filters     `json:"filters"`
	Verify       *VerifyInput `json:"verify"`
	DashboardURL *string      `json:"dashboardUrl"`
}

// EventRecord is one event a feed was sent, as "Last events" shows it.
type EventRecord struct {
	ID          uuid.UUID  `json:"id"`
	ReceivedAt  time.Time  `json:"receivedAt"`
	DeliveredAt *time.Time `json:"deliveredAt"`
	State       string     `json:"state"`
	Attempts    int        `json:"attempts"`
	LastError   string     `json:"lastError"`
	Test        bool       `json:"test"`
	Card        Card       `json:"card"`
	// Deliveries are what became of it at each destination.
	Deliveries []DeliveryRecord `json:"deliveries"`
}

// Event states.
const (
	StatePending   = "pending"
	StateDelivered = "delivered"
	StateSkipped   = "skipped"
	StateFailed    = "failed"
)

var errFeedNotFound = apperrors.New(apperrors.CodeNotFound, "feed not found")

// feedColumns reads a feed with its maker and how many of its events gave up
// in the last week. Its destinations are read beside it (withDestinations).
const feedColumns = `
	f.id, f.org_id, f.name, f.source, f.project,
	f.events, f.filters, f.personal, f.token_hint, f.verify, f.verify_header, f.header_value_hash, f.hmac_secret_sealed,
	f.created_by, cu.name, f.created_at, f.updated_at, f.last_event_at,
	(SELECT count(*) FROM feed_events e
	 WHERE e.feed_id = f.id AND e.state = 'failed' AND e.received_at > NOW() - interval '7 days'),
	f.connection_id, f.dashboard_url, cr.id, cr.full_name, cr.private, cr.present`

const feedFrom = `
	FROM feeds f
	LEFT JOIN users cu ON cu.id = f.created_by
	LEFT JOIN code_repositories cr ON cr.id = f.repository_id`

func (s *Service) scanFeed(row pgx.Row) (*Feed, error) {
	var (
		f         Feed
		hint      string
		filters   []byte
		createdBy uuid.NullUUID
		maker     *string
		repoID    uuid.NullUUID
		repoName  *string
		private   *bool
		present   *bool
	)
	err := row.Scan(&f.ID, &f.OrgID, &f.Name, &f.Source, &f.Project,
		&f.Events, &filters, &f.Personal, &hint, &f.Verify.Mode, &f.Verify.Header, &f.headerHash, &f.hmacSealed,
		&createdBy, &maker, &f.CreatedAt, &f.UpdatedAt, &f.LastEventAt, &f.FailedCount,
		&f.connectionID, &f.DashboardURL, &repoID, &repoName, &private, &present)
	if err != nil {
		return nil, err
	}
	if f.Verify.Mode != VerifyHeader {
		f.Verify.Header = ""
	}
	if err := json.Unmarshal(filters, &f.Filters); err != nil {
		return nil, fmt.Errorf("read filters: %w", err)
	}
	if c, msg := cleanFilters(f.Filters); msg == "" {
		f.Filters = c
	}
	if f.hasAddress() {
		f.URLHint = s.hookURL(tokenPrefix + "\u2026" + hint)
	}
	if repoID.Valid && repoName != nil && private != nil && present != nil {
		f.Repository = &CodeRepository{ID: repoID.UUID, Name: *repoName, Private: *private, Present: *present}
	}
	if createdBy.Valid {
		name := ""
		if maker != nil {
			name = *maker
		}
		f.CreatedBy = &Person{ID: createdBy.UUID, Name: name}
	}
	return &f, nil
}

// hookURL is the URL a tool posts to.
func (s *Service) hookURL(token string) string {
	return strings.TrimRight(s.cfg.BaseURL, "/") + "/api/hooks/" + token
}

// loadFeed reads a feed of the organization and its destinations, whoever asks.
func (s *Service) loadFeed(ctx context.Context, q querier, orgID, id uuid.UUID) (*Feed, error) {
	f, err := s.scanFeed(q.QueryRow(ctx, `SELECT `+feedColumns+feedFrom+` WHERE f.id = $1 AND f.org_id = $2`, id, orgID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errFeedNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load feed: %w", err)
	}
	if err := s.withDestinations(ctx, q, []*Feed{f}); err != nil {
		return nil, err
	}
	return f, nil
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// listFeeds reads the feeds a query finds, with their destinations, as the
// asker is to see them.
func (s *Service) listFeeds(ctx context.Context, a Actor, where string, args ...any) ([]Feed, error) {
	rows, err := s.db.Query(ctx, `SELECT `+feedColumns+feedFrom+where+` ORDER BY f.created_at, f.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list feeds: %w", err)
	}
	var feeds []*Feed
	for rows.Next() {
		f, err := s.scanFeed(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan feed: %w", err)
		}
		feeds = append(feeds, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list feeds: %w", err)
	}
	if err := s.withDestinations(ctx, s.db, feeds); err != nil {
		return nil, err
	}
	out := make([]Feed, 0, len(feeds))
	p := s.presenter(a)
	for _, f := range feeds {
		if err := p.present(ctx, f); err != nil {
			return nil, err
		}
		out = append(out, *f)
	}
	return out, nil
}

// List is the feeds posting into a channel, for its admins and organization
// admins, those that also post elsewhere included; or with no channel every
// feed of the organization, for organization admins.
func (s *Service) List(ctx context.Context, a Actor, channelID *uuid.UUID) ([]Feed, error) {
	if channelID != nil {
		if !a.OrgAdmin && !s.chat.IsChannelAdmin(ctx, *channelID, a.UserID) {
			return nil, apperrors.New(apperrors.CodeNotFound, "channel not found")
		}
		return s.listFeeds(ctx, a, ` WHERE f.org_id = $1 AND EXISTS (
			SELECT 1 FROM feed_destinations d WHERE d.feed_id = f.id AND d.channel_id = $2)`, a.OrgID, *channelID)
	}
	if !a.OrgAdmin {
		return nil, apperrors.New(apperrors.CodeForbidden, "only organization admins can see every feed")
	}
	return s.listFeeds(ctx, a, ` WHERE f.org_id = $1`, a.OrgID)
}

// ListMine is the feeds that reach the actor as a person: those they made
// for themselves, those an organization admin made for them, and those that
// post to them among other places. Only the first kind counts toward the cap
// of personal feeds.
func (s *Service) ListMine(ctx context.Context, a Actor) ([]Feed, error) {
	return s.listFeeds(ctx, a, ` WHERE f.org_id = $1 AND EXISTS (
		SELECT 1 FROM feed_destinations d WHERE d.feed_id = f.id AND d.user_id = $2)`, a.OrgID, a.UserID)
}

// Get is one feed the actor may manage, or one with a destination they may
// remove (their channel, or themselves), as they are to see it.
func (s *Service) Get(ctx context.Context, a Actor, id uuid.UUID) (*Feed, error) {
	f, err := s.seen(ctx, a, id)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Field rules.
const (
	maxFeedName      = 80
	maxProject       = 120
	maxHeaderName    = 100
	defaultHeader    = "Authorization"
	maxPersonalFeeds = 10
	maxEventsLimit   = 200
	defEventsLimit   = 50
)

// feedName is a name with its spaces collapsed, or a field error.
func feedName(s string) (string, string) {
	name := strings.Join(strings.Fields(clean(s)), " ")
	if name == "" || utf8.RuneCountInString(name) > maxFeedName {
		return "", "Give the feed a name of 1 to 80 characters."
	}
	return name, ""
}

func feedProjectInput(s string) (string, string) {
	p := clean(s)
	if strings.Contains(p, "\n") {
		return "", "The project is one line of up to 120 characters."
	}
	if utf8.RuneCountInString(p) > maxProject {
		return "", "The project is one line of up to 120 characters."
	}
	return p, ""
}

func feedEvents(events []string) ([]string, string) {
	const msg = `Choose "*" for every event, or events from the catalogue, each once.`
	if len(events) == 1 && events[0] == EventAll {
		return []string{EventAll}, ""
	}
	if len(events) == 0 {
		return nil, msg
	}
	seen := map[string]bool{}
	for _, e := range events {
		if !isChoosable(e) || seen[e] {
			return nil, msg
		}
		seen[e] = true
	}
	return append([]string(nil), events...), ""
}

// refusedHeaders are the headers a feed cannot require: the request's own,
// and the ones that carry a signature or a CloudEvent.
var refusedHeaders = map[string]bool{
	"content-type": true, "content-length": true, "host": true,
	"x-teamup-signature": true, "x-hub-signature-256": true,
}

// verifyInput is the verification asked for, made whole: the mode, and for
// a header the header's name.
func verifyInput(in *VerifyInput) (Verify, string) {
	if in == nil {
		return Verify{Mode: VerifyNone}, ""
	}
	v := Verify{Mode: strings.TrimSpace(in.Mode)}
	switch v.Mode {
	case VerifyNone, VerifyHMAC:
		return v, ""
	case VerifyHeader:
	default:
		return v, "Verification is none, header or hmac."
	}
	v.Header = defaultHeader
	if in.Header != nil {
		v.Header = strings.TrimSpace(*in.Header)
	}
	const msg = "The header's name is 1 to 100 letters, digits and dashes, and not one a request carries anyway."
	if v.Header == "" || len(v.Header) > maxHeaderName {
		return v, msg
	}
	for _, r := range v.Header {
		if !isHeaderChar(r) {
			return v, msg
		}
	}
	lower := strings.ToLower(v.Header)
	if refusedHeaders[lower] || strings.HasPrefix(lower, "ce-") {
		return v, msg
	}
	return v, ""
}

// isHeaderChar says whether r may be in a header's name as a feed asks for it.
func isHeaderChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-'
}

// newVerifySecret makes the secret a verification needs, and what is kept
// of it: a header value's hash, or a signing key sealed.
func (s *Service) newVerifySecret(v Verify) (secret string, headerHash, sealed []byte, err error) {
	switch v.Mode {
	case VerifyHeader:
		secret = NewHeaderValue()
		return secret, HashToken(secret), nil, nil
	case VerifyHMAC:
		if s.box == nil {
			return "", nil, nil, apperrors.Field(apperrors.CodeValidation, "verify",
				"Signed feeds need the server's auth secret, which is not set.")
		}
		secret = NewSigningKey()
		sealed, err = s.box.Seal(secret)
		if err != nil {
			return "", nil, nil, fmt.Errorf("seal signing key: %w", err)
		}
		return secret, nil, sealed, nil
	}
	return "", nil, nil, nil
}

// signingKey opens a signed feed's key.
func (s *Service) signingKey(f *Feed) (string, error) {
	if s.box == nil {
		return "", secretbox.ErrNoSecret
	}
	var key string
	err := s.box.Open(f.hmacSealed, &key)
	return key, err
}

var errDestination = apperrors.Field(apperrors.CodeValidation, "destination",
	"Send the feed to a channel, an active person or a team of this organization.")

// checkDestination says whether a destination is one a feed may post to.
func (s *Service) checkDestination(ctx context.Context, orgID uuid.UUID, typ string, id uuid.UUID) error {
	var ok bool
	var err error
	switch typ {
	case DestinationChannel:
		err = s.db.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM channels
			WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL AND NOT COALESCE(is_archived, false)
			  AND type IN ('public', 'group', 'announcement'))`, id, orgID).Scan(&ok)
	case DestinationPerson:
		err = s.db.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM users u
			WHERE u.id = $1 AND u.org_id = $2 AND u.deleted_at IS NULL AND COALESCE(u.is_active, true))`, id, orgID).Scan(&ok)
	case DestinationTeam:
		err = s.db.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM teams WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL)`, id, orgID).Scan(&ok)
	}
	if err != nil {
		return fmt.Errorf("check destination: %w", err)
	}
	if !ok {
		return errDestination
	}
	return nil
}

// Create makes a feed, and returns its URL with its token, shown once, and
// the secret its verification needs.
func (s *Service) Create(ctx context.Context, a Actor, in CreateInput) (*Feed, Secrets, error) {
	fields := map[string]string{}
	name, msg := feedName(in.Name)
	if msg != "" {
		fields["name"] = msg
	}
	project := ""
	if in.Project != nil {
		if project, msg = feedProjectInput(*in.Project); msg != "" {
			fields["project"] = msg
		}
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		source = SourceWebhook
	}
	if !slices.Contains(everySource, source) {
		fields["source"] = "A feed receives from a webhook, GitLab, GitHub or Bitbucket."
	}
	dashboard := ""
	if in.DashboardURL != nil {
		if dashboard, msg = dashboardInput(*in.DashboardURL, source); msg != "" {
			fields["dashboardUrl"] = msg
		}
	}
	events := DefaultEventsFor(source)
	if in.Events != nil {
		if events, msg = feedEvents(in.Events); msg != "" {
			fields["events"] = msg
		}
	}
	verify, msg := verifyInput(in.Verify)
	switch {
	case source == SourceGitLab:
		// GitLab sends the webhook's secret token in its own header.
		if in.Verify != nil && verify != gitlabVerify {
			msg = "A GitLab feed always checks the secret token GitLab sends."
		}
		verify = gitlabVerify
	case isConnectedSource(source):
		// Signed by the connection, which internal/integrations checks.
		verify, msg = Verify{Mode: VerifyNone}, ""
	}
	if msg != "" {
		fields["verify"] = msg
	}
	var filters Filters
	if in.Filters != nil {
		if filters, msg = cleanFilters(*in.Filters); msg != "" {
			fields["filters"] = msg
		}
	} else {
		filters, _ = cleanFilters(Filters{})
	}
	dests, msg := destinationsInput(in)
	if msg != "" {
		fields["destination"] = msg
	}
	if len(fields) > 0 {
		return nil, Secrets{}, apperrors.Fields(apperrors.CodeValidation, fields)
	}

	for _, d := range dests {
		if err := s.mayChoose(ctx, a, d.typ, d.target); err != nil {
			return nil, Secrets{}, err
		}
	}
	for _, d := range dests {
		if err := s.checkDestination(ctx, a.OrgID, d.typ, d.target); err != nil {
			return nil, Secrets{}, err
		}
	}
	// A feed to yourself alone is your own: anyone makes one, and manages it.
	personal := len(dests) == 1 && dests[0].typ == DestinationPerson && dests[0].target == a.UserID
	var connectionID, repositoryID *uuid.UUID
	if isConnectedSource(source) {
		var err error
		// A member's own feed reads one repository they can see; any other
		// feed's maker is an admin already, who may choose any or every one.
		var seenBy *uuid.UUID
		if personal && !a.OrgAdmin {
			seenBy = &a.UserID
		}
		if connectionID, repositoryID, err = s.codeSource(ctx, a.OrgID, source, in.RepositoryID, seenBy); err != nil {
			return nil, Secrets{}, err
		}
	}
	var token string
	var tokenHash []byte
	if source == SourceWebhook || source == SourceGitLab {
		token = NewToken()
		tokenHash = HashToken(token)
	}
	secret, headerHash, sealed, err := s.newVerifySecret(verify)
	if err != nil {
		return nil, Secrets{}, err
	}
	filtersJSON, err := json.Marshal(filters)
	if err != nil {
		return nil, Secrets{}, fmt.Errorf("encode filters: %w", err)
	}

	// The feed's own destination columns hold its first destination, so a
	// server still running the code before 0078 keeps working while the
	// next one starts (design-destinations.md, section 2.3).
	first := legacyColumns(dests[0])
	var f *Feed
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if personal {
			if err := s.checkPersonalCap(ctx, tx, a.OrgID, a.UserID); err != nil {
				return err
			}
		}
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO feeds (org_id, name, source, project,
				events, token_hash, token_hint, token_set_at, verify, verify_header, header_value_hash,
				hmac_secret_sealed, created_by, connection_id, repository_id, dashboard_url, filters, personal,
				destination_type, channel_id, user_id, team_id)
			VALUES ($1, $2, $12, $3, $4, $5, $6, CASE WHEN $5::bytea IS NULL THEN NULL ELSE NOW() END,
				$7, $8, $9, $10, $11, $13, $14, $15, $16, $17, $18, $19, $20, $21)
			RETURNING id
		`, a.OrgID, name, project, events, tokenHash, tokenHint(token),
			verify.Mode, verify.Header, headerHash, sealed, nullable(a.UserID), source, connectionID, repositoryID,
			dashboard, filtersJSON, personal, first.typ, first.channel, first.user, first.team).Scan(&id); err != nil {
			return fmt.Errorf("insert feed: %w", err)
		}
		for _, d := range dests {
			if _, err := s.insertDestination(ctx, tx, a, id, d); err != nil {
				return err
			}
		}
		var err error
		if f, err = s.loadFeed(ctx, tx, a.OrgID, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, a, "feed.created", f, nil, f)
	})
	if err != nil {
		return nil, Secrets{}, err
	}
	if err := s.presenter(a).present(ctx, f); err != nil {
		return nil, Secrets{}, err
	}
	out := Secrets{Token: token, Secret: secret}
	if token != "" {
		out.URL = s.hookURL(token)
	}
	return f, out, nil
}

// checkPersonalCap refuses a personal feed past the cap. It holds a lock on
// the person's personal feeds until the transaction ends, so creates at once
// are counted one after another.
func (s *Service) checkPersonalCap(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"feeds-personal:"+userID.String()); err != nil {
		return fmt.Errorf("lock personal feeds: %w", err)
	}
	var n int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM feeds f WHERE f.org_id = $1 AND f.personal
		  AND EXISTS (SELECT 1 FROM feed_destinations d WHERE d.feed_id = f.id AND d.user_id = $2)`,
		orgID, userID).Scan(&n); err != nil {
		return fmt.Errorf("count personal feeds: %w", err)
	}
	if n >= maxPersonalFeeds {
		return apperrors.Field(apperrors.CodeValidation, "destination",
			fmt.Sprintf("You can have up to %d personal feeds. Delete one to make another.", maxPersonalFeeds))
	}
	return nil
}

// Update changes a feed's name, project, events or verification. Changing
// the verification's mode, or its header's name, makes a new secret, which
// is returned once.
func (s *Service) Update(ctx context.Context, a Actor, id uuid.UUID, in UpdateInput) (*Feed, *Secrets, error) {
	old, err := s.managed(ctx, a, id)
	if err != nil {
		return nil, nil, err
	}
	fields := map[string]string{}
	name, project, events, filters := old.Name, old.Project, old.Events, old.Filters
	var msg string
	if in.Filters != nil {
		if filters, msg = cleanFilters(*in.Filters); msg != "" {
			fields["filters"] = msg
		}
	}
	if in.Name != nil {
		if name, msg = feedName(*in.Name); msg != "" {
			fields["name"] = msg
		}
	}
	if in.Project != nil {
		if project, msg = feedProjectInput(*in.Project); msg != "" {
			fields["project"] = msg
		}
	}
	if in.Events != nil {
		if events, msg = feedEvents(in.Events); msg != "" {
			fields["events"] = msg
		}
	}
	verify := old.Verify
	if in.Verify != nil {
		if verify, msg = verifyInput(in.Verify); msg != "" {
			fields["verify"] = msg
		}
		switch {
		case old.Source == SourceGitLab && verify != gitlabVerify:
			fields["verify"] = "A GitLab feed always checks the secret token GitLab sends."
		case old.Source != SourceWebhook && old.Source != SourceGitLab:
			fields["verify"] = "This feed's events are signed by its connection."
		}
	}
	dashboard := old.DashboardURL
	if in.DashboardURL != nil {
		if dashboard, msg = dashboardInput(*in.DashboardURL, old.Source); msg != "" {
			fields["dashboardUrl"] = msg
		}
	}
	if len(fields) > 0 {
		return nil, nil, apperrors.Fields(apperrors.CodeValidation, fields)
	}

	var secrets *Secrets
	headerHash, sealed := old.headerHash, old.hmacSealed
	if verify != old.Verify {
		secret, h, sl, err := s.newVerifySecret(verify)
		if err != nil {
			return nil, nil, err
		}
		headerHash, sealed = h, sl
		if secret != "" {
			secrets = &Secrets{Secret: secret}
		}
	}

	filtersJSON, err := json.Marshal(filters)
	if err != nil {
		return nil, nil, fmt.Errorf("encode filters: %w", err)
	}
	var f *Feed
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE feeds SET name = $3, project = $4, events = $5, verify = $6, verify_header = $7,
				header_value_hash = $8, hmac_secret_sealed = $9, dashboard_url = $10, filters = $11, updated_at = NOW()
			WHERE id = $1 AND org_id = $2
		`, id, a.OrgID, name, project, events, verify.Mode, verify.Header, headerHash, sealed, dashboard, filtersJSON)
		if err != nil {
			return fmt.Errorf("update feed: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return errFeedNotFound
		}
		if f, err = s.loadFeed(ctx, tx, a.OrgID, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, a, "feed.updated", f, old, f)
	})
	if err != nil {
		return nil, nil, err
	}
	if name != old.Name {
		if err := s.chat.RenameFeedInboxes(ctx, id, name); err != nil {
			s.logger.Error().Err(err).Str("feed", id.String()).Msg("renaming feed conversations failed")
		}
	}
	if err := s.presenter(a).present(ctx, f); err != nil {
		return nil, nil, err
	}
	return f, secrets, nil
}

// Delete deletes a feed and its events, and archives every person's
// conversation with it. What it posted stays.
//
// The conversations are archived first: feed_inboxes rows go with the feed,
// so afterwards there would be nothing to find them by. Should the delete
// then fail, the next delivery opens them again.
func (s *Service) Delete(ctx context.Context, a Actor, id uuid.UUID) error {
	old, err := s.managed(ctx, a, id)
	if err != nil {
		return err
	}
	if err := s.chat.ArchiveFeedInboxes(ctx, id); err != nil {
		return fmt.Errorf("archive feed conversations: %w", err)
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM feeds WHERE id = $1 AND org_id = $2`, id, a.OrgID)
		if err != nil {
			return fmt.Errorf("delete feed: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return errFeedNotFound
		}
		return s.audit(ctx, tx, a, "feed.deleted", old, old, nil)
	})
}

// ReplaceToken gives a feed a new token: the old URL stops working at once.
func (s *Service) ReplaceToken(ctx context.Context, a Actor, id uuid.UUID) (*Feed, Secrets, error) {
	old, err := s.managed(ctx, a, id)
	if err != nil {
		return nil, Secrets{}, err
	}
	if !old.hasAddress() {
		return nil, Secrets{}, apperrors.New(apperrors.CodeValidation, "this feed has no address of its own")
	}
	token := NewToken()
	var f *Feed
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			UPDATE feeds SET token_hash = $3, token_hint = $4, token_set_at = NOW(), updated_at = NOW()
			WHERE id = $1 AND org_id = $2
		`, id, a.OrgID, HashToken(token), TokenHint(token)); err != nil {
			return fmt.Errorf("replace token: %w", err)
		}
		var err error
		if f, err = s.loadFeed(ctx, tx, a.OrgID, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, a, "feed.token_replaced", f, old, f)
	})
	if err != nil {
		return nil, Secrets{}, err
	}
	if err := s.presenter(a).present(ctx, f); err != nil {
		return nil, Secrets{}, err
	}
	return f, Secrets{Token: token, URL: s.hookURL(token)}, nil
}

// SendTest queues a test event, delivered like any other and always posted.
func (s *Service) SendTest(ctx context.Context, a Actor, id uuid.UUID) (*EventRecord, error) {
	f, err := s.managed(ctx, a, id)
	if err != nil {
		return nil, err
	}
	card := Card{
		Kind: KindPlain, Source: "test", Event: EventTest, Status: StatusInfo, Title: "Test event",
		Text:       "If you can read this, " + f.Name + " reaches this conversation.",
		Project:    f.Project,
		OccurredAt: time.Now(),
	}
	Normalise(&card)
	receipt, err := s.Enqueue(ctx, f, card, "test:"+uuid.NewString(), true)
	if err != nil {
		return nil, err
	}
	return s.event(ctx, receipt.ID)
}

const eventColumns = `id, received_at, delivered_at, state, attempts, last_error, is_test, card`

func scanEvent(row pgx.Row) (*EventRecord, error) {
	var e EventRecord
	var card []byte
	if err := row.Scan(&e.ID, &e.ReceivedAt, &e.DeliveredAt, &e.State, &e.Attempts, &e.LastError, &e.Test, &card); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(card, &e.Card); err != nil {
		return nil, fmt.Errorf("read card: %w", err)
	}
	return &e, nil
}

func (s *Service) event(ctx context.Context, id uuid.UUID) (*EventRecord, error) {
	e, err := scanEvent(s.db.QueryRow(ctx, `SELECT `+eventColumns+` FROM feed_events WHERE id = $1`, id))
	if err != nil {
		return nil, fmt.Errorf("load event: %w", err)
	}
	events := []EventRecord{*e}
	if err := s.withDeliveries(ctx, events); err != nil {
		return nil, err
	}
	return &events[0], nil
}

// Events is a feed's last events, newest first: limit is 1 to 200, and
// anything else is 50.
func (s *Service) Events(ctx context.Context, a Actor, id uuid.UUID, limit int) ([]EventRecord, error) {
	if _, err := s.managed(ctx, a, id); err != nil {
		return nil, err
	}
	if limit < 1 || limit > maxEventsLimit {
		limit = defEventsLimit
	}
	rows, err := s.db.Query(ctx, `
		SELECT `+eventColumns+` FROM feed_events WHERE feed_id = $1
		ORDER BY received_at DESC, id DESC LIMIT $2`, id, limit)
	if err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	defer rows.Close()
	events := []EventRecord{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		events = append(events, *e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list events: %w", err)
	}
	if err := s.withDeliveries(ctx, events); err != nil {
		return nil, err
	}
	return events, nil
}

// audit records a change in the change's own transaction. Old and new are
// the feed as the API shows it, which carries no token, hash or secret.
func (s *Service) audit(ctx context.Context, tx pgx.Tx, a Actor, action string, f, old, new *Feed) error {
	e := audit.Entry{OrgID: a.OrgID, ActorID: a.UserID, Action: action, ResourceType: "feed", ResourceID: &f.ID}
	if old != nil {
		e.Old = old
	}
	if new != nil {
		e.New = new
	}
	if err := audit.Write(ctx, tx, e); err != nil {
		return fmt.Errorf("audit %s: %w", action, err)
	}
	return nil
}

func (s *Service) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func nullable(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// gitlabVerify is what a GitLab feed checks: the webhook's secret token.
var gitlabVerify = Verify{Mode: VerifyHeader, Header: "X-Gitlab-Token"}

const maxDashboardURL = 500

// dashboardInput is a Tekton Dashboard's address, for a webhook feed.
func dashboardInput(s, source string) (string, string) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return "", ""
	}
	if source != SourceWebhook {
		return "", "Only a webhook feed has a Tekton Dashboard."
	}
	if link(s) == "" || len(s) > maxDashboardURL {
		return "", "The dashboard's address is an http or https URL of up to 500 characters."
	}
	return s, ""
}

// tokenHint is a token's hint, or nothing for a feed with no token.
func tokenHint(token string) string {
	if token == "" {
		return ""
	}
	return TokenHint(token)
}
