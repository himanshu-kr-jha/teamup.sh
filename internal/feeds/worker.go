package feeds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/chat"
)

// messageNamespace makes a bot message's id from its event and conversation,
// the same on every attempt, so a retry posts only where it had not yet.
var messageNamespace = uuid.MustParse("b8d6c2a4-5e1f-4c7a-9d3e-2f6a8b1c0e57")

// MessageID is the id an event's message has in one conversation.
func MessageID(eventID, channelID uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(messageNamespace, append(eventID[:], channelID[:]...))
}

const (
	claimBatch  = 20
	maxAttempts = 8
	maxError    = 500
	retention   = 30 * 24 * time.Hour
	sweepEvery  = time.Hour
)

// backoff is how long after the nth failed attempt the next one is due.
var backoff = []time.Duration{
	10 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour,
}

// Kick wakes the worker now, instead of at its next tick.
func (s *Service) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Run delivers queued events every `every`, or as soon as Kick is called,
// until ctx ends; once an hour it forgets events older than 30 days. Every
// replica runs it: claiming is atomic.
func (s *Service) Run(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	var swept time.Time
	for {
		if now := s.now(); now.Sub(swept) >= sweepEvery {
			if err := s.sweep(ctx); err != nil && ctx.Err() == nil {
				s.logger.Error().Err(err).Msg("forgetting old feed events failed")
			}
			swept = now
		}
		if err := s.deliverDue(ctx); err != nil && ctx.Err() == nil {
			s.logger.Error().Err(err).Msg("delivering feed events failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.kick:
		}
	}
}

// claimed is one event this worker has taken to deliver.
type claimed struct {
	id, feedID, orgID uuid.UUID
	card              json.RawMessage
	attempts          int
	test              bool
	receivedAt        time.Time
}

// deliverDue claims due events, a round at a time, and delivers them.
func (s *Service) deliverDue(ctx context.Context) error {
	for ctx.Err() == nil {
		batch, err := s.claim(ctx)
		if err != nil {
			return err
		}
		for _, e := range batch {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.deliver(ctx, e)
		}
		if len(batch) < claimBatch {
			return nil
		}
	}
	return ctx.Err()
}

// claim takes up to 20 due events. Claiming moves next_attempt_at on by the
// two-minute lease, so a server that dies mid-delivery leaves them due again.
func (s *Service) claim(ctx context.Context) ([]claimed, error) {
	rows, err := s.db.Query(ctx, `
		UPDATE feed_events e
		SET attempts = e.attempts + 1, next_attempt_at = NOW() + interval '2 minutes'
		WHERE e.id IN (
			SELECT id FROM feed_events
			WHERE state = 'pending' AND next_attempt_at <= NOW()
			ORDER BY received_at, id
			LIMIT 20
			FOR UPDATE SKIP LOCKED)
		RETURNING e.id, e.feed_id, e.org_id, e.card, e.attempts, e.is_test, e.received_at`)
	if err != nil {
		return nil, fmt.Errorf("claim events: %w", err)
	}
	defer rows.Close()
	var out []claimed
	for rows.Next() {
		var c claimed
		if err := rows.Scan(&c.id, &c.feedID, &c.orgID, &c.card, &c.attempts, &c.test, &c.receivedAt); err != nil {
			return nil, fmt.Errorf("scan claimed event: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("claim events: %w", err)
	}
	// RETURNING keeps no order: deliver them as they came.
	sort.Slice(out, func(i, j int) bool {
		if !out[i].receivedAt.Equal(out[j].receivedAt) {
			return out[i].receivedAt.Before(out[j].receivedAt)
		}
		return out[i].id.String() < out[j].id.String()
	})
	return out, nil
}

// errNoAccess is why a code feed to a member skips an event.
const errNoAccess = "You no longer have access to this repository; nothing is posted."

// permanent is a failure no retry can mend: the destination is gone.
type permanent struct{ reason string }

func (p permanent) Error() string { return p.reason }

// skip is an event that is not to be posted, and is no failure: it is
// stored as skipped, with why.
type skip struct{ reason string }

func (s skip) Error() string { return s.reason }

// deliver posts one event everywhere it goes, and records how that went.
func (s *Service) deliver(ctx context.Context, e claimed) {
	f, err := s.loadFeed(ctx, s.db, e.orgID, e.feedID)
	if errors.Is(err, errFeedNotFound) {
		return // the event went with its feed
	}
	if err == nil {
		err = s.post(ctx, f, e)
	}
	log := s.logger.With().Str("feed", e.feedID.String()).Str("event", e.id.String()).Logger()
	var p permanent
	var sk skip
	switch {
	case errors.As(err, &sk):
		log.Info().Str("reason", sk.reason).Msg("feed event skipped")
		_, err = s.db.Exec(ctx, `UPDATE feed_events SET state = 'skipped', last_error = $2 WHERE id = $1`,
			e.id, cut(sk.reason, maxError))
	case err == nil:
		_, err = s.db.Exec(ctx, `
			UPDATE feed_events SET state = 'delivered', delivered_at = NOW(), last_error = ''
			WHERE id = $1`, e.id)
	case errors.As(err, &p):
		log.Warn().Str("reason", p.reason).Msg("feed event cannot be delivered")
		_, err = s.db.Exec(ctx, `UPDATE feed_events SET state = 'failed', last_error = $2 WHERE id = $1`,
			e.id, cut(p.reason, maxError))
	case e.attempts >= maxAttempts:
		log.Warn().Err(err).Int("attempts", e.attempts).Msg("feed event given up")
		_, err = s.db.Exec(ctx, `UPDATE feed_events SET state = 'failed', last_error = $2 WHERE id = $1`,
			e.id, cut(err.Error(), maxError))
	default:
		log.Info().Err(err).Int("attempts", e.attempts).Msg("feed event to be retried")
		wait := backoff[min(e.attempts, len(backoff))-1]
		_, err = s.db.Exec(ctx, `
			UPDATE feed_events SET last_error = $2, next_attempt_at = NOW() + make_interval(secs => $3)
			WHERE id = $1`, e.id, cut(err.Error(), maxError), wait.Seconds())
	}
	if err != nil && ctx.Err() == nil {
		log.Error().Err(err).Msg("recording a feed event's delivery failed")
	}
}

// post posts an event into each conversation its feed reaches.
func (s *Service) post(ctx context.Context, f *Feed, e claimed) error {
	var card Card
	if err := json.Unmarshal(e.card, &card); err != nil {
		return permanent{"the event's card cannot be read"}
	}
	conversations, err := s.conversations(ctx, f)
	if err != nil {
		return err
	}
	var alert *chat.BotAlert
	if card.Alert && !e.test {
		body := card.Text
		if body == "" {
			body = Summary(card)
		}
		alert = &chat.BotAlert{Title: Summary(card), Body: body}
	}
	for _, channelID := range conversations {
		err := s.postInThread(ctx, chat.BotPost{
			ID:         MessageID(e.id, channelID),
			ChannelID:  channelID,
			FeedID:     f.ID,
			SenderName: f.Name,
			Content:    Content(card),
			Card:       e.card,
			Alert:      alert,
		}, card, e.test)
		if err != nil {
			return fmt.Errorf("post to %s: %w", channelID, err)
		}
	}
	return nil
}

// conversations is where a feed posts now: its channel, the person's own
// conversation with it, or each active team member's.
func (s *Service) conversations(ctx context.Context, f *Feed) ([]uuid.UUID, error) {
	switch f.Destination.Type {
	case DestinationChannel:
		var deleted, archived bool
		err := s.db.QueryRow(ctx, `
			SELECT deleted_at IS NOT NULL, COALESCE(is_archived, false) FROM channels WHERE id = $1
		`, f.Destination.ID).Scan(&deleted, &archived)
		switch {
		case errors.Is(err, pgx.ErrNoRows) || deleted && !archived:
			return nil, permanent{"the channel was deleted"}
		case err != nil:
			return nil, fmt.Errorf("check channel: %w", err)
		case archived:
			return nil, permanent{"the channel was archived"}
		}
		return []uuid.UUID{f.Destination.ID}, nil

	case DestinationPerson:
		// A code feed to a member, whoever made it, follows a repository
		// only while they can see it, checked as the feed was loaded for
		// this delivery.
		if f.NoAccess {
			return nil, skip{errNoAccess}
		}
		var active bool
		err := s.db.QueryRow(ctx, `
			SELECT u.deleted_at IS NULL AND COALESCE(u.is_active, true) FROM users u WHERE u.id = $1
		`, f.Destination.ID).Scan(&active)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !active {
			return nil, permanent{"the person is no longer active"}
		}
		if err != nil {
			return nil, fmt.Errorf("check person: %w", err)
		}
		inbox, err := s.chat.OpenFeedInbox(ctx, f.OrgID, f.ID, f.Destination.ID, f.Name)
		if err != nil {
			return nil, fmt.Errorf("open feed conversation: %w", err)
		}
		return []uuid.UUID{inbox}, nil

	case DestinationTeam:
		var live bool
		err := s.db.QueryRow(ctx, `SELECT deleted_at IS NULL FROM teams WHERE id = $1`, f.Destination.ID).Scan(&live)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !live {
			return nil, permanent{"the team was deleted"}
		}
		if err != nil {
			return nil, fmt.Errorf("check team: %w", err)
		}
		rows, err := s.db.Query(ctx, `
			SELECT u.id FROM team_members tm JOIN users u ON u.id = tm.user_id
			WHERE tm.team_id = $1 AND u.org_id = $2 AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
			ORDER BY tm.joined_at, u.id`, f.Destination.ID, f.OrgID)
		if err != nil {
			return nil, fmt.Errorf("team members: %w", err)
		}
		members, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return nil, fmt.Errorf("team members: %w", err)
		}
		out := make([]uuid.UUID, 0, len(members))
		for _, m := range members {
			inbox, err := s.chat.OpenFeedInbox(ctx, f.OrgID, f.ID, m, f.Name)
			if err != nil {
				return nil, fmt.Errorf("open feed conversation: %w", err)
			}
			out = append(out, inbox)
		}
		return out, nil
	}
	return nil, permanent{"the feed has no destination"}
}

// sweep forgets events older than 30 days, and with them their delivery ids.
func (s *Service) sweep(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `DELETE FROM feed_events WHERE received_at < $1`, s.now().Add(-retention))
	if err != nil {
		return fmt.Errorf("sweep feed events: %w", err)
	}
	// Threads too: long closed for joining by then.
	if _, err := s.db.Exec(ctx, `DELETE FROM feed_threads WHERE last_event_at < $1`, s.now().Add(-retention)); err != nil {
		return fmt.Errorf("sweep feed threads: %w", err)
	}
	return nil
}
