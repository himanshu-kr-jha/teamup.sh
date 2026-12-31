// Package mailimport brings old mail into TeamUp mailboxes (mail stage 10,
// .scratch/mail/spec.md, "10. Bringing mail in and taking it out").
//
// Every source ends in the same writer: a message is read from the source,
// keyed (keys.go), and either found already in the mailbox (a duplicate,
// given any new folders) or uploaded and imported into the engine as the
// recovery administrator with the date the source gives and the keyword
// $teamup-imported, which the engine's own delivery never sets, so imported
// mail is never vouched for. Imports run in the background, one per lease,
// and resume at their cursor after a restart.
package mailimport

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/ratelimit"
	"github.com/teamup/teamup/internal/secretbox"
	"github.com/teamup/teamup/internal/virusscan"
	"github.com/teamup/teamup/pkg/protocol"
)

// Import states.
const (
	StateQueued    = "queued"
	StateRunning   = "running"
	StatePaused    = "paused"
	StateNeedsYou  = "needs_you"
	StateDone      = "done"
	StateCancelled = "cancelled"
	StateFailed    = "failed"
)

// Sources.
const (
	SourceGmailPassword   = "gmail_password"
	SourceIMAP            = "imap"
	SourceGoogleWorkspace = "google_workspace"
	SourceMicrosoft365    = "microsoft_365"
	SourceFile            = "file"
)

// Problem reasons.
const (
	ProblemTooLarge   = "too_large"
	ProblemUnreadable = "unreadable"
	// ProblemInfected is a message the virus scanner found a virus in
	// (stage 11): never written, and found again by a later import.
	ProblemInfected = "infected"
)

// SentenceScannerDown pauses an import while the virus scanner does not
// answer; it carries on by itself once it does (spec, section 11).
const SentenceScannerDown = "Paused: TeamUp cannot check mail for viruses right now; continues by itself."

// ScannerRetry is how soon an import paused for the virus scanner tries
// again.
const ScannerRetry = time.Minute

// InfectedSentence is what the report says of an infected message.
func InfectedSentence(signature string) string {
	return "Not copied: it carries a virus (" + signature + ")."
}

// Limits and windows (the spec's "Limits").
const (
	// MaxMessageBytes is the largest message an import writes; a larger one
	// is listed for the person, not written (owner decision 6).
	MaxMessageBytes = mailhost.MaxUploadBytes
	// CatchUpWindow is how long Catch up is offered after an import is done,
	// after which its stored password is deleted.
	CatchUpWindow = 30 * 24 * time.Hour
	// ProblemsKept is how long the problem list is kept after an import ends.
	ProblemsKept = 30 * 24 * time.Hour
	// StuckSecretKept is how long the saved password of an import that
	// failed or needs the person is kept after the import last changed
	// (the owner's decision of 30 December 2026).
	StuckSecretKept = 30 * 24 * time.Hour
	// leaseFor is how long a worker holds an import without renewing it;
	// it renews every leaseEvery.
	leaseFor   = 90 * time.Second
	leaseEvery = 30 * time.Second
	// maxFailures is how many connection failures in a row, with no message
	// written in between, fail an import.
	maxFailures = 20
	// DefaultWorkers is how many imports run at once on a server.
	DefaultWorkers = 2
	// subjectKept is the most of a problem message's subject kept.
	subjectKept = 80
	// progressEvery bounds the live progress events of one import.
	progressEvery = 2 * time.Second
	// StagedKept is how long an uploaded file waits for its import, and the
	// most it is kept: it is a copy of mail outside the engine.
	StagedKept = 7 * 24 * time.Hour
	// MaxFileMessages and MaxFileBytes are the most a file may hold (the
	// spec's "Limits"); a .zip entry that expands more than maxZipRatio to
	// 1 is a zip bomb.
	MaxFileMessages = 1_000_000
	MaxFileBytes    = int64(50) << 30
	maxZipRatio     = 100
	// zipRatioFloor is the size under which the ratio is not looked at.
	zipRatioFloor = 1 << 20
)

// Sentences the screens show, fixed by the test contract.
const (
	SentenceQueued          = "Waiting to start"
	SentencePasswordRefused = "The server refused the password; type a new one and Resume."
	SentenceGmailRefused    = "Google refused the app password; make a new one and Resume."
	// SentenceOverRoomTitle tells whoever started a bulk copy that a
	// person's old mail is larger than the room left in their mailbox.
	SentenceOverRoomTitle = "Old mail larger than the room left"
	// SentenceGmailBusy is Gmail turning a sign-in away for a while (too
	// many connections at once), which is tried again.
	SentenceGmailBusy = "Gmail did not let TeamUp sign in just now; try again in a few minutes."
	// SentenceGoogleLimitUsed is the start screen's answer when Google's
	// daily limit for the account is already used up.
	SentenceGoogleLimitUsed = "Google's daily limit for this account is used up, perhaps by its own devices; try again tomorrow."
	// SentenceStartLimited is too many sign-ins from the start screen.
	SentenceStartLimited = "Too many tries to sign in to old mail; wait an hour and try again."
	// SentenceBadCharacters is an address or password the old server could
	// not be sent safely.
	SentenceBadCharacters   = "The address and app password may hold only plain letters, digits and punctuation."
	SentenceCatchUpClosed   = "Catch up was offered for 30 days after the copy; start a new import."
	SentenceNotFound        = "That import was not found."
	SentenceNotTLS          = "The server did not offer a secure connection; TeamUp copies mail only over TLS."
	SentenceUntrusted       = "The server's certificate is not trusted; TeamUp copies mail only from servers with a valid certificate."
	SentenceSourceLater     = "Bringing mail from that source is not available yet."
	SentenceNotifyKind      = "mail.import"
	SentenceNotAnArchive    = "This file is not a mail archive TeamUp can read."
	SentenceFileExpired     = "The uploaded file is no longer kept; upload it again."
	SentenceFilesOff        = "Bringing mail from a file is not set up on this server."
	SentenceNeedsUpload     = "Upload the file first."
	SentenceFileOwnOnly     = "A file is brought into your own mailbox only; the person uploads it from their own Settings."
	SentenceTooManyMessages = "This file holds more than 1,000,000 messages, the most TeamUp reads from one file; split it and upload the parts."
	SentenceFileUnreadable  = "Could not read the uploaded file; Resume to try again."
)

// SentenceBadCertificate refuses a certificate made for another name.
func SentenceBadCertificate(host string) string {
	return "The server's certificate is not valid for " + host + "."
}

// SentenceBlocked refuses a host on a private or local address.
func SentenceBlocked(host string) string {
	return "TeamUp does not connect to " + host + ": it is a private or local address."
}

// SentenceUnreachable is a server that did not answer.
func SentenceUnreachable(host string, port int) string {
	return fmt.Sprintf("Could not reach %s on port %d.", host, port)
}

// SentenceFull pauses an import whose mailbox is full.
func SentenceFull(name string) string { return "Stopped: " + name + "'s storage is full" }

// EventImport is the live progress of an import over the WebSocket.
const EventImport = "mail.import"

// ImportPayload is EventImport's payload.
type ImportPayload struct {
	ID      uuid.UUID `json:"id"`
	State   string    `json:"state"`
	Found   int       `json:"found"`
	Written int       `json:"written"`
}

// Broadcaster sends live updates to a person's open screens.
type Broadcaster interface {
	BroadcastToUser(userID string, msg *protocol.Message)
}

// Notifier writes a TeamUp notification for a person.
type Notifier interface {
	Notify(ctx context.Context, orgID, userID uuid.UUID, kind, title, body string, data map[string]any) error
}

// Staging is where an uploaded file waits for its import (internal/files).
type Staging interface {
	StartMailImportUpload(ctx context.Context, orgID, userID uuid.UUID, filename string, size int64) (*files.MultipartUpload, error)
	CompleteMailImportUpload(ctx context.Context, orgID, userID, id uuid.UUID) (*files.MailImportFile, error)
	ClaimMailImportUpload(ctx context.Context, q files.RowQuerier, orgID, userID, id uuid.UUID) (*files.MailImportFile, error)
	FinishedMailImportUpload(ctx context.Context, orgID, userID, id uuid.UUID) (*files.MailImportFile, error)
	OpenMailImportFile(ctx context.Context, key string) (files.StoredFile, error)
	DeleteStored(ctx context.Context, key string) error
}

// Endpoints are the test hooks for the sources' addresses and trust: never
// set from the environment, so a production server always talks to the real
// hosts with the system's roots.
type Endpoints struct {
	// RootCAs replaces the system's roots for IMAP's TLS.
	RootCAs *x509.CertPool
	// StartTLSPort is the port that takes STARTTLS (143 when zero).
	StartTLSPort int
	// GmailAddr is where the Gmail source connects instead of
	// imap.gmail.com:993; its certificate is still checked for
	// imap.gmail.com.
	GmailAddr string
	// GoogleTokenURL is where Google Workspace tokens are asked for instead
	// of Google's own endpoint; the assertion's audience stays Google's.
	GoogleTokenURL string
	// GraphURL and MicrosoftLoginURL replace https://graph.microsoft.com
	// and https://login.microsoftonline.com.
	GraphURL          string
	MicrosoftLoginURL string
	// HTTPClient replaces the client the connections talk HTTPS with.
	HTTPClient *http.Client
	// IdleTimeout replaces the old server's idle deadline (idleTimeout when
	// zero).
	IdleTimeout time.Duration
}

// Service is stage 10's importer: its routes, its worker and its sweep.
type Service struct {
	db      *pgxpool.Pool
	boxes   *mailbox.Service
	engine  *mailhost.Client
	secrets *secretbox.Box
	logger  zerolog.Logger
	hub     Broadcaster
	notes   Notifier
	exports ExportStore
	staging Staging

	// Now is the clock; tests move it.
	Now func() time.Time
	// Endpoints are the tests' hooks; zero in production.
	Endpoints Endpoints
	// Sleep waits d, or until ctx ends; tests move their clock instead.
	Sleep func(ctx context.Context, d time.Duration) error
	// Workers is how many imports run at once (TEAMUP_MAIL_IMPORT_WORKERS).
	Workers int
	// GmailDailyBytes is how much one Google account is read from in 24
	// hours; zero is DefaultGmailDailyBytes. Tests lower it.
	GmailDailyBytes int64
	// afterEngine, when set, runs after the engine answered for a message
	// and before it is recorded; an error abandons the run there, as a crash
	// would (IE-9). n counts the messages written in this run.
	afterEngine func(importID uuid.UUID, n int) error
	// beforeEngine, when set, runs just before the engine is asked to take
	// a message (a test hook).
	beforeEngine func(importID uuid.UUID)
	// maxLiteral is the largest literal a Gmail connection keeps
	// (gmMaxLiteral when zero); tests lower it.
	maxLiteral int64
	// manifestPart is the largest manifest.json (or part of one) an export
	// writes and an import reads (manifestMaxBytes when zero); tests lower
	// it.
	manifestPart int64
	// limiter caps sign-ins from the start screen; room says how much a
	// mailbox may still hold. Either may be nil.
	limiter *ratelimit.Limiter
	room    Room
	// scanner scans each message before it is written; nil scans nothing.
	scanner virusscan.Scanner

	wake       chan struct{}
	exportWake chan struct{}
	// exportIDPage is how many ids of a folder are asked of the engine at
	// once (exportIDPageSize when 0), and afterExportIDPage, when set, runs
	// after each page: test seams.
	exportIDPage      int
	afterExportIDPage func(folderPath string)
	progress          sync.Map // import id -> time of the last progress event
}

// manifestCap is the largest manifest part written or read.
func (s *Service) manifestCap() int64 {
	if s.manifestPart > 0 {
		return s.manifestPart
	}
	return manifestMaxBytes
}

// NewService is the importer over the database, the mailboxes and the
// engine. authSecret seals the passwords it keeps.
func NewService(db *pgxpool.Pool, boxes *mailbox.Service, engine *mailhost.Client, authSecret string) (*Service, error) {
	// Without the server's secret no password can be kept, so imports stay
	// off (Installed answers false) rather than the server failing to start.
	box, err := secretbox.New(authSecret, "teamup mail import secrets")
	if errors.Is(err, secretbox.ErrNoSecret) {
		box, err = nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Service{
		db: db, boxes: boxes, engine: engine, secrets: box,
		logger: zerolog.Nop(), Now: time.Now, Sleep: sleep, Workers: DefaultWorkers,
		wake: make(chan struct{}, 1), exportWake: make(chan struct{}, 1),
	}, nil
}

// SetLogger sets the logger.
func (s *Service) SetLogger(l zerolog.Logger) { s.logger = l }

// SetBroadcaster wires live progress.
func (s *Service) SetBroadcaster(b Broadcaster) { s.hub = b }

// SetStaging wires the store uploaded files wait in; without it a file
// cannot be brought in.
func (s *Service) SetStaging(st Staging) { s.staging = st }

// SetNotifier wires the notifications the mailbox's person gets.
func (s *Service) SetNotifier(n Notifier) { s.notes = n }

// SetLimiter caps how often the start screen signs in to old mail.
func (s *Service) SetLimiter(l *ratelimit.Limiter) { s.limiter = l }

// Room is a person's storage as the quota counts it.
type Room interface {
	Me(ctx context.Context, orgID, userID uuid.UUID) (*quota.Me, error)
}

// SetRoom lets the estimate say how much room the mailbox has.
func (s *Service) SetRoom(r Room) { s.room = r }

// SetAfterEngine sets the test hook that runs between the engine's answer
// and the record of a message.
func (s *Service) SetAfterEngine(fn func(importID uuid.UUID, n int) error) { s.afterEngine = fn }

// SetScanner sets the virus scanner every message goes through before it is
// written (stage 11); nil or virusscan.Off writes without scanning, as a
// server without one.
func (s *Service) SetScanner(sc virusscan.Scanner) { s.scanner = sc }

// Installed says whether the engine is there to import into, and the
// server's secret to keep the old side's passwords with.
func (s *Service) Installed() bool { return s.engine != nil && s.secrets != nil }

// Options are what the person chose for an import.
type Options struct {
	// Trash also brings the old Trash (off by default, owner decision 4).
	Trash bool `json:"trash"`
	// MarkRead marks everything brought as read.
	MarkRead bool `json:"markRead"`
}

// secret is what an import keeps sealed: the old side's password.
type secret struct {
	Password string `json:"password"`
}

// sleep waits d, or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// httpClient is the client the connections talk HTTPS with: Google's and
// Microsoft's hosts are fixed in code, so no address check is needed.
func (s *Service) httpClient() *http.Client {
	if s.Endpoints.HTTPClient != nil {
		return s.Endpoints.HTTPClient
	}
	return defaultHTTP
}

// defaultHTTP allows a whole message of 50 MB to come in one answer.
var defaultHTTP = &http.Client{Timeout: 10 * time.Minute}

func (s *Service) nudge() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
