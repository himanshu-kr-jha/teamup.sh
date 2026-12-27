package calls

// Hide guest list (.scratch/mail/spec.md, "Invitations list everyone"): by
// default every guest's invitation names everybody taking part; the
// organizer, or an administrator, can hide the list for one meeting, or for
// a whole recurring one, so that each guest's invitation names only the
// organizer and that guest, and the guest page names nobody invited. The
// organizer and the members still see every guest in TeamUp.

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// guestListHidden says whether the home's guest list is hidden: the
// meeting's choice, or its series'.
func (s *Service) guestListHidden(ctx context.Context, h guestHome) (bool, error) {
	q, key := `SELECT hide_guest_list FROM calls WHERE id = $1`, h.callID
	if h.seriesID != nil {
		q, key = `SELECT hide_guest_list FROM meeting_series WHERE id = $1`, *h.seriesID
	}
	var hidden bool
	if err := s.db.QueryRow(ctx, q, key).Scan(&hidden); err != nil {
		return false, fmt.Errorf("read whether the guest list is hidden: %w", err)
	}
	return hidden, nil
}

// SetGuestListHidden hides a meeting's guest list from its guests, or shows
// it again. For an occurrence of a recurring meeting it is the series'. The
// invitations already sent are not sent again: the next one that goes, an
// invitation, a change or a cancellation, follows the choice.
func (s *Service) SetGuestListHidden(ctx context.Context, orgID, callID, userID uuid.UUID, admin, hidden bool) (*GuestLink, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return nil, err
	}
	if !mayManageGuests(call, userID, admin) {
		if may, _ := s.MayJoin(ctx, orgID, callID, userID); !may {
			return nil, apperrors.ErrNotFound
		}
		return nil, apperrors.New(apperrors.CodeForbidden, "only the organizer can change who guests see")
	}
	q, key := `UPDATE calls SET hide_guest_list = $3 WHERE id = $1 AND org_id = $2`, call.ID
	if call.SeriesID != nil {
		q, key = `UPDATE meeting_series SET hide_guest_list = $3 WHERE id = $1 AND org_id = $2`, *call.SeriesID
	}
	if _, err := s.db.Exec(ctx, q, key, orgID, hidden); err != nil {
		return nil, fmt.Errorf("save whether the guest list is hidden: %w", err)
	}
	return s.GuestLinkFor(ctx, orgID, callID, userID, admin)
}
