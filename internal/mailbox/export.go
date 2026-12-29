package mailbox

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PurposeExport is taking a mailbox's mail out as files (stage 10): the
// person's own active personal mailbox for "Download my mail". The
// administrator's export of other mailboxes is slice 10f and is added to
// this purpose there.
const PurposeExport Purpose = "export"

// OpenForExport opens mailboxID of the organization for PurposeExport by
// callerID: only an active personal mailbox that is the caller's own and has
// an account in the engine. Anything else, a leaver's mailbox included, is
// not found.
func (s *Service) OpenForExport(ctx context.Context, orgID, callerID, mailboxID uuid.UUID) (*Opened, error) {
	var o Opened
	var engineID *string
	err := s.db.QueryRow(ctx, `SELECT `+openedColumns+` FROM mailboxes mb
		WHERE mb.id = $1 AND mb.org_id = $2 AND mb.user_id = $3 AND mb.kind = 'personal' AND mb.state = 'active'`,
		mailboxID, orgID, callerID).Scan(&o.ID, &o.OrgID, &o.Kind, &o.Name, &engineID, &o.Address)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errMailboxNotFound
	}
	if err != nil {
		return nil, err
	}
	if engineID == nil {
		return nil, errMailboxNotFound
	}
	o.EngineID = *engineID
	return &o, nil
}
