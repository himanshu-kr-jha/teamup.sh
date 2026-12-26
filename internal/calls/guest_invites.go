package calls

// People from outside invited to a meeting by email. Inviting somebody turns the
// meeting's guest link on if it is off, and emails them the direct link, with
// the passcode link as a fallback. When the meeting moves or is cancelled they
// are emailed again. With no mail server set up, they are still listed, and the
// organizer sends the invitation themselves.
//
// For an occurrence of a recurring meeting, the invitation is to the series
// (series_guests.go).

import (
	"context"
	"fmt"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mail"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// maxGuestInvites is the most outside addresses one meeting may have.
const maxGuestInvites = 50

// GuestMailer sends the invitations, when the organization has mail set up.
type GuestMailer interface {
	Send(ctx context.Context, orgID uuid.UUID, msg mail.Message) error
	Configured(ctx context.Context, orgID uuid.UUID) bool
}

// SetGuestMailer lets invitations be emailed. baseURL is TeamUp's own address,
// which the links in them start with.
func (s *Service) SetGuestMailer(m GuestMailer, baseURL string) {
	s.guestMail = m
	s.baseURL = strings.TrimRight(baseURL, "/")
}

func (s *Service) guestInvites(ctx context.Context, h guestHome) ([]GuestInvite, error) {
	table, column, key := h.invites()
	rows, err := s.db.Query(ctx, fmt.Sprintf(`SELECT email, emailed_at, COALESCE(response, ''), responded_at FROM %s WHERE %s = $1 ORDER BY created_at, email`, table, column), key)
	if err != nil {
		return nil, fmt.Errorf("read invitations: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (GuestInvite, error) {
		var g GuestInvite
		return g, r.Scan(&g.Email, &g.EmailedAt, &g.Response, &g.RespondedAt)
	})
	if out == nil {
		out = []GuestInvite{}
	}
	return out, err
}

// cleanEmails reads a list of addresses, refusing any that is not one.
func cleanEmails(raw []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, r := range raw {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		addr, err := netmail.ParseAddress(r)
		if err != nil || strings.ContainsAny(addr.Address, " \r\n") || !strings.Contains(addr.Address[strings.LastIndex(addr.Address, "@")+1:], ".") {
			return nil, apperrors.New(apperrors.CodeValidation, fmt.Sprintf("%q is not an email address", r))
		}
		e := strings.ToLower(addr.Address)
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out, nil
}

// guestsOver says whether a meeting is too far over to invite anybody to: a
// recurring one is over only when none of its occurrences is still to come.
func (s *Service) guestsOver(ctx context.Context, call *CallModel) (bool, error) {
	if call.SeriesID == nil {
		return s.guestState(call) == "ended", nil
	}
	next, err := s.seriesOccurrenceFor(ctx, *call.SeriesID)
	if err != nil {
		return false, err
	}
	occ, err := s.GetCall(ctx, call.OrgID, next)
	if err != nil {
		return false, err
	}
	return s.guestState(occ) == "ended", nil
}

// InviteGuests invites people from outside to a meeting by email: the
// organizer or an administrator may. The guest link is turned on, with a
// passcode, if it was off. Everybody named is emailed, again if they were
// invited before, when mail is set up. timeZone is the inviter's, which the
// emails give the time in.
func (s *Service) InviteGuests(ctx context.Context, orgID, callID, userID uuid.UUID, admin bool, emails []string, timeZone string) (*GuestLink, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return nil, err
	}
	if !mayManageGuests(call, userID, admin) {
		if may, _ := s.MayJoin(ctx, orgID, callID, userID); !may {
			return nil, apperrors.ErrNotFound
		}
		return nil, apperrors.New(apperrors.CodeForbidden, "only the organizer can invite guests")
	}
	if over, err := s.guestsOver(ctx, call); err != nil {
		return nil, err
	} else if over {
		return nil, apperrors.New(apperrors.CodeConflict, "this meeting is over")
	}
	list, err := cleanEmails(emails)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, apperrors.New(apperrors.CodeValidation, "give at least one email address")
	}
	if _, err := time.LoadLocation(timeZone); err != nil || timeZone == "" {
		timeZone = "UTC"
	}
	home, err := s.guestHomeOf(ctx, call)
	if err != nil {
		return nil, err
	}
	table, column, key := home.invites()
	var have int
	if err := s.db.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE %s = $1 AND NOT (email = ANY($2))`, table, column), key, list).Scan(&have); err != nil {
		return nil, err
	}
	if have+len(list) > maxGuestInvites {
		return nil, apperrors.New(apperrors.CodeValidation, fmt.Sprintf("a meeting can have at most %d guests invited by email", maxGuestInvites))
	}

	// The link is turned on, with a passcode, if it is not on already.
	link, err := s.GuestLinkFor(ctx, orgID, callID, userID, admin)
	if err != nil {
		return nil, err
	}
	if !link.Enabled {
		code, err := newPasscode()
		if err != nil {
			return nil, err
		}
		if _, err := s.SetGuestLink(ctx, orgID, callID, userID, admin, GuestLinkChange{Enabled: true, Passcode: &code}); err != nil {
			return nil, err
		}
	}
	if _, err := s.db.Exec(ctx, fmt.Sprintf(`
		INSERT INTO %[1]s (%[2]s, email, time_zone, invited_by, created_at)
		SELECT $1, e, $3, $4, NOW() + n * interval '1 microsecond' -- listed in the order given
		FROM UNNEST($2::text[]) WITH ORDINALITY AS t(e, n)
		ON CONFLICT (%[2]s, email) DO UPDATE SET time_zone = EXCLUDED.time_zone`, table, column),
		key, list, timeZone, userID); err != nil {
		return nil, fmt.Errorf("save invitations: %w", err)
	}
	due, err := s.markEmailed(ctx, home, userID, list)
	if err != nil {
		return nil, err
	}
	s.emailGuests(ctx, orgID, home, due, mailInvited, nil)
	return s.GuestLinkFor(ctx, orgID, callID, userID, admin)
}

const (
	// resendAfter is how long an invitation waits before asking again emails it again.
	resendAfter = 10 * time.Minute
	// maxInviteEmailsPerHour is the most invitation emails one person sends in an hour.
	maxInviteEmailsPerHour = 200
)

// markEmailed picks out the invitations that are due an email, in the order
// given, and records that they are getting one. An invitation emailed in the
// last few minutes is not emailed again, and nobody sends more than so many an
// hour: the organization's mail is not a way to send anybody anything.
func (s *Service) markEmailed(ctx context.Context, h guestHome, userID uuid.UUID, list []string) ([]string, error) {
	table, column, key := h.invites()
	rows, err := s.db.Query(ctx, fmt.Sprintf(`
		SELECT email FROM %s
		WHERE %s = $1 AND email = ANY($2)
		  AND (last_emailed_at IS NULL OR last_emailed_at < NOW() - $3::interval)`, table, column),
		key, list, resendAfter.String())
	if err != nil {
		return nil, fmt.Errorf("read invitations: %w", err)
	}
	dueSet := map[string]bool{}
	for rows.Next() {
		var e string
		if err := rows.Scan(&e); err != nil {
			rows.Close()
			return nil, err
		}
		dueSet[e] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var due []string
	for _, e := range list {
		if dueSet[e] {
			due = append(due, e)
		}
	}
	if len(due) == 0 {
		return nil, nil
	}
	var sent int
	if err := s.db.QueryRow(ctx, `
		SELECT (SELECT COUNT(*) FROM call_guest_invites WHERE invited_by = $1 AND last_emailed_at > NOW() - interval '1 hour')
		     + (SELECT COUNT(*) FROM meeting_series_guest_invites WHERE invited_by = $1 AND last_emailed_at > NOW() - interval '1 hour')`,
		userID).Scan(&sent); err != nil {
		return nil, fmt.Errorf("count invitations: %w", err)
	}
	if sent+len(due) > maxInviteEmailsPerHour {
		return nil, apperrors.New(apperrors.CodeRateLimited,
			fmt.Sprintf("you have sent %d invitations in the last hour; try again later", sent))
	}
	if _, err := s.db.Exec(ctx, fmt.Sprintf(`
		UPDATE %s SET last_emailed_at = NOW(), invited_by = $3
		WHERE %s = $1 AND email = ANY($2)`, table, column), key, due, userID); err != nil {
		return nil, fmt.Errorf("record invitations: %w", err)
	}
	return due, nil
}

// RemoveGuestInvite takes somebody off a meeting's email invitations. It does
// not stop the link working for them; a new link does that.
func (s *Service) RemoveGuestInvite(ctx context.Context, orgID, callID, userID uuid.UUID, admin bool, email string) (*GuestLink, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return nil, err
	}
	if !mayManageGuests(call, userID, admin) {
		return nil, apperrors.New(apperrors.CodeForbidden, "only the organizer can change who is invited")
	}
	home, err := s.guestHomeOf(ctx, call)
	if err != nil {
		return nil, err
	}
	table, column, key := home.invites()
	if _, err := s.db.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s = $1 AND email = $2`, table, column),
		key, strings.ToLower(strings.TrimSpace(email))); err != nil {
		return nil, fmt.Errorf("remove invitation: %w", err)
	}
	return s.GuestLinkFor(ctx, orgID, callID, userID, admin)
}

// GuestsMeetingChanged emails everybody invited from outside that a meeting
// moved, was renamed or was cancelled. The calendar calls it. Each email is a
// newer version of the event, so the guest's calendar replaces the one it has
// rather than adding a second. For one occurrence of a recurring meeting it is
// that occurrence alone, by its RECURRENCE-ID, to the series' guests.
func (s *Service) GuestsMeetingChanged(ctx context.Context, orgID, callID uuid.UUID, cancelled bool) {
	kind := mailUpdated
	if cancelled {
		kind = mailCancelled
	}
	var seriesID *uuid.UUID
	var recurrenceID *time.Time
	if err := s.db.QueryRow(ctx, `SELECT series_id, recurrence_id FROM calls WHERE id = $1 AND org_id = $2`, callID, orgID).
		Scan(&seriesID, &recurrenceID); err != nil {
		s.logger.Warn().Err(err).Msg("could not read a meeting to tell its guests")
		return
	}
	if seriesID != nil && recurrenceID != nil {
		s.tellGuests(ctx, orgID, guestHome{callID: callID, seriesID: seriesID}, kind, &occurrenceNews{recurrenceID: *recurrenceID})
		return
	}
	s.tellGuests(ctx, orgID, guestHome{callID: callID}, kind, nil)
}

// emailGuests sends one kind of email to each address, when mail is set up. A
// failure is logged and does not undo anything.
func (s *Service) emailGuests(ctx context.Context, orgID uuid.UUID, h guestHome, emails []string, kind guestMailKind, occ *occurrenceNews) {
	if len(emails) == 0 {
		return
	}
	facts, err := s.meetingFactsFor(ctx, orgID, h.callID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not read a meeting to email its guests")
		return
	}
	// With mailboxes on, the organizer's own address sends it and is the
	// event's ORGANIZER, so the guests' answers come back to their mailbox.
	own := s.organizerAddress(ctx, orgID, facts.organizerID)
	if own != "" {
		facts.organizer.Email = own
	}
	wizard := s.guestMail != nil && s.guestMail.Configured(ctx, orgID)
	if own == "" && !wizard {
		return
	}
	if h.seriesID != nil {
		if facts.series, err = s.seriesFactsFor(ctx, *h.seriesID); err != nil {
			s.logger.Warn().Err(err).Msg("could not read a series to email its guests")
			return
		}
		facts.uidOf = *h.seriesID
	}
	table, column, key := h.invites()
	for _, email := range emails {
		var zone string
		var sequence int
		_ = s.db.QueryRow(ctx, fmt.Sprintf(`SELECT time_zone, ics_sequence FROM %s WHERE %s = $1 AND email = $2`, table, column), key, email).
			Scan(&zone, &sequence)
		msg, ok := s.guestEmail(facts, kind, email, zone, sequence, occ)
		if !ok {
			continue // the link was turned off: nothing to join with
		}
		if err := s.sendGuestEmail(ctx, orgID, facts.organizerID, own, wizard, msg); err != nil {
			s.logger.Warn().Err(err).Msg("could not email a guest")
			continue
		}
		if kind != mailCancelled {
			_, _ = s.db.Exec(ctx, fmt.Sprintf(`UPDATE %s SET emailed_at = $3 WHERE %s = $1 AND email = $2`, table, column), key, email, s.clock())
		}
	}
}
