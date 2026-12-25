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

// claimed is one event to one destination, which this worker has taken to deliver.
type claimed struct {
	id, destinationID, feedID, orgID uuid.UUID
	card                             json.RawMessage
	attempts                         int
	test                             bool
	receivedAt                       time.Time
}

// deliverDue claims due deliveries, a round at a time, and delivers them.
func (s *Service) deliverDue(ctx context.Context) error {
	if err := s.reconcile(ctx); err != nil && ctx.Err() == nil {
		s.logger.Error().Err(err).Msg("mending feeds and events of the previous version failed")
	}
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

// claim takes up to 20 due deliveries. Claiming moves next_attempt_at on by
// the two-minute lease, so a server that dies mid-delivery leaves them due
// again. Each destination of an event is claimed, retried and given up on
// its own, so one that keeps failing holds back no other.
func (s *Service) claim(ctx context.Context) ([]claimed, error) {
	rows, err := s.db.Query(ctx, `
		UPDATE feed_deliveries d
		SET attempts = d.attempts + 1, next_attempt_at = NOW() + interval '2 minutes'
		FROM feed_events e
		WHERE e.id = d.event_id AND (d.event_id, d.destination_id) IN (
			SELECT event_id, destination_id FROM feed_deliveries
			WHERE state = 'pending' AND next_attempt_at <= NOW()
			ORDER BY received_at, event_id, destination_id
			LIMIT 20
			FOR UPDATE SKIP LOCKED)
		RETURNING d.event_id, d.destination_id, e.feed_id, e.org_id, e.card, d.attempts, e.is_test, e.received_at`)
	if err != nil {
		return nil, fmt.Errorf("claim deliveries: %w", err)
	}
	defer rows.Close()
	var out []claimed
	for rows.Next() {
		var c claimed
		if err := rows.Scan(&c.id, &c.destinationID, &c.feedID, &c.orgID, &c.card, &c.attempts, &c.test, &c.receivedAt); err != nil {
			return nil, fmt.Errorf("scan claimed delivery: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("claim deliveries: %w", err)
	}
	// RETURNING keeps no order: deliver them as they came.
	sort.Slice(out, func(i, j int) bool {
		if !out[i].receivedAt.Equal(out[j].receivedAt) {
			return out[i].receivedAt.Before(out[j].receivedAt)
		}
		if out[i].id != out[j].id {
			return out[i].id.String() < out[j].id.String()
		}
		return out[i].destinationID.String() < out[j].destinationID.String()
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

// deliver posts one event to one destination, records how that went, and
// sums the event's deliveries up on the event.
func (s *Service) deliver(ctx context.Context, e claimed) {
	f, err := s.loadFeed(ctx, s.db, e.orgID, e.feedID)
	if errors.Is(err, errFeedNotFound) {
		return // the event went with its feed
	}
	var d *FeedDestination
	if err == nil {
		if d = f.destination(e.destinationID); d == nil {
			return // the delivery went with its destination
		}
		err = s.post(ctx, f, d, e)
	}
	log := s.logger.With().Str("feed", e.feedID.String()).Str("event", e.id.String()).
		Str("destination", e.destinationID.String()).Logger()
	var p permanent
	var sk skip
	var sql string
	var args []any
	switch {
	case errors.As(err, &sk):
		log.Info().Str("reason", sk.reason).Msg("feed event skipped")
		sql, args = `UPDATE feed_deliveries SET state = 'skipped', last_error = $3`, []any{cut(sk.reason, maxError)}
	case err == nil:
		sql = `UPDATE feed_deliveries SET state = 'delivered', delivered_at = NOW(), last_error = ''`
	case errors.As(err, &p):
		log.Warn().Str("reason", p.reason).Msg("feed event cannot be delivered")
		sql, args = `UPDATE feed_deliveries SET state = 'failed', last_error = $3`, []any{cut(p.reason, maxError)}
	case e.attempts >= maxAttempts:
		log.Warn().Err(err).Int("attempts", e.attempts).Msg("feed event given up")
		sql, args = `UPDATE feed_deliveries SET state = 'failed', last_error = $3`, []any{cut(err.Error(), maxError)}
	default:
		log.Info().Err(err).Int("attempts", e.attempts).Msg("feed event to be retried")
		wait := backoff[min(e.attempts, len(backoff))-1]
		sql = `UPDATE feed_deliveries SET last_error = $3, next_attempt_at = NOW() + make_interval(secs => $4)`
		args = []any{cut(err.Error(), maxError), wait.Seconds()}
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, sql+` WHERE event_id = $1 AND destination_id = $2`,
			append([]any{e.id, e.destinationID}, args...)...); err != nil {
			return err
		}
		_, err := settle(ctx, tx, e.id)
		return err
	})
	if err != nil && ctx.Err() == nil {
		log.Error().Err(err).Msg("recording a feed event's delivery failed")
	}
}

// post posts an event into each conversation one destination of its feed reaches.
func (s *Service) post(ctx context.Context, f *Feed, d *FeedDestination, e claimed) error {
	var card Card
	if err := json.Unmarshal(e.card, &card); err != nil {
		return permanent{"the event's card cannot be read"}
	}
	conversations, err := s.conversations(ctx, f, d)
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

// conversations is where a destination is now: its channel, the person's
// own conversation with the feed, or each active team member's. One that is
// gone (as the feed was read for this delivery) fails at once with why.
func (s *Service) conversations(ctx context.Context, f *Feed, d *FeedDestination) ([]uuid.UUID, error) {
	if d.Gone != "" {
		return nil, permanent{d.Gone}
	}
	switch d.Type {
	case DestinationChannel:
		return []uuid.UUID{d.TargetID}, nil

	case DestinationPerson:
		// A code feed to a member, whoever made it, follows a repository
		// only while they can see it, checked as the feed was loaded for
		// this delivery.
		if d.NoAccess {
			return nil, skip{errNoAccess}
		}
		inbox, err := s.chat.OpenFeedInbox(ctx, f.OrgID, f.ID, d.TargetID, f.Name)
		if err != nil {
			return nil, fmt.Errorf("open feed conversation: %w", err)
		}
		return []uuid.UUID{inbox}, nil

	case DestinationTeam:
		// Of a GitHub or Bitbucket feed, only the members who can see its
		// repository, as a person destination is checked.
		rows, err := s.db.Query(ctx, `
			SELECT u.id FROM team_members tm JOIN users u ON u.id = tm.user_id
			JOIN feeds f ON f.id = $3
			LEFT JOIN code_repositories cr ON cr.id = f.repository_id
			WHERE tm.team_id = $1 AND u.org_id = $2 AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
			  AND NOT `+lostSight("u.id")+`
			ORDER BY tm.joined_at, u.id`, d.TargetID, f.OrgID, f.ID)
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
