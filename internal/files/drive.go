package files

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Drive's files (internal/drive). They live in the same bucket and go up the
// same ways as every other file, a presigned PUT with the size signed in or
// resumable parts, but who may add or open one is Drive's rule, decided from
// its rows and never from the key (ADR 0004). So "drive" is not in
// allowedCategories: every generic route refuses a Drive key, as it refuses a
// meeting's files. The one generic path Drive uses is signing the parts of a
// large upload, and for that this package asks Drive every time.

// DriveCategory is the part of a key that marks a Drive file, and the category
// of a Drive upload's multipart_uploads row, whose ref is the parent folder.
const DriveCategory = "drive"

// driveUploadExpiry is how long a page has to start sending a small Drive
// file once it is told where to: the same as any other single upload.
const driveUploadExpiry = 15 * time.Minute

// DriveAccess is Drive's answer to "may this person still upload into this
// folder?": nil, or an error (NOT_FOUND) when the folder is gone, in the
// trash, or no longer theirs to edit.
type DriveAccess interface {
	RequireUploadInto(ctx context.Context, orgID, userID, folderID uuid.UUID) error
}

// SetDriveAccess wires Drive's answer. Without it every Drive upload in parts
// is refused.
func (s *Service) SetDriveAccess(a DriveAccess) { s.driveAccess = a }

// requireDriveUpload asks Drive whether userID may still upload into the
// folder a Drive upload's row names.
func (s *Service) requireDriveUpload(ctx context.Context, orgID, userID uuid.UUID, refID string) error {
	if s.driveAccess == nil {
		return apperrors.New(apperrors.CodeForbidden, "access denied")
	}
	folder, err := uuid.Parse(refID)
	if err != nil {
		return apperrors.New(apperrors.CodeForbidden, "access denied")
	}
	return s.driveAccess.RequireUploadInto(ctx, orgID, userID, folder)
}

// DriveObjectKey is where a Drive file's bytes are kept: under its
// organization and its item, with the time and a random part, ending in its
// name as it was uploaded.
func (s *Service) DriveObjectKey(orgID, itemID uuid.UUID, filename string) string {
	return s.buildObjectKey(UploadRequest{
		OrgID:    orgID.String(),
		Category: DriveCategory,
		RefID:    itemID.String(),
		Filename: filename,
	})
}

// AttachmentObjectKey is where a file filed against a parent (a channel for
// "chat", a task for "tasks") is kept, as an upload there would be: Drive
// copies a file it sends into a conversation to this key, so the
// conversation's own access rule is what opens it.
func (s *Service) AttachmentObjectKey(orgID uuid.UUID, category, refID, filename string) string {
	return s.buildObjectKey(UploadRequest{
		OrgID:    orgID.String(),
		Category: category,
		RefID:    refID,
		Filename: filename,
	})
}

// PresignDriveUpload is where a page puts a small Drive file's bytes in one
// PUT. The size is signed into the link, so storage refuses any other body;
// Drive has already decided the caller may add it, and that it fits.
func (s *Service) PresignDriveUpload(ctx context.Context, key string, size int64, contentType string) (string, map[string]string, time.Time, error) {
	if s.presigner == nil {
		return "", nil, time.Time{}, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	if size <= 0 {
		return "", nil, time.Time{}, apperrors.New(apperrors.CodeBadRequest, "an upload has to declare how large it is")
	}
	if threshold := s.MultipartThreshold(); size > threshold {
		return "", nil, time.Time{}, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf(
			"that file is %s; anything over %s has to go up as a resumable multipart upload",
			humanBytes(size), humanBytes(threshold)))
	}
	if contentType == "" {
		contentType = mime.TypeByExtension(path.Ext(key))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	signed := http.Header{}
	signed.Set("Content-Length", strconv.FormatInt(size, 10))
	u, err := s.presigner.PresignHeader(ctx, http.MethodPut, s.bucketName, key, driveUploadExpiry, nil, signed)
	if err != nil {
		return "", nil, time.Time{}, fmt.Errorf("presign drive upload: %w", err)
	}
	return u.String(), map[string]string{"Content-Type": contentType}, time.Now().Add(driveUploadExpiry), nil
}

// StartDriveMultipart starts a resumable upload of a large Drive file under
// key: a multipart_uploads row with category drive and the parent folder as
// its ref. Its parts are signed by the generic routes, which ask Drive about
// the folder every time; only Drive's own completion records it.
func (s *Service) StartDriveMultipart(ctx context.Context, orgID, userID, folderID uuid.UUID, key, filename, contentType string, size int64) (*MultipartUpload, error) {
	if s.presigner == nil || s.multipart == nil || s.db == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	if limit := s.uploadLimit(); size > limit {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf(
			"that file is %s; the largest this server accepts is %s", humanBytes(size), humanBytes(limit)))
	}
	partSize, partCount, err := planParts(size)
	if err != nil {
		return nil, err
	}
	if contentType == "" {
		contentType = mime.TypeByExtension(path.Ext(key))
	}
	storageUploadID, err := s.multipart.NewMultipartUpload(ctx, s.bucketName, key, minio.PutObjectOptions{ContentType: contentType})
	if err != nil {
		return nil, fmt.Errorf("start drive multipart upload: %w", err)
	}
	up := MultipartUpload{
		OrgID:           orgID,
		CreatedBy:       userID,
		Category:        DriveCategory,
		RefID:           folderID.String(),
		ObjectKey:       key,
		Filename:        sanitizeFilename(filename),
		ContentType:     contentType,
		TotalBytes:      size,
		PartSize:        partSize,
		PartCount:       partCount,
		storageUploadID: storageUploadID,
	}
	err = s.db.QueryRow(ctx, `
		INSERT INTO multipart_uploads (org_id, created_by, category, ref_id, object_key,
		                               storage_upload_id, filename, content_type,
		                               total_bytes, part_size, part_count)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		RETURNING id, created_at
	`, up.OrgID, up.CreatedBy, up.Category, up.RefID, up.ObjectKey, up.storageUploadID,
		up.Filename, up.ContentType, up.TotalBytes, up.PartSize, up.PartCount).
		Scan(&up.ID, &up.CreatedAt)
	if err != nil {
		s.abortQuietly(ctx, key, storageUploadID)
		return nil, fmt.Errorf("record drive multipart upload: %w", err)
	}
	return &up, nil
}

// AssembleDriveMultipart puts a Drive upload's parts together, for Drive's own
// completion, and answers the size storage then holds. Drive has already
// checked who is asking and that they may still upload into the folder; the
// row must be the caller's own. The row is forgotten once assembled, or once
// it can never be.
func (s *Service) AssembleDriveMultipart(ctx context.Context, orgID, userID, id uuid.UUID) (int64, error) {
	up, err := s.loadUpload(ctx, "drive_multipart_complete", orgID, userID, id)
	if err != nil {
		return 0, err
	}
	if up.Category != DriveCategory {
		return 0, apperrors.New(apperrors.CodeNotFound, "no upload in progress with that id")
	}
	size, err := s.assemble(ctx, up)
	if err != nil {
		return 0, err
	}
	s.dropUploadRecord(ctx, up.ID)
	return size, nil
}

// AbortDriveMultipart throws away a Drive upload's parts and its row.
func (s *Service) AbortDriveMultipart(ctx context.Context, orgID, id uuid.UUID) {
	if s.db == nil {
		return
	}
	var key, storageID string
	err := s.db.QueryRow(ctx, `
		DELETE FROM multipart_uploads WHERE id = $1 AND org_id = $2 AND category = $3
		RETURNING object_key, storage_upload_id`, id, orgID, DriveCategory).Scan(&key, &storageID)
	if err != nil {
		return
	}
	s.abortQuietly(ctx, key, storageID)
}

// PresignDriveRead is a link to a Drive file that works for expiry, served the
// way every stored file is: in place only when asked and only for kinds that
// cannot carry script, otherwise as a download under its current name.
func (s *Service) PresignDriveRead(ctx context.Context, key, filename string, inline bool, expiry time.Duration) (string, error) {
	if s.presigner == nil {
		return "", apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	u, err := s.presigner.PresignedGetObject(ctx, s.bucketName, key, expiry, servingParams(key, filename, inline))
	if err != nil {
		return "", fmt.Errorf("presign drive file: %w", err)
	}
	return u.String(), nil
}

// OpenStored reads the object under key from its start, for a server that
// streams it on, as a Drive zip does. The caller closes it.
func (s *Service) OpenStored(ctx context.Context, key string) (io.ReadCloser, error) {
	if s.internal == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	obj, err := s.internal.GetObject(ctx, s.bucketName, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", key, err)
	}
	return obj, nil
}

// unknownSizePart is the part a stream of unknown size goes up in.
const unknownSizePart = 16 << 20

// PutStored writes body under key, for bytes that pass through this server
// rather than going up from a browser, such as a mail's attachment saved to
// Drive or copied onto a task. size is -1 when it is not known; at most the
// server's largest upload is written, and a body longer than that is
// refused with nothing left behind. It answers the bytes stored.
func (s *Service) PutStored(ctx context.Context, key string, body io.Reader, size int64, contentType string) (int64, error) {
	if s.internal == nil {
		return 0, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	limit := s.uploadLimit()
	if size > limit {
		return 0, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf(
			"that file is %s; the largest this server accepts is %s", humanBytes(size), humanBytes(limit)))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	// One byte more than the limit is read, so a body that is too long is
	// noticed rather than cut short.
	opts := minio.PutObjectOptions{ContentType: contentType}
	if size < 0 {
		// Without a size minio-go plans for the largest object S3 allows and
		// holds a part of about 528 MiB in memory for it; parts of 16 MiB
		// cover the largest upload this server takes in a few of them.
		opts.PartSize = unknownSizePart
	}
	info, err := s.internal.PutObject(ctx, s.bucketName, key, io.LimitReader(body, limit+1), size, opts)
	if err != nil {
		return 0, fmt.Errorf("store %s: %w", key, err)
	}
	if info.Size > limit {
		s.removeObject(ctx, key)
		return 0, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf(
			"that file is larger than %s, the largest this server accepts", humanBytes(limit)))
	}
	return info.Size, nil
}
