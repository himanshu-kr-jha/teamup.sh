package feeds

// One thread per change (stage 3): an event that shares a pull request, a
// commit or a version with an open thread of its conversation is posted as a
// reply there, and the thread's first message's badge follows the change.
// Which events join, and what the badge says, is change.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/chat"
)

// threadWindow is how long a change stays open for joining after its last event.
const threadWindow = 14 * 24 * time.Hour

// openThread is a thread found by an event's keys.
type openThread struct {
	id, root   uuid.UUID
	key        string
	lastEvent  time.Time
	rootAlive  bool
	rootExists bool
}

// postInThread posts an event into one conversation: into the open thread of
// its change when there is one, else as a new thread's first message. One
// event of a conversation is placed at a time, across every replica, so two
// events of one change at once never both start a thread.
//
// The message, its thread and the badge it moves are written in one
// transaction, so a root is never there without its thread: the change's
// next event would start another. What the conversation is shown, live, and
// any alert, go out once it is committed.
func (s *Service) postInThread(ctx context.Context, p chat.BotPost, card Card, test bool) error {
	keys := ThreadKeys(card)
	if test || len(keys) == 0 {
		_, _, err := s.chat.PostBotMessage(ctx, p)
		return err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("place in thread: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op once committed
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"feed-thread:"+p.ChannelID.String()); err != nil {
		return fmt.Errorf("lock conversation's threads: %w", err)
	}
	now := s.now()

	var announce []func()
	root, posted, err := s.alreadyPosted(ctx, tx, p.ID)
	if err != nil {
		return err
	}
	if !posted {
		root = p.ID
		thread, err := s.findThread(ctx, tx, p.ChannelID, keys, now)
		if err != nil {
			return err
		}
		if thread != nil {
			root = thread.root
			p.ReplyTo = &root
		}
		_, _, shown, err := s.chat.PostBotMessageTx(ctx, tx, p)
		if err != nil {
			return err
		}
		announce = append(announce, shown)
	}

	var threadID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO feed_threads (org_id, channel_id, root_message_id, created_at, last_event_at)
		SELECT m.org_id, m.channel_id, m.id, $2, $2 FROM messages m WHERE m.id = $1
		ON CONFLICT (root_message_id) DO UPDATE SET last_event_at = GREATEST(feed_threads.last_event_at, EXCLUDED.last_event_at)
		RETURNING id
	`, root, now).Scan(&threadID)
	if errors.Is(err, pgx.ErrNoRows) {
		// The thread's first message is gone for good: there is nothing to
		// record the event under, and it is posted.
		return commitAndAnnounce(ctx, tx, announce)
	}
	if err != nil {
		return fmt.Errorf("record thread: %w", err)
	}
	// A key another open thread holds stays with it.
	if _, err := tx.Exec(ctx, `
		INSERT INTO feed_thread_keys (thread_id, channel_id, key)
		SELECT $1, $2, k FROM unnest($3::text[]) AS k
		ON CONFLICT DO NOTHING
	`, threadID, p.ChannelID, keys); err != nil {
		return fmt.Errorf("record thread keys: %w", err)
	}
	if root != p.ID {
		moved, err := s.followChange(ctx, tx, root)
		if err != nil {
			return err
		}
		announce = append(announce, moved)
	}
	return commitAndAnnounce(ctx, tx, announce)
}

// commitAndAnnounce commits, and then shows what was written.
func commitAndAnnounce(ctx context.Context, tx pgx.Tx, announce []func()) error {
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("place in thread: %w", err)
	}
	for _, a := range announce {
		a()
	}
	return nil
}

// alreadyPosted finds the event's message in this conversation, from an
// earlier attempt, and the thread it is in.
func (s *Service) alreadyPosted(ctx context.Context, tx pgx.Tx, id uuid.UUID) (root uuid.UUID, found bool, err error) {
	var replyTo *uuid.UUID
	err = tx.QueryRow(ctx, `SELECT reply_to FROM messages WHERE id = $1`, id).Scan(&replyTo)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return uuid.Nil, false, nil
	case err != nil:
		return uuid.Nil, false, fmt.Errorf("find posted message: %w", err)
	case replyTo != nil:
		return *replyTo, true, nil
	}
	return id, true, nil
}

// findThread is the open thread of the conversation the event's keys join,
// the first key that matches deciding. A thread whose first message was
// deleted is ended here, and the change starts a new one.
func (s *Service) findThread(ctx context.Context, tx pgx.Tx, channelID uuid.UUID, keys []string, now time.Time) (*openThread, error) {
	cutoff := now.Add(-threadWindow)
	// An ended or expired thread lets its keys go, for a new thread to take.
	if _, err := tx.Exec(ctx, `
		DELETE FROM feed_thread_keys k USING feed_threads t
		WHERE k.thread_id = t.id AND k.channel_id = $1 AND t.channel_id = $1
		  AND (t.ended_at IS NOT NULL OR t.last_event_at < $2)
	`, channelID, cutoff); err != nil {
		return nil, fmt.Errorf("forget old thread keys: %w", err)
	}
	rows, err := tx.Query(ctx, `
		SELECT t.id, t.root_message_id, k.key, t.last_event_at, m.id IS NOT NULL, m.deleted_at IS NULL
		FROM feed_thread_keys k
		JOIN feed_threads t ON t.id = k.thread_id
		LEFT JOIN messages m ON m.id = t.root_message_id
		WHERE k.channel_id = $1 AND t.ended_at IS NULL AND t.last_event_at >= $3
		  AND (k.key = ANY($2) OR (k.key LIKE 'commit:%' AND EXISTS (
		        SELECT 1 FROM unnest($2::text[]) AS w
		        WHERE w LIKE 'commit:%' AND (starts_with(k.key, w) OR starts_with(w, k.key)))))
	`, channelID, keys, cutoff)
	if err != nil {
		return nil, fmt.Errorf("find thread: %w", err)
	}
	var found []openThread
	for rows.Next() {
		var t openThread
		if err := rows.Scan(&t.id, &t.root, &t.key, &t.lastEvent, &t.rootExists, &t.rootAlive); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan thread: %w", err)
		}
		found = append(found, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find thread: %w", err)
	}

	for _, key := range keys {
		var best *openThread
		for i := range found {
			t := &found[i]
			if keysMatch(key, t.key) && (best == nil || t.lastEvent.After(best.lastEvent)) {
				best = t
			}
		}
		if best == nil {
			continue
		}
		if best.rootExists && best.rootAlive {
			return best, nil
		}
		// Its first message was deleted: that thread is over.
		if _, err := tx.Exec(ctx, `UPDATE feed_threads SET ended_at = $2 WHERE id = $1`, best.id, now); err != nil {
			return nil, fmt.Errorf("end thread: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM feed_thread_keys WHERE thread_id = $1`, best.id); err != nil {
			return nil, fmt.Errorf("end thread: %w", err)
		}
		return s.findThread(ctx, tx, channelID, keys, now)
	}
	return nil, nil
}

// followChange works the thread's badge out again from all its events, and
// moves the first message's badge when it changed.
func (s *Service) followChange(ctx context.Context, tx pgx.Tx, root uuid.UUID) (announce func(), err error) {
	nothing := func() {}
	rows, err := tx.Query(ctx, `
		SELECT id, card FROM messages
		WHERE (id = $1 OR reply_to = $1) AND kind = 'bot' AND deleted_at IS NULL AND card IS NOT NULL
		ORDER BY created_at, id
	`, root)
	if err != nil {
		return nothing, fmt.Errorf("read thread: %w", err)
	}
	var cards []Card
	var rootCard json.RawMessage
	for rows.Next() {
		var id uuid.UUID
		var raw json.RawMessage
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return nothing, fmt.Errorf("scan thread: %w", err)
		}
		var c Card
		if json.Unmarshal(raw, &c) != nil {
			continue // a card this version cannot read says nothing about the change
		}
		if id == root {
			rootCard = raw
		}
		cards = append(cards, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nothing, fmt.Errorf("read thread: %w", err)
	}
	if rootCard == nil {
		return nothing, nil // the first message is gone: nothing to show a badge on
	}

	// The root's card as stored, with only its badge replaced, so a field this
	// version does not know survives.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rootCard, &fields); err != nil {
		return nothing, nil
	}
	change := ChangeOf(cards)
	if change == nil {
		return nothing, nil
	}
	encoded, err := json.Marshal(change)
	if err != nil {
		return nothing, fmt.Errorf("encode change: %w", err)
	}
	fields["change"] = encoded
	updated, err := json.Marshal(fields)
	if err != nil {
		return nothing, fmt.Errorf("encode card: %w", err)
	}
	_, shown, err := s.chat.UpdateBotCardTx(ctx, tx, root, updated)
	if err != nil {
		return nothing, fmt.Errorf("move the thread's badge: %w", err)
	}
	return shown, nil
}
