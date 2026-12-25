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
		rows, err := tx.Query(ctx, `SELECT id, filters FROM feed_destinations WHERE feed_id = $1 ORDER BY created_at, id`, f.ID)
		if err != nil {
			return fmt.Errorf("read destinations: %w", err)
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
				return fmt.Errorf("scan destination: %w", err)
			}
			if err := json.Unmarshal(filters, &d.filters); err != nil {
				rows.Close()
				return fmt.Errorf("read destination filters: %w", err)
			}
			dests = append(dests, d)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("read destinations: %w", err)
		}
		if len(dests) == 0 {
			r.State = StateFailed
			_, err := tx.Exec(ctx, `UPDATE feed_events SET state = 'failed', last_error = $2 WHERE id = $1`,
				r.ID, "the feed has no destination")
			return err
		}
		for _, d := range dests {
			st, reason := StatePending, ""
			if !test && !d.filters.Allows(card) {
				st, reason = StateSkipped, errLeftOut
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO feed_deliveries (event_id, destination_id, feed_id, state, last_error, received_at)
				SELECT $1, $2, $3, $4, $5, received_at FROM feed_events WHERE id = $1
			`, r.ID, d.id, f.ID, st, reason); err != nil {
				return fmt.Errorf("queue delivery: %w", err)
			}
		}
		r.State, err = settle(ctx, tx, r.ID)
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
