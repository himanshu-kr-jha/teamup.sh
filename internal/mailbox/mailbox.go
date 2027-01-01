// Package mailbox is TeamUp Mail's mailboxes (.scratch/mail/spec.md,
// section 2): turning them on for an organization, people's addresses and
// the reserved ones, app passwords for mail apps, what each mailbox stores
// and the quota it may fill, and what happens to a leaver's mailbox.
//
// TeamUp's tables are the truth for who has which address; the mail engine
// (Stalwart) is told through mail setup's outbox, in the same transaction as
// TeamUp's own change, so an engine outage never loses a change. Each
// mailbox's engine account is named after its main address (owner decision
// 6), and TeamUp links to it by the engine's id, which never changes.
package mailbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Quota is what the mailboxes need of the storage quota; *quota.Service
// satisfies it.
type Quota interface {
	// MailRoom is how much a person's mailbox may hold, nil for no limit.
	MailRoom(ctx context.Context, orgID, userID uuid.UUID) (*int64, error)
}

// Service is the mailboxes of every organization on the server.
type Service struct {
	db     *pgxpool.Pool
	setup  *mailsetup.Service
	quota  Quota
	logger zerolog.Logger
	// notices tells people where they sign in now (stage 9); nil tells nobody.
	notices Notices
	// Now is the clock.
	Now func() time.Time
}

// NewService is the mailboxes, built on mail setup. It registers its outbox
// jobs and its listener for the engine's events with setup.
func NewService(db *pgxpool.Pool, setup *mailsetup.Service, quota Quota) *Service {
	s := &Service{db: db, setup: setup, quota: quota, logger: zerolog.Nop(), Now: time.Now}
	setup.HandleJobs("mailbox.", s.applyJob)
	setup.OnEvents(s.handleEvents)
	// Everybody whose email is on TeamUp Mail is listed before the preview
	// opens (stage 9).
	setup.SetMoreNeeds(func(ctx context.Context, orgID uuid.UUID) ([]string, error) {
		needs, _, err := recoveryNeeds(ctx, s.db, orgID)
		return needs, err
	})
	return s
}

// SetLogger sets the logger.
func (s *Service) SetLogger(l zerolog.Logger) { s.logger = l }

// Installed says whether this server has a mail engine.
func (s *Service) Installed() bool { return s.setup.Installed() }

func (s *Service) engine() *mailhost.Client { return s.setup.Engine() }

// errNotInstalled is every mail route on a server without the engine.
var errNotInstalled = apperrors.New(apperrors.CodeNotFound, mailsetup.SentenceNotInstalled)

// Sentences the screens and the tests share.
const (
	SentenceNoDomain       = "Prove a domain first."
	SentenceMailboxesOn    = "Mailboxes are already on."
	SentenceHoldMail       = "Mailboxes hold mail. Remove the MX record first, then ask the owner to close Mail."
	SentenceTooMany        = "You have 10 app passwords. Revoke one you no longer use first."
	SentenceEngineDown     = "The mail server is not answering. Try again in a minute."
	SentenceNoMailbox      = "You have no mailbox."
	SentenceNotPerson      = "That person was not found."
	SentenceWaitForAccount = "Your mailbox is still being made. Try again in a minute."
)

// SentenceTaken refuses an address somebody else has.
func SentenceTaken(address, name string) string {
	return fmt.Sprintf("%s is taken by %s.", address, name)
}

// SentenceReserved refuses an address used before, with nobody live on it.
func SentenceReserved(address string) string {
	return fmt.Sprintf("%s was used before. Tick the box to give it to somebody else.", address)
}

func refuse(sentence string) error { return apperrors.New(apperrors.CodeBadRequest, sentence) }

func conflict(sentence string) error { return apperrors.New(apperrors.CodeConflict, sentence) }

func (s *Service) inTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func isUnique(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

// runSoon applies the outbox now, as far as the engine lets it.
func (s *Service) runSoon(ctx context.Context) { s.setup.RunSoon(ctx) }
