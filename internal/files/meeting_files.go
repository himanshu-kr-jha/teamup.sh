package files

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Files shared in a meeting's chat. They are kept in the same bucket as every
// other file and go up the same way, a presigned PUT with the size signed in,
// but who may add or open one is the calls service's rule, not this package's:
// guests share files too, and they have no account here. So the calls service
// asks for these by key, as it does for recordings, and the files routes
// refuse every key under meetings/ (it is not in allowedCategories).

// MeetingFilesCategory is the part of a key that marks a meeting's file.
const MeetingFilesCategory = "meetings"

// meetingFileUploadExpiry is how long a page has to start sending a file once
// it is told where to: the same as any other single upload.
const meetingFileUploadExpiry = 15 * time.Minute

// MeetingFileLimit is the largest file a meeting's chat takes. A meeting file
// goes up in one request, for members and guests alike, so it is as large as
// one request may carry here, and never more than the server takes at all.
func (s *Service) MeetingFileLimit() int64 {
	return min(s.uploadLimit(), s.MultipartThreshold())
}

// MeetingFileKey is where a file shared in a call's chat is kept: under its
// organization and its call, with a random part so two files of one name in
// one second are two files.
func (s *Service) MeetingFileKey(orgID, callID uuid.UUID, filename string) string {
	return s.buildObjectKey(UploadRequest{
		OrgID:    orgID.String(),
		Category: MeetingFilesCategory,
		RefID:    callID.String(),
		Filename: filename,
	})
}

// PresignMeetingFileUpload is where a page puts a meeting file's bytes. The
// size is signed into the link, so storage refuses any other body, and the
// calls service has already decided the caller may add it.
func (s *Service) PresignMeetingFileUpload(ctx context.Context, key string, size int64, contentType string) (string, map[string]string, time.Time, error) {
	if size <= 0 {
		return "", nil, time.Time{}, apperrors.New(apperrors.CodeBadRequest, "that file is empty")
	}
	if limit := s.MeetingFileLimit(); size > limit {
		return "", nil, time.Time{}, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf(
			"that file is %s; files in a meeting can be up to %s", humanBytes(size), humanBytes(limit)))
	}
	if s.presigner == nil {
		return "", nil, time.Time{}, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	if contentType == "" {
		contentType = mime.TypeByExtension(path.Ext(key))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	signed := http.Header{}
	signed.Set("Content-Length", strconv.FormatInt(size, 10))
	u, err := s.presigner.PresignHeader(ctx, http.MethodPut, s.bucketName, key, meetingFileUploadExpiry, nil, signed)
	if err != nil {
		return "", nil, time.Time{}, fmt.Errorf("presign meeting file upload: %w", err)
	}
	return u.String(), map[string]string{"Content-Type": contentType}, time.Now().Add(meetingFileUploadExpiry), nil
}

// StoredSize is how large the object under key really is, which is also the
// only proof that its upload happened.
func (s *Service) StoredSize(ctx context.Context, key string) (int64, error) {
	if s.store == nil {
		return 0, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	info, err := s.store.StatObject(ctx, s.bucketName, key, minio.StatObjectOptions{})
	if err != nil {
		return 0, fmt.Errorf("stat %s: %w", key, err)
	}
	return info.Size, nil
}

// PresignMeetingFileRead is a link to a meeting file that works for expiry,
// served the way every stored file is: in place only for kinds that cannot
// carry script, and otherwise as a download under its own name.
func (s *Service) PresignMeetingFileRead(ctx context.Context, key, filename string, inline bool, expiry time.Duration) (string, error) {
	if s.presigner == nil {
		return "", apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	u, err := s.presigner.PresignedGetObject(ctx, s.bucketName, key, expiry, servingParams(key, filename, inline))
	if err != nil {
		return "", fmt.Errorf("presign meeting file: %w", err)
	}
	return u.String(), nil
}

// HumanBytes is a size as a person reads it: "16 MB", not "16777216 bytes".
func HumanBytes(n int64) string { return humanBytes(n) }

// RemoveStored deletes the object under key. Best effort, as for any upload
// thrown away: a leftover object is wasted space, not a leak.
func (s *Service) RemoveStored(ctx context.Context, key string) { s.removeObject(ctx, key) }

// DeleteStored deletes the object under key and says whether storage
// accepted, for a removal that has to know: a file its sender removed is
// retried by the sweep until its bytes are really gone.
func (s *Service) DeleteStored(ctx context.Context, key string) error {
	if s.store == nil {
		return apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	return s.store.RemoveObject(ctx, s.bucketName, key, minio.RemoveObjectOptions{})
}

// servingParams is what a stored file is served as. What a file is served as
// is decided here, never by whoever uploaded it: storage keeps the
// Content-Type the uploader sent, and files are served from the app's own
// address, so a page or an SVG shown in place would run with the session of
// whoever opened the link. Only kinds that cannot carry script are shown in
// place; everything else is a download.
func servingParams(objectKey, filename string, inline bool) url.Values {
	params := make(url.Values)
	if filename == "" {
		filename = path.Base(objectKey)
	}
	if shown := inlineType(objectKey); inline && shown != "" {
		params.Set("response-content-type", shown)
		params.Set("response-content-disposition", mime.FormatMediaType("inline", map[string]string{"filename": filename}))
	} else {
		params.Set("response-content-type", "application/octet-stream")
		params.Set("response-content-disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	}
	return params
}
