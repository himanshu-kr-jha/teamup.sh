package leave

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Mail is TeamUp Mail's side of leave, inside the transaction that changes
// the leave; *mailbox.Service satisfies it. Approved leave turns on the
// person's automatic reply, and leave that stops being approved takes it
// away. Each answered function (nil allowed) runs once the change has
// committed, and never when it rolls back, so an engine that is away never
// holds leave back.
type Mail interface {
	// LeaveApprovedTx is told that leave was approved, or that approved leave
	// now has these days. endsOn is nil for leave with no return date.
	LeaveApprovedTx(ctx context.Context, tx pgx.Tx, orgID, userID, leaveID uuid.UUID, startsOn string, endsOn *string) (func(context.Context), error)
	// LeaveEndedTx is told that leave was cancelled, or is no longer approved.
	LeaveEndedTx(ctx context.Context, tx pgx.Tx, orgID, leaveID uuid.UUID) (func(context.Context), error)
}

// SetMail wires TeamUp Mail. Without it leave touches no mail.
func (s *Service) SetMail(m Mail) { s.mail = m }

func (s *Service) mailApproved(ctx context.Context, tx pgx.Tx, orgID, userID, leaveID uuid.UUID, startsOn string, endsOn *string) (func(context.Context), error) {
	if s.mail == nil {
		return nil, nil
	}
	return s.mail.LeaveApprovedTx(ctx, tx, orgID, userID, leaveID, startsOn, endsOn)
}

func (s *Service) mailEnded(ctx context.Context, tx pgx.Tx, orgID, leaveID uuid.UUID) (func(context.Context), error) {
	if s.mail == nil {
		return nil, nil
	}
	return s.mail.LeaveEndedTx(ctx, tx, orgID, leaveID)
}

// afterCommit runs what mail asked to run once the change is committed.
func afterCommit(ctx context.Context, f func(context.Context)) {
	if f != nil {
		f(ctx)
	}
}
