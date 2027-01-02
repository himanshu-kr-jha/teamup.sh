package drive

import (
	"context"
	"fmt"
	"io"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/virusscan"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Drive files in mail (.scratch/mail/spec.md, section 4): a link to a file in
// a message, and "Attach from Drive", which copies a file's bytes into the
// mail. Both go through the same check as opening the file (visible): the
// caller's own, a team folder's, the organization folder's, or one shared
// with them, as a viewer or more, and not in the trash. A link names the item
// only; whoever opens it is checked again by Drive, so a recipient opens it
// only if they may (Drive's rule 10: never outside the organization).

// MailFile is a Drive file somebody put in a message.
type MailFile struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	ContentType string    `json:"contentType"`
}

// mailable is a file the caller may view, for a message.
func (s *Service) mailable(ctx context.Context, orgID, userID, id uuid.UUID) (*row, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	it, err := visible(ctx, s.db, orgID, userID, id, false)
	if err != nil {
		return nil, err
	}
	if it.isFolder() || it.ObjectKey == nil {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf("%s is a folder. Only files can go in a message.", it.Name))
	}
	return it, nil
}

// FileForMail is a file the caller may view, to link to in a message.
func (s *Service) FileForMail(ctx context.Context, orgID, userID, id uuid.UUID) (*MailFile, error) {
	it, err := s.mailable(ctx, orgID, userID, id)
	if err != nil {
		return nil, err
	}
	return &MailFile{ID: it.ID, Name: it.Name, Size: it.SizeBytes, ContentType: it.ContentType}, nil
}

// OpenForMail is a file the caller may view, with its bytes, to copy into a
// message; the caller closes them.
func (s *Service) OpenForMail(ctx context.Context, orgID, userID, id uuid.UUID) (*MailFile, io.ReadCloser, error) {
	it, err := s.mailable(ctx, orgID, userID, id)
	if err != nil {
		return nil, nil, err
	}
	body, err := s.store.OpenStored(ctx, *it.ObjectKey)
	if err != nil {
		return nil, nil, err
	}
	return &MailFile{ID: it.ID, Name: it.Name, Size: it.SizeBytes, ContentType: it.ContentType}, body, nil
}

// SaveFromMail is Save to Drive for a mail's attachment (.scratch/mail/spec.md,
// section 6): its bytes, streamed from the mail engine, become a new file
// owned by the caller in a folder they may edit, checked as Save checks a
// conversation's file. size is the attachment's size as the engine says it,
// -1 when it does not; the quota is checked with it before any bytes move and
// with the size stored when the item is recorded. The mail keeps its own
// copy, so the bytes count twice (ADR 0004).
func (s *Service) SaveFromMail(ctx context.Context, orgID, userID, parentID uuid.UUID, filename, contentType string, size int64, body io.Reader) (*Item, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	if err := s.RequireUploadInto(ctx, orgID, userID, parentID); err != nil {
		return nil, err
	}
	name := driveNameFor(filename)
	if s.quota != nil && size > 0 {
		if err := s.quota.Check(ctx, orgID, userID, name, size); err != nil {
			return nil, err
		}
	}
	id := uuid.New()
	key := s.store.DriveObjectKey(orgID, id, name)
	stored, err := s.store.PutStored(ctx, key, body, size, contentType)
	if err != nil {
		return nil, err
	}
	// A file shown in place has to be what its name says, and no file may
	// carry a virus, as for an upload. Nobody can retry this one: the bytes
	// came from the engine, and go whatever the reason.
	checked, err := s.store.CheckStored(ctx, files.Stored{
		OrgID: orgID, Key: key, Name: name, Size: stored, Outcome: "saved", Source: virusscan.SourceDrive,
	})
	if err != nil {
		s.removeBytes(ctx, key)
		return nil, err
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		parent, err := lockFolder(ctx, tx, orgID, userID, parentID)
		if err != nil {
			return err
		}
		if s.quota != nil {
			if err := s.quota.CheckTx(ctx, tx, orgID, userID, name, stored); err != nil {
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
			userID, checked.Key, truncate(contentTypeOr(contentType), 128), stored, checked.Mark); err != nil {
			return fmt.Errorf("drive: record a file saved from mail: %w", err)
		}
		return record(ctx, tx, orgID, id, userID, ActUploaded, "")
	})
	// The bytes as written are done with either way: the item holds the
	// checked copy, or nothing does.
	s.removeBytes(ctx, key)
	if err != nil {
		s.removeBytes(ctx, checked.Key)
		return nil, err
	}
	return s.itemFor(ctx, orgID, userID, id)
}

func contentTypeOr(t string) string {
	if t == "" {
		return "application/octet-stream"
	}
	return t
}
