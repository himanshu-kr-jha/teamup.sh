package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/health/tally"
	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

type Config struct {
	VAPIDPublicKey  string
	VAPIDPrivateKey string
	VAPIDSubject    string
	// PushServiceHosts are the push services a subscription may point at.
	// Empty means the browsers' own (DefaultPushServiceHosts). A host named
	// here explicitly may be reached over plain HTTP, as a test's fake is.
	PushServiceHosts []string
}

// DefaultPushServiceHosts are where browsers' push services live: Chrome and
// Edge on Android, Firefox, Safari, and Edge on Windows. A leading dot takes
// in every host under it.
var DefaultPushServiceHosts = []string{
	"fcm.googleapis.com", "android.googleapis.com",
	".push.services.mozilla.com",
	"web.push.apple.com",
	".notify.windows.com",
}

// pushEndpointAllowed says whether the server may deliver to endpoint. The
// address comes from the browser, so anybody could otherwise have the server
// send a POST, with every message, to whatever they name: the database, the
// file store, or the cloud's metadata service inside the network.
func (c Config) pushEndpointAllowed(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	hosts, explicit := c.PushServiceHosts, true
	if len(hosts) == 0 {
		hosts, explicit = DefaultPushServiceHosts, false
	}
	for _, h := range hosts {
		h = strings.ToLower(strings.TrimSpace(h))
		match := host == h || (strings.HasPrefix(h, ".") && strings.HasSuffix(host, h))
		if !match {
			continue
		}
		return u.Scheme == "https" || (explicit && u.Scheme == "http")
	}
	return false
}

// Broadcaster delivers a live notification over the existing WebSocket.
type Broadcaster interface {
	BroadcastToUser(userID string, msg *protocol.Message)
}

type Service struct {
	db          *pgxpool.Pool
	redis       *redis.Client
	cfg         Config
	logger      zerolog.Logger
	broadcaster Broadcaster

	stale staleTracker
}

func (s *Service) SetBroadcaster(b Broadcaster) { s.broadcaster = b }

// SetVAPIDKeys lets the keys stored with the organization at setup take
// precedence over the environment. Without this an instance provisioned
// through the wizard has no working keys unless TEAMUP_VAPID_* is also set.
func (s *Service) SetVAPIDKeys(publicKey, privateKey string) {
	if publicKey != "" && privateKey != "" {
		s.cfg.VAPIDPublicKey = publicKey
		s.cfg.VAPIDPrivateKey = privateKey
		// What the push services made of the old keys says nothing about
		// the new ones.
		s.stale.reset()
	}
}

// HasVAPIDKeys reports whether push can actually be signed.
func (s *Service) HasVAPIDKeys() bool {
	return s.cfg.VAPIDPublicKey != "" && s.cfg.VAPIDPrivateKey != ""
}

func (s *Service) VAPIDPublicKey() string { return s.cfg.VAPIDPublicKey }

type PushSubscription struct {
	ID         uuid.UUID
	OrgID      uuid.UUID
	UserID     uuid.UUID
	Endpoint   string
	P256DH     string
	Auth       string
	UserAgent  string
	DeviceName string
	CreatedAt  time.Time
}

type PushPayload struct {
	Title              string                 `json:"title"`
	Body               string                 `json:"body"`
	Icon               string                 `json:"icon,omitempty"`
	Badge              string                 `json:"badge,omitempty"`
	Image              string                 `json:"image,omitempty"`
	Tag                string                 `json:"tag,omitempty"`
	Renotify           bool                   `json:"renotify,omitempty"`
	Silent             bool                   `json:"silent,omitempty"`
	Data               map[string]interface{} `json:"data,omitempty"`
	Actions            []NotificationAction   `json:"actions,omitempty"`
	RequireInteraction bool                   `json:"requireInteraction,omitempty"`
	// How long the push service keeps trying a device that is off, in seconds.
	// Zero is an hour. Said to the push service, not put in the payload.
	TTL int `json:"-"`
	// How hard the push service tries to wake a device: "very-low", "low",
	// "normal" or "high". Empty is high. Said to the push service, not put in
	// the payload.
	Urgency string `json:"-"`
}

// defaultPushTTL is how long a push waits for a device that is off: a message
// an hour old is still worth seeing on the phone it was meant for.
const defaultPushTTL = 3600

type NotificationAction struct {
	Action string `json:"action"`
	Title  string `json:"title"`
	Icon   string `json:"icon,omitempty"`
}

type Notification struct {
	ID         uuid.UUID       `json:"id"`
	OrgID      uuid.UUID       `json:"orgId"`
	UserID     uuid.UUID       `json:"userId"`
	Type       string          `json:"type"`
	Title      string          `json:"title"`
	Body       string          `json:"body"`
	Data       json.RawMessage `json:"data"`
	ReadAt     *time.Time      `json:"readAt,omitempty"`
	ArchivedAt *time.Time      `json:"archivedAt,omitempty"`
	CreatedAt  time.Time       `json:"createdAt"`
}

func NewService(db *pgxpool.Pool, redis *redis.Client, cfg Config) *Service {
	return &Service{
		db:    db,
		redis: redis,
		cfg:   cfg,
	}
}

// SetLogger wires real logging. Left at the zero value every diagnostic in
// this package was written to a nil writer and silently discarded — including
// the fail-closed paths that swallow an error and deny access.
func (s *Service) SetLogger(l zerolog.Logger) {
	s.logger = l.With().Str("component", "notifications").Logger()
}

// SaveSubscription stores a device's push endpoint. Re-subscribing from the
// same device updates the existing row rather than accumulating duplicates —
// browsers rotate keys and would otherwise leave dead endpoints behind.
func (s *Service) SaveSubscription(ctx context.Context, userID, orgID string, sub *PushSubscription) error {
	uid, err := uuid.Parse(userID)
	if err != nil {
		return apperrors.New(apperrors.CodeBadRequest, "invalid user")
	}
	oid, err := uuid.Parse(orgID)
	if err != nil {
		return apperrors.New(apperrors.CodeBadRequest, "invalid organization")
	}
	if !s.cfg.pushEndpointAllowed(sub.Endpoint) {
		return apperrors.New(apperrors.CodeValidation, "that is not a browser push service")
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO push_subscriptions (id, org_id, user_id, endpoint, p256dh, auth, user_agent, device_name, last_used_at, created_at)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, ''), NOW(), NOW())
		ON CONFLICT (user_id, endpoint) DO UPDATE
		SET p256dh = EXCLUDED.p256dh, auth = EXCLUDED.auth,
		    device_name = EXCLUDED.device_name, last_used_at = NOW()
	`, oid, uid, sub.Endpoint, sub.P256DH, sub.Auth, sub.UserAgent, sub.DeviceName)
	if err != nil {
		return fmt.Errorf("save push subscription: %w", err)
	}
	return nil
}

// DeleteSubscriptionByEndpoint unsubscribes one device.
func (s *Service) DeleteSubscriptionByEndpoint(ctx context.Context, userID, endpoint string) error {
	uid, err := uuid.Parse(userID)
	if err != nil {
		return apperrors.New(apperrors.CodeBadRequest, "invalid user")
	}
	_, err = s.db.Exec(ctx,
		`DELETE FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2`, uid, endpoint)
	if err != nil {
		return fmt.Errorf("delete push subscription: %w", err)
	}
	return nil
}

// SendToUser pushes to every device a person has registered in the given
// organization. Somebody else's organization is not asked about.
func (s *Service) SendToUser(ctx context.Context, orgID, userID string, payload PushPayload) error {
	if !s.HasVAPIDKeys() {
		return nil // push not configured; in-app notification still stands
	}
	subs, err := s.getSubscriptions(ctx, orgID, userID)
	if err != nil {
		return err
	}

	// Bounded and synchronous with respect to the caller's context: the old
	// unbounded `go` per subscription leaked goroutines whenever the push
	// service hung, with no way to cancel them.
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, sub := range subs {
		wg.Add(1)
		sem <- struct{}{}
		go func(sub PushSubscription) {
			defer wg.Done()
			defer func() { <-sem }()
			s.sendToSubscription(ctx, sub, payload)
		}(sub)
	}
	wg.Wait()
	return nil
}

// pushClient is the one HTTP client every push goes through.
//
// A client was built per push. That is not as costly as it looks — a client
// with no Transport uses http.DefaultTransport, which is shared and does pool
// connections — but DefaultTransport keeps only two idle connections per host,
// and the fan-out below sends to one host (a browser vendor's push service)
// many at a time. Everything past the second finishes, finds the idle pool
// full, and has its connection closed, so the next burst pays for the
// handshakes again. Sixty devices at three messages a second is enough to make
// that the dominant cost of sending a message.
//
// One client with a transport sized for the fan-out keeps the connections
// between bursts instead.
var pushClient = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        128,
		MaxIdleConnsPerHost: pushFanOut,
		// No more connections to one push service than pushes in flight. Without
		// it a push that started as another finished opened a new connection
		// before the finished one was back in the pool, a few per burst on a
		// busy machine; with it, it waits the moment for the free one.
		MaxConnsPerHost:       pushFanOut,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
}

func (s *Service) sendToSubscription(ctx context.Context, sub PushSubscription, payload PushPayload) {
	// One saved before push services were checked is not sent to either.
	if !s.cfg.pushEndpointAllowed(sub.Endpoint) {
		s.logger.Warn().Str("endpoint", endpointForLog(sub.Endpoint)).Msg("push subscription is not a browser push service; skipped")
		return
	}
	pushSub := &webpush.Subscription{
		Endpoint: sub.Endpoint,
		Keys: webpush.Keys{
			P256dh: sub.P256DH,
			Auth:   sub.Auth,
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		s.logger.Error().Err(err).Msg("encode push payload")
		return
	}

	ttl := payload.TTL
	if ttl <= 0 {
		ttl = defaultPushTTL
	}
	// High unless said otherwise. Every push here puts something on the screen
	// that a person is waiting for, and an Android phone asleep in a pocket
	// holds back anything less until it next wakes up on its own, which can be
	// many minutes: a call that arrives then has long been missed.
	urgency := webpush.UrgencyHigh
	if payload.Urgency != "" {
		urgency = webpush.Urgency(payload.Urgency)
	}

	resp, err := webpush.SendNotification(body, pushSub, &webpush.Options{
		VAPIDPublicKey:  s.cfg.VAPIDPublicKey,
		VAPIDPrivateKey: s.cfg.VAPIDPrivateKey,
		Subscriber:      webpushSubscriber(s.cfg.VAPIDSubject),
		TTL:             ttl,
		Urgency:         urgency,
		HTTPClient:      pushClient,
	})
	if err != nil {
		// net/http's error quotes the whole URL, and with it the device's
		// address; the cause alone says what went wrong.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		s.logger.Warn().Err(err).Str("endpoint", endpointForLog(sub.Endpoint)).Msg("push delivery failed")
		tally.Count(ctx, s.db, sub.OrgID, tally.Push)
		return
	}
	// The body has to be drained and closed or every push leaks a connection.
	defer func() { _ = resp.Body.Close() }() // nothing to recover if closing fails
	reason := readReason(resp.Body)
	_, _ = io.Copy(io.Discard, resp.Body)

	host := pushHost(sub.Endpoint)
	switch {
	case resp.StatusCode < 300:
		s.stale.accepted(host, sub.ID)

	// A dead endpoint answers 404/410 with no error, so checking only err
	// meant expired subscriptions were never pruned.
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		s.stale.forget(sub.ID)
		if err := s.deleteSubscription(ctx, sub.ID); err != nil {
			s.logger.Warn().Err(err).Msg("could not prune expired push subscription")
		}

	// Anything else that is not accepted is a push that never arrives. The
	// push service says why in the body: Apple as {"reason": ...}, FCM and
	// Mozilla as text.
	default:
		tally.Count(ctx, s.db, sub.OrgID, tally.Push)
		s.logger.Warn().
			Int("status", resp.StatusCode).
			Str("push_host", host).
			Str("endpoint", endpointForLog(sub.Endpoint)).
			Str("reason", reason).
			Msg("push refused by the push service")

		if resp.StatusCode == http.StatusForbidden && keyMismatchRefusal(sub.Endpoint, reason) &&
			s.stale.refused(host, sub.ID) {
			s.stale.forget(sub.ID)
			if err := s.deleteSubscription(ctx, sub.ID); err != nil {
				s.logger.Warn().Err(err).Msg("could not remove a push subscription made with another key")
				return
			}
			s.logger.Info().
				Str("push_host", host).
				Str("endpoint", endpointForLog(sub.Endpoint)).
				Str("user_id", sub.UserID.String()).
				Msg("push subscription removed: its push service refuses it every time while taking pushes signed with the same key for other devices, so it was made with an earlier key; the browser subscribes again with the current key when the app next opens")
		}
	}
}

// webpushSubscriber is the subject as webpush-go wants it. It writes "mailto:"
// in front of anything that does not start with "https:", so a subject already
// written as mailto:someone went out as mailto:mailto:someone, which Apple's
// push service refuses as a bad JWT.
func webpushSubscriber(subject string) string {
	return strings.TrimPrefix(strings.TrimSpace(subject), "mailto:")
}

// maxReasonBytes is how much of a refusal's body is kept for the log: enough
// for any push service's explanation, not a page of HTML.
const maxReasonBytes = 512

func readReason(body io.Reader) string {
	raw, _ := io.ReadAll(io.LimitReader(body, maxReasonBytes))
	return strings.TrimSpace(strings.ToValidUTF8(string(raw), "?"))
}

// pushHost is the host (and port, if any) of a push endpoint.
func pushHost(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

// endpointForLog is enough of an endpoint to tell devices apart in a log
// without writing down the device's address: the endpoint is a bearer
// capability, and anybody holding it (and the keys) can push to that device.
func endpointForLog(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "(unparseable endpoint)"
	}
	path := u.EscapedPath()
	const keep = 12
	if len(path) > keep {
		path = path[:keep] + "..."
	}
	return strings.ToLower(u.Host) + path
}

// keyMismatchRefusal says whether a 403 can mean "this subscription was made
// with another key", the one refusal that is about the device rather than us.
// FCM and Mozilla answer that way when the VAPID key differs from the one the
// browser subscribed with. Apple's 403 is BadJwtToken, about the JWT we signed
// (its subject, its expiry), which a new subscription would not cure.
func keyMismatchRefusal(endpoint, reason string) bool {
	if strings.Contains(reason, "BadJwtToken") || strings.Contains(reason, "ExpiredJwtToken") {
		return false
	}
	host := pushHost(endpoint)
	return host != "web.push.apple.com" && !strings.HasSuffix(host, ".push.apple.com")
}

// staleKeyStrikes is how many 403s in a row, with nothing accepted between,
// a subscription gets before it is removed.
const staleKeyStrikes = 3

// staleTracker decides when a subscription refused with 403 is to be
// forgotten. A subscription the browser made with an earlier VAPID key is
// refused every time and never recovers, and production carried several,
// each logging a warning on every message. But a 403 is also what a push
// service says when the fault is ours (a key or subject it will not take), and
// then every subscription on it is refused at once: removing on refusal alone
// would wipe out every working device.
//
// So a subscription goes only when
//   - its push service has refused it staleKeyStrikes times in a row, with no
//     push to it accepted between (a server error neither counts nor resets),
//     and
//   - the same push service has, since these keys were set, accepted a push
//     signed with them for some other device: proof that the keys and subject
//     are fine there and the fault is this one subscription's.
//
// It is kept in memory. A restart starts every count again, which only delays
// a removal; there is one server process per deployment, and losing a count is
// always the safe direction.
type staleTracker struct {
	mu        sync.Mutex
	strikes   map[uuid.UUID]int
	accepting map[string]bool
}

func (t *staleTracker) accepted(host string, id uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.accepting == nil {
		t.accepting = map[string]bool{}
	}
	t.accepting[host] = true
	delete(t.strikes, id)
}

// refused counts one more refusal and says whether the subscription should go.
func (t *staleTracker) refused(host string, id uuid.UUID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.strikes == nil {
		t.strikes = map[uuid.UUID]int{}
	}
	t.strikes[id]++
	return t.strikes[id] >= staleKeyStrikes && t.accepting[host]
}

func (t *staleTracker) forget(id uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.strikes, id)
}

func (t *staleTracker) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.strikes = nil
	t.accepting = nil
}

func (s *Service) getSubscriptions(ctx context.Context, orgID, userID string) ([]PushSubscription, error) {
	uid, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.New(apperrors.CodeBadRequest, "invalid user")
	}
	oid, err := uuid.Parse(orgID)
	if err != nil {
		return nil, apperrors.New(apperrors.CodeBadRequest, "invalid organization")
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, org_id, user_id, endpoint, p256dh, auth,
		       COALESCE(user_agent, ''), COALESCE(device_name, ''), created_at
		FROM push_subscriptions WHERE user_id = $1 AND org_id = $2
	`, uid, oid)
	if err != nil {
		return nil, fmt.Errorf("list push subscriptions: %w", err)
	}
	defer rows.Close()

	subs := []PushSubscription{}
	for rows.Next() {
		var p PushSubscription
		if err := rows.Scan(&p.ID, &p.OrgID, &p.UserID, &p.Endpoint, &p.P256DH, &p.Auth,
			&p.UserAgent, &p.DeviceName, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan push subscription: %w", err)
		}
		subs = append(subs, p)
	}
	return subs, rows.Err()
}

// subscriptionsFor loads the push subscriptions of several people in one
// statement.
//
// One query per recipient was a round trip per person before a single push had
// been sent — sixty of them for one message in a busy channel, all the same
// statement with a different id, all competing for the same connection pool as
// the traffic that people are waiting on.
func (s *Service) subscriptionsFor(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID][]PushSubscription, error) {
	byUser := map[uuid.UUID][]PushSubscription{}
	if len(userIDs) == 0 {
		return byUser, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, org_id, user_id, endpoint, p256dh, auth,
		       COALESCE(user_agent, ''), COALESCE(device_name, ''), created_at
		FROM push_subscriptions WHERE user_id = ANY($1)
	`, userIDs)
	if err != nil {
		return nil, fmt.Errorf("list push subscriptions: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var p PushSubscription
		if err := rows.Scan(&p.ID, &p.OrgID, &p.UserID, &p.Endpoint, &p.P256DH, &p.Auth,
			&p.UserAgent, &p.DeviceName, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan push subscription: %w", err)
		}
		byUser[p.UserID] = append(byUser[p.UserID], p)
	}
	return byUser, rows.Err()
}

func (s *Service) deleteSubscription(ctx context.Context, id uuid.UUID) error {
	if _, err := s.db.Exec(ctx, `DELETE FROM push_subscriptions WHERE id = $1`, id); err != nil {
		return fmt.Errorf("delete push subscription: %w", err)
	}
	return nil
}

// CreateNotification stores the notification and pushes it live over the
// existing WebSocket, so the bell updates without a refresh.
func (s *Service) CreateNotification(ctx context.Context, notif *Notification) error {
	if notif.ID == uuid.Nil {
		notif.ID = uuid.New()
	}
	notif.Title = fitTitle(notif.Title)
	if len(notif.Data) == 0 {
		notif.Data = json.RawMessage(`{}`)
	}
	err := s.db.QueryRow(ctx, `
		INSERT INTO notifications (id, org_id, user_id, type, title, body, data, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		RETURNING created_at
	`, notif.ID, notif.OrgID, notif.UserID, notif.Type, notif.Title, notif.Body, notif.Data).
		Scan(&notif.CreatedAt)
	if err != nil {
		return fmt.Errorf("create notification: %w", err)
	}

	if s.broadcaster != nil {
		s.broadcaster.BroadcastToUser(notif.UserID.String(), protocol.NewMessage(
			protocol.TypeNotificationNew, map[string]any{
				"id": notif.ID.String(), "type": notif.Type,
				"title": notif.Title, "body": notif.Body,
				"data": notif.Data, "createdAt": notif.CreatedAt,
			}))
	}
	return nil
}

// maxTitleRunes is the size of notifications.title. Titles are built from things
// people named, which can be longer: a task or a meeting may be 500 characters.
const maxTitleRunes = 255

// fitTitle shortens a title that would not fit. Over-long, the insert fails, and
// the person is told nothing at all about the thing they most needed to hear of.
func fitTitle(title string) string {
	runes := []rune(title)
	if len(runes) <= maxTitleRunes {
		return title
	}
	return string(runes[:maxTitleRunes-1]) + "\u2026"
}

// Notify is the convenience entry point used by the features that raise
// notifications: it records the in-app item and fans out a web push.
// NotifyMany raises the same notification for a set of people in one
// statement. An announcement reaches everybody in the organization, so doing it
// one insert at a time cost a round trip per person.
func (s *Service) NotifyMany(ctx context.Context, orgID uuid.UUID, userIDs []uuid.UUID, kind, title, body string, data map[string]any) error {
	if len(userIDs) == 0 {
		return nil
	}
	title = fitTitle(title)
	raw, err := json.Marshal(data)
	if err != nil {
		raw = []byte(`{}`)
	}
	if _, err := s.db.Exec(ctx, `
		INSERT INTO notifications (id, org_id, user_id, type, title, body, data, created_at)
		SELECT gen_random_uuid(), $1, recipient, $2, $3, $4, $5, NOW()
		FROM UNNEST($6::uuid[]) AS recipient
	`, orgID, kind, title, body, raw, userIDs); err != nil {
		return fmt.Errorf("create notifications: %w", err)
	}

	// Push is best effort and slow enough that it must not hold up the post.
	go func() {
		pushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
		defer cancel()
		s.deliverToUsers(pushCtx, userIDs, PushPayload{
			Title: title, Body: body, Tag: kind, Data: data,
		})
	}()
	return nil
}

// PushToUsers delivers to devices without recording anything in the bell.
//
// For the things that happen constantly — every message in every channel — an
// item per person per message would bury the notifications list under exactly
// the traffic the list exists to summarise. The conversation is already the
// record; this is only the tap on the shoulder.
//
// Best effort and detached: delivery takes seconds per device and must never
// hold up the thing that caused it.
func (s *Service) PushToUsers(ctx context.Context, userIDs []uuid.UUID, push protocol.Push) {
	if !s.HasVAPIDKeys() || len(userIDs) == 0 {
		return
	}
	payload := payloadOf(push)
	pushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	go func() {
		defer cancel()
		s.pushToUsers(pushCtx, userIDs, payload)
	}()
}

// DeliverToUsers is PushToUsers waited on: it returns once every device has
// been sent the push, for a caller that must not send the next thing before
// this one has arrived (a call's ringing, then its "Call ended").
func (s *Service) DeliverToUsers(ctx context.Context, userIDs []uuid.UUID, push protocol.Push) {
	s.deliverToUsers(ctx, userIDs, payloadOf(push))
}

func payloadOf(push protocol.Push) PushPayload {
	return PushPayload{
		Title:              push.Title,
		Body:               push.Body,
		Tag:                push.Tag,
		Renotify:           push.Renotify,
		Data:               push.Data,
		RequireInteraction: push.RequireInteraction,
		TTL:                push.TTL,
		Urgency:            push.Urgency,
	}
}

// pushFanOut bounds how many pushes are in flight at once. High enough that a
// channel's worth of devices goes out in a couple of waves rather than one at a
// time, low enough not to open an unbounded number of sockets to a push service
// that will rate-limit us for it.
const pushFanOut = 32

// pushToUsers is PushToUsers with the goroutine taken off, so it can be waited
// on — by a test, and by anything that needs delivery finished before it moves.
//
// Every device is reached, including those of somebody who has TeamUp open
// somewhere. People with a live socket used to be skipped on the grounds that
// the open page raises its own notification, but a socket is a person's, not a
// device's: a laptop left open on a desk silenced the phone in their pocket,
// and a phone app put in the background keeps its socket for minutes after it
// has stopped being able to show anything. Whether this device needs telling
// is for this device to decide, and its service worker does: it stays quiet
// when TeamUp is in front of the person, and the page in turn leaves to the
// push what the push will show (useDesktopNotifications).
func (s *Service) pushToUsers(ctx context.Context, userIDs []uuid.UUID, payload PushPayload) {
	s.deliverToUsers(ctx, userIDs, payload)
}

// deliverToUsers sends one payload to every device of every person named, with
// one subscription query for all of them and a bounded number of deliveries in
// flight.
func (s *Service) deliverToUsers(ctx context.Context, userIDs []uuid.UUID, payload PushPayload) {
	if !s.HasVAPIDKeys() || len(userIDs) == 0 {
		return
	}
	byUser, err := s.subscriptionsFor(ctx, userIDs)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not read push subscriptions")
		return
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, pushFanOut)
	for _, subs := range byUser {
		for _, sub := range subs {
			wg.Add(1)
			sem <- struct{}{}
			go func(sub PushSubscription) {
				defer wg.Done()
				defer func() { <-sem }()
				s.sendToSubscription(ctx, sub, payload)
			}(sub)
		}
	}
	wg.Wait()
}

func (s *Service) Notify(ctx context.Context, orgID, userID uuid.UUID, kind, title, body string, data map[string]any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		raw = []byte(`{}`)
	}
	notif := &Notification{
		OrgID: orgID, UserID: userID, Type: kind,
		Title: title, Body: body, Data: raw,
	}
	if err := s.CreateNotification(ctx, notif); err != nil {
		return err
	}
	// Push is best effort and must not hold up the action that triggered it:
	// delivery can take seconds per device. Detached from the request context
	// so cancelling the HTTP request does not cancel delivery.
	go func() {
		pushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if err := s.SendToUser(pushCtx, orgID.String(), userID.String(), PushPayload{
			Title: title, Body: body, Tag: kind, Data: data,
		}); err != nil {
			s.logger.Warn().Err(err).Str("user", userID.String()).Msg("web push delivery failed")
		}
	}()
	return nil
}

func (s *Service) ListNotifications(ctx context.Context, userID string, unreadOnly bool, limit int) ([]Notification, error) {
	uid, err := uuid.Parse(userID)
	if err != nil {
		return nil, apperrors.New(apperrors.CodeBadRequest, "invalid user")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, org_id, user_id, type, title, body, COALESCE(data, '{}'::jsonb),
		       read_at, archived_at, created_at
		FROM notifications
		WHERE user_id = $1 AND archived_at IS NULL AND ($2 = false OR read_at IS NULL)
		ORDER BY created_at DESC LIMIT $3
	`, uid, unreadOnly, limit)
	if err != nil {
		return nil, fmt.Errorf("list notifications: %w", err)
	}
	defer rows.Close()

	items := []Notification{}
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.OrgID, &n.UserID, &n.Type, &n.Title, &n.Body,
			&n.Data, &n.ReadAt, &n.ArchivedAt, &n.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan notification: %w", err)
		}
		items = append(items, n)
	}
	return items, rows.Err()
}

func (s *Service) UnreadCount(ctx context.Context, userID uuid.UUID) (int, error) {
	var count int
	err := s.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM notifications
		WHERE user_id = $1 AND read_at IS NULL AND archived_at IS NULL
	`, userID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count unread: %w", err)
	}
	return count, nil
}

// MarkRead is scoped to the recipient: a notification id must not be
// actionable by anyone else.
func (s *Service) MarkRead(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx,
		`UPDATE notifications SET read_at = NOW() WHERE id = $1 AND user_id = $2 AND read_at IS NULL`,
		id, userID)
	if err != nil {
		return fmt.Errorf("mark read: %w", err)
	}
	if tag.RowsAffected() > 0 {
		s.announceRead(userID)
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := s.db.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM notifications WHERE id = $1 AND user_id = $2)`,
			id, userID).Scan(&exists); err != nil {
			return fmt.Errorf("verify notification: %w", err)
		}
		if !exists {
			return apperrors.ErrNotFound
		}
	}
	return nil
}

func (s *Service) MarkAllRead(ctx context.Context, userID uuid.UUID) error {
	tag, err := s.db.Exec(ctx,
		`UPDATE notifications SET read_at = NOW() WHERE user_id = $1 AND read_at IS NULL`, userID)
	if err != nil {
		return fmt.Errorf("mark all read: %w", err)
	}
	if tag.RowsAffected() > 0 {
		s.announceRead(userID)
	}
	return nil
}

// UnreadTask is what somebody has not yet read about one task: enough for the
// board to say on the card what happened ("Pat commented", "Status: In review")
// rather than only that something did.
type UnreadTask struct {
	TaskID string `json:"taskId"`
	// Count is how many unread notifications there are about it.
	Count int `json:"count"`
	// Type is the latest one's kind: task.comment, task.updated, task.mention...
	Type string `json:"type"`
	// ActorName is who did the latest thing, when the notification said so.
	// Notifications raised before it was recorded have none.
	ActorName string `json:"actorName,omitempty"`
	// Status is the status the latest change of status moved it to.
	Status string `json:"status,omitempty"`
	// Fields are every field the unread changes touched (status, dueDate...).
	Fields []string `json:"fields"`
	// LatestAt is when the latest arrived; Since is when the earliest did, the
	// moment the task page draws its "new since you last looked" line at.
	LatestAt time.Time `json:"latestAt"`
	Since    time.Time `json:"since"`
}

// UnreadTaskSummaries is every task this person has a notification about and
// has not read, newest news first. A task since deleted is left out: the
// number on Tasks must count only tasks there are to find.
func (s *Service) UnreadTaskSummaries(ctx context.Context, userID uuid.UUID) ([]UnreadTask, error) {
	// The task id is cast only when it looks like one, so a malformed value in
	// somebody's data cannot fail the whole list; the cast keeps the join on
	// the tasks' primary key.
	rows, err := s.db.Query(ctx, `
		SELECT n.data->>'taskId', COUNT(*),
		       (ARRAY_AGG(n.type ORDER BY n.created_at DESC, n.id DESC))[1],
		       COALESCE((ARRAY_AGG(n.data->>'actorName' ORDER BY n.created_at DESC, n.id DESC))[1], ''),
		       COALESCE((ARRAY_AGG(n.data->>'status' ORDER BY n.created_at DESC, n.id DESC)
		                 FILTER (WHERE n.data ? 'status'))[1], ''),
		       COALESCE(jsonb_agg(n.data->'fields') FILTER (WHERE jsonb_typeof(n.data->'fields') = 'array'), '[]'::jsonb),
		       MAX(n.created_at), MIN(n.created_at)
		FROM notifications n
		JOIN tasks t ON t.id = CASE WHEN n.data->>'taskId' ~ '^[0-9a-fA-F-]{36}$' THEN (n.data->>'taskId')::uuid END
		             AND t.org_id = n.org_id AND t.deleted_at IS NULL
		WHERE n.user_id = $1 AND n.read_at IS NULL AND n.archived_at IS NULL AND n.data->>'taskId' <> ''
		GROUP BY n.data->>'taskId'
		ORDER BY MAX(n.created_at) DESC, n.data->>'taskId'
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("unread tasks: %w", err)
	}
	defer rows.Close()
	out := []UnreadTask{}
	for rows.Next() {
		var u UnreadTask
		var fields [][]string
		if err := rows.Scan(&u.TaskID, &u.Count, &u.Type, &u.ActorName, &u.Status, &fields, &u.LatestAt, &u.Since); err != nil {
			return nil, fmt.Errorf("scan unread task: %w", err)
		}
		u.Fields = unionOf(fields)
		out = append(out, u)
	}
	return out, rows.Err()
}

// unionOf is every field named once, in the order first named.
func unionOf(lists [][]string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, list := range lists {
		for _, f := range list {
			if f != "" && !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	return out
}

// UnreadTasks is which tasks have a notification this person has not read,
// so the app can mark them wherever they are listed.
func (s *Service) UnreadTasks(ctx context.Context, userID uuid.UUID) ([]string, error) {
	tasks, err := s.UnreadTaskSummaries(ctx, userID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.TaskID
	}
	return ids, nil
}

// MarkTaskRead marks everything this person was told about one task as read:
// opening the task is reading it.
func (s *Service) MarkTaskRead(ctx context.Context, userID, taskID uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE notifications SET read_at = NOW()
		WHERE user_id = $1 AND read_at IS NULL AND data->>'taskId' = $2
	`, userID, taskID.String())
	if err != nil {
		return fmt.Errorf("mark task read: %w", err)
	}
	if tag.RowsAffected() > 0 {
		s.announceRead(userID)
	}
	return nil
}

// announceRead lets this person's other tabs and devices take the badges down.
func (s *Service) announceRead(userID uuid.UUID) {
	if s.broadcaster != nil {
		s.broadcaster.BroadcastToUser(userID.String(), protocol.NewMessage(protocol.TypeNotificationRead, map[string]any{}))
	}
}

func (s *Service) Archive(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx,
		`UPDATE notifications SET archived_at = NOW() WHERE id = $1 AND user_id = $2 AND archived_at IS NULL`,
		id, userID)
	if err != nil {
		return fmt.Errorf("archive notification: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperrors.ErrNotFound
	}
	return nil
}
