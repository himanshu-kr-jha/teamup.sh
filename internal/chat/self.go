package chat

// Your own chat (owner, 27 Dec 2026): every person has one conversation with
// themselves, as WhatsApp's "Message yourself": notes, links and files kept
// where they keep everything else. It is a channel of type 'self' with its
// person as its only member, shown to them as "<name> (You)" at the top of
// their conversations. Nobody else can be added, nobody is told about what is
// written in it, and it has no settings.
//
// A file sent in it is also in its person's Drive (SelfFiles), as the same
// stored object, counted once, as My files.

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// SelfChannelType is channels.type for a person's chat with themselves.
const SelfChannelType = "self"

// selfSuffix follows a person's name where their own chat is named.
const selfSuffix = " (You)"

// SelfFiles puts files sent in somebody's own chat into their Drive: each
// becomes a Drive file of theirs over the same stored object, and the
// attachment points at it. *drive.Service satisfies it; chat knows nothing
// else of Drive.
type SelfFiles interface {
	FilesSentToSelf(ctx context.Context, orgID, userID uuid.UUID, attachmentIDs []uuid.UUID) error
}

// SetSelfFiles wires Drive. Without it a file sent to yourself stays a chat
// file, counted as chat.
func (s *Service) SetSelfFiles(f SelfFiles) { s.selfFiles = f }

// errSelfChat is any change a chat with yourself does not take.
var errSelfChat = apperrors.New(apperrors.CodeBadRequest, "this is your own chat; it has nobody else in it and no settings")

// ensureSelfChat makes userID's own chat if they have none, and answers its id.
// Made in one statement that does nothing when it exists, so listing
// conversations costs a read; two made at once meet at the unique index.
func (s *Service) ensureSelfChat(ctx context.Context, orgID, userID uuid.UUID) (uuid.UUID, error) {
	if _, err := s.db.Exec(ctx, `
		WITH made AS (
			INSERT INTO channels (id, org_id, name, type, created_by, is_private, created_at, updated_at)
			SELECT gen_random_uuid(), u.org_id, NULL, 'self', u.id, TRUE, NOW(), NOW()
			FROM users u
			WHERE u.id = $2 AND u.org_id = $1 AND u.deleted_at IS NULL
			  AND NOT EXISTS (SELECT 1 FROM channels c
			                  WHERE c.created_by = $2 AND c.type = 'self' AND c.deleted_at IS NULL)
			ON CONFLICT (created_by) WHERE type = 'self' AND deleted_at IS NULL DO NOTHING
			RETURNING id
		)
		INSERT INTO channel_members (channel_id, user_id, role, joined_at)
		SELECT id, $2, 'owner', NOW() FROM made
	`, orgID, userID); err != nil {
		return uuid.Nil, fmt.Errorf("make your own chat: %w", err)
	}
	var id uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT id FROM channels
		WHERE org_id = $1 AND created_by = $2 AND type = 'self' AND deleted_at IS NULL`, orgID, userID).Scan(&id)
	if err == pgx.ErrNoRows {
		return uuid.Nil, apperrors.New(apperrors.CodeNotFound, "that person is not in this organization")
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("find your own chat: %w", err)
	}
	return id, nil
}

// openSelfChat is OpenDirectMessage with yourself.
func (s *Service) openSelfChat(ctx context.Context, orgID, userID uuid.UUID) (*Channel, error) {
	id, err := s.ensureSelfChat(ctx, orgID, userID)
	if err != nil {
		return nil, err
	}
	return s.GetChannel(ctx, orgID, id)
}

// channelType is a channel's type, or "" when there is no such channel.
func (s *Service) channelType(ctx context.Context, channelID uuid.UUID) (string, error) {
	var kind string
	err := s.db.QueryRow(ctx, `SELECT type FROM channels WHERE id = $1`, channelID).Scan(&kind)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("channel type: %w", err)
	}
	return kind, nil
}

// filesToDrive hands files just sent in a channel to Drive when the channel is
// the sender's own chat. The message is sent already, so a failure here is
// logged rather than answered: the file stays a chat file, counted once, as
// chat, and nothing is lost.
func (s *Service) filesToDrive(ctx context.Context, orgID, channelID, userID uuid.UUID, atts []Attachment) {
	if s.selfFiles == nil || len(atts) == 0 {
		return
	}
	kind, err := s.channelType(ctx, channelID)
	if err != nil {
		s.logger.Error().Err(err).Msg("could not tell whether files went to your own chat")
		return
	}
	if kind != SelfChannelType {
		return
	}
	ids := make([]uuid.UUID, 0, len(atts))
	for _, a := range atts {
		if id, err := uuid.Parse(a.ID); err == nil {
			ids = append(ids, id)
		}
	}
	if err := s.selfFiles.FilesSentToSelf(ctx, orgID, userID, ids); err != nil {
		s.logger.Error().Err(err).Str("channel", channelID.String()).Msg("files sent to yourself did not reach Drive; they stay chat files")
	}
}

// dropDriveCopies lets go of, and deletes, the Drive items of a deleted
// message's files, in its transaction. Each file is marked removed so the
// hourly sweep of removed files deletes its bytes, which the Drive item no
// longer owns.
func dropDriveCopies(ctx context.Context, tx pgx.Tx, messageID uuid.UUID) error {
	rows, err := tx.Query(ctx, `
		SELECT drive_item_id FROM attachments
		WHERE message_id = $1 AND drive_item_id IS NOT NULL
		FOR UPDATE`, messageID)
	if err != nil {
		return fmt.Errorf("find files in Drive: %w", err)
	}
	var items []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("find files in Drive: %w", err)
		}
		items = append(items, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("find files in Drive: %w", err)
	}
	if len(items) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE attachments
		SET drive_item_id = NULL, removed_at = COALESCE(removed_at, NOW()), removed_by = COALESCE(removed_by, uploaded_by)
		WHERE message_id = $1 AND drive_item_id IS NOT NULL`, messageID); err != nil {
		return fmt.Errorf("let go of files in Drive: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM drive_items WHERE id = ANY($1)`, items); err != nil {
		return fmt.Errorf("delete files from Drive: %w", err)
	}
	return nil
}
