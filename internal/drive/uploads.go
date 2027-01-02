package drive

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/virusscan"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Upload is where a page sends a file's bytes. Its UploadID is the item's id
// to be. A small file goes up in one PUT to UploadURL with Headers; a large
// one in parts, signed by the generic multipart routes.
type Upload struct {
	UploadID  uuid.UUID              `json:"uploadId"`
	UploadURL string                 `json:"uploadUrl,omitempty"`
	Headers   map[string]string      `json:"headers,omitempty"`
	ExpiresAt *time.Time             `json:"expiresAt,omitempty"`
	Multipart *files.MultipartUpload `json:"multipart,omitempty"`
}

// Link is a presigned link to a file's bytes.
type Link struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// pending is an upload asked for and not yet completed.
type pending struct {
	ID          uuid.UUID
	OrgID       uuid.UUID
	CreatedBy   uuid.UUID
	ParentID    uuid.UUID
	Name        string
	ContentType string
	SizeBytes   int64
	ObjectKey   string
	MultipartID *uuid.UUID
}

// RequireUploadInto is nil while userID may still upload into folderID:
// NOT_FOUND when the folder is unseen, in the trash or deleted, and FORBIDDEN
// when they may only view it. The generic multipart routes ask it before signing
// any part of a Drive upload (files.DriveAccess).
func (s *Service) RequireUploadInto(ctx context.Context, orgID, userID, folderID uuid.UUID) error {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return errNotFound
	}
	f, err := editable(ctx, s.db, orgID, userID, folderID, false)
	if err != nil {
		return err
	}
	if !f.isFolder() {
		return errNotFound
	}
	return nil
}

// AskUpload is the first step of putting a file into a folder: the name is
// checked, the caller must be able to edit the folder, and the declared size
// must fit their storage before any bytes move.
func (s *Service) AskUpload(ctx context.Context, orgID, userID, parentID uuid.UUID, filename string, size int64, contentType string) (*Upload, error) {
	name, err := ValidateName(filename)
	if err != nil {
		return nil, err
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	if err := s.RequireUploadInto(ctx, orgID, userID, parentID); err != nil {
		return nil, err
	}
	if size <= 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "An upload has to say how large it is.")
	}
	if limit := s.store.MaxUploadBytes(); size > limit {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf(
			"%s is %s; the largest file this server takes is %s.", name, files.HumanBytes(size), files.HumanBytes(limit)))
	}
	if s.quota != nil {
		if err := s.quota.Check(ctx, orgID, userID, name, size); err != nil {
			return nil, err
		}
	}
	if len(contentType) > 128 {
		contentType = ""
	}

	id := uuid.New()
	key := s.store.DriveObjectKey(orgID, id, name)
	if size > s.store.MultipartThreshold() {
		mp, err := s.store.StartDriveMultipart(ctx, orgID, userID, parentID, key, name, contentType, size)
		if err != nil {
			return nil, err
		}
		if err := s.recordPending(ctx, pending{
			ID: id, OrgID: orgID, CreatedBy: userID, ParentID: parentID, Name: name,
			ContentType: mp.ContentType, SizeBytes: size, ObjectKey: key, MultipartID: &mp.ID,
		}); err != nil {
			s.store.AbortDriveMultipart(ctx, orgID, mp.ID)
			return nil, err
		}
		return &Upload{UploadID: id, Multipart: mp}, nil
	}

	url, headers, expires, err := s.store.PresignDriveUpload(ctx, key, size, contentType)
	if err != nil {
		return nil, err
	}
	if err := s.recordPending(ctx, pending{
		ID: id, OrgID: orgID, CreatedBy: userID, ParentID: parentID, Name: name,
		ContentType: headers["Content-Type"], SizeBytes: size, ObjectKey: key,
	}); err != nil {
		return nil, err
	}
	return &Upload{UploadID: id, UploadURL: url, Headers: headers, ExpiresAt: &expires}, nil
}

func (s *Service) recordPending(ctx context.Context, p pending) error {
	if _, err := s.db.Exec(ctx, `
		INSERT INTO drive_uploads (id, org_id, created_by, parent_id, name, content_type, size_bytes, object_key, multipart_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		p.ID, p.OrgID, p.CreatedBy, p.ParentID, p.Name, truncate(p.ContentType, 128), p.SizeBytes, p.ObjectKey, p.MultipartID); err != nil {
		return fmt.Errorf("drive: record upload: %w", err)
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return ""
}

// loadPending reads the caller's own upload in progress, or errNotFound.
func (s *Service) loadPending(ctx context.Context, orgID, userID, id uuid.UUID) (*pending, error) {
	var p pending
	err := s.db.QueryRow(ctx, `
		SELECT id, org_id, created_by, parent_id, name, content_type, size_bytes, object_key, multipart_id
		FROM drive_uploads WHERE id = $1 AND org_id = $2 AND created_by = $3`, id, orgID, userID).
		Scan(&p.ID, &p.OrgID, &p.CreatedBy, &p.ParentID, &p.Name, &p.ContentType, &p.SizeBytes, &p.ObjectKey, &p.MultipartID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("drive: read upload: %w", err)
	}
	return &p, nil
}

// throwAway forgets an upload and removes whatever of it storage holds.
func (s *Service) throwAway(ctx context.Context, p *pending) {
	if _, err := s.db.Exec(ctx, `DELETE FROM drive_uploads WHERE id = $1`, p.ID); err != nil {
		s.logger.Warn().Err(err).Str("upload", p.ID.String()).Msg("could not forget a Drive upload; the sweep will")
	}
	if p.MultipartID != nil {
		s.store.AbortDriveMultipart(ctx, p.OrgID, *p.MultipartID)
	}
	s.removeBytes(ctx, p.ObjectKey)
}

// removeBytes deletes an object, saying so in the log when storage refuses.
func (s *Service) removeBytes(ctx context.Context, key string) {
	if err := s.store.DeleteStored(ctx, key); err != nil {
		s.logger.Warn().Err(err).Str("object", key).Msg("could not remove a Drive file's bytes")
	}
}

// CompleteUpload records an upload as an item once its bytes are in storage:
// the caller must still be able to edit the folder, the stored size must be
// the declared one, and it must fit their storage, checked under a lock on
// them. A name already taken in the folder is numbered.
//
// Completing the same upload again, after an answer that was lost or at the
// same moment as another request, answers the item the first made: the item
// takes the upload's id, so only one is ever written, charged once.
func (s *Service) CompleteUpload(ctx context.Context, orgID, userID, id uuid.UUID) (*Item, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	it, err := s.completeUpload(ctx, orgID, userID, id)
	if err != nil {
		var done bool
		if qerr := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM drive_items WHERE id = $1 AND org_id = $2 AND created_by = $3)`,
			id, orgID, userID).Scan(&done); qerr == nil && done {
			return s.itemFor(ctx, orgID, userID, id)
		}
	}
	return it, err
}

func (s *Service) completeUpload(ctx context.Context, orgID, userID, id uuid.UUID) (*Item, error) {
	p, err := s.loadPending(ctx, orgID, userID, id)
	if err != nil {
		return nil, err
	}
	if err := s.RequireUploadInto(ctx, orgID, userID, p.ParentID); err != nil {
		// It can never be completed now.
		s.throwAway(ctx, p)
		return nil, err
	}

	var size int64
	if p.MultipartID != nil {
		size, err = s.store.AssembleDriveMultipart(ctx, orgID, userID, *p.MultipartID)
		if err != nil {
			return nil, err
		}
		// Assembled, its parts are one object: a retry of this completion
		// (the scanner not answering) finds it as a single upload's.
		if _, err := s.db.Exec(ctx, `UPDATE drive_uploads SET multipart_id = NULL WHERE id = $1`, p.ID); err != nil {
			return nil, fmt.Errorf("drive: note an assembled upload: %w", err)
		}
		p.MultipartID = nil
	} else {
		size, err = s.store.StoredSize(ctx, p.ObjectKey)
		if err != nil {
			// Not there yet: the page may still send it.
			return nil, apperrors.New(apperrors.CodeBadRequest, "That file has not finished uploading.")
		}
	}
	if size != p.SizeBytes {
		s.throwAway(ctx, p)
		return nil, apperrors.New(apperrors.CodeBadRequest, "That upload is not the size it said it would be.")
	}
	// What is recorded is a checked copy under a key the browser never had a
	// URL for: it really is what its name says, and carries no virus. One
	// refused goes, bytes and all. A check that could not be made (the
	// scanner not answering) is left to retry, the staging bytes kept.
	checked, err := s.store.CheckStored(ctx, files.Stored{
		OrgID: orgID, Key: p.ObjectKey, Name: p.Name, Size: size, Outcome: "added", Source: virusscan.SourceDrive,
	})
	if err != nil {
		if files.Refused(err) {
			s.throwAway(ctx, p)
		}
		return nil, err
	}

	err = s.inTx(ctx, func(tx pgx.Tx) error {
		parent, err := lockFolder(ctx, tx, orgID, userID, p.ParentID)
		if err != nil {
			return err
		}
		if s.quota != nil {
			if err := s.quota.CheckTx(ctx, tx, orgID, userID, p.Name, size); err != nil {
				return err
			}
		}
		name, err := freeName(ctx, tx, parent.ID, p.Name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO drive_items (id, org_id, space_kind, space_user_id, space_team_id, parent_id, kind, name,
			                         owner_id, object_key, content_type, size_bytes, created_by, updated_by, scan)
			VALUES ($1, $2, $3, $4, $5, $6, 'file', $7, $8, $9, $10, $11, $8, $8, $12)`,
			p.ID, orgID, parent.SpaceKind, parent.SpaceUserID, parent.SpaceTeamID, parent.ID, name,
			userID, checked.Key, p.ContentType, size, checked.Mark); err != nil {
			return fmt.Errorf("drive: record file: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM drive_uploads WHERE id = $1`, p.ID); err != nil {
			return fmt.Errorf("drive: forget upload: %w", err)
		}
		return record(ctx, tx, orgID, p.ID, userID, ActUploaded, "")
	})
	if err != nil {
		// Nobody can reach the checked copy without its item. Refused (the
		// quota, or the folder gone meanwhile): the staging bytes go too.
		s.removeBytes(ctx, checked.Key)
		if apperrors.HTTPStatus(err) < 500 {
			s.throwAway(ctx, p)
		}
		return nil, err
	}
	// The staging bytes are done with: the item holds the checked copy.
	s.removeBytes(ctx, p.ObjectKey)
	return s.itemFor(ctx, orgID, userID, p.ID)
}

// DiscardUpload throws away the caller's own upload that is not completed.
func (s *Service) DiscardUpload(ctx context.Context, orgID, userID, id uuid.UUID) error {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return err
	}
	p, err := s.loadPending(ctx, orgID, userID, id)
	if err != nil {
		return err
	}
	s.throwAway(ctx, p)
	return nil
}

// LinkTo is a presigned link to a file the caller may see and that is not in
// the trash, working for LinkExpiry, under the file's current name: shown in
// place when inline is asked for and the kind cannot run script, otherwise a
// download.
func (s *Service) LinkTo(ctx context.Context, orgID, userID, id uuid.UUID, inline bool) (*Link, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	it, err := visible(ctx, s.db, orgID, userID, id, false)
	if err != nil {
		return nil, err
	}
	if it.isFolder() || it.ObjectKey == nil {
		return nil, apperrors.New(apperrors.CodeBadRequest, "A folder has no link of its own.")
	}
	url, err := s.store.PresignDriveRead(ctx, *it.ObjectKey, it.Name, inline, LinkExpiry)
	if err != nil {
		return nil, err
	}
	s.recordOpened(ctx, orgID, it.ID, userID)
	return &Link{URL: url, ExpiresAt: time.Now().Add(LinkExpiry)}, nil
}

// SweepAbandonedUploads throws away uploads asked for and never completed
// that are older than olderThan, with their bytes. Answers how many.
func (s *Service) SweepAbandonedUploads(ctx context.Context, olderThan time.Duration) (int, error) {
	rows, err := s.db.Query(ctx, `
		DELETE FROM drive_uploads WHERE created_at < NOW() - $1::interval
		RETURNING id, org_id, object_key, multipart_id`, olderThan.String())
	if err != nil {
		return 0, fmt.Errorf("drive: sweep uploads: %w", err)
	}
	var gone []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.ID, &p.OrgID, &p.ObjectKey, &p.MultipartID); err != nil {
			rows.Close()
			return 0, fmt.Errorf("drive: sweep uploads: %w", err)
		}
		gone = append(gone, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("drive: sweep uploads: %w", err)
	}
	for i := range gone {
		if gone[i].MultipartID != nil {
			s.store.AbortDriveMultipart(ctx, gone[i].OrgID, *gone[i].MultipartID)
		}
		s.removeBytes(ctx, gone[i].ObjectKey)
	}
	return len(gone), nil
}
