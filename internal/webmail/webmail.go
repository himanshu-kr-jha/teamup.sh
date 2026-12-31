// Package webmail is the /api/mail routes a person's own mail screens use
// (.scratch/mail/spec.md, sections 3 and 4): folders, conversations, messages
// with their HTML cleaned, attachments, search, read and unread, moves, the
// unread badge, and the live updates and notifications new mail brings; and
// writing: drafts, attachments, Drive links, sending, replies and forwards,
// contacts and the signature.
//
// TeamUp keeps no copy of mail (ADR 0005): every route reads the engine
// (Stalwart) live over JMAP through internal/mailhost, acting for the account
// internal/mailbox's Open allows, and answers 404 for a mailbox the caller may
// not open. While the engine cannot be reached every route answers 503 with
// one sentence, and nothing else in TeamUp is touched.
package webmail

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/drive"
	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/virusscan"
	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// Sentences the screens and the tests share.
const (
	SentenceUnreachable     = "Mail is not reachable just now. Try again in a minute."
	SentenceMessageNotFound = "That message was not found."
	SentenceThreadNotFound  = "That conversation was not found."
	SentenceFolderNotFound  = "That folder was not found."
	SentenceNoIDs           = "Choose at least one message."
	SentenceBadTarget       = "Move to archive, inbox, trash, junk or notjunk."
	SentenceBadLevel        = "Choose all, inside or none."
	SentenceListChanged     = "The list changed. Start again from the top."
	SentenceTooManyTrusted  = "Keep at most 1000 trusted senders."
)

// Broadcaster sends a frame to one person's open screens; the WebSocket hub
// satisfies it.
type Broadcaster interface {
	BroadcastToUser(userID string, msg *protocol.Message)
}

// Notifier reaches a person's devices without writing to the bell's list;
// *notifications.Service satisfies it.
type Notifier interface {
	PushToUsers(ctx context.Context, userIDs []uuid.UUID, push protocol.Push)
}

// Service is the mail screens' server side.
type Service struct {
	db          *pgxpool.Pool
	boxes       *mailbox.Service
	engine      *mailhost.Client
	broadcaster Broadcaster
	notifier    Notifier
	drive       Drive
	tasks       Tasks
	chat        Chat
	store       Store
	quota       Quota
	baseURL     string
	// guestReplies records guests' answers to TeamUp meetings (stage 7).
	guestReplies GuestReplies
	// scanner scans the composer's attachments as they are added (stage
	// 11); nil scans nothing.
	scanner virusscan.Scanner
	// spoolDir is where attachments are copied to be scanned, and spools
	// the places for them (SetSpool); milterOn says the engine has the
	// virus scanner's milter in front of it (SetMilter).
	spoolDir string
	spools   chan struct{}
	milterOn bool
	logger   zerolog.Logger
	// Now is the clock; the notifications' 5 minutes count by it.
	Now func() time.Time

	// senders says who addresses are, for sender pictures (the mailboxes).
	senders senderLookup
	// mailHost is the mail host's name, which the engine stamps its
	// Authentication-Results with: the only ones that vouch for a sender.
	mailHost string

	mu       sync.Mutex
	notified map[string]time.Time // reader and conversation -> last notification
	pending  sync.WaitGroup       // event batches still being handled
}

// NewService is the mail screens over the engine (nil on a server without
// TeamUp Mail, where every route answers 404).
func NewService(db *pgxpool.Pool, boxes *mailbox.Service, engine *mailhost.Client) *Service {
	s := &Service{db: db, boxes: boxes, engine: engine, logger: zerolog.Nop(), Now: time.Now, notified: map[string]time.Time{},
		spools: make(chan struct{}, DefaultSpools)}
	if boxes != nil {
		s.senders = boxes
	}
	return s
}

// SetLogger sets the logger.
func (s *Service) SetLogger(l zerolog.Logger) { s.logger = l }

// SetBroadcaster wires live updates.
func (s *Service) SetBroadcaster(b Broadcaster) { s.broadcaster = b }

// SetNotifier wires desktop and phone notifications.
func (s *Service) SetNotifier(n Notifier) { s.notifier = n }

// Drive is what writing mail needs of Drive: a file the caller may view, to
// link to or to copy into a message. *drive.Service satisfies it.
type Drive interface {
	FileForMail(ctx context.Context, orgID, userID, id uuid.UUID) (*drive.MailFile, error)
	OpenForMail(ctx context.Context, orgID, userID, id uuid.UUID) (*drive.MailFile, io.ReadCloser, error)
	// SaveFromMail is Save to Drive for an attachment (stage 6).
	SaveFromMail(ctx context.Context, orgID, userID, parentID uuid.UUID, filename, contentType string, size int64, body io.Reader) (*drive.Item, error)
}

// SetDrive wires Drive links and Attach from Drive; baseURL is TeamUp's own
// address, which a link to a Drive file starts with.
func (s *Service) SetDrive(d Drive, baseURL string) {
	s.drive = d
	s.baseURL = baseURL
}

// Listen hands the engine's events to the service, for live updates and
// notifications.
func (s *Service) Listen(setup *mailsetup.Service) {
	s.mailHost = setup.MailHostname()
	setup.OnEvents(s.HandleEvents)
}

// Installed says whether this server has a mail engine.
func (s *Service) Installed() bool { return s.engine != nil }

var (
	errUnreachable     = apperrors.New(apperrors.CodeUnavailable, SentenceUnreachable)
	errMessageNotFound = apperrors.New(apperrors.CodeNotFound, SentenceMessageNotFound)
	errThreadNotFound  = apperrors.New(apperrors.CodeNotFound, SentenceThreadNotFound)
	errFolderNotFound  = apperrors.New(apperrors.CodeNotFound, SentenceFolderNotFound)
	errListChanged     = apperrors.New(apperrors.CodeConflict, SentenceListChanged)
)

// engineErr turns what the engine answered into what the screens are told:
// an engine that is down is one sentence and 503, an id it does not have is
// 404, and anything else stays an error of the server.
func engineErr(err error, notFound error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, mailhost.ErrUnavailable):
		return errUnreachable
	case errors.Is(err, mailhost.ErrNotFound):
		return notFound
	}
	var me *mailhost.MethodError
	if errors.As(err, &me) && (me.Type == "invalidArguments" || me.Type == "notFound") {
		return notFound
	}
	return err
}

// open is the mailbox the caller may read.
func (s *Service) open(ctx context.Context, orgID, userID, boxID uuid.UUID) (*mailbox.Opened, error) {
	return s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeRead)
}
