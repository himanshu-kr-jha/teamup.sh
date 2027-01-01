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
// it again. For an occurrence of a recurring meeting it is the series'.
// Hiding it sends every guest already emailed a quiet update naming only the
// organizer and them, so their calendars drop the others; showing it sends
// nothing, and the next email about the meeting names everybody.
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
	// Whether it was hidden before, read in the same statement that changes
	// it, so two people hiding it at once send one update.
	q, key := `UPDATE calls x SET hide_guest_list = $3 FROM calls old WHERE old.id = x.id AND x.id = $1 AND x.org_id = $2
		RETURNING old.hide_guest_list`, call.ID
	if call.SeriesID != nil {
		q, key = `UPDATE meeting_series x SET hide_guest_list = $3 FROM meeting_series old WHERE old.id = x.id AND x.id = $1 AND x.org_id = $2
			RETURNING old.hide_guest_list`, *call.SeriesID
	}
	var was bool
	if err := s.db.QueryRow(ctx, q, key, orgID, hidden).Scan(&was); err != nil {
		return nil, fmt.Errorf("save whether the guest list is hidden: %w", err)
	}
	if hidden && !was {
		s.GuestListMadePrivate(ctx, orgID, callID)
	}
	return s.GuestLinkFor(ctx, orgID, callID, userID, admin)
}

// GuestListMadePrivate sends every guest of the meeting (or of its series)
// already emailed a quiet update: the same event, a newer version, naming
// only the organizer and that guest, so their calendars drop the others. The
// calendar calls it when an edit hid the list and changed nothing else.
func (s *Service) GuestListMadePrivate(ctx context.Context, orgID, callID uuid.UUID) {
	var seriesID *uuid.UUID
	if err := s.db.QueryRow(ctx, `SELECT series_id FROM calls WHERE id = $1 AND org_id = $2`, callID, orgID).Scan(&seriesID); err != nil {
		s.logger.Warn().Err(err).Msg("could not read a meeting to tell its guests the list is private")
		return
	}
	h := guestHome{callID: callID, seriesID: seriesID}
	if seriesID != nil {
		// A series' emails are about the meeting that is next.
		next, err := s.seriesOccurrenceFor(ctx, *seriesID)
		if err != nil {
			s.logger.Warn().Err(err).Msg("could not read a series to tell its guests the list is private")
			return
		}
		h.callID = next
	}
	table, column, key := h.invites()
	rows, err := s.db.Query(ctx, fmt.Sprintf(`
		UPDATE %s SET ics_sequence = ics_sequence + 1
		WHERE %s = $1 AND emailed_at IS NOT NULL RETURNING email, created_at`, table, column), key)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not read a meeting's guests to tell them the list is private")
		return
	}
	s.emailGuests(ctx, orgID, h, inOrder(rows), mailPrivate, nil)
}
