package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// Hiding a conversation (owner, 31 Dec 2026), as Slack's "Close conversation":
// somebody takes a conversation with a person, or with a feed, out of their
// own list. Nothing is deleted, the history stays, and the other side notices
// nothing. It comes back by itself when anything new is said in it, and when
// they open that person again or call them.
//
// The mark is channel_members.hidden_at (migration 0086). A conversation is
// hidden while nothing on its timeline is newer than that, so a new message
// brings it back without anything having to clear the mark: sending stays one
// insert, and a hide and a message at the same moment cannot leave it hidden
// over a message that came after.

// hideableTypes are the conversations that can be hidden: with a person, or a
// feed's with you. A channel is left or archived instead, and your own chat is
// pinned.
var hideableTypes = map[string]bool{"dm": true, FeedChannelType: true}

// stillHidden is the rule ListChannels applies, and the web applies again to
// the list it keeps up to date from the socket (web/src/features/chat/hidden.ts).
func stillHidden(hiddenAt, lastMessageAt *time.Time) bool {
	if hiddenAt == nil {
		return false
	}
	return lastMessageAt == nil || !lastMessageAt.After(*hiddenAt)
}

// userBroadcaster reaches every device one person has open. The hub is one;
// a broadcaster without it (as in most tests) simply tells nobody.
type userBroadcaster interface {
	BroadcastToUser(userID string, msg *protocol.Message)
}

// HideConversation hides a conversation from one person's list and returns as
// of when. Only a member can, and only a conversation with a person or a
// feed's; somebody else's, or another organization's, is not found.
func (s *Service) HideConversation(ctx context.Context, orgID, channelID, userID uuid.UUID) (time.Time, error) {
	kind, err := s.memberConversationType(ctx, orgID, channelID, userID)
	if err != nil {
		return time.Time{}, err
	}
	if !hideableTypes[kind] {
		return time.Time{}, apperrors.New(apperrors.CodeBadRequest,
			"only a conversation with a person or a feed can be hidden; leave a channel instead")
	}
	// As of the newest of now and the latest message, so whatever was already
	// there is hidden with it whichever clock stamped it. Now is taken here,
	// as every message's time is (createMessage), not from the database.
	var at time.Time
	if err := s.db.QueryRow(ctx, `
		UPDATE channel_members cm
		SET hidden_at = GREATEST($3::timestamptz,
		      (SELECT MAX(m.created_at) FROM messages m
		       WHERE m.channel_id = cm.channel_id AND m.deleted_at IS NULL AND m.reply_to IS NULL))
		WHERE cm.channel_id = $1 AND cm.user_id = $2
		RETURNING cm.hidden_at
	`, channelID, userID, time.Now()).Scan(&at); err != nil {
		return time.Time{}, fmt.Errorf("hide conversation: %w", err)
	}
	s.announceHidden(channelID, userID, "hidden")
	return at, nil
}

// UnhideConversation puts a hidden conversation back in its person's list, as
// Undo does. Not hidden is nothing to do.
func (s *Service) UnhideConversation(ctx context.Context, orgID, channelID, userID uuid.UUID) error {
	if _, err := s.memberConversationType(ctx, orgID, channelID, userID); err != nil {
		return err
	}
	return s.showConversation(ctx, channelID, userID)
}

// ShowDirectMessage brings back somebody's conversation with another person
// if they had hidden it, as starting a call with that person does. No
// conversation between them yet is nothing to do.
func (s *Service) ShowDirectMessage(ctx context.Context, orgID, userID, otherID uuid.UUID) error {
	var shown []uuid.UUID
	rows, err := s.db.Query(ctx, `
		UPDATE channel_members mine SET hidden_at = NULL
		FROM channels c
		JOIN channel_members theirs ON theirs.channel_id = c.id AND theirs.user_id = $3
		WHERE mine.channel_id = c.id AND mine.user_id = $2 AND mine.hidden_at IS NOT NULL
		  AND c.org_id = $1 AND c.type = 'dm' AND c.deleted_at IS NULL
		RETURNING c.id
	`, orgID, userID, otherID)
	if err != nil {
		return fmt.Errorf("show direct message: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("show direct message: %w", err)
		}
		shown = append(shown, id)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("show direct message: %w", err)
	}
	for _, id := range shown {
		s.announceHidden(id, userID, "shown")
	}
	return nil
}

// showConversation clears one person's hidden mark on a conversation, and
// tells their other devices when there was one.
func (s *Service) showConversation(ctx context.Context, channelID, userID uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE channel_members SET hidden_at = NULL
		WHERE channel_id = $1 AND user_id = $2 AND hidden_at IS NOT NULL
	`, channelID, userID)
	if err != nil {
		return fmt.Errorf("show conversation: %w", err)
	}
	if tag.RowsAffected() > 0 {
		s.announceHidden(channelID, userID, "shown")
	}
	return nil
}

// memberConversationType is the type of a live conversation in the
// organization that the person is a member of, or not found.
func (s *Service) memberConversationType(ctx context.Context, orgID, channelID, userID uuid.UUID) (string, error) {
	var kind string
	err := s.db.QueryRow(ctx, `
		SELECT c.type FROM channels c
		JOIN channel_members cm ON cm.channel_id = c.id AND cm.user_id = $3
		WHERE c.id = $1 AND c.org_id = $2 AND c.deleted_at IS NULL
	`, channelID, orgID, userID).Scan(&kind)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", apperrors.New(apperrors.CodeNotFound, "conversation not found")
		}
		return "", fmt.Errorf("find conversation: %w", err)
	}
	return kind, nil
}

// announceHidden tells the person's other devices, and nobody else, so a
// conversation hidden on the laptop leaves the phone's list too. Sent as a
// membership change, which every page already answers by re-reading the list.
func (s *Service) announceHidden(channelID, userID uuid.UUID, action string) {
	b, ok := s.broadcaster.(userBroadcaster)
	if !ok {
		return
	}
	b.BroadcastToUser(userID.String(), protocol.NewMessage(protocol.TypeChatMembership, protocol.ChatMembershipChangedPayload{
		ChannelID: channelID.String(),
		UserIDs:   []string{userID.String()},
		Action:    action,
	}))
}
