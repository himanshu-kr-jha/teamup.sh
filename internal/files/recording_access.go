package files

import (
	"context"
	"fmt"
	"mime"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// RecordingAccess answers who may watch a call recording, which is the calls
// service's rule and not the organization's: the files service asks it for any
// key under recordings/.
type RecordingAccess interface {
	MayWatchRecording(ctx context.Context, orgID, userID uuid.UUID, objectKey string) (bool, error)
}

// SetRecordingAccess wires the calls service's answer.
func (s *Service) SetRecordingAccess(access RecordingAccess) { s.recordingAccess = access }

// requireRecordingAccess refuses a recording's key to anybody the calls
// service does not say may watch it, and to everybody when nothing answers.
func (s *Service) requireRecordingAccess(ctx context.Context, orgID, userID uuid.UUID, objectKey string) error {
	if s.recordingAccess == nil {
		return apperrors.New(apperrors.CodeForbidden, "access denied")
	}
	ok, err := s.recordingAccess.MayWatchRecording(ctx, orgID, userID, objectKey)
	if err != nil {
		return fmt.Errorf("check recording access: %w", err)
	}
	if !ok {
		return apperrors.New(apperrors.CodeForbidden, "access denied")
	}
	return nil
}

// PresignGet is a link to read a recording that works for expiry, served as
// an MP4. An empty downloadName plays it in place; otherwise the link
// downloads it under that name. The calls service has already decided who may
// have it.
func (s *Service) PresignGet(ctx context.Context, key string, expiry time.Duration, downloadName string) (string, error) {
	if s.presigner == nil {
		return "", apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	params := make(url.Values)
	params.Set("response-content-type", "video/mp4")
	if downloadName == "" {
		params.Set("response-content-disposition", "inline")
	} else {
		params.Set("response-content-disposition", mime.FormatMediaType("attachment", map[string]string{"filename": downloadName}))
	}
	u, err := s.presigner.PresignedGetObject(ctx, s.bucketName, key, expiry, params)
	if err != nil {
		return "", fmt.Errorf("presign recording: %w", err)
	}
	return u.String(), nil
}

// RemoveAllVersions deletes key and every version a versioned bucket keeps of
// it, so that deleting is for good. That needs s3:ListBucketVersions and
// s3:DeleteObjectVersion; without them the error says so.
func (s *Service) RemoveAllVersions(ctx context.Context, key string) error {
	if s.internal == nil {
		return apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	for obj := range s.internal.ListObjects(ctx, s.bucketName, minio.ListObjectsOptions{Prefix: key, WithVersions: true}) {
		if obj.Err != nil {
			return fmt.Errorf("list the versions of %s (needs s3:ListBucketVersions): %w", key, obj.Err)
		}
		if obj.Key != key {
			continue
		}
		opts := minio.RemoveObjectOptions{}
		if obj.VersionID != "" && obj.VersionID != "null" {
			opts.VersionID = obj.VersionID
		}
		if err := s.internal.RemoveObject(ctx, s.bucketName, key, opts); err != nil {
			return fmt.Errorf("delete a version of %s (needs s3:DeleteObjectVersion): %w", key, err)
		}
	}
	return nil
}
