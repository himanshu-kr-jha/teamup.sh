package feeds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/ratelimit"
)

// MaxHookBody is the largest event a hook takes.
const MaxHookBody = 2 << 20

// Receiving's refusals, as the hook answers them.
var (
	// ErrUnknownToken: no feed has this token, it was replaced, or it is not a token. 404.
	ErrUnknownToken = errors.New("no feed has this address")
	// ErrUnverified: the required header or signature is missing or wrong. 401.
	ErrUnverified = errors.New("this feed needs its header or signature")
	// ErrTooLarge: a body over MaxHookBody. 413.
	ErrTooLarge = errors.New("an event can be at most 2 MB")
)

// TooManyError is the feed's own rate limit. 429, with Retry-After.
type TooManyError struct {
	Wait time.Duration
}

func (e *TooManyError) Error() string {
	return "this feed is sending too many events; try again later"
}

// A feed's own limits, whatever address its events come from.
var (
	feedMinute = ratelimit.Limit{N: 300, Per: time.Minute}
	feedHour   = ratelimit.Limit{N: 6000, Per: time.Hour}
)

// Incoming is one request to a feed's hook.
type Incoming struct {
	Header http.Header
	Body   []byte
}

// Receipt is what became of an event.
type Receipt struct {
	ID        uuid.UUID
	State     string // "pending" or "skipped", or the stored state of a duplicate
	Duplicate bool
}

// Receive takes one request to a feed's hook, end to end until it is queued.
func (s *Service) Receive(ctx context.Context, token string, in Incoming) (Receipt, error) {
	if len(in.Body) > MaxHookBody {
		return Receipt{}, ErrTooLarge
	}
	if !LooksLikeToken(token) {
		return Receipt{}, ErrUnknownToken
	}
	f, err := s.scanFeed(s.db.QueryRow(ctx, `SELECT `+feedColumns+feedFrom+`
		WHERE f.token_hash = $1 AND f.source IN ('webhook', 'gitlab')`, HashToken(token)))
	if errors.Is(err, pgx.ErrNoRows) {
		return Receipt{}, ErrUnknownToken
	}
	if err != nil {
		return Receipt{}, fmt.Errorf("find feed: %w", err)
	}
	// Verified first, then counted: a request that fails the feed's header or
	// signature never uses up its limit, so somebody holding only a leaked URL
	// cannot keep the real, signed sender out. The route's limit per address
	// bounds what checking them costs.
	if err := s.verify(f, in); err != nil {
		return Receipt{}, err
	}
	if s.limiter != nil {
		for _, l := range []struct {
			name  string
			limit ratelimit.Limit
		}{{"feed-minute", feedMinute}, {"feed-hour", feedHour}} {
			if ok, wait := s.limiter.Allow(ctx, l.name, f.ID.String(), l.limit); !ok {
				return Receipt{}, &TooManyError{Wait: wait}
			}
		}
	}
	card, deliveryID, err := Read(in.Header, in.Body, f)
	if err != nil {
		return Receipt{}, err
	}
	return s.Enqueue(ctx, f, card, deliveryID, false)
}

// verify checks what the feed asks a request to carry besides its token.
func (s *Service) verify(f *Feed, in Incoming) error {
	switch f.Verify.Mode {
	case VerifyHeader:
		if !CheckHeader(in.Header, f.Verify.Header, f.headerHash) {
			return ErrUnverified
		}
	case VerifyHMAC:
		key, err := s.signingKey(f)
		if err != nil {
			s.logger.Error().Err(err).Str("feed", f.ID.String()).Msg("a signed feed's key cannot be opened")
			return ErrUnverified
		}
		if !CheckSignature(in.Header, in.Body, key) {
			return ErrUnverified
		}
	}
	return nil
}

// Enqueue stores one normalised event for a feed, and its delivery to each
// of the feed's destinations. Receive ends here, and so do GitHub's and
// Bitbucket's events. The feed's events and filters choose it for every
// destination; a destination's own filters may then leave it out there.
func (s *Service) Enqueue(ctx context.Context, f *Feed, card Card, deliveryID string, test bool) (Receipt, error) {
	state := StatePending
	if !test && (!Chooses(f.Events, card.Event) || !f.Filters.Allows(card)) {
		state = StateSkipped
	}
	raw, err := json.Marshal(card)
	if err != nil {
		return Receipt{}, fmt.Errorf("encode card: %w", err)
	}
	r := Receipt{State: state}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO feed_events (org_id, feed_id, delivery_id, event_name, card, state, is_test)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (feed_id, delivery_id) DO NOTHING
			RETURNING id
		`, f.OrgID, f.ID, deliveryID, card.Event, raw, state, test).Scan(&r.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			r.Duplicate = true
			if err := tx.QueryRow(ctx, `
				SELECT id, state FROM feed_events WHERE feed_id = $1 AND delivery_id = $2
			`, f.ID, deliveryID).Scan(&r.ID, &r.State); err != nil {
				return fmt.Errorf("find the first delivery: %w", err)
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("queue event: %w", err)
		}
		if state != StatePending {
			return nil
		}
		r.State, err = queueDeliveries(ctx, tx, f.ID, r.ID, card, test)
		return err
	})
	if err != nil {
		return Receipt{}, err
	}
	if !r.Duplicate && r.State == StatePending {
		if _, err := s.db.Exec(ctx, `UPDATE feeds SET last_event_at = NOW() WHERE id = $1`, f.ID); err != nil {
			s.logger.Warn().Err(err).Str("feed", f.ID.String()).Msg("recording a feed's last event failed")
		}
		s.Kick()
	}
	return r, nil
}

// queueDeliveries makes an event's delivery to each of its feed's
// destinations, each left out where that destination's own filters leave it
// out (a test event never is), and sums them up on the event.
func queueDeliveries(ctx context.Context, tx pgx.Tx, feedID, eventID uuid.UUID, card Card, test bool) (string, error) {
	rows, err := tx.Query(ctx, `SELECT id, filters FROM feed_destinations WHERE feed_id = $1 ORDER BY created_at, id`, feedID)
	if err != nil {
		return "", fmt.Errorf("read destinations: %w", err)
	}
	type dest struct {
		id      uuid.UUID
		filters Filters
	}
	var dests []dest
	for rows.Next() {
		var d dest
		var filters []byte
		if err := rows.Scan(&d.id, &filters); err != nil {
			rows.Close()
			return "", fmt.Errorf("scan destination: %w", err)
		}
		if err := json.Unmarshal(filters, &d.filters); err != nil {
			rows.Close()
			return "", fmt.Errorf("read destination filters: %w", err)
		}
		dests = append(dests, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("read destinations: %w", err)
	}
	if len(dests) == 0 {
		if _, err := tx.Exec(ctx, `UPDATE feed_events SET state = 'failed', last_error = $2 WHERE id = $1`,
			eventID, "the feed has no destination"); err != nil {
			return "", fmt.Errorf("fail event: %w", err)
		}
		return StateFailed, nil
	}
	for _, d := range dests {
		st, reason := StatePending, ""
		if !test && !d.filters.Allows(card) {
			st, reason = StateSkipped, errLeftOut
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO feed_deliveries (event_id, destination_id, feed_id, state, last_error, received_at)
			SELECT $1, $2, $3, $4, $5, received_at FROM feed_events WHERE id = $1
			ON CONFLICT DO NOTHING
		`, eventID, d.id, feedID, st, reason); err != nil {
			return "", fmt.Errorf("queue delivery: %w", err)
		}
	}
	return settle(ctx, tx, eventID)
}

// reconcile mends what a server still running the code before 0078 leaves
// while the next one starts: a feed it made has its one destination only in
// the feed's own columns, and an event it took has no deliveries. Both are
// given theirs here, so no feed goes without its destination and no event
// waits for ever. Doing it again does nothing.
func (s *Service) reconcile(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `
		INSERT INTO feed_destinations (org_id, feed_id, type, channel_id, user_id, team_id, created_by, created_at)
		SELECT f.org_id, f.id, f.destination_type, f.channel_id, f.user_id, f.team_id, f.created_by, f.created_at
		FROM feeds f
		WHERE f.destination_type IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM feed_destinations d WHERE d.feed_id = f.id)
		ON CONFLICT DO NOTHING`); err != nil {
		return fmt.Errorf("give feeds their destination: %w", err)
	}
	rows, err := s.db.Query(ctx, `
		SELECT e.id, e.feed_id, e.card, e.is_test FROM feed_events e
		WHERE e.state = 'pending' AND NOT EXISTS (SELECT 1 FROM feed_deliveries dl WHERE dl.event_id = e.id)
		ORDER BY e.received_at, e.id
		LIMIT 100`)
	if err != nil {
		return fmt.Errorf("find events without deliveries: %w", err)
	}
	type stranded struct {
		id, feedID uuid.UUID
		card       []byte
		test       bool
	}
	var found []stranded
	for rows.Next() {
		var e stranded
		if err := rows.Scan(&e.id, &e.feedID, &e.card, &e.test); err != nil {
			rows.Close()
			return fmt.Errorf("scan event: %w", err)
		}
		found = append(found, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("find events without deliveries: %w", err)
	}
	for _, e := range found {
		var card Card
		if err := json.Unmarshal(e.card, &card); err != nil {
			s.logger.Warn().Err(err).Str("event", e.id.String()).Msg("an event's card cannot be read")
			continue
		}
		err := s.inTx(ctx, func(tx pgx.Tx) error {
			// Held while its deliveries are made, so two servers do it once.
			var state string
			if err := tx.QueryRow(ctx, `SELECT state FROM feed_events WHERE id = $1 FOR UPDATE`, e.id).Scan(&state); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				return fmt.Errorf("lock event: %w", err)
			}
			var has bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM feed_deliveries WHERE event_id = $1)`, e.id).Scan(&has); err != nil {
				return fmt.Errorf("check deliveries: %w", err)
			}
			if state != StatePending || has {
				return nil
			}
			_, err := queueDeliveries(ctx, tx, e.feedID, e.id, card, e.test)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}
