package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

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
// the file once, to the person who uploaded it, and forgets the row.
func (s *Service) ClaimMailImportUpload(ctx context.Context, orgID, userID, id uuid.UUID) (*MailImportFile, error) {
	if s.db == nil {
		return nil, apperrors.New(apperrors.CodeInternal, "file access control unavailable")
	}
	var f MailImportFile
	err := s.db.QueryRow(ctx, `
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

// OpenMailImportFile reads a staged file at any place; the reads go over the
// server's internal address. The caller closes it.
func (s *Service) OpenMailImportFile(ctx context.Context, key string) (StoredFile, error) {
	if s.internal == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	obj, err := s.internal.GetObject(ctx, s.bucketName, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", key, err)
	}
	info, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, ErrStoredFileMissing
		}
		return nil, fmt.Errorf("stat %s: %w", key, err)
	}
	return &storedObject{obj: obj, size: info.Size}, nil
}

type storedObject struct {
	obj  *minio.Object
	size int64
}

func (o *storedObject) ReadAt(p []byte, off int64) (int, error) { return o.obj.ReadAt(p, off) }
func (o *storedObject) Close() error                            { return o.obj.Close() }
func (o *storedObject) Size() int64                             { return o.size }
