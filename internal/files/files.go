package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/minio/minio-go/v7"
	"github.com/rs/zerolog"
	"github.com/teamup/teamup/internal/storagecreds"
	"github.com/teamup/teamup/internal/virusscan"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

type Config struct {
	// Endpoint is where the BROWSER reaches object storage. Presigned URLs are
	// opened by the browser, not by this process, so a Docker-internal
	// hostname here means every upload and every inline image fails: the name
	// does not resolve, and an http:// URL on an https page is blocked as
	// mixed content before it is even tried.
	Endpoint  string
	AccessKey string
	SecretKey string
	Bucket    string
	Secure    bool

	// InternalEndpoint is where this process reaches object storage itself —
	// bucket checks, stat, delete. It defaults to Endpoint, but pointing it at
	// the container network keeps server-side calls off the public origin and
	// out of the reverse proxy. It is never handed to a browser.
	InternalEndpoint string
	InternalSecure   bool

	// Region has to match what the object store reports, because it is part of
	// the signing key. Setting it here also keeps presigning offline: with no
	// region the client asks the endpoint where the bucket lives before it can
	// sign, which on the public endpoint means a round trip back through the
	// reverse proxy.
	Region string

	// MaxUploadBytes is the largest file that will be accepted at all, by
	// either path. Zero means DefaultMaxUploadBytes; there is no "unlimited".
	MaxUploadBytes int64

	// MultipartThresholdBytes is where a file stops going up in a single PUT
	// and starts going up in resumable parts. Zero means
	// DefaultMultipartThreshold. It is clamped to MaxUploadBytes.
	MultipartThresholdBytes int64
}

// objectStore is the part of the MinIO API this package calls directly, as
// opposed to signs URLs for. minioObjects (content.go) satisfies it.
type objectStore interface {
	StatObject(ctx context.Context, bucket, object string, opts minio.StatObjectOptions) (minio.ObjectInfo, error)
	RemoveObject(ctx context.Context, bucket, object string, opts minio.RemoveObjectOptions) error
	BucketExists(ctx context.Context, bucket string) (bool, error)
	// ReadHead is the first n bytes of an object, read with one ranged GET.
	ReadHead(ctx context.Context, bucket, object string, n int64) ([]byte, error)
	// CopyStored copies an object to another key inside the bucket, of any
	// size the bucket holds.
	CopyStored(ctx context.Context, bucket, src, dst string) error
}

type Service struct {
	// presigner signs the URLs the browser opens; internal is the same storage
	// reached over the container network. They are separate clients because
	// the host is part of an S3 signature: a URL signed for one host cannot be
	// replayed against the other.
	presigner *minio.Client
	internal  *minio.Client
	store     objectStore
	// multipart is the same internal client through the low-level S3 API.
	// Starting, listing, assembling and aborting an upload are all server-side
	// calls; only the part PUTs are presigned for the browser.
	multipart multipartStore

	bucketName         string
	maxUploadBytes     int64
	multipartThreshold int64
	db                 *pgxpool.Pool
	// recordingAccess is the calls service's rule for who may watch a call
	// recording; without it every recording key is refused.
	recordingAccess RecordingAccess
	// quota is the storage quota's check; nil checks nothing.
	quota QuotaChecker
	// driveAccess is Drive's rule for who may still upload into a folder;
	// without it every Drive upload in parts is refused.
	driveAccess DriveAccess
	// scanner is the virus scanner stored files pass (virus.go); nil is
	// virusscan.Off. scanMaxBytes is the largest file sent to it.
	scanner      virusscan.Scanner
	scanMaxBytes int64
	// sweepBatch is how many keys the sweep of unheld objects checks at a
	// time (sweep.go); zero is its default.
	sweepBatch int
	// sweepMode is TEAMUP_SWEEP_UNHELD (empty is log); sweepMax and
	// sweepShare are the cap on one run, zero for UnheldMoveMax and
	// UnheldMoveShare.
	sweepMode  string
	sweepMax   int
	sweepShare float64
	// removalListeners are told when a sender removes a file they sent.
	removalMu        sync.Mutex
	removalListeners []RemovalListener
	cfg              Config
	logger           zerolog.Logger
	initErr          error
}

type UploadRequest struct {
	OrgID       string
	Category    string
	RefID       string
	Filename    string
	ContentType string
	Size        int64
	UserID      string
}

type UploadResponse struct {
	UploadURL string            `json:"uploadUrl"`
	ObjectKey string            `json:"objectKey"`
	ExpiresAt time.Time         `json:"expiresAt"`
	Headers   map[string]string `json:"headers"`
}

// DefaultMaxUploadBytes is the cap applied when a deployment sets none.
//
// It was 100 MiB, and that number existed only because a single PUT had to
// carry the whole file in one unresumable request. Real multipart removed that
// constraint, so the ceiling is now a policy choice about disk rather than a
// protocol limit: 5 GiB comfortably holds the screen recordings the product is
// for, and is still small enough that one person cannot fill the volume with
// one file. It is deliberately not "unlimited" — the bytes go straight to
// object storage and nothing downstream ever sees them.
const DefaultMaxUploadBytes int64 = 5 << 30 // 5 GiB

// DefaultRegion is MinIO's own default. A deployment that sets MINIO_REGION
// must set TEAMUP_MINIO_REGION to the same value or every signature is wrong.
const DefaultRegion = "us-east-1"

// withDefaults fills in what the caller left unset. It deliberately does NOT
// read the environment: cmd/teamup owns every setting and validates it at boot,
// so a second parser here would be a second source of truth — and one that
// silently bypassed the validation. It would also let the ambient environment
// leak into a Config a test constructed by hand.
func (c Config) withDefaults() Config {
	if c.Region == "" {
		c.Region = DefaultRegion
	}
	if c.MaxUploadBytes <= 0 {
		c.MaxUploadBytes = DefaultMaxUploadBytes
	}
	if c.MultipartThresholdBytes <= 0 {
		c.MultipartThresholdBytes = DefaultMultipartThreshold
	}
	return c
}

func NewService(cfg Config) *Service {
	cfg = cfg.withDefaults()

	// A discarded error here left a nil client that panicked on first use;
	// the service now reports the misconfiguration when it is asked to work.
	presigner, err := newClient(cfg, cfg.Endpoint, cfg.Secure)

	// Server-side calls take the internal address when there is one. Falling
	// back to the public endpoint keeps a single-address deployment working.
	internalEndpoint, internalSecure := cfg.Endpoint, cfg.Secure
	if cfg.InternalEndpoint != "" {
		internalEndpoint, internalSecure = cfg.InternalEndpoint, cfg.InternalSecure
	}
	internal, ierr := newClient(cfg, internalEndpoint, internalSecure)
	if err == nil {
		err = ierr
	}

	s := &Service{
		presigner:          presigner,
		internal:           internal,
		bucketName:         cfg.Bucket,
		maxUploadBytes:     cfg.MaxUploadBytes,
		multipartThreshold: cfg.MultipartThresholdBytes,
		cfg:                cfg,
		initErr:            err,
	}
	// A typed nil in an interface is not nil, so only a real client goes in.
	if internal != nil {
		s.store = minioObjects{internal}
		// Core is the same client through the low-level S3 API — one
		// connection pool, not a second one.
		s.multipart = &minio.Core{Client: internal}
	}
	return s
}

func newClient(cfg Config, endpoint string, secure bool) (*minio.Client, error) {
	// No key configured means the machine's IAM role signs instead.
	creds, err := storagecreds.New(cfg.AccessKey, cfg.SecretKey)
	if err != nil {
		return nil, err
	}
	c, err := minio.New(endpoint, &minio.Options{
		Creds:  creds,
		Secure: secure,
		Region: cfg.Region,
		// Path-style addressing, explicitly. The browser reaches storage
		// through the site's own origin, so the bucket cannot be a DNS label;
		// it has to be the first path segment for nginx to route on, and the
		// signature covers that path.
		BucketLookup: minio.BucketLookupPath,
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// PublicOrigin is the scheme and host the browser is sent to for uploads and
// downloads, read from a URL the presigner really signs rather than from the
// configured endpoint. They differ: for an Amazon endpoint minio-go signs for
// the dualstack host (s3.dualstack.ap-south-1.amazonaws.com for
// s3.ap-south-1.amazonaws.com), and a Content-Security-Policy that named the
// configured host blocked every upload on the live site. Signing is offline,
// since the region is configured.
func (s *Service) PublicOrigin() string {
	fallback := func() string {
		scheme := "http"
		if s.cfg.Secure {
			scheme = "https"
		}
		if s.cfg.Endpoint == "" {
			return ""
		}
		return scheme + "://" + s.cfg.Endpoint
	}
	if s.presigner == nil {
		return fallback()
	}
	u, err := s.presigner.PresignedPutObject(context.Background(), s.bucketName, "origin-probe", time.Minute)
	if err != nil || u.Host == "" {
		return fallback()
	}
	return u.Scheme + "://" + u.Host
}

// internalAddr is the address this process itself dials, which is the one worth
// naming when a server-side call fails.
func (s *Service) internalAddr() string {
	if s.internal != nil {
		return s.internal.EndpointURL().String()
	}
	return s.cfg.Endpoint
}

// SetLogger wires real logging. Left at the zero value every diagnostic in
// this package was written to a nil writer and silently discarded — including
// the fail-closed paths that swallow an error and deny access.
func (s *Service) SetLogger(l zerolog.Logger) {
	s.logger = l.With().Str("component", "files").Logger()
}

func (s *Service) SetDB(db *pgxpool.Pool) {
	s.db = db
}

// Ping reports whether object storage can actually serve this instance's
// uploads: the endpoint is reachable, the credentials are accepted, and the
// configured bucket is there. It backs the readiness probe, which is what
// keeps a replica that cannot reach MinIO out of the load balancer instead of
// letting it answer 500 to every upload.
func (s *Service) Ping(ctx context.Context) error {
	if s.initErr != nil {
		return fmt.Errorf("object storage is misconfigured: %w", s.initErr)
	}
	if s.store == nil {
		return errors.New("object storage is not configured")
	}
	exists, err := s.store.BucketExists(ctx, s.bucketName)
	if err != nil {
		return fmt.Errorf("object storage at %s is unreachable: %w", s.internalAddr(), err)
	}
	if !exists {
		return fmt.Errorf("bucket %q does not exist at %s", s.bucketName, s.internalAddr())
	}
	return nil
}

func (s *Service) GenerateUploadURL(ctx context.Context, req UploadRequest) (*UploadResponse, error) {
	if s.presigner == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	if err := s.authorizeUpload(ctx, "upload_url", req); err != nil {
		return nil, err
	}
	if req.Size <= 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "an upload has to declare how large it is")
	}
	// The only chance to refuse a file. The PUT goes straight to object
	// storage, so nothing downstream of this ever sees the bytes.
	if limit := s.uploadLimit(); req.Size > limit {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf(
			"that file is %s; the largest this server accepts is %s", humanBytes(req.Size), humanBytes(limit)))
	}
	// Above the threshold a single PUT is the wrong shape, not merely a slower
	// one: it is one unresumable request, so a connection that drops at 80%
	// costs the whole file, and the reverse proxy in front of object storage
	// has to be sized for the largest file rather than for one part. Refused
	// here rather than merely discouraged, so there is one answer to "how did
	// a 2 GB body get to storage in one request".
	if threshold := s.MultipartThreshold(); req.Size > threshold {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf(
			"that file is %s; anything over %s has to go up as a resumable multipart upload",
			humanBytes(req.Size), humanBytes(threshold)))
	}
	// A file that would not fit the person's storage is refused before any
	// bytes move. The stored size is checked again when it is recorded.
	if err := s.checkDeclared(ctx, req); err != nil {
		return nil, err
	}

	objectKey := s.buildObjectKey(req)
	contentType := req.ContentType
	if contentType == "" {
		contentType = mime.TypeByExtension(filepath.Ext(req.Filename))
	}

	// One PUT carries the whole object, and nothing on this path is now bigger
	// than the multipart threshold, so a fixed short expiry is enough: 15
	// minutes is under 20 kB/s for a 16 MiB file. This replaces a branch that
	// stretched the expiry to two hours above 50 MiB — a size that can no
	// longer reach this path at all, since anything that large is multipart.
	const expiry = 15 * time.Minute

	// The declared size is signed into the URL, which is what turns the limit
	// from a request the client may ignore into one object storage enforces:
	// a body of any other length fails the signature check and never lands.
	// The browser sets Content-Length itself from the file, so it matches by
	// construction and cannot be forged from script.
	signedHeaders := http.Header{}
	signedHeaders.Set("Content-Length", strconv.FormatInt(req.Size, 10))

	// The error has to be checked before touching the URL: minio-go returns a
	// nil *url.URL alongside it, so calling String() first panics.
	presigned, err := s.presigner.PresignHeader(ctx, http.MethodPut, s.bucketName, objectKey, expiry, nil, signedHeaders)
	if err != nil {
		return nil, fmt.Errorf("presign upload: %w", err)
	}
	return &UploadResponse{
		UploadURL: presigned.String(),
		ObjectKey: objectKey,
		ExpiresAt: time.Now().Add(expiry),
		Headers:   map[string]string{"Content-Type": contentType},
	}, nil
}

// uploadLimit never returns zero: an unconfigured service is capped, not open.
func (s *Service) uploadLimit() int64 {
	if s.maxUploadBytes > 0 {
		return s.maxUploadBytes
	}
	return DefaultMaxUploadBytes
}

// MaxUploadBytes is what the client is told so it can refuse a file before
// starting an upload that is going to be rejected.
func (s *Service) MaxUploadBytes() int64 { return s.uploadLimit() }

// humanBytes renders a size the way the message needs to read: "100 MB", not
// "104857600 bytes".
func humanBytes(n int64) string {
	for _, u := range []struct {
		size int64
		name string
	}{{1 << 30, "GB"}, {1 << 20, "MB"}, {1 << 10, "KB"}} {
		if n >= u.size {
			v := float64(n) / float64(u.size)
			if v >= 10 {
				return fmt.Sprintf("%.0f %s", v, u.name)
			}
			return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") + " " + u.name
		}
	}
	return fmt.Sprintf("%d bytes", n)
}

func (s *Service) buildObjectKey(req UploadRequest) string {
	safeName := sanitizeFilename(req.Filename)
	timestamp := time.Now().UTC().Format("20060102T150405Z")
	// The random part keeps two uploads of image.png in the same second apart.
	// Without it the second landed on the first, and anybody could have put
	// their own bytes under a name somebody else was about to send.
	return fmt.Sprintf("org-%s/%s/%s/%s-%s-%s", req.OrgID, req.Category, req.RefID, timestamp, uuid.NewString()[:12], safeName)
}

// inlineTypes are the only kinds of file shown in place, by the extension of
// the name they were stored under. None of them can run script on the page.
var inlineTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".mov": "video/quicktime", ".ogv": "video/ogg",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".wav": "audio/wav",
	".opus": "audio/ogg", ".aac": "audio/aac", ".flac": "audio/flac",
	".pdf": "application/pdf",
}

// inlineType is what a stored file may be shown in place as, or "" if it may not.
func inlineType(objectKey string) string {
	return inlineTypes[strings.ToLower(path.Ext(objectKey))]
}

func (s *Service) GenerateDownloadURL(ctx context.Context, orgID, userID, objectKey, filename string, inline bool) (string, error) {
	if s.presigner == nil {
		return "", apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	if err := s.authorizeObject(ctx, "download_url", orgID, userID, objectKey); err != nil {
		return "", err
	}
	// A file that was deleted, or whose message was, is gone for everybody,
	// even somebody who kept its key from before; so is one its sender removed.
	var recorded, gone, removed bool
	if s.db == nil {
		return "", apperrors.New(apperrors.CodeUnavailable, "the database is not configured")
	}
	if err := s.db.QueryRow(ctx, `
		SELECT
			EXISTS (SELECT 1 FROM attachments WHERE object_key = $1),
			EXISTS (
				SELECT 1 FROM attachments a LEFT JOIN messages m ON m.id = a.message_id
				WHERE a.object_key = $1 AND (a.deleted_at IS NOT NULL OR m.deleted_at IS NOT NULL)),
			EXISTS (SELECT 1 FROM attachments WHERE object_key = $1 AND removed_at IS NOT NULL)
	`, objectKey).Scan(&recorded, &gone, &removed); err != nil {
		return "", fmt.Errorf("check file: %w", err)
	}
	if removed {
		return "", ErrFileRemoved
	}
	if gone {
		return "", apperrors.New(apperrors.CodeNotFound, "that file was deleted")
	}
	// Only a recorded file is handed out: recording is where it is checked
	// for viruses, so bytes put under a key and never recorded (still being
	// scanned, refused, or never finished) reach nobody, its uploader
	// included (.scratch/mail/spec.md, section 11, V-19). A recording is the
	// calls service's, which keeps its own rows.
	if !recorded && !isRecordingKey(objectKey) {
		return "", apperrors.New(apperrors.CodeNotFound, "file not found")
	}

	presigned, err := s.presigner.PresignedGetObject(ctx, s.bucketName, objectKey, 1*time.Hour, servingParams(objectKey, filename, inline))
	if err != nil {
		return "", fmt.Errorf("presign download: %w", err)
	}
	return presigned.String(), nil
}

// isRecordingKey says the key is a call recording's (org-<id>/recordings/...).
func isRecordingKey(objectKey string) bool {
	parts := strings.Split(objectKey, "/")
	return len(parts) == 4 && parts[1] == "recordings"
}

// blockSource is what a refused file of category is counted under.
func blockSource(category string) string {
	switch category {
	case "tasks":
		return virusscan.SourceTasks
	case "avatars":
		return virusscan.SourcePicture
	}
	return virusscan.SourceChat
}

// CopyObject copies a stored file to a new key inside the bucket, without it
// passing through this process. Forwarding a file in chat uses it.
func (s *Service) CopyObject(ctx context.Context, srcKey, dstKey string) error {
	if s.internal == nil {
		return apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	_, err := s.internal.CopyObject(ctx,
		minio.CopyDestOptions{Bucket: s.bucketName, Object: dstKey},
		minio.CopySrcOptions{Bucket: s.bucketName, Object: srcKey})
	if err != nil {
		return fmt.Errorf("copy object: %w", err)
	}
	return nil
}

// Presigned URLs bypass this application once issued, so these two checks are
// the only thing standing between an authenticated user and every file in
// every organization. They previously accepted everything unconditionally.

// allowedCategories mirrors the binding tag on the upload handler. Keeping the
// set here as well means the service is safe even if it gains another caller.
var allowedCategories = map[string]bool{
	"chat": true, "tasks": true, "recordings": true, "avatars": true, "exports": true,
}

// refusal is a refused access check. It reads, to everybody outside, exactly
// as the plain error it wraps, and carries the internal word for why, which
// only the log sees.
type refusal struct {
	err    *apperrors.AppError
	reason string
}

func (r *refusal) Error() string { return r.err.Error() }
func (r *refusal) Unwrap() error { return r.err }

// denied is the uniform "access denied", with the reason it is for the log.
// Deliberately uniform to the client: never disclose whether the object exists
// or which part of the request was wrong.
func denied(reason string) error {
	return &refusal{err: apperrors.New(apperrors.CodeForbidden, "access denied"), reason: reason}
}

// logRefusal writes one warn line for a refused access check, and hands the
// error back unchanged. It is called by the two checks themselves, so every
// caller of them is logged without remembering to. Whatever is logged is who
// asked and for what; never a presigned URL, a query string or a token.
func (s *Service) logRefusal(err error, action string, fields func(*zerolog.Event)) error {
	var r *refusal
	if !errors.As(err, &r) {
		return err
	}
	e := s.logger.Warn().Str("event", "file_access_refused").Str("action", action)
	fields(e)
	e.Str("reason", r.reason).Msg("a file request was refused")
	return err
}

// authorizeUpload is validateAccess that logs a refusal. action says which
// request this is for.
func (s *Service) authorizeUpload(ctx context.Context, action string, req UploadRequest) error {
	return s.logRefusal(s.validateAccess(ctx, req), action, func(e *zerolog.Event) {
		e.Str("user_id", req.UserID).Str("org_id", req.OrgID).
			Str("category", req.Category).Str("ref_id", req.RefID).Str("filename", req.Filename)
	})
}

// validateAccess authorises an upload: the caller must belong to the
// organization the object will be filed under, and must be entitled to the
// parent the attachment hangs off.
func (s *Service) validateAccess(ctx context.Context, req UploadRequest) error {
	orgID, err := uuid.Parse(req.OrgID)
	if err != nil {
		return denied("malformed_id")
	}
	userID, err := uuid.Parse(req.UserID)
	if err != nil {
		return denied("malformed_id")
	}
	if !allowedCategories[req.Category] {
		return &refusal{err: apperrors.New(apperrors.CodeBadRequest, "unknown attachment category"), reason: "unknown_category"}
	}
	refID, err := uuid.Parse(req.RefID)
	if err != nil {
		return &refusal{err: apperrors.New(apperrors.CodeBadRequest, "invalid attachment reference"), reason: "malformed_ref"}
	}

	if err := s.requireOrgMember(ctx, orgID, userID); err != nil {
		return err
	}
	return s.requireParentAccess(ctx, orgID, userID, req.Category, refID)
}

// authorizeObject is validateObjectAccess that logs a refusal. action says
// which request this is for.
func (s *Service) authorizeObject(ctx context.Context, action, orgID, userID, objectKey string) error {
	return s.logRefusal(s.validateObjectAccess(ctx, orgID, userID, objectKey), action, func(e *zerolog.Event) {
		e.Str("user_id", userID).Str("org_id", orgID).Str("object_key", objectKey)
	})
}

// validateObjectAccess authorises a download or a multipart completion. The
// object key encodes the organization and parent, so it is re-derived and
// re-checked rather than trusted.
func (s *Service) validateObjectAccess(ctx context.Context, orgID, userID, objectKey string) error {
	org, err := uuid.Parse(orgID)
	if err != nil {
		return denied("malformed_id")
	}
	user, err := uuid.Parse(userID)
	if err != nil {
		return denied("malformed_id")
	}

	category, refID, err := parseObjectKey(objectKey, org)
	if err != nil {
		return denied(err.Error())
	}
	if err := s.requireOrgMember(ctx, org, user); err != nil {
		return err
	}
	if category == "recordings" {
		return s.requireRecordingAccess(ctx, org, user, objectKey)
	}
	return s.requireParentAccess(ctx, org, user, category, refID)
}

// What is wrong with an object key, as the word the log gives for it.
var (
	errMalformedKey    = errors.New("malformed_key")
	errOtherOrg        = errors.New("other_org")
	errUnknownCategory = errors.New("unknown_category")
)

// parseObjectKey validates the key's shape and confirms it belongs to org.
// Any traversal segment or unexpected shape is rejected outright.
func parseObjectKey(objectKey string, org uuid.UUID) (category string, refID uuid.UUID, err error) {
	if objectKey == "" || strings.Contains(objectKey, "..") || strings.Contains(objectKey, "%") {
		return "", uuid.Nil, errMalformedKey
	}
	// org-<uuid>/<category>/<refId>/<file>
	parts := strings.Split(objectKey, "/")
	if len(parts) != 4 {
		return "", uuid.Nil, errMalformedKey
	}
	if parts[0] != "org-"+org.String() {
		return "", uuid.Nil, errOtherOrg
	}
	if !allowedCategories[parts[1]] {
		return "", uuid.Nil, errUnknownCategory
	}
	refID, err = uuid.Parse(parts[2])
	if err != nil {
		return "", uuid.Nil, errMalformedKey
	}
	return parts[1], refID, nil
}

func (s *Service) requireOrgMember(ctx context.Context, orgID, userID uuid.UUID) error {
	if s.db == nil {
		return apperrors.New(apperrors.CodeInternal, "file access control unavailable")
	}
	var ok bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM users
			WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL AND COALESCE(is_active, true)
		)`, userID, orgID).Scan(&ok)
	if err != nil {
		return fmt.Errorf("check organization membership: %w", err)
	}
	if !ok {
		return denied("not_a_member")
	}
	return nil
}

// requireParentAccess checks the caller against whatever the attachment hangs
// off, so entitlement follows the parent rather than the file.
func (s *Service) requireParentAccess(ctx context.Context, orgID, userID uuid.UUID, category string, refID uuid.UUID) error {
	var query string
	var args []any

	switch category {
	case "chat":
		// Must be a member of the channel, and the channel must be ours.
		query = `SELECT EXISTS (
			SELECT 1 FROM channel_members cm
			JOIN channels c ON c.id = cm.channel_id
			WHERE cm.channel_id = $1 AND cm.user_id = $2 AND c.org_id = $3 AND c.deleted_at IS NULL)`
		args = []any{refID, userID, orgID}
	case "tasks":
		query = `SELECT EXISTS (
			SELECT 1 FROM tasks WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL)`
		args = []any{refID, orgID}
	case "recordings":
		// Who may watch a recording is the calls service's rule, asked by key
		// (requireRecordingAccess); nothing is ever uploaded here by hand.
		return apperrors.New(apperrors.CodeForbidden, "access denied")
	case "avatars":
		// The reference is the user themselves; nobody may write another
		// person's avatar.
		if refID != userID {
			return denied("not_the_uploader")
		}
		return nil
	case "exports":
		// Exports are per-user artefacts keyed by the requester.
		if refID != userID {
			return denied("not_the_uploader")
		}
		return nil
	default:
		return &refusal{err: apperrors.New(apperrors.CodeBadRequest, "unknown attachment category"), reason: "unknown_category"}
	}

	var ok bool
	if err := s.db.QueryRow(ctx, query, args...).Scan(&ok); err != nil {
		return fmt.Errorf("check %s access: %w", category, err)
	}
	if !ok {
		return denied("no_parent_access")
	}
	return nil
}

func sanitizeFilename(name string) string {
	name = filepath.Base(name)
	if len(name) > 255 {
		ext := filepath.Ext(name)
		name = name[:255-len(ext)] + ext
	}
	return name
}

func (s *Service) GenerateThumbnail(ctx context.Context, objectKey string) (string, error) {
	return "", nil
}

func (s *Service) CalculateChecksum(reader io.Reader) (string, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, reader); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// ── Attachment records ────────────────────────────────────────────────────
//
// Issuing a presigned URL was only half the job: nothing recorded that the
// upload happened, so a file became unreachable the moment the browser forgot
// its object key, and history never returned attachments at all.

// AttachmentRecord is what the client reports once its upload has completed.
type AttachmentRecord struct {
	OrgID       uuid.UUID `json:"orgId"`
	UploadedBy  uuid.UUID `json:"uploadedBy"`
	Category    string    `json:"category"`
	RefID       string    `json:"refId"`
	ObjectKey   string    `json:"objectKey"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"contentType"`
	SizeBytes   int64     `json:"sizeBytes"`
	// Copy is a file copied from one already stored, such as a Drive file
	// sent into chat: it keeps that file's Mark and is not scanned again. A
	// client can never say so.
	Copy bool    `json:"-"`
	Mark *string `json:"-"`
}

// Attachment is a stored file as it is handed back to a client.
type Attachment struct {
	ID          uuid.UUID `json:"id"`
	OrgID       uuid.UUID `json:"orgId"`
	UploadedBy  uuid.UUID `json:"uploadedBy"`
	Category    string    `json:"category"`
	RefID       string    `json:"refId"`
	ObjectKey   string    `json:"objectKey"`
	Filename    string    `json:"filename"`
	ContentType string    `json:"contentType"`
	SizeBytes   int64     `json:"sizeBytes"`
	CreatedAt   time.Time `json:"createdAt"`
	// Scan is what the virus scanner said of it: clean, too_large or off;
	// null for a file from before stage 11.
	Scan *string `json:"scan"`
	// Removed is a file its sender took away. It is listed in its place, as
	// {id, removed: true} and nothing else, so nobody learns its name, size
	// or key afterwards.
	Removed bool `json:"removed,omitempty"`
}

// MarshalJSON writes a removed file as only its id and removed: true.
func (a Attachment) MarshalJSON() ([]byte, error) {
	if a.Removed {
		return json.Marshal(struct {
			ID      uuid.UUID `json:"id"`
			Removed bool      `json:"removed"`
		}{a.ID, true})
	}
	type plain Attachment
	return json.Marshal(plain(a))
}

// RecordAttachment registers a completed upload. It re-runs the same access
// check as issuing the URL, so a caller cannot register a row against an
// object they were never entitled to write.
func (s *Service) RecordAttachment(ctx context.Context, rec AttachmentRecord) (*Attachment, error) {
	if err := s.authorizeUpload(ctx, "record", UploadRequest{
		OrgID:    rec.OrgID.String(),
		UserID:   rec.UploadedBy.String(),
		Category: rec.Category,
		RefID:    rec.RefID,
		Filename: rec.Filename,
		Size:     rec.SizeBytes,
	}); err != nil {
		return nil, err
	}
	// The key encodes the organization, category and parent it was issued for.
	// Trusting the body's category/refId instead would let a caller re-file
	// somebody else's object under a parent only they can read.
	keyCategory, keyRef, err := parseObjectKey(rec.ObjectKey, rec.OrgID)
	if err != nil {
		return nil, apperrors.New(apperrors.CodeForbidden, "access denied")
	}
	if keyCategory != rec.Category || keyRef.String() != rec.RefID {
		return nil, apperrors.New(apperrors.CodeForbidden, "access denied")
	}

	if s.store == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, "object storage is not configured")
	}
	if s.db == nil {
		return nil, apperrors.New(apperrors.CodeUnavailable, "the database is not configured")
	}

	// A key a row already holds is a recorded file. Its uploader recording it
	// again refreshes the row's words and nothing else: it is not checked or
	// scanned again, so recording in a loop cannot hold the scanner's turns.
	// Anybody else touches nothing, its bytes least of all.
	if a, held, err := s.refreshRecorded(ctx, rec); held || err != nil {
		return a, err
	}
	// A staging key already recorded, as its checked copy: the same request
	// again after an answer that was lost, or a second one at the same time.
	// It answers that row; nothing is copied, checked or charged twice.
	if !rec.Copy {
		if a, err := s.recordedCopyOf(ctx, s.db, rec); a != nil || err != nil {
			// Bytes put under the staging key again since are nobody's: no
			// row holds that key.
			if a != nil {
				s.removeObject(context.WithoutCancel(ctx), rec.ObjectKey)
			}
			return a, err
		}
	}

	// The size in the body is a claim, not a measurement; this server never
	// saw the bytes. Asking storage how big the object actually is makes
	// size_bytes true, and is also the only proof the upload happened at all.
	info, err := s.store.StatObject(ctx, s.bucketName, rec.ObjectKey, minio.StatObjectOptions{})
	if err != nil {
		// Recorded meanwhile by a request at the same time, which deletes the
		// staging bytes once its row is written.
		if a, _ := s.recordedCopyOf(context.WithoutCancel(ctx), s.db, rec); a != nil {
			return a, nil
		}
		s.logger.Warn().Err(err).Str("object", rec.ObjectKey).Msg("recording an object that is not in storage")
		return nil, apperrors.New(apperrors.CodeBadRequest, "that upload is not in storage")
	}
	if limit := s.uploadLimit(); info.Size > limit {
		// Belt and braces: the signed content length should already have kept
		// this out, but if it is here it does not get to stay.
		s.removeObject(ctx, rec.ObjectKey)
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf(
			"that file is %s; the largest this server accepts is %s", humanBytes(info.Size), humanBytes(limit)))
	}
	rec.SizeBytes = info.Size

	// What is recorded is a checked copy under a key nobody was given a URL
	// for (CheckStored): it really is what its name says, and it carries no
	// virus. One refused is removed, staging bytes and all: nobody may be
	// shown it, and nobody could reach it. One that could not be looked at
	// just now stays at its staging key for the same request again.
	checked, err := s.CheckStored(ctx, Stored{
		OrgID: rec.OrgID, Key: rec.ObjectKey, Name: rec.Filename, Size: info.Size,
		Outcome: "sent", Source: blockSource(rec.Category), Copy: rec.Copy, Mark: rec.Mark,
	})
	if err != nil {
		if Refused(err) {
			s.removeObject(ctx, rec.ObjectKey)
		}
		// Recorded meanwhile by a request at the same time: its row.
		if !rec.Copy {
			if a, _ := s.recordedCopyOf(context.WithoutCancel(ctx), s.db, rec); a != nil {
				return a, nil
			}
		}
		return nil, err
	}
	staging := rec.ObjectKey
	rec.ObjectKey = checked.Key
	// Anything that keeps the row from being written leaves nobody able to
	// reach the checked copy, so it goes; the staging bytes go with a refusal.
	drop := func(refused bool) {
		if checked.Key != staging {
			s.removeObject(context.WithoutCancel(ctx), checked.Key)
		}
		if refused {
			s.removeObject(context.WithoutCancel(ctx), staging)
		}
	}

	// The stored size is checked against the uploader's storage inside the
	// transaction that writes the row, under a lock on the uploader, so two
	// uploads recorded at once cannot both slip under the limit. A file that
	// does not fit is removed: nobody could ever reach it.
	tx, err := s.db.Begin(ctx)
	if err != nil {
		drop(false)
		return nil, fmt.Errorf("record attachment: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// One record of a staging key at a time: a second request, at the same
	// moment, waits here and then finds the first one's row.
	if !rec.Copy {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, staging); err != nil {
			drop(false)
			return nil, fmt.Errorf("record attachment: %w", err)
		}
		first, err := s.recordedCopyOf(ctx, tx, AttachmentRecord{OrgID: rec.OrgID, UploadedBy: rec.UploadedBy, ObjectKey: staging})
		if err != nil {
			drop(false)
			return nil, err
		}
		if first != nil {
			_ = tx.Rollback(ctx)
			drop(false)
			return first, nil
		}
	}
	if s.quota != nil && countsAgainstQuota(rec.Category) {
		if err := s.quota.CheckTx(ctx, tx, rec.OrgID, rec.UploadedBy, rec.Filename, rec.SizeBytes); err != nil {
			_ = tx.Rollback(ctx)
			drop(true)
			return nil, err
		}
	}

	var a Attachment
	err = tx.QueryRow(ctx, `
		INSERT INTO attachments (id, org_id, uploaded_by, category, ref_id, object_key,
		                         filename, content_type, size_bytes, created_at, scan)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, $5, $6, $7, $8, NOW(), $9)
		RETURNING id, org_id, uploaded_by, category, ref_id, object_key,
		          filename, content_type, size_bytes, created_at, scan
	`, rec.OrgID, rec.UploadedBy, rec.Category, rec.RefID, rec.ObjectKey,
		rec.Filename, rec.ContentType, rec.SizeBytes, checked.Mark).Scan(
		&a.ID, &a.OrgID, &a.UploadedBy, &a.Category, &a.RefID, &a.ObjectKey,
		&a.Filename, &a.ContentType, &a.SizeBytes, &a.CreatedAt, &a.Scan)
	if err != nil {
		drop(false)
		return nil, fmt.Errorf("record attachment: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		// The commit may have gone through all the same: the copy goes only
		// if no row holds it.
		s.removeUnrecorded(context.WithoutCancel(ctx), checked.Key)
		return nil, fmt.Errorf("record attachment: %w", err)
	}
	// The staging bytes are done with: what was recorded is the checked copy.
	if checked.Key != staging {
		s.removeObject(context.WithoutCancel(ctx), staging)
	}
	return &a, nil
}

// recordedCopyOf is the live row of rec's uploader holding a checked copy of
// the staging key rec.ObjectKey (CheckStored's checkedKey: the same folder,
// 20 random characters, a dash, the same name), or nil when there is none.
func (s *Service) recordedCopyOf(ctx context.Context, q RowQuerier, rec AttachmentRecord) (*Attachment, error) {
	dir, base := path.Split(rec.ObjectKey)
	like := escapeLike(dir) + strings.Repeat("_", 20) + "-" + escapeLike(base)
	var a Attachment
	err := q.QueryRow(ctx, `
		SELECT id, org_id, uploaded_by, category, ref_id, object_key,
		       filename, content_type, size_bytes, created_at, scan
		FROM attachments
		WHERE org_id = $1 AND uploaded_by = $2 AND deleted_at IS NULL AND object_key LIKE $3 ESCAPE '\'
		ORDER BY created_at LIMIT 1`, rec.OrgID, rec.UploadedBy, like).Scan(
		&a.ID, &a.OrgID, &a.UploadedBy, &a.Category, &a.RefID, &a.ObjectKey,
		&a.Filename, &a.ContentType, &a.SizeBytes, &a.CreatedAt, &a.Scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("record attachment: %w", err)
	}
	return &a, nil
}

// escapeLike makes s match itself in a LIKE pattern escaped with a backslash.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// refreshRecorded answers a record of a key an attachments row already holds
// (held): the uploader's own live row, with its words refreshed and nothing
// checked again, or 403 for anybody else and for a deleted file. Nothing in
// storage is touched either way.
func (s *Service) refreshRecorded(ctx context.Context, rec AttachmentRecord) (*Attachment, bool, error) {
	var a Attachment
	err := s.db.QueryRow(ctx, `
		UPDATE attachments SET filename = $4, content_type = $5
		WHERE object_key = $1 AND org_id = $2 AND uploaded_by = $3 AND deleted_at IS NULL
		RETURNING id, org_id, uploaded_by, category, ref_id, object_key,
		          filename, content_type, size_bytes, created_at, scan`,
		rec.ObjectKey, rec.OrgID, rec.UploadedBy, rec.Filename, rec.ContentType).Scan(
		&a.ID, &a.OrgID, &a.UploadedBy, &a.Category, &a.RefID, &a.ObjectKey,
		&a.Filename, &a.ContentType, &a.SizeBytes, &a.CreatedAt, &a.Scan)
	if err == nil {
		return &a, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, true, fmt.Errorf("record attachment: %w", err)
	}
	var someoneElses bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM attachments WHERE object_key = $1)`, rec.ObjectKey).Scan(&someoneElses); err != nil {
		return nil, true, fmt.Errorf("record attachment: %w", err)
	}
	if someoneElses {
		return nil, true, apperrors.New(apperrors.CodeForbidden, "access denied")
	}
	return nil, false, nil
}

// ListAttachments returns the files hanging off one parent. A file its sender
// removed is listed in its place as {id, removed: true}.
func (s *Service) ListAttachments(ctx context.Context, orgID uuid.UUID, category, refID string) ([]Attachment, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, org_id, uploaded_by, category, ref_id, object_key,
		       filename, content_type, size_bytes, created_at, scan, removed_at IS NOT NULL
		FROM attachments
		WHERE org_id = $1 AND category = $2 AND ref_id = $3 AND deleted_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.id = attachments.message_id AND m.deleted_at IS NOT NULL)
		ORDER BY created_at
	`, orgID, category, refID)
	if err != nil {
		return nil, fmt.Errorf("list attachments: %w", err)
	}
	defer rows.Close()

	out := []Attachment{}
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.OrgID, &a.UploadedBy, &a.Category, &a.RefID, &a.ObjectKey,
			&a.Filename, &a.ContentType, &a.SizeBytes, &a.CreatedAt, &a.Scan, &a.Removed); err != nil {
			return nil, fmt.Errorf("scan attachment: %w", err)
		}
		if a.Removed {
			a = Attachment{ID: a.ID, Removed: true}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DiscardUpload removes an upload that was never sent, both the row and the
// object. Only the person who uploaded it can discard it, and only while it is
// still unattached — once it belongs to a message it is part of the
// conversation and this refuses.
func (s *Service) DiscardUpload(ctx context.Context, orgID, userID, attachmentID uuid.UUID) error {
	var objectKey string
	err := s.db.QueryRow(ctx, `
		DELETE FROM attachments
		WHERE id = $1 AND org_id = $2 AND uploaded_by = $3 AND message_id IS NULL
		RETURNING object_key
	`, attachmentID, orgID, userID).Scan(&objectKey)
	if err != nil {
		if err == pgx.ErrNoRows {
			return apperrors.New(apperrors.CodeNotFound, "no unsent upload with that id")
		}
		return fmt.Errorf("discard upload: %w", err)
	}
	s.removeObject(ctx, objectKey)
	return nil
}

// SweepAbandonedUploads deletes chat uploads that were never sent with a
// message. Staging an attachment and then navigating away leaves the bytes in
// object storage and a row pointing at them for ever; nothing else ever
// reclaims them.
//
// It also reclaims multipart uploads nobody came back to. That work belongs to
// SweepAbandonedMultipartUploads, but it is driven from here so the hourly job
// in cmd/teamup keeps calling one thing: a second ticker that somebody forgot
// to wire up is exactly how parts end up living for ever.
//
// Returns how many were removed, across both.
func (s *Service) SweepAbandonedUploads(ctx context.Context, olderThan time.Duration) (int, error) {
	rows, err := s.db.Query(ctx, `
		DELETE FROM attachments
		WHERE category = 'chat'
		  AND message_id IS NULL
		  AND created_at < NOW() - $1::interval
		RETURNING object_key
	`, olderThan.String())
	if err != nil {
		return 0, fmt.Errorf("sweep abandoned uploads: %w", err)
	}
	defer rows.Close()

	keys := []string{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return 0, fmt.Errorf("scan abandoned upload: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}

	for _, key := range keys {
		s.removeObject(ctx, key)
	}

	// Files their senders removed whose bytes storage refused to delete at the
	// time: try again until it accepts.
	removed, removeErr := s.sweepRemovedFiles(ctx)

	multipart, err := s.SweepAbandonedMultipartUploads(ctx, olderThan)
	if err == nil {
		err = removeErr
	}
	if err != nil {
		// The single-upload half already succeeded; report what it did rather
		// than losing the count to the second half's failure.
		return len(keys) + removed, err
	}
	return len(keys) + removed + multipart, nil
}

// removeObject deletes the stored bytes. Best effort: the row is already gone,
// and a leftover object is wasted space rather than a correctness problem.
func (s *Service) removeObject(ctx context.Context, objectKey string) {
	if s.store == nil {
		return
	}
	if err := s.store.RemoveObject(ctx, s.bucketName, objectKey, minio.RemoveObjectOptions{}); err != nil {
		s.logger.Warn().Err(err).Str("object", objectKey).Msg("could not remove stored object")
	}
}

// RequireParentAccess exposes the parent entitlement check for callers that
// need it without issuing a URL, such as listing a parent's attachments.
func (s *Service) RequireParentAccess(ctx context.Context, orgID uuid.UUID, userID, category, refID string) error {
	user, err := uuid.Parse(userID)
	if err != nil {
		return apperrors.New(apperrors.CodeForbidden, "access denied")
	}
	if !allowedCategories[category] {
		return apperrors.New(apperrors.CodeBadRequest, "unknown attachment category")
	}
	ref, err := uuid.Parse(refID)
	if err != nil {
		return apperrors.New(apperrors.CodeBadRequest, "invalid attachment reference")
	}
	if err := s.requireOrgMember(ctx, orgID, user); err != nil {
		return err
	}
	return s.requireParentAccess(ctx, orgID, user, category, ref)
}
