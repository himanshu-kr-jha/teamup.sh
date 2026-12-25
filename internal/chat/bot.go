package chat

// Bot messages: what a feed (internal/feeds) posts into a conversation.
//
// A bot message has no author. A bot user per organization was the other way,
// and it would have turned up in member lists, people search and the licence
// count; a message with no user_id touches only the message queries here, and
// the database enforces which rows may have none (migration 0074).
//
// Text from outside never pings anybody: a bot message does not go through
// mentions, announcements or the per-message push. Only an alert, a failure or
// a rollback, reaches the bell and phones.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// BotKind is messages.kind for a feed's message.
const BotKind = "bot"

// FeedChannelType is channels.type for a person's own conversation with a
// feed: one member, read only, named after the feed.
const FeedChannelType = "feed"

// MaxSenderName is the longest name a bot message is shown from, a feed's name.
const MaxSenderName = 80

var (
	// ErrFeedConversation refuses anybody writing into a feed conversation.
	ErrFeedConversation = apperrors.New(apperrors.CodeForbidden, "this conversation only shows a feed's events")
	// ErrBotMessageEdit refuses editing what a feed posted.
	ErrBotMessageEdit = apperrors.New(apperrors.CodeForbidden, "a feed's message cannot be edited")
)

// BotSender is who a bot message is shown from. FeedID is nil once the feed is
// deleted; the name stays on the message.
type BotSender struct {
	Name   string     `json:"name"`
	FeedID *uuid.UUID `json:"feedId"`
}

// BotPost is one feed event posted into one conversation.
type BotPost struct {
	// ID is chosen by the caller and makes the post idempotent: a second post
	// with the same ID posts nothing and reports created == false.
	ID         uuid.UUID
	ChannelID  uuid.UUID
	FeedID     uuid.UUID
	SenderName string          // the feed's name, at most 80 characters
	Content    string          // plain text summary: search, push, forward, older clients
	Card       json.RawMessage // stored as is in messages.card
	ReplyTo    *uuid.UUID      // the thread of the event's change, when it has one
	Alert      *BotAlert       // nil: post only
}

// BotAlert is what the bell and phones say about a failure or a rollback.
type BotAlert struct {
	Title string
	Body  string
}

func botToProtocol(b *BotSender) *protocol.BotSender {
	if b == nil {
		return nil
	}
	out := &protocol.BotSender{Name: b.Name}
	if b.FeedID != nil {
		id := b.FeedID.String()
		out.FeedID = &id
	}
	return out
}

// dbtx is the pool, or a transaction a caller holds.
type dbtx interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// PostBotMessage writes a bot message, shows it live in the conversation,
// and, for an alert, notifies its members. created is false when a message
// with p.ID already exists; then nothing is broadcast or notified, and the
// message returned is the one already there.
func (s *Service) PostBotMessage(ctx context.Context, p BotPost) (*Message, bool, error) {
	msg, created, announce, err := s.postBot(ctx, s.db, p)
	if err == nil {
		announce()
	}
	return msg, created, err
}

// PostBotMessageTx is PostBotMessage inside the caller's transaction, so the
// message is there exactly when what the caller records beside it is.
// Nothing is shown or notified until the caller calls announce, which it
// does once the transaction is committed, and not at all when it is not.
func (s *Service) PostBotMessageTx(ctx context.Context, tx pgx.Tx, p BotPost) (msg *Message, created bool, announce func(), err error) {
	return s.postBot(ctx, tx, p)
}

func (s *Service) postBot(ctx context.Context, q dbtx, p BotPost) (*Message, bool, func(), error) {
	nothing := func() {}
	if p.ID == uuid.Nil {
		return nil, false, nothing, apperrors.New(apperrors.CodeValidation, "a bot message needs an id")
	}
	sender := strings.TrimSpace(p.SenderName)
	if sender == "" {
		return nil, false, nothing, apperrors.New(apperrors.CodeValidation, "a bot message needs a name to be shown from")
	}
	if utf8.RuneCountInString(sender) > MaxSenderName {
		sender = string([]rune(sender)[:MaxSenderName])
	}
	content := sentinelStripper.Replace(p.Content)
	if err := checkLength(content); err != nil {
		return nil, false, nothing, err
	}
	replyTo := p.ReplyTo
	if replyTo != nil {
		root, err := threadRootIn(ctx, q, p.ChannelID, *replyTo)
		if err != nil {
			return nil, false, nothing, err
		}
		replyTo = &root
	}
	var feedID *uuid.UUID
	if p.FeedID != uuid.Nil {
		id := p.FeedID
		feedID = &id
	}
	var card any
	if len(p.Card) > 0 {
		card = p.Card
	}

	// The same shape as createMessage: the organization comes from the
	// channel, which must not be deleted. A channel row with no inserted row
	// beside it is a message with this id already there.
	var createdAt *time.Time
	var orgID uuid.UUID
	var channelType, channelName string
	err := q.QueryRow(ctx, `
		WITH target AS (
			SELECT c.org_id, c.type, COALESCE(c.name, '') AS name
			FROM channels c WHERE c.id = $2 AND c.deleted_at IS NULL
		), inserted AS (
			INSERT INTO messages (id, org_id, channel_id, user_id, content, reply_to, kind, created_at,
			                      feed_id, sender_name, card)
			SELECT $1, t.org_id, $2, NULL, $3, $4, 'bot', $5, $6, $7, $8 FROM target t
			ON CONFLICT (id) DO NOTHING
			RETURNING created_at
		)
		SELECT inserted.created_at, target.org_id, target.type, target.name
		FROM target LEFT JOIN inserted ON TRUE
	`, p.ID, p.ChannelID, content, replyTo, time.Now(), feedID, sender, card).
		Scan(&createdAt, &orgID, &channelType, &channelName)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, false, nothing, apperrors.New(apperrors.CodeNotFound, "channel not found")
		}
		return nil, false, nothing, fmt.Errorf("post bot message: %w", err)
	}
	if createdAt == nil {
		existing, err := loadMessageIn(ctx, q, p.ID)
		return existing, false, nothing, err
	}

	msg := &Message{
		ID:          p.ID,
		ChannelID:   p.ChannelID,
		UserName:    sender,
		Content:     content,
		ReplyTo:     replyTo,
		Kind:        BotKind,
		Bot:         &BotSender{Name: sender, FeedID: feedID},
		Card:        p.Card,
		Attachments: []Attachment{},
		Reactions:   map[string][]string{},
		CreatedAt:   *createdAt,
	}
	announce := func() {
		if s.broadcaster != nil {
			// Nobody wrote it, so nobody is left out.
			s.broadcaster.BroadcastToChannel(p.ChannelID.String(), protocol.NewMessage(
				protocol.TypeChatMessage, protocol.ChatMessagePayload{Message: s.messageToData(msg)},
			), "")
		}
		if p.Alert != nil {
			title := "#" + channelName + ": " + p.Alert.Title
			if channelType == FeedChannelType {
				title = sender + ": " + p.Alert.Title
			}
			s.notifyAlert(ctx, orgID, msg, title, p.Alert.Body)
		}
	}
	return msg, true, announce, nil
}

// notifyAlert tells everybody in the conversation who has not turned its
// notifications off: the bell, and every device they have. Best effort, like
// every notification: the message is posted either way.
func (s *Service) notifyAlert(ctx context.Context, orgID uuid.UUID, msg *Message, title, body string) {
	if s.notifier == nil {
		return
	}
	rows, err := s.db.Query(ctx, `
		SELECT cm.user_id FROM channel_members cm
		JOIN users u ON u.id = cm.user_id
		WHERE cm.channel_id = $1
		  AND COALESCE(cm.notify_level, 'all') <> 'none'
		  AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
	`, msg.ChannelID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("feed alert recipient lookup failed")
		return
	}
	recipients, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		s.logger.Warn().Err(err).Msg("feed alert recipient scan failed")
		return
	}
	if len(recipients) == 0 {
		return
	}
	data := map[string]any{
		"kind":      "feed.alert",
		"channelId": msg.ChannelID.String(),
		"messageId": msg.ID.String(),
		"url":       "/chat/" + msg.ChannelID.String(),
	}
	// A reply is in its thread, not the conversation: the link opens it there.
	if msg.ReplyTo != nil {
		data["threadId"] = msg.ReplyTo.String()
		data["url"] = "/chat/" + msg.ChannelID.String() + "?message=" + msg.ID.String()
	}
	if err := s.notifier.NotifyMany(ctx, orgID, recipients, "feed.alert", title, body, data); err != nil {
		s.logger.Warn().Err(err).Msg("feed alert notification failed")
	}
}

// UpdateBotCard replaces what a feed's message shows, and shows it live
// wherever the message is open: a change's thread moving its first message's
// badge on. The text stays the first event's, and it is not an edit. A
// message that is not a bot message, was deleted, or already shows this card
// is left as it is: changed is false, and nothing is broadcast.
func (s *Service) UpdateBotCard(ctx context.Context, messageID uuid.UUID, card json.RawMessage) (bool, error) {
	changed, announce, err := s.updateBotCard(ctx, s.db, messageID, card)
	if err == nil {
		announce()
	}
	return changed, err
}

// UpdateBotCardTx is UpdateBotCard inside the caller's transaction; as with
// PostBotMessageTx, the caller calls announce once it is committed.
func (s *Service) UpdateBotCardTx(ctx context.Context, tx pgx.Tx, messageID uuid.UUID, card json.RawMessage) (changed bool, announce func(), err error) {
	return s.updateBotCard(ctx, tx, messageID, card)
}

func (s *Service) updateBotCard(ctx context.Context, q dbtx, messageID uuid.UUID, card json.RawMessage) (bool, func(), error) {
	nothing := func() {}
	if !json.Valid(card) {
		return false, nothing, apperrors.New(apperrors.CodeValidation, "a card is JSON")
	}
	var channelID uuid.UUID
	err := q.QueryRow(ctx, `
		UPDATE messages SET card = $2
		WHERE id = $1 AND kind = 'bot' AND deleted_at IS NULL AND card IS DISTINCT FROM $2::jsonb
		RETURNING channel_id
	`, messageID, card).Scan(&channelID)
	if err == pgx.ErrNoRows {
		return false, nothing, nil
	}
	if err != nil {
		return false, nothing, fmt.Errorf("update bot card: %w", err)
	}
	return true, func() {
		if s.broadcaster != nil {
			s.broadcaster.BroadcastToChannel(channelID.String(), protocol.NewMessage(protocol.TypeChatCard, protocol.ChatCardPayload{
				ChannelID: channelID.String(),
				MessageID: messageID.String(),
				Card:      card,
			}), "")
		}
	}, nil
}

// loadMessageIn reads one message as the timeline would show it.
func loadMessageIn(ctx context.Context, q dbtx, id uuid.UUID) (*Message, error) {
	rows, err := q.Query(ctx, `
		SELECT `+messageColumns+`
		FROM messages m
		LEFT JOIN users u ON u.id = m.user_id
		WHERE m.id = $1
	`, id)
	if err != nil {
		return nil, fmt.Errorf("load message: %w", err)
	}
	messages, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, apperrors.ErrNotFound
	}
	return &messages[0], nil
}

// OpenFeedInbox returns the person's own conversation with a feed, creating
// it the first time: a channel of type 'feed', named after the feed, with
// that person as its only member (role 'member'), and a feed_inboxes row.
// Safe against two callers at once (advisory lock on feed and user).
//
// One that was archived (ArchiveFeedInboxes) while its feed lives on, because
// deleting the feed failed after it, is opened again rather than posted into
// unseen.
func (s *Service) OpenFeedInbox(ctx context.Context, orgID, feedID, userID uuid.UUID, name string) (uuid.UUID, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("open feed conversation: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op once committed
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"feed-inbox:"+feedID.String()+":"+userID.String()); err != nil {
		return uuid.Nil, fmt.Errorf("lock feed conversation: %w", err)
	}

	var existing uuid.UUID
	err = tx.QueryRow(ctx, `
		SELECT i.channel_id FROM feed_inboxes i
		JOIN channels c ON c.id = i.channel_id
		WHERE i.feed_id = $1 AND i.user_id = $2 AND c.deleted_at IS NULL
	`, feedID, userID).Scan(&existing)
	switch {
	case err == nil:
		if _, err := tx.Exec(ctx, `
			UPDATE channels SET is_archived = FALSE, updated_at = NOW()
			WHERE id = $1 AND is_archived`, existing); err != nil {
			return uuid.Nil, fmt.Errorf("reopen feed conversation: %w", err)
		}
		return existing, tx.Commit(ctx)
	case err != pgx.ErrNoRows:
		return uuid.Nil, fmt.Errorf("find feed conversation: %w", err)
	}

	if utf8.RuneCountInString(name) > MaxSenderName {
		name = string([]rune(name)[:MaxSenderName])
	}
	var channelID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO channels (id, org_id, name, type, created_by, is_private, created_at, updated_at)
		SELECT gen_random_uuid(), u.org_id, $3, 'feed', u.id, TRUE, NOW(), NOW()
		FROM users u WHERE u.id = $2 AND u.org_id = $1 AND u.deleted_at IS NULL
		RETURNING id
	`, orgID, userID, name).Scan(&channelID); err != nil {
		if err == pgx.ErrNoRows {
			return uuid.Nil, apperrors.New(apperrors.CodeNotFound, "that person is not in this organization")
		}
		return uuid.Nil, fmt.Errorf("create feed conversation: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO channel_members (channel_id, user_id, role, joined_at) VALUES ($1, $2, 'member', NOW())
	`, channelID, userID); err != nil {
		return uuid.Nil, fmt.Errorf("add feed conversation member: %w", err)
	}
	// A conversation whose channel was deleted leaves its feed_inboxes row
	// behind; the new one takes its place.
	if _, err := tx.Exec(ctx, `
		INSERT INTO feed_inboxes (feed_id, user_id, channel_id) VALUES ($1, $2, $3)
		ON CONFLICT (feed_id, user_id) DO UPDATE SET channel_id = EXCLUDED.channel_id, created_at = NOW()
	`, feedID, userID, channelID); err != nil {
		return uuid.Nil, fmt.Errorf("record feed conversation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("open feed conversation: %w", err)
	}
	// Their sidebar is a cached list; this is how the new conversation joins it.
	s.announceAdded(channelID, userID.String())
	return channelID, nil
}

// RenameFeedInboxes follows a feed's new name.
func (s *Service) RenameFeedInboxes(ctx context.Context, feedID uuid.UUID, name string) error {
	if _, err := s.db.Exec(ctx, `
		UPDATE channels SET name = $2, updated_at = NOW()
		WHERE id IN (SELECT channel_id FROM feed_inboxes WHERE feed_id = $1)
	`, feedID, name); err != nil {
		return fmt.Errorf("rename feed conversations: %w", err)
	}
	return nil
}

// ArchiveFeedInboxes archives every person's conversation with a feed that is
// being deleted. Their history stays readable in search; the conversations
// leave the sidebar. It has to run before the feed's row is deleted, which
// takes the feed_inboxes rows with it.
func (s *Service) ArchiveFeedInboxes(ctx context.Context, feedID uuid.UUID) error {
	if _, err := s.db.Exec(ctx, `
		UPDATE channels SET is_archived = TRUE, updated_at = NOW()
		WHERE id IN (SELECT channel_id FROM feed_inboxes WHERE feed_id = $1)
	`, feedID); err != nil {
		return fmt.Errorf("archive feed conversations: %w", err)
	}
	return nil
}

// ArchiveFeedInboxesOf archives the conversations these people have with a
// feed, when it no longer reaches them: a person or a team was removed from
// its destinations. The feed's other conversations are left as they are, and
// one archived here opens again if the feed reaches that person later.
func (s *Service) ArchiveFeedInboxesOf(ctx context.Context, feedID uuid.UUID, userIDs []uuid.UUID) error {
	if len(userIDs) == 0 {
		return nil
	}
	if _, err := s.db.Exec(ctx, `
		UPDATE channels SET is_archived = TRUE, updated_at = NOW()
		WHERE id IN (SELECT channel_id FROM feed_inboxes WHERE feed_id = $1 AND user_id = ANY($2))
	`, feedID, userIDs); err != nil {
		return fmt.Errorf("archive feed conversations: %w", err)
	}
	return nil
}
