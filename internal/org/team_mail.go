package org

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TeamMail is TeamUp Mail's side of a team changing, inside the transaction
// that changes it; *mailbox.Service satisfies it. A team's address delivers to
// its direct members and its manager, so it is told whenever either changes.
// Each answered function (nil allowed) runs once the change has committed,
// and never when it rolls back.
type TeamMail interface {
	// TeamChangedTx is told that a team's members or manager changed.
	TeamChangedTx(ctx context.Context, tx pgx.Tx, orgID, teamID uuid.UUID) (func(context.Context), error)
	// TeamDeletedTx is told that a team is being deleted: its addresses stop
	// delivering and stay reserved.
	TeamDeletedTx(ctx context.Context, tx pgx.Tx, orgID, teamID uuid.UUID) (func(context.Context), error)
}

// SetTeamMail wires TeamUp Mail. Without it a team's change touches no mail.
func (s *Service) SetTeamMail(m TeamMail) { s.teamMail = m }

// teamChanged tells mail, inside tx, that a team's members or manager
// changed; the answered function runs after the commit.
func (s *Service) teamChanged(ctx context.Context, tx pgx.Tx, orgID, teamID uuid.UUID) (func(context.Context), error) {
	if s.teamMail == nil {
		return nil, nil
	}
	return s.teamMail.TeamChangedTx(ctx, tx, orgID, teamID)
}
