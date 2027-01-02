package chat

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ThreadSummary is one thread as the Threads panel lists it: the message it
// hangs off, how big it is, the last thing said in it, who took part, and how
// many of its replies the reader has not seen.
type ThreadSummary struct {
	Root        Message   `json:"root"`
	ReplyCount  int       `json:"replyCount"`
	LastReplyAt time.Time `json:"lastReplyAt"`
	LastReply   *Message  `json:"lastReply,omitempty"`
	// Participants are the root's author and then the people who answered,
	// in the order they joined in, at most maxThreadParticipants.
	Participants []Person `json:"participants"`
	// Unread is how many replies by others came after the reader last read
	// the thread, or last answered in it.
	Unread int `json:"unread"`
}

const (
	// defaultThreadsPage and maxThreadsPage bound one read of the list.
	defaultThreadsPage = 30
	maxThreadsPage     = 100
	// maxThreadParticipants is as many faces as a row of the list has room for.
	maxThreadParticipants = 5
)

// ThreadsCursor is where a page of the threads list ended: the last thread's
// lastReplyAt and its root's id. The id breaks a tie, so two threads whose
// last replies landed at the same instant are not skipped at a page break.
type ThreadsCursor struct {
	At time.Time
	// RootID may be nil, for a cursor of the time alone: threads strictly
	// older than At.
	RootID uuid.UUID
}

// ListThreads lists a conversation's threads, the one that moved last first,
// for userID. before pages: only threads after it in that order are
// returned.
//
// Org-scoped: a conversation in another organization lists nothing. Whether
// the reader may read the conversation is the caller's to check, as for
// GetThread.
func (s *Service) ListThreads(ctx context.Context, orgID, channelID, userID uuid.UUID, before *ThreadsCursor, limit int) ([]ThreadSummary, error) {
	if limit <= 0 {
		limit = defaultThreadsPage
	}
	if limit > maxThreadsPage {
		limit = maxThreadsPage
	}

	var beforeAt *time.Time
	var beforeID *uuid.UUID
	if before != nil {
		beforeAt = &before.At
		if before.RootID != uuid.Nil {
			beforeID = &before.RootID
		}
	}

	// A deleted reply is counted, as it is on the thread link: it keeps its
	// place in the thread.
	rows, err := s.db.Query(ctx, `
		WITH t AS (
			SELECT r.reply_to AS root_id, COUNT(*) AS n, MAX(r.created_at) AS last_at
			FROM messages r
			WHERE r.channel_id = $2 AND r.reply_to IS NOT NULL
			  AND EXISTS (SELECT 1 FROM channels c
			              WHERE c.id = $2 AND c.org_id = $1 AND c.deleted_at IS NULL)
			GROUP BY r.reply_to
			-- Without an id the cursor is the time alone: the row comparison
			-- is NULL on a tie, so only strictly older threads come back.
			HAVING $4::timestamptz IS NULL
			    OR (MAX(r.created_at), r.reply_to) < ($4::timestamptz, $6::uuid)
			ORDER BY MAX(r.created_at) DESC, r.reply_to DESC
			LIMIT $5
		)
		SELECT t.root_id, t.n, t.last_at,
		       (SELECT COUNT(*) FROM messages u
		          WHERE u.reply_to = t.root_id AND u.deleted_at IS NULL
		            AND u.user_id IS DISTINCT FROM $3
		            AND u.created_at > GREATEST(
		                  COALESCE((SELECT tr.last_read_at FROM thread_reads tr
		                            WHERE tr.root_id = t.root_id AND tr.user_id = $3), 'epoch'::timestamptz),
		                  COALESCE((SELECT MAX(mine.created_at) FROM messages mine
		                            WHERE mine.reply_to = t.root_id AND mine.user_id = $3), 'epoch'::timestamptz)))
		FROM t
		ORDER BY t.last_at DESC, t.root_id DESC
	`, orgID, channelID, userID, beforeAt, limit, beforeID)
	if err != nil {
		return nil, fmt.Errorf("list threads: %w", err)
	}
	threads := []ThreadSummary{}
	var ids []uuid.UUID
	for rows.Next() {
		var t ThreadSummary
		if err := rows.Scan(&t.Root.ID, &t.ReplyCount, &t.LastReplyAt, &t.Unread); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan thread: %w", err)
		}
		t.Participants = []Person{}
		threads = append(threads, t)
		ids = append(ids, t.Root.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(threads) == 0 {
		return threads, nil
	}
	index := make(map[uuid.UUID]int, len(threads))
	for i, t := range threads {
		index[t.Root.ID] = i
	}

	// The roots, hydrated as a page so each costs what a timeline message does.
	rootRows, err := s.db.Query(ctx, `
		SELECT `+messageColumns+`
		FROM messages m
		LEFT JOIN users u ON u.id = m.user_id
		WHERE m.id = ANY($1)
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("read thread roots: %w", err)
	}
	roots, err := scanMessages(rootRows)
	if err != nil {
		return nil, err
	}
	roots, err = s.hydrate(ctx, channelID, roots)
	if err != nil {
		return nil, err
	}
	for _, r := range roots {
		if i, ok := index[r.ID]; ok {
			threads[i].Root = r
		}
	}

	// The newest reply of each.
	lastRows, err := s.db.Query(ctx, `
		SELECT DISTINCT ON (m.reply_to) `+messageColumns+`
		FROM messages m
		LEFT JOIN users u ON u.id = m.user_id
		WHERE m.reply_to = ANY($1)
		ORDER BY m.reply_to, m.created_at DESC, m.id DESC
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("read last replies: %w", err)
	}
	lasts, err := scanMessages(lastRows)
	if err != nil {
		return nil, err
	}
	for i := range lasts {
		if lasts[i].ReplyTo == nil {
			continue
		}
		if at, ok := index[*lasts[i].ReplyTo]; ok {
			last := lasts[i]
			// A deleted reply says so and nothing more.
			if last.DeletedAt != nil {
				last.Content = ""
			}
			threads[at].LastReply = &last
		}
	}

	// Who took part: the root's author first, then each replier in the order
	// they joined in.
	partRows, err := s.db.Query(ctx, `
		SELECT p.root_id, u.id, u.name, COALESCE(u.avatar_url, '')
		FROM (
			SELECT m.id AS root_id, m.user_id, m.created_at AS first_at
			FROM messages m WHERE m.id = ANY($1) AND m.user_id IS NOT NULL
			UNION ALL
			SELECT r.reply_to, r.user_id, MIN(r.created_at)
			FROM messages r WHERE r.reply_to = ANY($1) AND r.user_id IS NOT NULL AND r.deleted_at IS NULL
			GROUP BY r.reply_to, r.user_id
		) p
		JOIN users u ON u.id = p.user_id
		ORDER BY p.root_id, p.first_at
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("read thread participants: %w", err)
	}
	defer partRows.Close()
	seen := map[[2]uuid.UUID]bool{}
	for partRows.Next() {
		var rootID uuid.UUID
		var p Person
		if err := partRows.Scan(&rootID, &p.ID, &p.Name, &p.Avatar); err != nil {
			return nil, fmt.Errorf("scan thread participant: %w", err)
		}
		i, ok := index[rootID]
		key := [2]uuid.UUID{rootID, p.ID}
		if !ok || seen[key] || len(threads[i].Participants) >= maxThreadParticipants {
			continue
		}
		seen[key] = true
		threads[i].Participants = append(threads[i].Participants, p)
	}
	return threads, partRows.Err()
}

// maxRepliers is how many faces the thread link under a message shows.
const maxRepliers = 3

// repliersSQL reads, for a page's thread roots, the people who answered most
// recently, each once, in one round trip.
const repliersSQL = `
	SELECT x.reply_to, u.id, u.name, COALESCE(u.avatar_url, '')
	FROM (
		SELECT reply_to, user_id,
		       ROW_NUMBER() OVER (PARTITION BY reply_to ORDER BY MAX(created_at) DESC, user_id) AS rn
		FROM messages
		WHERE reply_to = ANY($1) AND user_id IS NOT NULL AND deleted_at IS NULL
		GROUP BY reply_to, user_id
	) x
	JOIN users u ON u.id = x.user_id
	WHERE x.rn <= $2
	ORDER BY x.reply_to, x.rn`

// attachRepliers sets Repliers on each message of the page that has replies.
// One query for the page, and none for a page without threads.
func (s *Service) attachRepliers(ctx context.Context, messages []Message) ([]Message, error) {
	index := map[uuid.UUID]int{}
	var roots []uuid.UUID
	for i, m := range messages {
		if m.ReplyCount > 0 {
			index[m.ID] = i
			roots = append(roots, m.ID)
		}
	}
	if len(roots) == 0 {
		return messages, nil
	}
	rows, err := s.db.Query(ctx, repliersSQL, roots, maxRepliers)
	if err != nil {
		return nil, fmt.Errorf("read repliers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var rootID uuid.UUID
		var p Person
		if err := rows.Scan(&rootID, &p.ID, &p.Name, &p.Avatar); err != nil {
			return nil, fmt.Errorf("scan replier: %w", err)
		}
		if i, ok := index[rootID]; ok {
			messages[i].Repliers = append(messages[i].Repliers, p)
		}
	}
	return messages, rows.Err()
}
