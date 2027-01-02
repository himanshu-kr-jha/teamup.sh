package webmail

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// Send later (mail_scheduled, migration 0121). A draft scheduled for a time
// stays in Drafts and waits in the Scheduled folder; when it is due the
// scheduler sends it through SendDraft, as the person who scheduled it, so
// every check of a send (who it may be from, the daily cap, attachments)
// applies then. The row is the schedule, so a restart loses nothing.

// MaxScheduleAhead is how far ahead a message can be scheduled.
const MaxScheduleAhead = 366 * 24 * time.Hour

// claimFor is how long a replica that took a due message has to send it
// before another may take it again.
const claimFor = 5 * time.Minute

// EventScheduled tells a person's open pages that their Scheduled folder
// changed: something was sent, or could not be.
const EventScheduled = "mail.scheduled"

// Scheduled is a message waiting to be sent later, as the Scheduled folder
// lists it.
type Scheduled struct {
	ID      uuid.UUID `json:"id"`
	DraftID string    `json:"draftId"`
	SendAt  time.Time `json:"sendAt"`
	Subject string    `json:"subject"`
	To      []string  `json:"to"`
	// Failure says why the send at its time did not go; empty while it waits.
	Failure  string     `json:"failure"`
	FailedAt *time.Time `json:"failedAt"`
}

var errScheduledNotFound = apperrors.New(apperrors.CodeNotFound, "That scheduled message is not there any more.")

// ScheduleDraft schedules a draft to be sent at sendAt, or moves the time of
// one already scheduled. The draft must have somebody to go to, and the time
// must be ahead, within a year.
func (s *Service) ScheduleDraft(ctx context.Context, orgID, userID, boxID uuid.UUID, draftID string, sendAt time.Time) (*Scheduled, error) {
	now := s.Now()
	if !sendAt.After(now) {
		return nil, apperrors.New(apperrors.CodeBadRequest, "Choose a time that has not passed yet.")
	}
	if sendAt.After(now.Add(MaxScheduleAhead)) {
		return nil, apperrors.New(apperrors.CodeBadRequest, "A message can be scheduled at most a year ahead.")
	}
	w, err := s.writer(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	if err := w.folders(ctx, s); err != nil {
		return nil, err
	}
	d, err := s.readDraft(ctx, w, draftID)
	if err != nil {
		return nil, err
	}
	to, cc, bcc, err := CheckRecipients(written(d.To), written(d.Cc), written(d.Bcc))
	if err != nil {
		return nil, err
	}
	recipients := make([]string, 0, len(to)+len(cc)+len(bcc))
	for _, list := range [][]string{addresses(to), addresses(cc), addresses(bcc)} {
		recipients = append(recipients, list...)
	}
	out := &Scheduled{DraftID: draftID, SendAt: sendAt.UTC(), Subject: OneLine(d.Subject), To: recipients}
	if err := s.db.QueryRow(ctx, `
		INSERT INTO mail_scheduled (org_id, mailbox_id, user_id, draft_id, send_at, subject, recipients)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (mailbox_id, draft_id) DO UPDATE
		SET user_id = EXCLUDED.user_id, send_at = EXCLUDED.send_at, subject = EXCLUDED.subject,
		    recipients = EXCLUDED.recipients, claimed_at = NULL, failed_at = NULL, failure = ''
		RETURNING id`, orgID, w.opened.ID, userID, draftID, out.SendAt, out.Subject, recipients).Scan(&out.ID); err != nil {
		return nil, fmt.Errorf("webmail: schedule a send: %w", err)
	}
	return out, nil
}

// ListScheduled answers what waits to be sent from a mailbox the caller may
// send from, soonest first.
func (s *Service) ListScheduled(ctx context.Context, orgID, userID, boxID uuid.UUID) ([]Scheduled, error) {
	w, err := s.writer(ctx, orgID, userID, boxID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, draft_id, send_at, subject, recipients, failure, failed_at
		FROM mail_scheduled WHERE mailbox_id = $1 AND org_id = $2
		ORDER BY send_at, id`, w.opened.ID, orgID)
	if err != nil {
		return nil, fmt.Errorf("webmail: list scheduled: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Scheduled, error) {
		var sc Scheduled
		err := r.Scan(&sc.ID, &sc.DraftID, &sc.SendAt, &sc.Subject, &sc.To, &sc.Failure, &sc.FailedAt)
		return sc, err
	})
	if err != nil {
		return nil, fmt.Errorf("webmail: list scheduled: %w", err)
	}
	return out, nil
}

// takeScheduled deletes a scheduled message of a mailbox the caller may send
// from and answers its draft: Cancel and Send now both start here.
func (s *Service) takeScheduled(ctx context.Context, orgID, userID, boxID, id uuid.UUID) (string, error) {
	w, err := s.writer(ctx, orgID, userID, boxID)
	if err != nil {
		if apperrors.IsCode(err, apperrors.CodeNotFound) || apperrors.IsCode(err, apperrors.CodeForbidden) {
			return "", errScheduledNotFound
		}
		return "", err
	}
	var draftID string
	err = s.db.QueryRow(ctx, `DELETE FROM mail_scheduled WHERE id = $1 AND mailbox_id = $2 AND org_id = $3 RETURNING draft_id`,
		id, w.opened.ID, orgID).Scan(&draftID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errScheduledNotFound
	}
	if err != nil {
		return "", fmt.Errorf("webmail: take a scheduled message: %w", err)
	}
	return draftID, nil
}

// CancelScheduled stops a scheduled send; the message stays in Drafts.
func (s *Service) CancelScheduled(ctx context.Context, orgID, userID, boxID, id uuid.UUID) error {
	_, err := s.takeScheduled(ctx, orgID, userID, boxID, id)
	return err
}

// SendScheduledNow sends a scheduled message at once, as the caller.
func (s *Service) SendScheduledNow(ctx context.Context, orgID, userID, boxID, id uuid.UUID) (*Sent, error) {
	draftID, err := s.takeScheduled(ctx, orgID, userID, boxID, id)
	if err != nil {
		return nil, err
	}
	return s.SendDraft(ctx, orgID, userID, boxID, draftID)
}

type dueSend struct {
	id, org, box, user uuid.UUID
	draft              string
}

// SendDue sends every scheduled message whose time has come, and answers how
// many went. Every replica may run it: each message is taken by one. Nothing
// is sent on a server without Mail.
func (s *Service) SendDue(ctx context.Context) int {
	if !s.Installed() {
		return 0
	}
	rows, err := s.db.Query(ctx, `
		UPDATE mail_scheduled SET claimed_at = NOW()
		WHERE id IN (
			SELECT id FROM mail_scheduled
			WHERE send_at <= $1 AND failed_at IS NULL AND (claimed_at IS NULL OR claimed_at < NOW() - $2::interval)
			ORDER BY send_at LIMIT 20 FOR UPDATE SKIP LOCKED)
		RETURNING id, org_id, mailbox_id, user_id, draft_id`, s.Now(), claimFor.String())
	if err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not read scheduled sends")
		return 0
	}
	due, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (dueSend, error) {
		var d dueSend
		err := r.Scan(&d.id, &d.org, &d.box, &d.user, &d.draft)
		return d, err
	})
	if err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not read scheduled sends")
		return 0
	}
	sent := 0
	for _, d := range due {
		_, err := s.sendClaimed(ctx, d)
		if err != nil && apperrors.HTTPStatus(err) >= 500 {
			// The engine did not answer: tried again after the claim runs out.
			s.logger.Warn().Err(err).Msg("mail: a scheduled send will be tried again")
			continue
		}
		if err != nil {
			// Refused for good (the draft is gone, the cap is reached, the
			// address may not be sent from): kept, with why, for the person.
			words := apperrors.GetMessage(err)
			if _, uerr := s.db.Exec(ctx, `UPDATE mail_scheduled SET failed_at = NOW(), failure = $2 WHERE id = $1`, d.id, words); uerr != nil {
				s.logger.Warn().Err(uerr).Msg("mail: could not mark a scheduled send failed")
			}
		} else {
			sent++
			if _, derr := s.db.Exec(ctx, `DELETE FROM mail_scheduled WHERE id = $1`, d.id); derr != nil {
				s.logger.Warn().Err(derr).Msg("mail: could not forget a scheduled send")
			}
		}
		if s.broadcaster != nil {
			s.broadcaster.BroadcastToUser(d.user.String(), protocol.NewMessage(EventScheduled, map[string]any{"boxId": d.box}))
		}
	}
	return sent
}

// sendClaimed sends a message this replica claimed. A send that takes long
// (a slow engine, large attachments) keeps its claim fresh while it runs, so
// no other replica takes it again and sends it a second time; only a claim
// left by a replica that stopped runs out.
func (s *Service) sendClaimed(ctx context.Context, d dueSend) (*Sent, error) {
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(claimFor / 5)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if _, err := s.db.Exec(context.WithoutCancel(ctx), `UPDATE mail_scheduled SET claimed_at = NOW() WHERE id = $1`, d.id); err != nil {
					s.logger.Warn().Err(err).Msg("mail: could not keep the claim on a scheduled send")
				}
			}
		}
	}()
	return s.SendDraft(ctx, d.org, d.user, d.box, d.draft)
}

// RunScheduled sends scheduled messages as they fall due until ctx ends.
func (s *Service) RunScheduled(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.SendDue(ctx)
		}
	}
}

// addresses are the bare addresses of a list, as the Scheduled folder shows them.
func addresses(list []mailhost.MailAddress) []string {
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, a.Email)
	}
	return out
}

// followDraft keeps a scheduled message on its draft when the draft is saved
// again under a new id, with the subject and recipients as they now are.
// Best effort: the save itself has already been made.
func (s *Service) followDraft(ctx context.Context, boxID uuid.UUID, oldID, newID string, b DraftBody) {
	var recipients []string
	if to, cc, bcc, err := CheckRecipients(b.To, b.Cc, b.Bcc); err == nil {
		for _, list := range [][]string{addresses(to), addresses(cc), addresses(bcc)} {
			recipients = append(recipients, list...)
		}
	}
	if _, err := s.db.Exec(ctx, `
		UPDATE mail_scheduled SET draft_id = $3, subject = $4, recipients = COALESCE($5, recipients)
		WHERE mailbox_id = $1 AND draft_id = $2`, boxID, oldID, newID, OneLine(b.Subject), recipients); err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not keep a scheduled send on its edited draft")
	}
}

// forgetSchedule takes a draft that was sent or deleted out of Scheduled.
func (s *Service) forgetSchedule(ctx context.Context, boxID uuid.UUID, draftID string) {
	if _, err := s.db.Exec(ctx, `DELETE FROM mail_scheduled WHERE mailbox_id = $1 AND draft_id = $2`, boxID, draftID); err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not take a draft out of Scheduled")
	}
}
