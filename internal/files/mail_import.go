package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/minio/minio-go/v7"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// A file to bring into a mailbox (internal/mailimport, mail stage 10): a
// Google Takeout archive, an .mbox, a .zip of .eml files or TeamUp's own
// export. It goes up with the same resumable multipart upload as any large
// file, under a category that is not in allowedCategories, so no generic
// route serves it back: it is the uploader's alone until their import takes
// it, it counts against nobody's quota, and mailimport deletes it when the
// import ends (and the sweeps delete it after 7 days at the latest).

// MailImportCategory is the category of a mail import file's
// multipart_uploads row and the part of its key that marks it.
const MailImportCategory = "mail_import"

// MailImportMaxBytes is the largest file an import takes: Google Takeout's
// largest archive part (the spec's "Limits").
const MailImportMaxBytes int64 = 50 << 30

// MailImportKept is how long a mail import's upload is kept, finished or
// not, before the sweep of abandoned uploads takes it: the 7 days the spec
// keeps a staged file, so a slow 50 GB upload is not cut short at a day.
const MailImportKept = 7 * 24 * time.Hour

// RowQuerier is a pool or a transaction.
type RowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ErrStoredFileMissing is a staged file that is no longer in storage.
var ErrStoredFileMissing = errors.New("files: the stored file is not there")

// MailImportFile is a finished upload, as the mail import reads it.
type MailImportFile struct {
	ID       uuid.UUID `json:"id"`
	Key      string    `json:"-"`
	Filename string    `json:"filename"`
	Size     int64     `json:"size"`
}

// StoredFile is a stored object read at any place, for a server that reads
// the inside of a .zip. The caller closes it.
type StoredFile interface {
	io.ReaderAt
	io.Closer
	Size() int64
}

// StartMailImportUpload starts the resumable upload of a file to bring in.
// Its parts are signed by the generic route, for the uploader only.
func (s *Service) StartMailImportUpload(ctx context.Context, orgID, userID uuid.UUID, filename string, size int64) (*MultipartUpload, error) {
	if s.presigner == nil || s.multipart == nil || s.db == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	filename = sanitizeFilename(strings.TrimSpace(filename))
	if size <= 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "an upload has to declare how large it is")
	}
	if size > MailImportMaxBytes {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf(
			"that file is %s; the largest TeamUp brings in is %s", humanBytes(size), humanBytes(MailImportMaxBytes)))
	}
	if err := s.requireOrgMember(ctx, orgID, userID); err != nil {
		return nil, err
	}
	partSize, partCount, err := planParts(size)
	if err != nil {
		return nil, err
	}
	key := s.buildObjectKey(UploadRequest{OrgID: orgID.String(), Category: MailImportCategory, RefID: userID.String(), Filename: filename})
	const contentType = "application/octet-stream"
	storageUploadID, err := s.multipart.NewMultipartUpload(ctx, s.bucketName, key, minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return nil, fmt.Errorf("start mail import upload: %w", err)
	}
	up := MultipartUpload{
		OrgID: orgID, CreatedBy: userID, Category: MailImportCategory, RefID: userID.String(), ObjectKey: key,
		Filename: filename, ContentType: contentType, TotalBytes: size, PartSize: partSize, PartCount: partCount,
		storageUploadID: storageUploadID,
	}
	err = s.db.QueryRow(ctx, `
		INSERT INTO multipart_uploads (org_id, created_by, category, ref_id, object_key,
		                               storage_upload_id, filename, content_type,
		                               total_bytes, part_size, part_count)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		RETURNING id, created_at
	`, up.OrgID, up.CreatedBy, up.Category, up.RefID, up.ObjectKey, up.storageUploadID,
		up.Filename, up.ContentType, up.TotalBytes, up.PartSize, up.PartCount).Scan(&up.ID, &up.CreatedAt)
	if err != nil {
		s.abortQuietly(ctx, key, storageUploadID)
		return nil, fmt.Errorf("record mail import upload: %w", err)
	}
	return &up, nil
}

// CompleteMailImportUpload puts the parts together and keeps the row, marked
// finished, until the person's import claims it.
func (s *Service) CompleteMailImportUpload(ctx context.Context, orgID, userID, id uuid.UUID) (*MailImportFile, error) {
	up, err := s.loadUpload(ctx, "mail_import_complete", orgID, userID, id)
	if err != nil {
		return nil, err
	}
	if up.Category != MailImportCategory {
		return nil, apperrors.New(apperrors.CodeNotFound, "no upload in progress with that id")
	}
	size, err := s.assemble(ctx, up)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(ctx, `UPDATE multipart_uploads SET completed_at = NOW() WHERE id = $1`, up.ID); err != nil {
		return nil, fmt.Errorf("mark mail import upload complete: %w", err)
	}
	return &MailImportFile{ID: up.ID, Key: up.ObjectKey, Filename: up.Filename, Size: size}, nil
}

// ClaimMailImportUpload takes a finished upload for an import: it answers
// the file once, to the person who uploaded it, and forgets the row. q is
// the transaction that makes the import, so a claim whose import is never
// made leaves the row for the sweep; nil is the pool.
func (s *Service) ClaimMailImportUpload(ctx context.Context, q RowQuerier, orgID, userID, id uuid.UUID) (*MailImportFile, error) {
	if q == nil {
		if s.db == nil {
			return nil, apperrors.New(apperrors.CodeInternal, "file access control unavailable")
		}
		q = s.db
	}
	var f MailImportFile
	err := q.QueryRow(ctx, `
		DELETE FROM multipart_uploads
		WHERE id = $1 AND org_id = $2 AND created_by = $3 AND category = $4 AND completed_at IS NOT NULL
		RETURNING id, object_key, filename, total_bytes
	`, id, orgID, userID, MailImportCategory).Scan(&f.ID, &f.Key, &f.Filename, &f.Size)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperrors.New(apperrors.CodeNotFound, "no finished upload with that id")
	}
	if err != nil {
		return nil, fmt.Errorf("claim mail import upload: %w", err)
	}
	return &f, nil
}

// FinishedMailImportUpload answers a finished upload to its uploader without
// taking it, for the start screen's estimate: its name and its size.
func (s *Service) FinishedMailImportUpload(ctx context.Context, orgID, userID, id uuid.UUID) (*MailImportFile, error) {
	if s.db == nil {
		return nil, apperrors.New(apperrors.CodeInternal, "file access control unavailable")
	}
	var f MailImportFile
	err := s.db.QueryRow(ctx, `
		SELECT id, object_key, filename, total_bytes FROM multipart_uploads
		WHERE id = $1 AND org_id = $2 AND created_by = $3 AND category = $4 AND completed_at IS NOT NULL
	`, id, orgID, userID, MailImportCategory).Scan(&f.ID, &f.Key, &f.Filename, &f.Size)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperrors.New(apperrors.CodeNotFound, "no finished upload with that id")
	}
	if err != nil {
		return nil, fmt.Errorf("read mail import upload: %w", err)
	}
	return &f, nil
}

// OpenMailImportFile reads a staged file at any place; the reads go over the
// server's internal address. The caller closes it.
func (s *Service) OpenMailImportFile(ctx context.Context, key string) (StoredFile, error) {
	if s.internal == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	// The key holds the person's file name, and storage's errors hold the
	// key; neither goes into what the import shows or logs.
	obj, err := s.internal.GetObject(ctx, s.bucketName, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, errStagedRead(err)
	}
	info, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, ErrStoredFileMissing
		}
		return nil, errStagedRead(err)
	}
	return &storedObject{obj: obj, size: info.Size}, nil
}

// errStagedRead is a failed read of a staged file in words without its key,
// keeping only storage's error code and whether the context ended.
func errStagedRead(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("files: could not read the staged file: %w", context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("files: could not read the staged file: %w", context.DeadlineExceeded)
	}
	if code := minio.ToErrorResponse(err).Code; code != "" {
		return fmt.Errorf("files: could not read the staged file (%s)", code)
	}
	return errors.New("files: could not read the staged file: storage did not answer")
}

type storedObject struct {
	obj  *minio.Object
	size int64
}

func (o *storedObject) ReadAt(p []byte, off int64) (int, error) { return o.obj.ReadAt(p, off) }
func (o *storedObject) Close() error                            { return o.obj.Close() }
func (o *storedObject) Size() int64                             { return o.size }
