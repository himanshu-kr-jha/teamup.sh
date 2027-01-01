// Package drive is TeamUp Drive: people's files and folders, uploads into
// them, links to their bytes, and the trash.
//
// Every item is a row in drive_items, in one space under the space's root
// folder. Who may see or change an item is decided here, from the rows, never
// from an object key (ADR 0004); anything the caller may not see answers 404
// whatever the reason, so its existence is never given away.
//
// A person is the owner of what they put there and an editor of everything in
// their own My files. Stage 4 adds sharing: grants to people and teams on an
// item and everything under it, and link access for the whole organization
// (access.go, sharing.go).
package drive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/files"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

const (
	// TrashDays is how long an item stays in the trash before the hourly
	// sweep deletes it forever.
	TrashDays = 30
	// MaxDepth is how deep folders nest below a space's root (level 0).
	MaxDepth = 20
	// LinkExpiry is how long a presigned download or preview link works.
	LinkExpiry = time.Hour
	// UploadKeep is how long an upload asked for and never completed is kept
	// before the sweep throws it away with its bytes: long enough to come back
	// to a paused large file the next day, as the generic uploads allow.
	UploadKeep = 24 * time.Hour

	// myFilesName is what a person's own space is called, on its root.
	myFilesName = "My files"
	trashFor    = TrashDays * 24 * time.Hour
)

// Storage is the object storage Drive keeps bytes in. *files.Service
// satisfies it.
type Storage interface {
	MaxUploadBytes() int64
	MultipartThreshold() int64
	DriveObjectKey(orgID, itemID uuid.UUID, filename string) string
	PresignDriveUpload(ctx context.Context, key string, size int64, contentType string) (string, map[string]string, time.Time, error)
	StartDriveMultipart(ctx context.Context, orgID, userID, folderID uuid.UUID, key, filename, contentType string, size int64) (*files.MultipartUpload, error)
	AssembleDriveMultipart(ctx context.Context, orgID, userID, id uuid.UUID) (int64, error)
	AbortDriveMultipart(ctx context.Context, orgID, id uuid.UUID)
	StoredSize(ctx context.Context, key string) (int64, error)
	// CheckStored checks a copy of the staging key under a key nobody was
	// given a URL for, and answers that key, to record, and its scan mark. A
	// refused file (files.Refused) is the caller's to delete; a moment's
	// trouble (files.Retryable) leaves the staging bytes for a retry.
	CheckStored(ctx context.Context, f files.Stored) (files.Checked, error)
	PresignDriveRead(ctx context.Context, key, filename string, inline bool, expiry time.Duration) (string, error)
	DeleteStored(ctx context.Context, key string) error
	OpenStored(ctx context.Context, key string) (io.ReadCloser, error)

	// For conversations (stage 6): copying inside the bucket, where a file
	// sent into a channel or onto a task is kept, recording it as an upload
	// of the sender's, and who may open a conversation's files.
	CopyObject(ctx context.Context, srcKey, dstKey string) error
	AttachmentObjectKey(orgID uuid.UUID, category, refID, filename string) string
	RecordAttachment(ctx context.Context, rec files.AttachmentRecord) (*files.Attachment, error)
	RequireParentAccess(ctx context.Context, orgID uuid.UUID, userID, category, refID string) error

	// For mail (TeamUp Mail stage 6): writing bytes that pass through this
	// server, a mail's attachment, under a key.
	PutStored(ctx context.Context, key string, body io.Reader, size int64, contentType string) (int64, error)
	// TellRemoved tells the conversation a file of it was removed: a file
	// sent to yourself, deleted forever in Drive.
	TellRemoved(ctx context.Context, f files.RemovedFile)
}

// QuotaChecker is the storage quota's check (internal/quota), the same as
// files.QuotaChecker: the declared size before any bytes move, and the
// stored size inside the transaction that records the item.
type QuotaChecker = files.QuotaChecker

// Notifier sends a person a TeamUp notification; *notifications.Service
// satisfies it, as it does for every other service.
type Notifier interface {
	Notify(ctx context.Context, orgID, userID uuid.UUID, kind, title, body string, data map[string]any) error
}

// Service is Drive.
type Service struct {
	db       *pgxpool.Pool
	store    Storage
	quota    QuotaChecker
	notifier Notifier
	chat     Chat
	tasks    Tasks
	meetings Meetings
	logger   zerolog.Logger
	// zipSlots holds one token for each zip being built (MaxZipsAtOnce).
	zipSlots chan struct{}
}

// NewService builds Drive over the database, object storage and the quota.
func NewService(db *pgxpool.Pool, store Storage, q QuotaChecker) *Service {
	return &Service{db: db, store: store, quota: q, logger: zerolog.Nop(), zipSlots: make(chan struct{}, MaxZipsAtOnce)}
}

// SetNotifier wires notifications: a person something is shared with is told.
// Without one, sharing works and nobody is told.
func (s *Service) SetNotifier(n Notifier) {
	s.notifier = n
}

// SetLogger wires real logging.
func (s *Service) SetLogger(l zerolog.Logger) {
	s.logger = l.With().Str("component", "drive").Logger()
}

// querier is the pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Roles, lowest first.
const (
	RoleViewer = "viewer"
	RoleEditor = "editor"
	RoleOwner  = "owner"
)

func rank(role string) int {
	switch role {
	case RoleOwner:
		return 3
	case RoleEditor:
		return 2
	case RoleViewer:
		return 1
	}
	return 0
}

// The errors every route shares.
var (
	errNotFound = apperrors.New(apperrors.CodeNotFound, "Not found.")
	errInactive = apperrors.New(apperrors.CodeUnauthorized, "Your session has ended. Sign in again.")
	errReadOnly = apperrors.New(apperrors.CodeForbidden, "You can view this, but not change it.")
)

func clash(name string) error {
	return apperrors.New(apperrors.CodeConflict, fmt.Sprintf("There is already something called %s in this folder.", name))
}

var errTooDeep = apperrors.New(apperrors.CodeValidation, fmt.Sprintf("Folders can be at most %d deep.", MaxDepth))

// isUniqueViolation is Postgres refusing a second row for a unique index.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// requireActive refuses somebody who is no longer an active member of the
// organization, should a session outlive their deactivation.
func (s *Service) requireActive(ctx context.Context, orgID, userID uuid.UUID) error {
	var ok bool
	if err := s.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM users
			WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL AND COALESCE(is_active, true)
		)`, userID, orgID).Scan(&ok); err != nil {
		return fmt.Errorf("drive: check member: %w", err)
	}
	if !ok {
		return errInactive
	}
	return nil
}

// inTx runs fn in a transaction, committed when fn returns nil.
func (s *Service) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("drive: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("drive: commit: %w", err)
	}
	return nil
}
