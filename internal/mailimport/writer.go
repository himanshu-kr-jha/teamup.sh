package mailimport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/virusscan"
)

// The writer every source ends in (the spec's "How a message is written").

// message is one message read from a source.
type message struct {
	// raw is the whole message; nil when it is over MaxMessageBytes, and
	// then size says how large it is.
	raw        []byte
	size       int64
	receivedAt time.Time
	keywords   []string
	// folder is the source folder's name, and targets the engine's folders
	// it goes into.
	folder string
	// cursor is the source folder's row in mail_import_folders when it is
	// not named folder (a file's entries, named by their kind).
	cursor  string
	targets []string
	// uid is its place in the source folder's cursor, and offset its place
	// in a file's (an mbox's byte offset after it, an entry count).
	uid    uint32
	offset int64
	// subject is for the problem list, when the message is not written.
	subject string
	// unreadable is a message the source would not give, listed as such.
	unreadable bool
	// signature is the virus the scanner found in it (outInfected).
	signature string
}

// outcome is what the writer did with a message.
type outcome int

const (
	outWritten outcome = iota
	outDuplicate
	outTooLarge
	outUnreadable
	outInfected
)

// errFull is the engine refusing a message because the mailbox is full.
var errFull = errors.New("mailimport: the mailbox is full")

// errStopped is an import that is no longer running: cancelled, or taken
// over by another worker.
var errStopped = errors.New("mailimport: the import stopped")

// errAbandon leaves the run where it is, its lease to run out, as a crash
// would.
var errAbandon = errors.New("mailimport: the run was abandoned")

// errScannerDown is the virus scanner not answering: the import pauses and
// carries on by itself, never writing a message unscanned.
var errScannerDown = errors.New("mailimport: the virus scanner is not answering")

// write writes one message into the run's mailbox and records it with its
// cursor. It answers errFull for a full mailbox (nothing recorded),
// errStopped when the import stopped meanwhile (the message recorded), and
// any other error for something to try again.
func (s *Service) write(ctx context.Context, r *run, m message) error {
	if m.unreadable {
		return s.commit(ctx, r, m, outUnreadable, "")
	}
	if m.raw == nil || m.size > MaxMessageBytes {
		return s.commit(ctx, r, m, outTooLarge, "")
	}
	key := Key(m.raw)
	// One run at a time writes a key into a mailbox: another run writing the
	// same message waits here, then finds it written.
	unlock, err := s.lockKey(ctx, r.mailboxID, key)
	if err != nil {
		return err
	}
	defer unlock()
	var emailID *string
	err = s.db.QueryRow(ctx, `SELECT email_id FROM mail_import_keys WHERE mailbox_id = $1 AND key = $2`,
		r.mailboxID, key).Scan(&emailID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Recorded as pending before the engine is asked, so a crash
		// between its answer and the record is settled on the next pass.
		if _, err := s.db.Exec(ctx, `INSERT INTO mail_import_keys (mailbox_id, key) VALUES ($1, $2)
			ON CONFLICT DO NOTHING`, r.mailboxID, key); err != nil {
			return err
		}
	case err != nil:
		return err
	case emailID != nil:
		if err := s.addFolders(ctx, r, *emailID, m.targets); err != nil {
			return err
		}
		return s.commit(ctx, r, m, outDuplicate, "")
	default:
		// Pending: written by a run that stopped before recording it?
		if id, err := s.settle(ctx, r, m); err != nil {
			return err
		} else if id != "" {
			if err := s.addFolders(ctx, r, id, m.targets); err != nil {
				return err
			}
			return s.commit(ctx, r, m, outWritten, id)
		}
	}
	// Scanned after the key shows it is new, so a duplicate costs no scan,
	// and before the engine has a byte of it: Email/import passes no milter
	// (spec, section 11, "Imports").
	if sig, err := s.scan(ctx, m); err != nil {
		s.forget(ctx, r, key)
		return err
	} else if sig != "" {
		// Not recorded as written: a later import finds it again and
		// skips it again.
		s.forget(ctx, r, key)
		if err := virusscan.RecordBlock(context.WithoutCancel(ctx), s.db, r.orgID, virusscan.SourceMailImport, sig); err != nil {
			s.logger.Warn().Err(err).Msg("mail import: could not count a blocked message")
		}
		m.signature = sig
		return s.commit(ctx, r, m, outInfected, "")
	}
	if s.beforeEngine != nil {
		s.beforeEngine(r.id)
	}
	id, err := s.importOne(ctx, r, m)
	switch {
	case errors.Is(err, mailhost.ErrOverQuota):
		s.forget(ctx, r, key)
		return errFull
	case errors.Is(err, errUnreadable):
		s.forget(ctx, r, key)
		return s.commit(ctx, r, m, outUnreadable, "")
	case err != nil:
		// Perhaps written, perhaps not: the pending key settles it later.
		return err
	}
	r.writtenThisRun++
	if s.afterEngine != nil {
		if err := s.afterEngine(r.id, r.writtenThisRun); err != nil {
			return errAbandon
		}
	}
	return s.commit(ctx, r, m, outWritten, id)
}

// scan says what virus the message carries, "" for none (or no scanner),
// or errScannerDown. The message is already in memory, so the scanner reads
// it at its own pace.
func (s *Service) scan(ctx context.Context, m message) (string, error) {
	if s.scanner == nil || !virusscan.Enabled(s.scanner) {
		return "", nil
	}
	v, err := s.scanner.Scan(ctx, bytes.NewReader(m.raw), int64(len(m.raw)))
	switch {
	case err == nil:
		return v.Signature, nil
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		// The run is ending: as any other stop, not the scanner's fault.
		return "", err
	case errors.Is(err, virusscan.ErrUnavailable) && !errors.Is(err, virusscan.ErrTooLarge) && !errors.Is(err, virusscan.ErrUnreadable):
		s.logger.Warn().Err(err).Msg("mail import: the virus scanner did not answer")
		return "", errScannerDown
	}
	return "", fmt.Errorf("mailimport: scan a message: %w", err)
}

// lockKey holds a transaction's advisory lock on a message's key in a
// mailbox until unlock; a crash or a dropped connection lets it go.
func (s *Service) lockKey(ctx context.Context, mailboxID uuid.UUID, key []byte) (func(), error) {
	h := fnv.New64a()
	_, _ = h.Write([]byte("mail_import_keys"))
	_, _ = h.Write(mailboxID[:])
	_, _ = h.Write(key)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(h.Sum64())); err != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
		return nil, err
	}
	return func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }, nil
}

// errUnreadable is a message the engine would not take.
var errUnreadable = errors.New("mailimport: the engine refused the message")

// importOne uploads the message and imports it with its date, folders and
// keywords, always with mailhost.KeywordImported besides.
func (s *Service) importOne(ctx context.Context, r *run, m message) (string, error) {
	up, err := s.engine.Upload(ctx, r.accountID, bytes.NewReader(m.raw), "message/rfc822")
	if err != nil {
		if errors.Is(err, mailhost.ErrUnavailable) || ctx.Err() != nil {
			return "", err
		}
		return "", errUnreadable
	}
	at := m.receivedAt
	if at.IsZero() {
		at = dateOf(m.raw)
	}
	if at.IsZero() {
		at = s.Now()
	}
	keywords := append([]string{mailhost.KeywordImported}, m.keywords...)
	if r.options.MarkRead {
		keywords = append(keywords, "$seen")
	}
	made, err := s.engine.ImportEmailAt(ctx, r.accountID, up.BlobID, m.targets, keywords, at)
	if err != nil {
		var me *mailhost.MethodError
		if errors.As(err, &me) && !errors.Is(err, mailhost.ErrOverQuota) {
			return "", errUnreadable
		}
		return "", err
	}
	return made.ID, nil
}

// settle looks for a message a stopped run wrote but did not record: one
// received in the same second with the same Message-ID and size.
func (s *Service) settle(ctx context.Context, r *run, m message) (string, error) {
	at := m.receivedAt
	if at.IsZero() {
		at = dateOf(m.raw)
	}
	if at.IsZero() {
		return "", nil
	}
	list, err := s.engine.ReceivedWithin(ctx, r.accountID, at)
	if err != nil {
		return "", err
	}
	key := Key(m.raw)
	head, _ := splitHeader(m.raw)
	hasID := normalID(firstID(headerFields(head)["message-id"])) != ""
	for _, e := range list {
		if e.Size != int64(len(m.raw)) {
			continue
		}
		if hasID {
			if k := KeyOfFields(e.MessageID, e.DateHeader); k != nil && bytes.Equal(k, key) {
				return e.ID, nil
			}
		} else if len(e.MessageID) == 0 {
			// Neither has a Message-ID: the same size in the same second
			// is taken as the same message.
			return e.ID, nil
		}
	}
	return "", nil
}

// addFolders puts a message the mailbox already has into the folders this
// copy of it would go to as well. A message the person has since deleted
// stays deleted.
func (s *Service) addFolders(ctx context.Context, r *run, emailID string, targets []string) error {
	if len(targets) == 0 {
		return nil
	}
	patch := map[string]any{}
	for _, t := range targets {
		patch["mailboxIds/"+t] = true
	}
	_, err := s.engine.UpdateEach(ctx, r.accountID, map[string]map[string]any{emailID: patch})
	return err
}

// forget takes back a pending key for a message that was not written.
func (s *Service) forget(ctx context.Context, r *run, key []byte) {
	if _, err := s.db.Exec(ctx, `DELETE FROM mail_import_keys WHERE mailbox_id = $1 AND key = $2 AND email_id IS NULL`,
		r.mailboxID, key); err != nil {
		s.logger.Warn().Err(err).Msg("mail import: could not take back a pending key")
	}
}

// commit records what happened to a message in one transaction: its key,
// its problem, the folder's cursor and the import's counts. It answers
// errStopped when the import is no longer running.
func (s *Service) commit(ctx context.Context, r *run, m message, o outcome, emailID string) error {
	// Recorded even when the run's context is ending: what the engine took
	// must not be left unrecorded for want of a moment.
	ctx = context.WithoutCancel(ctx)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if emailID != "" {
		if _, err := tx.Exec(ctx, `UPDATE mail_import_keys SET email_id = $3 WHERE mailbox_id = $1 AND key = $2`,
			r.mailboxID, Key(m.raw), emailID); err != nil {
			return err
		}
	}
	written, dup, large, bad, infected, bytesW := 0, 0, 0, 0, 0, int64(0)
	switch o {
	case outWritten:
		written, bytesW = 1, int64(len(m.raw))
	case outDuplicate:
		dup = 1
	case outTooLarge, outUnreadable, outInfected:
		reason := ProblemTooLarge
		switch o {
		case outUnreadable:
			reason, bad = ProblemUnreadable, 1
		case outInfected:
			reason, infected = ProblemInfected, 1
		default:
			large = 1
		}
		subject := m.subject
		if subject == "" && m.raw != nil {
			subject = subjectOf(m.raw)
		}
		var at *time.Time
		if !m.receivedAt.IsZero() {
			t := m.receivedAt
			at = &t
		}
		var sig *string
		if m.signature != "" {
			sig = &m.signature
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mail_import_problems (import_id, reason, folder, received_at, size, subject, created_at, signature)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, r.id, reason, m.folder, at, m.size, cut(subject, subjectKept), s.Now(), sig); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE mail_import_folders SET last_uid = $3, found = found + 1, written = written + $4,
			file_offset = CASE WHEN $5::bigint > 0 THEN $5::bigint ELSE file_offset END
		WHERE import_id = $1 AND source_name = $2`, r.id, m.cursorName(), int64(m.uid), written, m.offset); err != nil {
		return err
	}
	var state string
	if err := tx.QueryRow(ctx, `UPDATE mail_imports SET found = found + 1, written = written + $2, duplicates = duplicates + $3,
			too_large = too_large + $4, unreadable = unreadable + $5, bytes_written = bytes_written + $6, infected = infected + $7, failures = 0
		WHERE id = $1 RETURNING state, found, written`, r.id, written, dup, large, bad, bytesW, infected).Scan(&state, &r.found, &r.written); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.progressed(r, false)
	if state != StateRunning {
		return errStopped
	}
	return nil
}

// prefill adds the keys of the messages the mailbox already has that were
// not brought by an import (mail that reached it normally and may also be
// on the old side), so they count as duplicates.
func (s *Service) prefill(ctx context.Context, r *run) error {
	const page = 500
	for pos := 0; ; pos += page {
		list, total, err := s.engine.KeyFieldsPage(ctx, r.accountID, map[string]any{"notKeyword": mailhost.KeywordImported}, pos, page)
		if err != nil {
			return err
		}
		batch := &pgx.Batch{}
		for _, e := range list {
			if k := KeyOfFields(e.MessageID, e.DateHeader); k != nil {
				batch.Queue(`INSERT INTO mail_import_keys (mailbox_id, key, email_id) VALUES ($1, $2, $3)
					ON CONFLICT (mailbox_id, key) DO UPDATE SET email_id = EXCLUDED.email_id WHERE mail_import_keys.email_id IS NULL`,
					r.mailboxID, k, e.ID)
			}
		}
		if batch.Len() > 0 {
			if err := s.db.SendBatch(ctx, batch).Close(); err != nil {
				return err
			}
		}
		if len(list) < page || pos+page >= total {
			return nil
		}
	}
}

// run is one claimed import while a worker holds it.
type run struct {
	id         uuid.UUID
	orgID      uuid.UUID
	mailboxID  uuid.UUID
	accountID  string
	ownerID    uuid.UUID
	startedBy  *uuid.UUID
	source     string
	address    string
	host       string
	port       int
	sealed     []byte
	options    Options
	uploadKey  string
	lease      time.Time
	failures   int
	found      int
	written    int
	finishedAt *time.Time
	// connectionID is the organization's connection it reads through.
	connectionID *uuid.UUID
	// needsEstimate is a bulk import whose run counts the source first.
	needsEstimate bool
	// writtenThisRun counts what this run wrote, for the test hook.
	writtenThisRun int
}

// cursorName is the message's source folder's row in mail_import_folders.
func (m message) cursorName() string {
	if m.cursor != "" {
		return m.cursor
	}
	return m.folder
}
