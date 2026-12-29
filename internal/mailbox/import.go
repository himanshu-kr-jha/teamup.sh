package mailbox

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// PurposeImport is writing old mail into a mailbox (stage 10): the
// mailbox's own person, or somebody holding mail.manage for any personal
// mailbox of the organization. Never a shared inbox or a leaver's mailbox in
// stage 10.
const PurposeImport Purpose = "import"

// SentenceImportOwnOnly refuses bringing mail into a mailbox that is not a
// person's own: a shared inbox, or a leaver's.
const SentenceImportOwnOnly = "Old mail can be brought only into a person's own mailbox, not a shared inbox or a leaver's mailbox."

// ImportTarget is a mailbox opened for PurposeImport, with the person whose
// mailbox it is.
type ImportTarget struct {
	Opened
	// UserID is the person whose mailbox it is.
	UserID uuid.UUID
}

// OpenForImport opens mailboxID of the organization for writing old mail
// into it: the caller's own personal mailbox, or, when manage (the caller
// holds mail.manage), any active personal mailbox with an account in the
// engine. A shared inbox or a leaver's mailbox the caller could otherwise
// reach answers 403; anything else 404, as a mailbox that does not exist.
func (s *Service) OpenForImport(ctx context.Context, orgID, callerID, mailboxID uuid.UUID, manage bool) (*ImportTarget, error) {
	var t ImportTarget
	var engineID *string
	var userID *uuid.UUID
	var state string
	err := s.db.QueryRow(ctx, `SELECT `+openedColumns+`, mb.user_id, mb.state::text FROM mailboxes mb
		WHERE mb.id = $1 AND mb.org_id = $2`, mailboxID, orgID).
		Scan(&t.ID, &t.OrgID, &t.Kind, &t.Name, &engineID, &t.Address, &userID, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errMailboxNotFound
	}
	if err != nil {
		return nil, err
	}
	own := userID != nil && *userID == callerID
	if t.Kind != KindPersonal || state != "active" {
		// Somebody who could reach it some other way is told why not.
		if manage || own {
			return nil, apperrors.New(apperrors.CodeForbidden, SentenceImportOwnOnly)
		}
		if _, err := s.Open(ctx, orgID, callerID, mailboxID, PurposeRead); err == nil {
			return nil, apperrors.New(apperrors.CodeForbidden, SentenceImportOwnOnly)
		}
		return nil, errMailboxNotFound
	}
	if !own && !manage {
		return nil, errMailboxNotFound
	}
	if engineID == nil || userID == nil {
		return nil, errMailboxNotFound
	}
	t.EngineID, t.UserID = *engineID, *userID
	return &t, nil
}
