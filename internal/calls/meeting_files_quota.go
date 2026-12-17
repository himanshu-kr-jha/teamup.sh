package calls

// Drive stage 1 in a meeting's chat: a member's files count against their
// storage, a guest's against nobody but the organization's total, and a
// member removes a file they sent at any time.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// QuotaChecker is the storage quota's check (internal/quota). Every refusal
// is apperrors.CodeQuotaExceeded, which answers 413.
type QuotaChecker interface {
	// Check is a member's file of the declared size.
	Check(ctx context.Context, orgID, userID uuid.UUID, filename string, size int64) error
	// CheckGuest is a guest's file: the organization's total only.
	CheckGuest(ctx context.Context, orgID uuid.UUID, filename string, size int64) error
	// CheckTx is a member's file with its stored size, inside the transaction
	// that binds it, holding a lock on the member until it ends.
	CheckTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID, filename string, size int64) error
}

// SetQuota wires the storage quota. Without it nothing is refused for size
// beyond the meeting file limit.
func (s *Service) SetQuota(q QuotaChecker) { s.quota = q }

// checkDeclared is the check when a file is added, with its declared size.
func (s *Service) checkDeclared(ctx context.Context, orgID uuid.UUID, from chatSender, name string, size int64) error {
	if s.quota == nil {
		return nil
	}
	if from.userID != nil {
		return s.quota.Check(ctx, orgID, *from.userID, name, size)
	}
	return s.quota.CheckGuest(ctx, orgID, name, size)
}

// checkStored is the check when a member's file is sent, with the size
// storage measured. A guest's was checked against the organization's total
// when it was added, and counts against nobody.
func (s *Service) checkStored(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, from chatSender, f pendingFile) error {
	if s.quota == nil || from.userID == nil {
		return nil
	}
	return s.quota.CheckTx(ctx, tx, orgID, *from.userID, f.Filename, f.SizeBytes)
}

// storedDeleter is a MeetingFileStore that can say whether a delete was
// accepted. *files.Service is one; without it a delete is taken as done.
type storedDeleter interface {
	DeleteStored(ctx context.Context, key string) error
}

// deleteStored deletes the bytes at key and says whether storage accepted.
func (s *Service) deleteStored(ctx context.Context, key string) bool {
	if s.meetingFiles == nil {
		return false
	}
	if d, ok := s.meetingFiles.(storedDeleter); ok {
		if err := d.DeleteStored(ctx, key); err != nil {
			s.logger.Warn().Err(err).Msg("could not delete a removed meeting file's bytes; the sweep will try again")
			return false
		}
		return true
	}
	s.meetingFiles.RemoveStored(ctx, key)
	return true
}

// RemoveChatFile is a member taking a file they sent out of a meeting's chat,
// during the meeting or at any time after. Only the member who sent it may;
// anybody else, whatever their permissions, gets ErrNoChatFile, as for a file
// that is not there. The message stays, and the people in the room are sent
// it again with the file marked removed.
func (s *Service) RemoveChatFile(ctx context.Context, orgID, callID, userID, fileID uuid.UUID) error {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return ErrNoChatFile
	}
	var (
		key       string
		messageID uuid.UUID
	)
	err = s.db.QueryRow(ctx, `
		UPDATE call_message_files SET removed_at = NOW(), removed_by = $4
		WHERE id = $1 AND call_id = $2 AND org_id = $3 AND uploaded_by_user = $4
		  AND message_id IS NOT NULL AND removed_at IS NULL
		RETURNING object_key, message_id
	`, fileID, call.ID, call.OrgID, userID).Scan(&key, &messageID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoChatFile
	}
	if err != nil {
		return fmt.Errorf("remove meeting file: %w", err)
	}

	if s.deleteStored(ctx, key) {
		s.markChatFileBytesDeleted(ctx, fileID)
	}

	// The whole message again, so pages replace the one they have.
	msg, err := s.chatMessage(ctx, call.ID, messageID)
	if err != nil {
		s.logger.Warn().Err(err).Str("call", call.ID.String()).Msg("could not read a meeting chat message after a removal")
		return nil
	}
	payload, _ := json.Marshal(msg)
	if err := s.mediaOf().SendData(ctx, call.RoomName, MeetingChatTopic, payload); err != nil && !errors.Is(err, errNoMedia) {
		// After the meeting there is no room to tell; whoever opens the chat reads it.
		s.logger.Debug().Err(err).Str("call", call.ID.String()).Msg("could not tell the room a file was removed")
	}
	return nil
}

func (s *Service) markChatFileBytesDeleted(ctx context.Context, id uuid.UUID) {
	if _, err := s.db.Exec(ctx, `UPDATE call_message_files SET bytes_deleted_at = NOW() WHERE id = $1`, id); err != nil {
		s.logger.Warn().Err(err).Str("file", id.String()).Msg("could not mark a removed meeting file's bytes deleted")
	}
}

// chatMessage is one message of a call's chat with its files.
func (s *Service) chatMessage(ctx context.Context, callID, messageID uuid.UUID) (*ChatMessage, error) {
	var (
		m               ChatMessage
		userID, guestID *uuid.UUID
	)
	if err := s.db.QueryRow(ctx, `
		SELECT id, call_id, sender_user_id, sender_guest_id, sender_name, content, created_at, system
		FROM call_messages WHERE id = $1 AND call_id = $2
	`, messageID, callID).Scan(&m.ID, &m.CallID, &userID, &guestID, &m.SenderName, &m.Content, &m.CreatedAt, &m.System); err != nil {
		return nil, fmt.Errorf("read meeting chat message: %w", err)
	}
	m.CreatedAt = m.CreatedAt.UTC()
	switch {
	case guestID != nil:
		m.SenderID, m.Guest = GuestIdentityPrefix+guestID.String(), true
	case userID != nil:
		m.SenderID = userID.String()
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, filename, content_type, size_bytes, removed_at IS NOT NULL FROM call_message_files
		WHERE message_id = $1 ORDER BY position
	`, messageID)
	if err != nil {
		return nil, fmt.Errorf("read meeting chat message: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var f ChatFile
		if err := rows.Scan(&f.ID, &f.Filename, &f.ContentType, &f.SizeBytes, &f.Removed); err != nil {
			return nil, fmt.Errorf("read meeting chat message: %w", err)
		}
		if f.Removed {
			f = ChatFile{ID: f.ID, Removed: true}
		}
		m.Files = append(m.Files, f)
	}
	return &m, rows.Err()
}

// sweepRemovedChatFiles deletes the bytes of removed meeting files that
// storage refused to delete before, and marks each one it accepts.
func (s *Service) sweepRemovedChatFiles(ctx context.Context) (int, error) {
	if s.meetingFiles == nil {
		return 0, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, object_key FROM call_message_files
		WHERE removed_at IS NOT NULL AND bytes_deleted_at IS NULL
		ORDER BY removed_at LIMIT 1000`)
	if err != nil {
		return 0, fmt.Errorf("sweep removed meeting files: %w", err)
	}
	type pending struct {
		id  uuid.UUID
		key string
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.key); err != nil {
			rows.Close()
			return 0, fmt.Errorf("sweep removed meeting files: %w", err)
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("sweep removed meeting files: %w", err)
	}
	done := 0
	for _, p := range todo {
		if s.deleteStored(ctx, p.key) {
			s.markChatFileBytesDeleted(ctx, p.id)
			done++
		}
	}
	return done, nil
}
