package drive

// Save to Drive (stage 6): a copy of a file in a conversation, made inside the
// bucket and owned by whoever saves it. The conversation's file is not touched.

import (
	"context"
	"fmt"
	"path"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/files"
)

// errFileRemoved is a file its sender took out of its conversation: the same
// words the conversation shows in its place.
var errFileRemoved = files.ErrFileRemoved

// SaveSource names a file in a conversation.
type SaveSource struct {
	Kind string    `json:"kind"`
	ID   uuid.UUID `json:"id"`
}

// Save copies a file the caller may open in a conversation into a folder they
// may edit, as a new file they own. The folder may be in their My files, a
// team folder of theirs, the organization folder when they hold
// storage.manage, or a folder shared with them as an editor: the same check
// as an upload (editable, through roleOf), so the copy counts towards the
// saver's storage wherever it lands. The quota is checked with the file's
// stored size before anything is copied, and again when the item is recorded.
func (s *Service) Save(ctx context.Context, orgID, userID uuid.UUID, from SaveSource, parentID uuid.UUID, p Powers) (*Item, error) {
	if !validKind(from.Kind) {
		return nil, badRequest("Choose chat, tasks or meetings.")
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	src, err := s.openSource(ctx, orgID, userID, from.Kind, from.ID, p)
	if err != nil {
		return nil, err
	}
	if err := s.RequireUploadInto(ctx, orgID, userID, parentID); err != nil {
		return nil, err
	}
	name := driveNameFor(src.name)
	if s.quota != nil {
		if err := s.quota.Check(ctx, orgID, userID, name, src.size); err != nil {
			return nil, err
		}
	}

	id := uuid.New()
	// What a file is shown as is decided by its key's extension, and the
	// source was checked as what its own key says; the name a file goes by
	// may have been changed since. So the copy's key keeps the source key's
	// extension: a text file renamed "notes.pdf" is never shown as a PDF.
	key := s.store.DriveObjectKey(orgID, id, strings.TrimSuffix(name, path.Ext(name))+path.Ext(src.key))
	if err := s.store.CopyObject(ctx, src.key, key); err != nil {
		return nil, err
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		parent, err := lockFolder(ctx, tx, orgID, userID, parentID)
		if err != nil {
			return err
		}
		if s.quota != nil {
			if err := s.quota.CheckTx(ctx, tx, orgID, userID, name, src.size); err != nil {
				return err
			}
		}
		free, err := freeName(ctx, tx, parent.ID, name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO drive_items (id, org_id, space_kind, space_user_id, space_team_id, parent_id, kind, name,
			                         owner_id, object_key, content_type, size_bytes, created_by, updated_by, scan)
			VALUES ($1, $2, $3, $4, $5, $6, 'file', $7, $8, $9, $10, $11, $8, $8, $12)`,
			id, orgID, parent.SpaceKind, parent.SpaceUserID, parent.SpaceTeamID, parent.ID, free,
			userID, key, truncate(src.contentType, 128), src.size, src.scan); err != nil {
			return fmt.Errorf("drive: record saved file: %w", err)
		}
		return record(ctx, tx, orgID, id, userID, ActUploaded, "")
	})
	if err != nil {
		// Nothing points at the copy, so it goes.
		s.removeBytes(ctx, key)
		return nil, err
	}
	return s.itemFor(ctx, orgID, userID, id)
}

// driveNameFor is a conversation file's name as a Drive name: the same name
// where it is one, with what Drive does not allow in a name taken out.
func driveNameFor(filename string) string {
	n := strings.Map(func(r rune) rune {
		switch {
		case r == '/':
			return '_'
		case r < 0x20 || r == 0x7f:
			return -1
		}
		return r
	}, filename)
	if valid, err := ValidateName(n); err == nil {
		return valid
	}
	if r := []rune(strings.TrimSpace(n)); len(r) > maxNameRunes {
		// Too long: keep its start and its extension.
		ext := []rune(path.Ext(string(r)))
		if len(ext) >= maxNameRunes {
			ext = nil
		}
		short := string(r[:maxNameRunes-len(ext)]) + string(ext)
		if valid, err := ValidateName(short); err == nil {
			return valid
		}
	}
	return "File"
}
