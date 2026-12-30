package files

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/url"
	"time"

	"github.com/minio/minio-go/v7"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Mail exports (mail stage 10, slice 10e): a zip of a person's mail built by
// the server and streamed into the bucket as it is made, then handed out as
// a short-lived link to whoever asked.

// PutExport streams body into the bucket under key without knowing its size
// and without a limit: a mailbox's zip is as large as the mailbox. It is
// sent in parts of 16 MiB, so at most one part is held in memory. It answers
// the bytes stored; a failed or cancelled stream leaves nothing behind.
func (s *Service) PutExport(ctx context.Context, key string, body io.Reader) (int64, error) {
	if s.internal == nil {
		return 0, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	info, err := s.internal.PutObject(ctx, s.bucketName, key, body, -1, minio.PutObjectOptions{
		ContentType: "application/zip",
		PartSize:    unknownSizePart,
	})
	if err != nil {
		return 0, fmt.Errorf("store %s: %w", key, err)
	}
	return info.Size, nil
}

// PresignExport is a link to an export's zip that works for expiry and
// downloads it as filename. The mail service has already decided who may
// have it.
func (s *Service) PresignExport(ctx context.Context, key, filename string, expiry time.Duration) (string, error) {
	if s.presigner == nil {
		return "", apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	params := make(url.Values)
	params.Set("response-content-type", "application/zip")
	params.Set("response-content-disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	u, err := s.presigner.PresignedGetObject(ctx, s.bucketName, key, expiry, params)
	if err != nil {
		return "", fmt.Errorf("presign export: %w", err)
	}
	return u.String(), nil
}

// AbortIncompleteExports clears the multipart uploads under prefix that were
// started before the given time and never finished: a build killed halfway
// leaves its parts in the bucket, where they would be kept and paid for for
// ever. Young uploads are left, they may be a build under way.
func (s *Service) AbortIncompleteExports(ctx context.Context, prefix string, before time.Time) error {
	if s.internal == nil {
		return nil
	}
	var firstErr error
	for up := range s.internal.ListIncompleteUploads(ctx, s.bucketName, prefix, true) {
		if up.Err != nil {
			if firstErr == nil {
				firstErr = up.Err
			}
			continue
		}
		if up.Initiated.After(before) {
			continue
		}
		if err := s.internal.RemoveIncompleteUpload(ctx, s.bucketName, up.Key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
