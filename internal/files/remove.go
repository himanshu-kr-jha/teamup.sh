package files

// Removing a file you sent (Drive stage 1, owner decision 17 December 2026):
// the sender of a chat file or a task comment file can take it away from its
// conversation at any time. The message stays, showing "File removed by the
// sender"; nobody can open the file any more; its bytes are deleted and it no
// longer counts against the sender's storage.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/minio/minio-go/v7"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// ErrFileRemoved is what every link route answers for a file its sender removed.
var ErrFileRemoved = apperrors.New(apperrors.CodeNotFound, "File removed by the sender")

// errNoSentFile is the one answer for every file the caller cannot remove,
// whatever the reason, so nobody learns whether somebody else's file exists.
var errNoSentFile = apperrors.New(apperrors.CodeNotFound, "no file you sent with that id")

// RemovedFile is a sent file just removed, for whoever shows its conversation.
type RemovedFile struct {
	ID       uuid.UUID
	OrgID    uuid.UUID
	Category string // "chat" or "tasks"
	// RefID is the channel or the task.
	RefID     string
	MessageID *uuid.UUID // chat
	CommentID *uuid.UUID // tasks
	RemovedBy uuid.UUID
}

// RemovalListener is told, after the removal is committed, that a sent file
// was removed, so the pages showing its conversation can change without a reload.
type RemovalListener interface {
	SentFileRemoved(ctx context.Context, f RemovedFile)
}

// AddRemovalListener adds l to those told about every removal.
func (s *Service) AddRemovalListener(l RemovalListener) {
	s.removalMu.Lock()
	defer s.removalMu.Unlock()
	s.removalListeners = append(s.removalListeners, l)
}

// TellRemoved tells every removal listener that f was removed some other way
// than RemoveSentFile: a file sent to yourself, deleted forever in Drive.
func (s *Service) TellRemoved(ctx context.Context, f RemovedFile) { s.tellRemoved(ctx, f) }

func (s *Service) tellRemoved(ctx context.Context, f RemovedFile) {
	s.removalMu.Lock()
	listeners := append([]RemovalListener(nil), s.removalListeners...)
	s.removalMu.Unlock()
	for _, l := range listeners {
		l.SentFileRemoved(ctx, f)
	}
}

// RemoveSentFile removes a chat or task comment file the caller uploaded and
// sent. Anybody else, administrators included, and a file that is not sent,
// already removed or deleted, get the same not-found answer.
func (s *Service) RemoveSentFile(ctx context.Context, orgID, userID, attachmentID uuid.UUID) error {
	if s.db == nil {
		return apperrors.New(apperrors.CodeUnavailable, "the database is not configured")
	}
	var (
		f         = RemovedFile{ID: attachmentID, OrgID: orgID, RemovedBy: userID}
		key       string
		driveItem *uuid.UUID
	)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("remove sent file: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op once committed
	// A file sent to yourself is also a file in your Drive (internal/chat,
	// self.go): it lets go of the Drive item, which goes too, and the bytes
	// are deleted here as for any removed file.
	err = tx.QueryRow(ctx, `
		WITH old AS (SELECT id, drive_item_id FROM attachments WHERE id = $1 FOR UPDATE)
		UPDATE attachments a
		SET removed_at = NOW(), removed_by = $3, drive_item_id = NULL
		FROM old
		WHERE a.id = old.id AND a.org_id = $2 AND a.uploaded_by = $3
		  AND a.category IN ('chat', 'tasks')
		  AND (a.message_id IS NOT NULL OR a.comment_id IS NOT NULL)
		  AND a.removed_at IS NULL AND a.deleted_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.id = a.message_id AND m.deleted_at IS NOT NULL)
		RETURNING a.object_key, a.category, a.ref_id, a.message_id, a.comment_id, old.drive_item_id
	`, attachmentID, orgID, userID).Scan(&key, &f.Category, &f.RefID, &f.MessageID, &f.CommentID, &driveItem)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNoSentFile
	}
	if err != nil {
		return fmt.Errorf("remove sent file: %w", err)
	}
	if driveItem != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM drive_items WHERE id = $1`, *driveItem); err != nil {
			return fmt.Errorf("remove sent file from Drive: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("remove sent file: %w", err)
	}

	// The row is what stops every link and every listing; the bytes go now if
	// storage lets them, and otherwise the hourly sweep keeps trying.
	if s.deleteBytes(ctx, key) {
		s.markBytesDeleted(ctx, attachmentID)
	}
	s.tellRemoved(ctx, f)
	return nil
}

// deleteBytes deletes a removed file's object, saying whether storage accepted.
func (s *Service) deleteBytes(ctx context.Context, key string) bool {
	if s.store == nil {
		return false
	}
	if err := s.store.RemoveObject(ctx, s.bucketName, key, minio.RemoveObjectOptions{}); err != nil {
		s.logger.Warn().Err(err).Str("object", key).Msg("could not delete a removed file's bytes; the sweep will try again")
		return false
	}
	return true
}

func (s *Service) markBytesDeleted(ctx context.Context, id uuid.UUID) {
	if _, err := s.db.Exec(ctx, `UPDATE attachments SET bytes_deleted_at = NOW() WHERE id = $1`, id); err != nil {
		s.logger.Warn().Err(err).Str("attachment", id.String()).Msg("could not mark a removed file's bytes deleted")
	}
}

// sweepRemovedFiles deletes the objects of removed files whose bytes storage
// refused to delete before, and marks each one it accepts.
func (s *Service) sweepRemovedFiles(ctx context.Context) (int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, object_key FROM attachments
		WHERE removed_at IS NOT NULL AND bytes_deleted_at IS NULL
		ORDER BY removed_at
		LIMIT 1000`)
	if err != nil {
		return 0, fmt.Errorf("sweep removed files: %w", err)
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
			return 0, fmt.Errorf("sweep removed files: %w", err)
		}
		todo = append(todo, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("sweep removed files: %w", err)
	}

	done, refused := 0, 0
	for _, p := range todo {
		if s.deleteBytes(ctx, p.key) {
			s.markBytesDeleted(ctx, p.id)
			done++
		} else {
			refused++
		}
	}
	if refused > 0 {
		return done, fmt.Errorf("sweep removed files: storage refused %d of %d deletes", refused, len(todo))
	}
	return done, nil
}
