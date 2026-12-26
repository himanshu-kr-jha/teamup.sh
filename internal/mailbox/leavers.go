package mailbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
)

// Leavers (spec section 8): when somebody with a mailbox is deactivated, the
// deactivate dialog chooses what happens to their mail.
//
//   - forward: for 30 days a copy of each new message goes to the receiver's
//     main address and each sender is answered once with "<name> no longer
//     works at <organization>. Your message has been passed to <receiver>.";
//     then the hourly sweep stops that and the mode becomes keep;
//   - keep: the mailbox keeps receiving, read-only for the receiver;
//   - close: the engine refuses new mail to its addresses at RCPT with
//     "This address is no longer in use." (stage 5's retired-address script).
//
// In every case the addresses stay reserved, nobody signs in to the mailbox,
// and what it stores counts in the organization's total only. Under forward
// and keep the receiver reads it as KindLeft, like a shared inbox with a read
// grant; that is not audited access (the choice itself is audited, as
// mail.leaver_mode). The engine is told through the outbox (jobLeaver).

// Leaver modes.
const (
	LeaverForward = "forward"
	LeaverKeep    = "keep"
	LeaverClose   = "close"
)

// LeaverForwardDays is how long a leaver's mail is forwarded.
const LeaverForwardDays = 30

// ActionLeaverMode is the audit action of a leaver's mode, chosen or moved
// on by the sweep.
const ActionLeaverMode = "mail.leaver_mode"

// jobLeaver brings a leaver's account in the engine to its mode: the forward
// script on or off, no out-of-office of their own, no per-person limit.
const jobLeaver = "mailbox.leaver"

// SentenceBadLeaverMode refuses a mode that is none of the three.
const SentenceBadLeaverMode = "Choose forward, keep or close for their mail."

// SentenceNoForwardTo refuses forwarding to somebody without a mailbox.
func SentenceNoForwardTo(name string) string {
	return name + " has no mailbox to forward to. Choose somebody with one, or keep the mail."
}

// LeaverReply is the leaver's automatic reply.
func LeaverReply(leaver, organization, receiver string) string {
	return fmt.Sprintf("%s no longer works at %s. Your message has been passed to %s.", leaver, organization, receiver)
}

// LeaverReplySubject is its subject.
func LeaverReplySubject(leaver, organization string) string {
	return fmt.Sprintf("%s no longer works at %s", leaver, organization)
}

// receiverMailbox is the main address of somebody's own active mailbox, ""
// when they have none, and their name.
func receiverMailbox(ctx context.Context, q pgx.Tx, orgID, userID uuid.UUID) (address, name string, err error) {
	err = q.QueryRow(ctx, `
		SELECT COALESCE(u.name, ''), COALESCE((
			SELECT a.address FROM mailboxes mb JOIN mail_addresses a ON a.mailbox_id = mb.id
			WHERE mb.user_id = u.id AND mb.org_id = $1 AND mb.kind = 'personal' AND mb.state = 'active'
			  AND mb.engine_id IS NOT NULL AND a.kind = 'main' AND a.removed_at IS NULL AND a.released_at IS NULL
			LIMIT 1), '')
		FROM users u WHERE u.id = $2 AND u.org_id = $1`, orgID, userID).Scan(&name, &address)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return address, name, err
}

// LeaverTx is the mailbox's side of deactivating somebody, inside the
// transaction that deactivates them: every app password is revoked (in the
// engine through the outbox), the mailbox becomes a leaver's with mode and
// receiverID (uuid.Nil for nobody), and its addresses stay reserved. An
// empty mode is the default: forward to the receiver when they have a
// mailbox, otherwise keep. Forwarding to somebody without a mailbox is
// refused, so the deactivation rolls back. The answered function (nil
// allowed) runs once that has committed.
func (s *Service) LeaverTx(ctx context.Context, tx pgx.Tx, orgID, actorID, userID uuid.UUID, mode string, receiverID uuid.UUID) (func(context.Context), error) {
	if !s.Installed() {
		return nil, nil
	}
	switch mode {
	case "", LeaverForward, LeaverKeep, LeaverClose:
	default:
		return nil, refuse(SentenceBadLeaverMode)
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		UPDATE mailboxes SET state = 'leaver'
		WHERE org_id = $1 AND user_id = $2 AND kind = 'personal' AND state = 'active'
		RETURNING id`, orgID, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if mode == LeaverClose || receiverID == userID {
		receiverID = uuid.Nil
	}
	if mode == "" || mode == LeaverForward {
		address, name := "", ""
		if receiverID != uuid.Nil {
			if address, name, err = receiverMailbox(ctx, tx, orgID, receiverID); err != nil {
				return nil, err
			}
		}
		switch {
		case address != "":
			mode = LeaverForward
		case mode == LeaverForward:
			if name == "" {
				name = "Nobody"
			}
			return nil, refuse(SentenceNoForwardTo(name))
		default:
			mode = LeaverKeep
		}
	}
	var receiver *uuid.UUID
	if receiverID != uuid.Nil {
		r := receiverID
		receiver = &r
	}
	var until *time.Time
	if mode == LeaverForward {
		u := s.Now().UTC().AddDate(0, 0, LeaverForwardDays)
		until = &u
	}
	if _, err := tx.Exec(ctx, `
		UPDATE mailboxes SET leaver_mode = $2, leaver_receiver = $3, leaver_forward_until = $4 WHERE id = $1`,
		id, mode, receiver, until); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE mail_app_passwords SET revoked_at = NOW() WHERE mailbox_id = $1 AND revoked_at IS NULL`, id); err != nil {
		return nil, err
	}
	if err := mailsetup.Enqueue(ctx, tx, orgID, jobRevokeAll, &id, map[string]any{"mailboxId": id}); err != nil {
		return nil, err
	}
	if err := mailsetup.Enqueue(ctx, tx, orgID, jobRoles, nil, map[string]any{}); err != nil {
		return nil, err
	}
	if err := mailsetup.Enqueue(ctx, tx, orgID, jobLeaver, &id, map[string]any{"mailboxId": id}); err != nil {
		return nil, err
	}
	if mode == LeaverClose {
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobRetired, nil, map[string]any{}); err != nil {
			return nil, err
		}
	}
	// A leaver is taken off every alias and team address.
	if err := refreshPeopleTx(ctx, tx, orgID); err != nil {
		return nil, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: "mail.mailbox_leaver", ResourceType: "mail", ResourceID: &id,
		New: map[string]string{"user": userID.String()}}); err != nil {
		return nil, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actorID, Action: ActionLeaverMode, ResourceType: "mail", ResourceID: &id,
		New: map[string]any{"mode": mode, "receiverId": receiver, "until": until, "user": userID}}); err != nil {
		return nil, err
	}
	return func(ctx context.Context) { s.runSoon(ctx) }, nil
}

// SweepLeavers ends every forward whose 30 days are over by the service's
// clock: the mode becomes keep, read-only for the same receiver, recorded as
// mail.leaver_mode with no actor, and the engine is told to remove the
// forward and the automatic reply.
func (s *Service) SweepLeavers(ctx context.Context) error {
	if !s.Installed() {
		return nil
	}
	n := 0
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE mailboxes SET leaver_mode = 'keep', leaver_forward_until = NULL
			WHERE state = 'leaver' AND leaver_mode = 'forward' AND leaver_forward_until <= $1
			RETURNING id, org_id, leaver_receiver`, s.Now().UTC())
		if err != nil {
			return err
		}
		type swept struct {
			id, org  uuid.UUID
			receiver *uuid.UUID
		}
		var list []swept
		for rows.Next() {
			var w swept
			if err := rows.Scan(&w.id, &w.org, &w.receiver); err != nil {
				rows.Close()
				return err
			}
			list = append(list, w)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, w := range list {
			id := w.id
			if err := mailsetup.Enqueue(ctx, tx, w.org, jobLeaver, &id, map[string]any{"mailboxId": id}); err != nil {
				return err
			}
			if err := audit.Write(ctx, tx, audit.Entry{OrgID: w.org, Action: ActionLeaverMode, ResourceType: "mail", ResourceID: &id,
				New: map[string]any{"mode": LeaverKeep, "receiverId": w.receiver, "after": fmt.Sprintf("%d days of forwarding", LeaverForwardDays)}}); err != nil {
				return err
			}
		}
		n = len(list)
		return nil
	})
	if err != nil {
		return err
	}
	if n > 0 {
		s.runSoon(ctx)
	}
	return nil
}

// applyLeaver brings a leaver's account to its mode: the forward and its
// automatic reply while forwarding, nothing of the kind otherwise; never an
// out-of-office of their own; never their old per-person limit, since what
// it stores counts against nobody.
func (s *Service) applyLeaver(ctx context.Context, tx pgx.Tx, engine *mailhost.Client, mailboxID uuid.UUID) error {
	var (
		orgID                  uuid.UUID
		state                  string
		engineID, mode         *string
		until                  *time.Time
		leaver, orgName        string
		receiverID             *uuid.UUID
		receiverAddr, rcptName string
	)
	err := tx.QueryRow(ctx, `
		SELECT mb.org_id, mb.state, mb.engine_id, mb.leaver_mode, mb.leaver_forward_until,
		       COALESCE(NULLIF(u.name, ''), mb.name), COALESCE(o.name, ''), mb.leaver_receiver
		FROM mailboxes mb
		LEFT JOIN users u ON u.id = mb.user_id
		JOIN organizations o ON o.id = mb.org_id
		WHERE mb.id = $1`, mailboxID).Scan(&orgID, &state, &engineID, &mode, &until, &leaver, &orgName, &receiverID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if state != "leaver" || engineID == nil {
		return nil
	}
	if receiverID != nil {
		if receiverAddr, rcptName, err = receiverMailbox(ctx, tx, orgID, *receiverID); err != nil {
			return err
		}
	}
	notFound := func(err error) error {
		if errors.Is(err, mailhost.ErrNotFound) {
			return nil
		}
		return err
	}
	if err := notFound(engine.SetDiskQuota(ctx, *engineID, nil)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO mail_usage (mailbox_id, org_id, engine_quota_bytes, engine_quota_known) VALUES ($1, $2, NULL, TRUE)
		ON CONFLICT (mailbox_id) DO UPDATE SET engine_quota_bytes = NULL, engine_quota_known = TRUE`, mailboxID, orgID); err != nil {
		return err
	}
	if mode != nil && *mode == LeaverForward && until != nil && until.After(s.Now()) && receiverAddr != "" {
		return notFound(engine.SetLeaverForward(ctx, *engineID, &mailhost.LeaverForward{
			To:      receiverAddr,
			Subject: LeaverReplySubject(leaver, orgName),
			Text:    LeaverReply(leaver, orgName, rcptName),
			Days:    LeaverForwardDays,
		}))
	}
	if err := notFound(engine.SetLeaverForward(ctx, *engineID, nil)); err != nil {
		return err
	}
	return notFound(engine.SetVacationWindow(ctx, *engineID, mailhost.Vacation{}))
}

// MailAddresses is the main address of everybody in the organization whose
// own mailbox is active, by person: who has a mailbox to leave, and who has
// one to forward to.
func (s *Service) MailAddresses(ctx context.Context, orgID uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if !s.Installed() {
		return out, nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT mb.user_id, a.address FROM mailboxes mb JOIN mail_addresses a ON a.mailbox_id = mb.id
		WHERE mb.org_id = $1 AND mb.kind = 'personal' AND mb.state = 'active' AND mb.user_id IS NOT NULL
		  AND mb.engine_id IS NOT NULL AND a.kind = 'main' AND a.removed_at IS NULL AND a.released_at IS NULL`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var a string
		if err := rows.Scan(&id, &a); err != nil {
			return nil, err
		}
		out[id] = a
	}
	return out, rows.Err()
}
