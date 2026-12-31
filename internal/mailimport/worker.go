package mailimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/pkg/protocol"
)

// The worker (the spec's "Running in the background"): one import at a time
// per lease, renewed every 30 seconds, so a restart or a deploy stops it
// mid-message and the next start picks it up at its cursor.

// Run works imports until ctx ends, Workers at a time, builds exports one at
// a time, and sweeps once a day.
func (s *Service) Run(ctx context.Context) {
	n := s.Workers
	if n <= 0 {
		n = DefaultWorkers
	}
	if !s.Installed() {
		n = 0
	}
	var wg sync.WaitGroup
	if s.ExportsInstalled() {
		// One export at a time on the server.
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				did, err := s.RunExportOnce(ctx)
				if err != nil && ctx.Err() == nil {
					s.logger.Warn().Err(err).Msg("mail export: a run failed")
				}
				if did {
					continue
				}
				select {
				case <-ctx.Done():
				case <-s.exportWake:
				case <-time.After(15 * time.Second):
				}
			}
		}()
	}
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				did, err := s.RunOnce(ctx)
				if err != nil && ctx.Err() == nil {
					s.logger.Warn().Err(err).Msg("mail import: a run failed")
				}
				if did {
					continue
				}
				select {
				case <-ctx.Done():
				case <-s.wake:
				case <-time.After(15 * time.Second):
				}
			}
		}()
	}
	go func() {
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
				s.logger.Warn().Err(err).Msg("mail import: the daily sweep failed")
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	wg.Wait()
}

// RunOnce claims the next import that is due and runs it until it is done,
// paused, needs somebody or stops. It answers whether it claimed one.
func (s *Service) RunOnce(ctx context.Context) (bool, error) {
	r, err := s.claim(ctx)
	if err != nil || r == nil {
		return false, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go s.keepLease(runCtx, cancel, r)
	err = s.runSource(runCtx, r)
	return true, s.settleRun(ctx, r, err)
}

// claim takes the oldest import that is queued, due again after a pause, or
// running on a lease nobody renewed.
func (s *Service) claim(ctx context.Context) (*run, error) {
	now := s.Now()
	r := &run{lease: now.Add(leaseFor)}
	var opts []byte
	var address, host, uploadKey *string
	var port *int
	err := s.db.QueryRow(ctx, `
		UPDATE mail_imports i SET state = 'running', lease_until = $2, resume_at = NULL, state_reason = NULL,
			started_at = COALESCE(i.started_at, $1), state_changed_at = CASE WHEN i.state = 'running' THEN i.state_changed_at ELSE $1 END
		FROM mailboxes mb
		WHERE i.id = (SELECT id FROM mail_imports
			WHERE state = 'queued' OR (state = 'paused' AND resume_at IS NOT NULL AND resume_at <= $1)
			   OR (state = 'running' AND lease_until < $1)
			ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		  AND mb.id = i.mailbox_id AND mb.engine_id IS NOT NULL AND mb.user_id IS NOT NULL
		RETURNING i.id, i.org_id, i.mailbox_id, mb.engine_id, mb.user_id, i.started_by, i.source,
			i.source_address, i.imap_host, i.imap_port, i.secret, i.upload_key, i.options, i.failures, i.found, i.written, i.finished_at,
			i.connection_id, i.estimate_count IS NULL`,
		now, r.lease).Scan(&r.id, &r.orgID, &r.mailboxID, &r.accountID, &r.ownerID, &r.startedBy, &r.source,
		&address, &host, &port, &r.sealed, &uploadKey, &opts, &r.failures, &r.found, &r.written, &r.finishedAt,
		&r.connectionID, &r.needsEstimate)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if address != nil {
		r.address = *address
	}
	if host != nil {
		r.host = *host
	}
	if port != nil {
		r.port = *port
	}
	if uploadKey != nil {
		r.uploadKey = *uploadKey
	}
	_ = json.Unmarshal(opts, &r.options)
	s.progressed(r, true)
	return r, nil
}

// keepLease renews the run's lease until ctx ends, and cancels the run when
// the lease was lost or the import is no longer running.
func (s *Service) keepLease(ctx context.Context, cancel context.CancelFunc, r *run) {
	t := time.NewTicker(leaseEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		next := s.Now().Add(leaseFor)
		tag, err := s.db.Exec(ctx, `UPDATE mail_imports SET lease_until = $3 WHERE id = $1 AND state = 'running' AND lease_until = $2`,
			r.id, r.lease, next)
		if err != nil {
			continue
		}
		if tag.RowsAffected() == 0 {
			cancel()
			return
		}
		r.lease = next
	}
}

// runSource reads the import's source to its end.
func (s *Service) runSource(ctx context.Context, r *run) error {
	if err := s.prefill(ctx, r); err != nil {
		return err
	}
	switch r.source {
	case SourceIMAP:
		return s.runIMAP(ctx, r)
	case SourceFile:
		return s.runFile(ctx, r)
	case SourceGmailPassword:
		return s.runGmail(ctx, r)
	case SourceGoogleWorkspace:
		return s.runWorkspace(ctx, r)
	case SourceMicrosoft365:
		return s.runMicrosoft(ctx, r)
	default:
		return &sourceError{state: StateFailed, sentence: SentenceSourceLater}
	}
}

// sourceError is a source that cannot go on as it is: a refused password, a
// certificate, an address; it carries the state and sentence it leaves.
type sourceError struct {
	state    string
	sentence string
	// resumeAt, with StatePaused, is when the worker carries on by itself.
	resumeAt *time.Time
}

func (e *sourceError) Error() string { return e.sentence }

// settleRun leaves the import in the state its run ended in.
func (s *Service) settleRun(ctx context.Context, r *run, err error) error {
	ctx = context.WithoutCancel(ctx)
	var se *sourceError
	switch {
	case err == nil:
		return s.finish(ctx, r)
	case errors.Is(err, errStopped):
		return nil
	case errors.Is(err, errAbandon), errors.Is(err, context.Canceled):
		// As a crash: the lease runs out and the next run carries on.
		return nil
	case errors.Is(err, errFull):
		name := s.ownerName(ctx, r)
		return s.leave(ctx, r, StatePaused, SentenceFull(name), nil, true)
	case errors.Is(err, errScannerDown):
		// Waits for the scanner with the import's backoff, however long it
		// takes: never given up on and nobody told, since nobody can do
		// anything about it but the operator, whom the monitor tells.
		failures := r.failures + 1
		wait := min(30*time.Second<<min(failures-1, 6), 30*time.Minute)
		at := s.Now().Add(wait)
		if _, e := s.db.Exec(ctx, `UPDATE mail_imports SET failures = $2 WHERE id = $1`, r.id, failures); e != nil {
			return e
		}
		return s.leave(ctx, r, StatePaused, SentenceScannerDown, &at, false)
	case errors.As(err, &se):
		return s.leave(ctx, r, se.state, se.sentence, se.resumeAt, se.resumeAt == nil)
	default:
		// Something to try again: back off from 30 seconds to 30 minutes;
		// after maxFailures in a row with nothing written, give up.
		// A file's staged copy is kept for Resume until the 7-day sweep.
		failures := r.failures + 1
		file := r.source == SourceFile
		if failures >= maxFailures {
			s.logger.Warn().Err(err).Str("import", r.id.String()).Msg("mail import: stopped after failures in a row")
			if file {
				return s.leaveKeeping(ctx, r, StateFailed, SentenceFileUnreadable, nil, true)
			}
			return s.leave(ctx, r, StateFailed, "The copy stopped after "+strconv.Itoa(failures)+" failures in a row: "+err.Error(), nil, true)
		}
		wait := 30 * time.Second << min(failures-1, 6)
		wait = min(wait, 30*time.Minute)
		at := s.Now().Add(wait)
		if _, e := s.db.Exec(ctx, `UPDATE mail_imports SET failures = $2 WHERE id = $1`, r.id, failures); e != nil {
			return e
		}
		s.logger.Warn().Err(err).Str("import", r.id.String()).Msg("mail import: trying again later")
		what := "Could not reach the old mail server"
		if file {
			what = "Could not read the uploaded file"
		}
		return s.leave(ctx, r, StatePaused, what+"; trying again at "+at.UTC().Format("15:04")+" UTC.", &at, false)
	}
}

// leave sets a state the worker does not carry on from by itself, unless
// resumeAt says when. notify tells the mailbox's person it needs them.
func (s *Service) leave(ctx context.Context, r *run, state, sentence string, resumeAt *time.Time, notify bool) error {
	return s.ending(ctx, r, state, sentence, resumeAt, notify, false)
}

// leaveKeeping is leave for a failure Resume may get past: a file import's
// staged copy stays until the 7-day sweep.
func (s *Service) leaveKeeping(ctx context.Context, r *run, state, sentence string, resumeAt *time.Time, notify bool) error {
	return s.ending(ctx, r, state, sentence, resumeAt, notify, true)
}

func (s *Service) ending(ctx context.Context, r *run, state, sentence string, resumeAt *time.Time, notify, keep bool) error {
	tag, err := s.db.Exec(ctx, `UPDATE mail_imports SET state = $2, state_reason = $3, resume_at = $4, lease_until = NULL,
		state_changed_at = $5 WHERE id = $1 AND state = 'running'`, r.id, state, sentence, resumeAt, s.Now())
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if state == StateFailed && !keep {
		s.dropStaged(ctx, r.id)
	}
	s.progressed(&run{id: r.id, ownerID: r.ownerID, startedBy: r.startedBy, found: r.found, written: r.written}, true)
	if notify {
		s.notify(ctx, r, "Copying your old mail needs you", sentence)
	}
	return nil
}

// finish marks a run that read its whole source done, with its report.
func (s *Service) finish(ctx context.Context, r *run) error {
	now := s.Now()
	var found, written, dup, large, bad, infected int
	err := s.db.QueryRow(ctx, `UPDATE mail_imports SET state = 'done', state_reason = NULL, lease_until = NULL, resume_at = NULL,
			finished_at = $2, state_changed_at = $2, catch_up_until = CASE WHEN source = 'file' THEN NULL ELSE COALESCE(catch_up_until, $3) END
		WHERE id = $1 AND state = 'running'
		RETURNING found, written, duplicates, too_large, unreadable, infected`, r.id, now, now.Add(CatchUpWindow)).
		Scan(&found, &written, &dup, &large, &bad, &infected)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	actor := uuid.Nil
	if r.startedBy != nil {
		actor = *r.startedBy
	}
	id := r.id
	if err := audit.Write(ctx, s.db, audit.Entry{OrgID: r.orgID, ActorID: actor, Action: "mail.import_finished",
		ResourceType: "mail", ResourceID: &id, New: map[string]any{"importId": r.id, "found": found, "written": written,
			"duplicates": dup, "tooLarge": large, "unreadable": bad, "infected": infected}}); err != nil {
		return err
	}
	s.dropStaged(ctx, r.id)
	r.found, r.written = found, written
	s.progressed(r, true)
	body := doneSentence(large + bad + infected)
	s.notify(ctx, r, "Your old mail is in TeamUp", fmt.Sprintf("%s: %d messages copied.", body, written))
	return nil
}

// doneSentence is a done import's state sentence.
func doneSentence(problems int) string {
	switch problems {
	case 0:
		return "Done"
	case 1:
		return "Done, 1 message not copied"
	default:
		return "Done, " + grouped(problems) + " messages not copied"
	}
}

func (s *Service) ownerName(ctx context.Context, r *run) string {
	var name string
	if err := s.db.QueryRow(ctx, `SELECT COALESCE(NULLIF(name, ''), email) FROM users WHERE id = $1`, r.ownerID).Scan(&name); err != nil {
		return "the mailbox"
	}
	return name
}

// notify tells the mailbox's person about their import.
func (s *Service) notify(ctx context.Context, r *run, title, body string) {
	if s.notes == nil {
		return
	}
	if err := s.notes.Notify(ctx, r.orgID, r.ownerID, SentenceNotifyKind, title, body, map[string]any{"importId": r.id}); err != nil {
		s.logger.Warn().Err(err).Msg("mail import: could not notify the mailbox's person")
	}
}

// progressed sends the import's progress to its person and whoever started
// it, at most once every two seconds unless the state changed.
func (s *Service) progressed(r *run, stateChanged bool) {
	if s.hub == nil {
		return
	}
	now := time.Now()
	if !stateChanged {
		if last, ok := s.progress.Load(r.id); ok && now.Sub(last.(time.Time)) < progressEvery {
			return
		}
	}
	s.progress.Store(r.id, now)
	var state string
	var found, written int
	if err := s.db.QueryRow(context.Background(), `SELECT state, found, written FROM mail_imports WHERE id = $1`, r.id).
		Scan(&state, &found, &written); err != nil {
		return
	}
	msg := protocol.NewMessage(EventImport, ImportPayload{ID: r.id, State: state, Found: found, Written: written})
	s.hub.BroadcastToUser(r.ownerID.String(), msg)
	if r.startedBy != nil && *r.startedBy != r.ownerID {
		s.hub.BroadcastToUser(r.startedBy.String(), msg)
	}
}

// Sweep deletes what is kept only for a while: the problem lists 30 days
// after their import ended, the stored passwords once Catch up is no longer
// offered, the uploaded files of ended imports, or after 7 days at the
// most (an import still waiting for one then fails, in words), and the
// files of exports 7 days after they were ready.
func (s *Service) Sweep(ctx context.Context) error {
	now := s.Now()
	// Every step runs, whatever an earlier one did; what failed is reported.
	var errs []error
	if _, err := s.db.Exec(ctx, `DELETE FROM mail_import_problems p USING mail_imports i
		WHERE p.import_id = i.id AND i.finished_at IS NOT NULL AND i.finished_at < $1`, now.Add(-ProblemsKept)); err != nil {
		errs = append(errs, err)
	}
	if _, err := s.db.Exec(ctx, `DELETE FROM mail_import_windows WHERE window_start < $1`, now.Add(-2*gmailWindow)); err != nil {
		errs = append(errs, err)
	}
	// A password is kept no longer than it can be used (owner decision 15,
	// and the owner's decision of 30 December 2026): not after Cancel, not
	// after the catch-up window of a finished import, and not 30 days after
	// an import that failed or needs the person last changed.
	if _, err := s.db.Exec(ctx, `UPDATE mail_imports SET secret = NULL
		WHERE secret IS NOT NULL AND ((state = 'done' AND catch_up_until < $1) OR state = 'cancelled'
			OR (state IN ('failed', 'needs_you') AND state_changed_at < $2))`, now, now.Add(-StuckSecretKept)); err != nil {
		errs = append(errs, err)
	}
	if err := s.sweepStaged(ctx, now); err != nil {
		errs = append(errs, err)
	}
	if err := s.sweepExports(ctx); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// sweepStaged fails the imports still waiting for a file after 7 days, and
// deletes the files of imports that ended.
func (s *Service) sweepStaged(ctx context.Context, now time.Time) error {
	if _, err := s.db.Exec(ctx, `UPDATE mail_imports SET state = 'failed', state_reason = $2, lease_until = NULL, resume_at = NULL, finished_at = $1,
		state_changed_at = $1
		WHERE upload_key IS NOT NULL AND state IN ('queued', 'running', 'paused', 'needs_you') AND created_at < $3`,
		now, SentenceFileExpired, now.Add(-StagedKept)); err != nil {
		return err
	}
	// A failed import's file may have been kept for Resume; it goes with
	// the 7 days too.
	rows, err := s.db.Query(ctx, `SELECT id FROM mail_imports WHERE upload_key IS NOT NULL
		AND (state IN ('done', 'cancelled') OR (state = 'failed' AND (state_reason IS DISTINCT FROM $1 OR created_at < $2)))`,
		SentenceFileUnreadable, now.Add(-StagedKept))
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		s.dropStaged(ctx, id)
	}
	return nil
}
