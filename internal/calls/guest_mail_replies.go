package calls

// Guests' invitations when the organization has TeamUp Mail's mailboxes on
// (.scratch/mail/spec.md section 7): each goes from the organizer's own
// address through the mail engine, with ORGANIZER that address, instead of
// from noreply@ or the setup wizard's mail server; and a guest's iMIP REPLY,
// which arrives in the organizer's mailbox, is recorded on the guest's row.
// Without mailboxes, everything is as before (guest_invites.go).

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mail"
)

// OrganizerMail sends a member's mail from their own address. An interface
// so this package does not depend on the mail screens; *webmail.Service
// satisfies it.
type OrganizerMail interface {
	// MailAddress is the member's own main address when their organization
	// has mailboxes on and theirs is open, and "" otherwise.
	MailAddress(ctx context.Context, orgID, userID uuid.UUID) (string, error)
	// SendAs sends msg from that address as the member.
	SendAs(ctx context.Context, orgID, userID uuid.UUID, msg mail.Message) error
}

// SetOrganizerMail lets invitations go from organizers' own addresses.
func (s *Service) SetOrganizerMail(m OrganizerMail) { s.organizerMail = m }

// organizerAddress is the organizer's own mail address, or "" when the
// invitations go as before.
func (s *Service) organizerAddress(ctx context.Context, orgID, organizer uuid.UUID) string {
	if s.organizerMail == nil || organizer == uuid.Nil {
		return ""
	}
	addr, err := s.organizerMail.MailAddress(ctx, orgID, organizer)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not read an organizer's mail address")
		return ""
	}
	return addr
}

// canEmailGuests says whether a meeting's invitations can be emailed: from
// the organizer's own address, or through the organization's mail server.
func (s *Service) canEmailGuests(ctx context.Context, orgID, organizer uuid.UUID) bool {
	if s.organizerAddress(ctx, orgID, organizer) != "" {
		return true
	}
	return s.guestMail != nil && s.guestMail.Configured(ctx, orgID)
}

// sendGuestEmail sends one guest's email: from the organizer's own address
// when they have one, as the organizer writes it (their name, no "via");
// otherwise, or when the engine definitely did not take it (the organizer's
// daily cap reached, a refusal), as before. When it is not known whether the
// engine sent it (no answer), it is not sent again, so nobody gets it twice.
func (s *Service) sendGuestEmail(ctx context.Context, orgID, organizer uuid.UUID, own string, wizard bool, msg mail.Message) error {
	if own != "" {
		mine := msg
		mine.FromName = strings.TrimSpace(strings.SplitN(msg.FromName, " via ", 2)[0])
		mine.ReplyTo = ""
		err := s.organizerMail.SendAs(ctx, orgID, organizer, mine)
		if err == nil || !wizard || !errors.Is(err, mail.ErrNotSent) {
			return err
		}
		s.logger.Warn().Err(err).Msg("an invitation could not go from the organizer's own address; sending it as before")
	}
	return s.guestMail.Send(ctx, orgID, msg)
}

// GuestReplied records a guest's answer that arrived by mail in organizer's
// mailbox (an iMIP REPLY), and says whether it named one of their meetings.
// uid must be one TeamUp gave a meeting or a series of organizer's in this
// organization (eventUID: "<id>@<TeamUp's host>"), and guest an address
// invited to it; anything else changes nothing. response is accepted,
// declined or tentative.
func (s *Service) GuestReplied(ctx context.Context, orgID, organizer uuid.UUID, uid, guest, response string) (bool, error) {
	switch response {
	case "accepted", "declined", "tentative":
	default:
		return false, nil
	}
	idText, host, ok := strings.Cut(strings.TrimSpace(uid), "@")
	if !ok || !strings.EqualFold(host, s.ownHost()) {
		return false, nil
	}
	id, err := uuid.Parse(idText)
	if err != nil {
		return false, nil
	}
	guest = strings.ToLower(strings.TrimSpace(guest))
	// A series' invitations carry the series' id; a one-off meeting's its own.
	var table, column string
	err = s.db.QueryRow(ctx, `SELECT 'meeting_series_guest_invites', 'series_id' FROM meeting_series WHERE id = $1 AND org_id = $2 AND created_by = $3
		UNION ALL
		SELECT 'call_guest_invites', 'call_id' FROM calls WHERE id = $1 AND org_id = $2 AND created_by = $3 AND series_id IS NULL`,
		id, orgID, organizer).Scan(&table, &column)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find the meeting a reply answers: %w", err)
	}
	// Both names come from the query above, never from the reply.
	tag, err := s.db.Exec(ctx, fmt.Sprintf(`UPDATE %s SET response = $3, responded_at = $4 WHERE %s = $1 AND email = $2`, table, column),
		id, guest, response, s.clock())
	if err != nil {
		return false, fmt.Errorf("record a guest's answer: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// ownHost is the host eventUID puts in every UID.
func (s *Service) ownHost() string {
	if u, err := url.Parse(s.baseURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return "teamup"
}
