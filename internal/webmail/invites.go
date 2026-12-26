package webmail

// Calendar invitations by mail (spec section 7, stage 7).
//
// Invitations from outside: when the engine says it took a message (the
// stage 3 delivery event) for a person's own mailbox and the message has a
// text/calendar part, a REQUEST puts the event on their calendar
// (mail_calendar_invites, which the calendar reads as items with source
// "mail"), a later REQUEST with a higher SEQUENCE moves it, a lower one
// changes nothing, and a CANCEL takes it off. Accept, Maybe and Decline send
// the iMIP REPLY from the person's own address through the engine, as any
// message of theirs goes, and record the answer.
//
// Answers from outside guests: a REPLY that arrives in the mailbox of the
// organizer of a TeamUp meeting is handed to the calls service, which
// records it on the guest's row when the UID is one TeamUp gave that
// organizer's meeting and the address is one invited to it.
//
// What is trusted: only the recipient's own mailbox's invitations are put
// on their calendar; a shared inbox's never are (an invitation to orders@
// is nobody's meeting), and spam, a message in Junk or Trash, and a message
// whose DMARC check failed are never read for one. A change or a CANCEL is
// taken only from the organizer the invitation first named. A REPLY counts
// only when the address it came from is the attendee it answers for, and
// when its ORGANIZER is the mailbox's own address.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Sentences the screens and the tests share.
const (
	SentenceInviteNotFound = "That invitation was not found."
	SentenceInviteCanceled = "This event was cancelled, so there is nothing to answer."
	SentenceBadResponse    = "Answer accepted, tentative or declined."
)

var errInviteNotFound = apperrors.New(apperrors.CodeNotFound, SentenceInviteNotFound)

// maxCalendarBytes is the largest calendar part read; an invitation is a
// few kilobytes.
const maxCalendarBytes = 1 << 20

// GuestReplies records a guest's answer to a TeamUp meeting, arrived by
// mail in its organizer's mailbox. An interface so this package does not
// depend on calls; *calls.Service satisfies it.
type GuestReplies interface {
	GuestReplied(ctx context.Context, orgID, organizer uuid.UUID, uid, guest, response string) (bool, error)
}

// SetGuestReplies wires guests' answers to TeamUp meetings.
func (s *Service) SetGuestReplies(g GuestReplies) { s.guestReplies = g }

// Settle waits for the engine's events being handled; for tests in other
// packages.
func (s *Service) Settle() { s.pending.Wait() }

// InviteCard is an invitation as a message shows it.
type InviteCard struct {
	// ID is the invitation on the reader's calendar, which the answer route
	// and the calendar item's inviteId name; nil when it is on nobody's (a
	// shared inbox's, a guest's REPLY).
	ID *uuid.UUID `json:"id,omitempty"`
	// Method is REQUEST, CANCEL or REPLY.
	Method string `json:"method"`
	Title  string `json:"title"`
	// Start and End are instants (RFC 3339), or dates (YYYY-MM-DD) for an
	// event of whole days, whose end is the day after its last.
	Start    string `json:"start"`
	End      string `json:"end"`
	AllDay   bool   `json:"allDay"`
	TimeZone string `json:"timeZone"`
	Location string `json:"location,omitempty"`
	Link     string `json:"link,omitempty"`
	// Repeats says the event repeats (it has an RRULE).
	Repeats   bool   `json:"repeats"`
	Organizer Person `json:"organizer"`
	// State is invited, accepted, tentative, declined or cancelled; on a
	// REPLY, what the guest answered.
	State string `json:"state"`
	// Updated says a newer version of the invitation came since this one.
	Updated bool `json:"updated"`
	// CanAnswer says Accept, Maybe and Decline may be pressed.
	CanAnswer bool `json:"canAnswer"`
}

// inviteRow is an invitation as kept.
type inviteRow struct {
	id, org, user, mailbox uuid.UUID
	uid                    string
	sequence               int
	organizer, orgName     string
	attendee               string
	title, location, desc  string
	start, end             time.Time
	allDay                 bool
	zone, rrule            string
	cancelled              bool
	response               string
}

const inviteColumns = `id, org_id, user_id, mailbox_id, ical_uid, sequence, organizer, organizer_name, attendee,
	title, location, description, starts_at, ends_at, all_day, time_zone, rrule, cancelled_at IS NOT NULL, COALESCE(response, '')`

func scanInvite(row pgx.Row) (*inviteRow, error) {
	var r inviteRow
	err := row.Scan(&r.id, &r.org, &r.user, &r.mailbox, &r.uid, &r.sequence, &r.organizer, &r.orgName, &r.attendee,
		&r.title, &r.location, &r.desc, &r.start, &r.end, &r.allDay, &r.zone, &r.rrule, &r.cancelled, &r.response)
	return &r, err
}

// stateOf is an invitation's state word for the card.
func (r *inviteRow) stateOf() string {
	switch {
	case r.cancelled:
		return "cancelled"
	case r.response == "":
		return "invited"
	}
	return r.response
}

// ── arriving ────────────────────────────────────────────────────────────

// calendarPart is the message's calendar: its text/calendar part, else an
// .ics attachment.
func calendarPart(e *mailhost.Email) *mailhost.BodyPart {
	parts := append(append([]mailhost.BodyPart{}, e.Attachments...), e.TextBody...)
	for i := range parts {
		if strings.EqualFold(strings.TrimSpace(parts[i].Type), "text/calendar") {
			return &parts[i]
		}
	}
	for i := range parts {
		t := strings.ToLower(strings.TrimSpace(parts[i].Type))
		if t == "application/ics" || strings.HasSuffix(strings.ToLower(parts[i].Name), ".ics") {
			return &parts[i]
		}
	}
	return nil
}

// readCalendar reads a message's calendar part from the engine.
func (s *Service) readCalendar(ctx context.Context, accountID string, part *mailhost.BodyPart) (*Invitation, error) {
	blob, err := s.engine.Download(ctx, accountID, part.BlobID, "invite.ics", "text/calendar")
	if err != nil {
		return nil, err
	}
	defer func() { _ = blob.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(blob.Body, maxCalendarBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", mailhost.ErrUnavailable, err)
	}
	if len(raw) > maxCalendarBytes {
		return nil, errors.New("webmail: the calendar part is too large")
	}
	return ReadInvitation(raw)
}

// dmarcFailed says the engine found the message's From forged: its top
// Authentication-Results header says dmarc=fail.
func dmarcFailed(e *mailhost.Email) bool {
	if len(e.AuthResults) == 0 {
		return false
	}
	for _, clause := range strings.Split(strings.ToLower(e.AuthResults[0]), ";") {
		if f := strings.Fields(clause); len(f) > 0 && f[0] == "dmarc=fail" {
			return true
		}
	}
	return false
}

// invitationArrived reads a message the engine just took for d for an
// invitation, and acts on it.
func (s *Service) invitationArrived(ctx context.Context, d *mailbox.Delivered, messageID string) {
	// An invitation to a shared inbox is nobody's meeting; a REPLY is to a
	// person, the organizer.
	if d.Kind != mailbox.KindPersonal || len(d.Readers) != 1 {
		return
	}
	head, err := s.findArrival(ctx, d.EngineID, messageID)
	if err != nil || head == nil {
		if err != nil {
			s.logger.Warn().Err(err).Msg("mail: could not read new mail for an invitation")
		}
		return
	}
	bodies, err := s.engine.EmailBodies(ctx, d.EngineID, []string{head.ID})
	if err != nil || len(bodies) == 0 {
		return
	}
	e := &bodies[0]
	part := calendarPart(e)
	if part == nil || dmarcFailed(e) {
		return
	}
	byRole, err := s.folders(ctx, d.EngineID)
	if err != nil {
		return
	}
	for _, role := range []string{"junk", "trash"} {
		if f, ok := byRole[role]; ok && e.MailboxIDs[f.ID] {
			return
		}
	}
	inv, err := s.readCalendar(ctx, d.EngineID, part)
	if err != nil {
		s.logger.Info().Err(err).Msg("mail: a calendar part could not be read")
		return
	}
	user := d.Readers[0]
	addresses, err := s.boxAddresses(ctx, d.ID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not read a mailbox's addresses")
		return
	}
	switch inv.Method {
	case MethodRequest, "":
		err = s.takeRequest(ctx, d, user, addresses, inv)
	case MethodCancel:
		err = s.takeCancel(ctx, user, inv)
	case MethodReply:
		err = s.takeReply(ctx, d, user, addresses, e, inv)
	}
	if err != nil {
		s.logger.Warn().Err(err).Str("method", inv.Method).Msg("mail: could not act on an invitation")
	}
}

// boxAddresses is every address a mailbox receives at and sends as.
func (s *Service) boxAddresses(ctx context.Context, mailboxID uuid.UUID) ([]string, error) {
	rows, err := s.db.Query(ctx, `
		SELECT lower(address) FROM mail_addresses
		WHERE mailbox_id = $1 AND kind IN ('main', 'old', 'alias') AND removed_at IS NULL AND released_at IS NULL
		ORDER BY kind = 'main' DESC, created_at`, mailboxID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func isOneOf(address string, list []string) bool {
	for _, a := range list {
		if strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(address)) {
			return true
		}
	}
	return false
}

// takeRequest puts a REQUEST on the person's calendar, or moves the one
// there: a lower SEQUENCE than the kept one, a REQUEST from another
// organizer, and one of the person's own (they organize it) change nothing.
func (s *Service) takeRequest(ctx context.Context, d *mailbox.Delivered, user uuid.UUID, addresses []string, inv *Invitation) error {
	if inv.RecurrenceID != nil || inv.Start.IsZero() || inv.Organizer.Address == "" || isOneOf(inv.Organizer.Address, addresses) {
		// One occurrence moved on its own is not shown in v1; a REQUEST with
		// no time or no organizer is nothing to answer.
		return nil
	}
	attendee := addresses[0]
	if me, ok := inv.Attendee(addresses); ok {
		attendee = me.Address
	}
	start, end, zone, err := s.placed(ctx, user, inv)
	if err != nil {
		return err
	}
	existing, err := scanInvite(s.db.QueryRow(ctx, `SELECT `+inviteColumns+` FROM mail_calendar_invites WHERE user_id = $1 AND ical_uid = $2`, user, inv.UID))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		_, err = s.db.Exec(ctx, `
			INSERT INTO mail_calendar_invites (org_id, user_id, mailbox_id, ical_uid, sequence, organizer, organizer_name, attendee,
			                                   title, location, description, starts_at, ends_at, all_day, time_zone, rrule, exdates)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
			ON CONFLICT (user_id, ical_uid) DO NOTHING`,
			d.OrgID, user, d.ID, inv.UID, inv.Sequence, inv.Organizer.Address, OneLine(inv.Organizer.Name), attendee,
			OneLine(inv.Title), OneLine(inv.Location), inv.Description, start, end, inv.AllDay, zone, inv.RRule, exdates(inv.ExDates))
		return err
	case err != nil:
		return err
	}
	if !strings.EqualFold(existing.organizer, inv.Organizer.Address) || inv.Sequence < existing.sequence ||
		(existing.cancelled && inv.Sequence <= existing.sequence) {
		return nil
	}
	// A new time asks again: the answer given was to the old one.
	moved := !existing.start.Equal(start) || !existing.end.Equal(end)
	_, err = s.db.Exec(ctx, `
		UPDATE mail_calendar_invites SET sequence = $2, organizer_name = $3, attendee = $4, title = $5, location = $6, description = $7,
		       starts_at = $8, ends_at = $9, all_day = $10, time_zone = $11, rrule = $12, exdates = $13, cancelled_at = NULL,
		       response = CASE WHEN $14 THEN NULL ELSE response END,
		       responded_at = CASE WHEN $14 THEN NULL ELSE responded_at END, updated_at = NOW()
		WHERE id = $1`,
		existing.id, inv.Sequence, OneLine(inv.Organizer.Name), attendee, OneLine(inv.Title), OneLine(inv.Location), inv.Description,
		start, end, inv.AllDay, zone, inv.RRule, exdates(inv.ExDates), moved && inv.Sequence > existing.sequence)
	return err
}

func exdates(list []time.Time) []time.Time {
	if list == nil {
		return []time.Time{}
	}
	return list
}

// placed is when an invitation is, as kept: an event of whole days from
// midnight on the person's own clock (their days, not UTC's), anything
// else as the invitation says, with the zone it repeats in.
func (s *Service) placed(ctx context.Context, user uuid.UUID, inv *Invitation) (time.Time, time.Time, string, error) {
	zone := "UTC"
	if inv.Zone != nil {
		if _, err := time.LoadLocation(inv.Zone.String()); err == nil {
			zone = inv.Zone.String()
		}
	}
	if !inv.AllDay {
		return inv.Start, inv.End, zone, nil
	}
	loc := time.UTC
	var tz *string
	if err := s.db.QueryRow(ctx, `SELECT timezone FROM users WHERE id = $1`, user).Scan(&tz); err != nil {
		return time.Time{}, time.Time{}, "", err
	}
	if tz != nil && *tz != "" {
		if l, err := time.LoadLocation(*tz); err == nil {
			loc = l
		}
	}
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc) }
	start, end := day(inv.Start), day(inv.End)
	if !end.After(start) {
		end = start.AddDate(0, 0, 1)
	}
	return start, end, loc.String(), nil
}

// takeCancel takes an invitation off the calendar, when its organizer sent
// the CANCEL and it is not older than what is kept; a CANCEL of one
// occurrence takes that occurrence alone.
func (s *Service) takeCancel(ctx context.Context, user uuid.UUID, inv *Invitation) error {
	existing, err := scanInvite(s.db.QueryRow(ctx, `SELECT `+inviteColumns+` FROM mail_calendar_invites WHERE user_id = $1 AND ical_uid = $2`, user, inv.UID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.EqualFold(existing.organizer, inv.Organizer.Address) || inv.Sequence < existing.sequence {
		return nil
	}
	if inv.RecurrenceID != nil {
		_, err = s.db.Exec(ctx, `UPDATE mail_calendar_invites SET exdates = array_append(exdates, $2), updated_at = NOW() WHERE id = $1`,
			existing.id, *inv.RecurrenceID)
		return err
	}
	_, err = s.db.Exec(ctx, `UPDATE mail_calendar_invites SET cancelled_at = NOW(), sequence = $2, updated_at = NOW() WHERE id = $1`,
		existing.id, inv.Sequence)
	return err
}

// takeReply hands a guest's answer, arrived in the organizer's own mailbox,
// to the calls service.
func (s *Service) takeReply(ctx context.Context, d *mailbox.Delivered, user uuid.UUID, addresses []string, e *mailhost.Email, inv *Invitation) error {
	if s.guestReplies == nil || len(e.From) == 0 || !isOneOf(inv.Organizer.Address, addresses) {
		return nil
	}
	from := strings.ToLower(strings.TrimSpace(e.From[0].Email))
	for _, a := range inv.Attendees {
		if a.Address != from {
			continue
		}
		response := ResponseOf(a.Status)
		if response == "" {
			return nil
		}
		_, err := s.guestReplies.GuestReplied(ctx, d.OrgID, user, inv.UID, from, response)
		return err
	}
	return nil
}

// ── reading ─────────────────────────────────────────────────────────────

// inviteCard is the invitation a message carries, as the reader sees it;
// nil when it carries none or it cannot be read.
func (s *Service) inviteCard(ctx context.Context, opened *mailbox.Opened, userID uuid.UUID, e *mailhost.Email) *InviteCard {
	part := calendarPart(e)
	if part == nil {
		return nil
	}
	inv, err := s.readCalendar(ctx, opened.EngineID, part)
	if err != nil {
		return nil
	}
	card := &InviteCard{
		Method: inv.Method, Title: inv.Title, AllDay: inv.AllDay, Location: inv.Location,
		Link: firstWebLink(inv.Location, inv.Description), Repeats: inv.RRule != "",
		Organizer: Person{Name: inv.Organizer.Name, Address: inv.Organizer.Address}, State: "invited",
	}
	if card.Method == "" {
		card.Method = MethodRequest
	}
	if inv.Zone != nil && inv.Zone != time.UTC {
		if _, err := time.LoadLocation(inv.Zone.String()); err == nil {
			card.TimeZone = inv.Zone.String()
		}
	}
	card.Start, card.End = cardTimes(inv.Start, inv.End, inv.AllDay)
	switch card.Method {
	case MethodCancel:
		card.State = "cancelled"
	case MethodReply:
		card.State = ""
		if len(inv.Attendees) > 0 {
			card.State = ResponseOf(inv.Attendees[0].Status)
		}
		return card
	}
	if opened.Kind != mailbox.KindPersonal {
		return card
	}
	r, err := scanInvite(s.db.QueryRow(ctx, `SELECT `+inviteColumns+` FROM mail_calendar_invites WHERE user_id = $1 AND ical_uid = $2 AND mailbox_id = $3`,
		userID, inv.UID, opened.ID))
	if err != nil {
		return card
	}
	id := r.id
	card.ID = &id
	card.Updated = inv.Sequence < r.sequence
	if card.Method == MethodRequest {
		card.State = r.stateOf()
		card.CanAnswer = !r.cancelled
	}
	if card.Updated || card.Method == MethodCancel {
		// The card shows the invitation as it now is.
		card.Title, card.Location = r.title, r.location
		card.Start, card.End = cardTimes(r.start, r.end, r.allDay)
		card.AllDay = r.allDay
		card.State = r.stateOf()
	}
	return card
}

func cardTimes(start, end time.Time, allDay bool) (string, string) {
	if allDay {
		return start.Format("2006-01-02"), end.Format("2006-01-02")
	}
	return start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339)
}

// firstWebLink is the first http or https address in the texts.
func firstWebLink(texts ...string) string {
	for _, t := range texts {
		for _, f := range strings.Fields(t) {
			f = strings.TrimRight(f, ".,;)>\"")
			f = strings.TrimLeft(f, "(<\"")
			if strings.HasPrefix(f, "https://") || strings.HasPrefix(f, "http://") {
				return f
			}
		}
	}
	return ""
}

// ── answering ───────────────────────────────────────────────────────────

// Invite is one of the caller's invitations, as its card shows it.
func (s *Service) Invite(ctx context.Context, orgID, userID, id uuid.UUID) (*InviteCard, error) {
	r, err := s.ownInvite(ctx, orgID, userID, id)
	if err != nil {
		return nil, err
	}
	return r.card(), nil
}

func (s *Service) ownInvite(ctx context.Context, orgID, userID, id uuid.UUID) (*inviteRow, error) {
	r, err := scanInvite(s.db.QueryRow(ctx, `SELECT `+inviteColumns+` FROM mail_calendar_invites WHERE id = $1 AND org_id = $2 AND user_id = $3`, id, orgID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errInviteNotFound
	}
	return r, err
}

func (r *inviteRow) card() *InviteCard {
	id := r.id
	c := &InviteCard{
		ID: &id, Method: MethodRequest, Title: r.title, AllDay: r.allDay, Location: r.location,
		Link: firstWebLink(r.location, r.desc), Repeats: r.rrule != "",
		Organizer: Person{Name: r.orgName, Address: r.organizer}, State: r.stateOf(), CanAnswer: !r.cancelled,
	}
	if r.zone != "UTC" {
		c.TimeZone = r.zone
	}
	c.Start, c.End = cardTimes(r.start, r.end, r.allDay)
	return c
}

// replySubjects are the subjects of the REPLY, as calendars write them.
var replySubjects = map[string]string{
	ResponseAccepted:  "Accepted: ",
	ResponseTentative: "Tentative: ",
	ResponseDeclined:  "Declined: ",
}

var replyWords = map[string]string{
	ResponseAccepted:  "has accepted this invitation",
	ResponseTentative: "might attend (tentatively accepted)",
	ResponseDeclined:  "has declined this invitation",
}

// Answer answers one of the caller's invitations: the REPLY goes to its
// organizer from the address it was sent to (or the mailbox's main
// address), as a message of theirs, counted under the daily cap like any
// other, and the answer is recorded once the engine took it.
func (s *Service) Answer(ctx context.Context, orgID, userID, id uuid.UUID, response string) (*InviteCard, error) {
	partstat := Partstat(response)
	if partstat == "" {
		return nil, apperrors.New(apperrors.CodeValidation, SentenceBadResponse)
	}
	r, err := s.ownInvite(ctx, orgID, userID, id)
	if err != nil {
		return nil, err
	}
	if r.cancelled {
		return nil, apperrors.New(apperrors.CodeConflict, SentenceInviteCanceled)
	}
	w, err := s.writer(ctx, orgID, userID, r.mailbox)
	if err != nil {
		if apperrors.IsCode(err, apperrors.CodeNotFound) {
			return nil, errInviteNotFound
		}
		return nil, err
	}
	from := w.mainAddr
	if isOneOf(r.attendee, w.addresses) {
		from = strings.ToLower(r.attendee)
	}
	inv := &Invitation{UID: r.uid, Sequence: r.sequence, Organizer: Party{Name: r.orgName, Address: r.organizer},
		Title: r.title, Start: r.start, End: r.end, AllDay: r.allDay}
	now := s.Now().UTC()
	ics, err := WriteReply(inv, Party{Name: w.name, Address: from}, partstat, now)
	if err != nil {
		return nil, err
	}
	title := r.title
	if strings.TrimSpace(title) == "" {
		title = "(no title)"
	}
	msg := mail.Message{
		To:       r.organizer,
		Subject:  replySubjects[response] + title,
		Body:     w.name + " " + replyWords[response] + ".\n",
		FromName: w.name,
		Calendar: &mail.Calendar{Method: MethodReply, ICS: ics},
	}
	if err := s.sendRaw(ctx, w, userID, from, msg); err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(ctx, `UPDATE mail_calendar_invites SET response = $2, responded_at = $3, updated_at = NOW() WHERE id = $1`,
		r.id, response, now); err != nil {
		return nil, fmt.Errorf("webmail: record the answer: %w", err)
	}
	r.response = response
	return r.card(), nil
}

// sendRaw sends a message TeamUp shapes itself (an invitation, a REPLY)
// from one of the mailbox's addresses, as the stage 4 send path sends a
// draft: through the address's identity, so the engine signs it with the
// domain's key; under the daily cap, its place given back only when the
// engine definitely refused; and kept in Sent.
func (s *Service) sendRaw(ctx context.Context, w *author, userID uuid.UUID, from string, msg mail.Message) error {
	if err := w.folders(ctx, s); err != nil {
		return err
	}
	identity, err := s.engine.IdentityFor(ctx, w.opened.EngineID, from)
	if err != nil {
		if errors.Is(err, mailhost.ErrNotFound) {
			return apperrors.New(apperrors.CodeForbidden, "You cannot send from "+from+" just now. Try again in a minute.")
		}
		return engineErr(err, errMessageNotFound)
	}
	now := s.Now().UTC()
	place, err := s.takePlace(ctx, w, userID, now)
	if err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	giveBack := func() {
		if _, err := s.db.Exec(ctx, `DELETE FROM mail_sends WHERE ctid = $1::tid AND mailbox_id = $2`, place, w.opened.ID); err != nil {
			s.logger.Warn().Err(err).Msg("mail: could not give back a place under the cap after a refused send")
		}
	}
	raw := mail.Compose(from, msg)
	up, err := s.engine.Upload(ctx, w.opened.EngineID, strings.NewReader(raw), "message/rfc822")
	if err != nil {
		giveBack()
		return engineErr(err, errMessageNotFound)
	}
	made, err := s.engine.ImportEmail(ctx, w.opened.EngineID, up.BlobID, []string{w.byRole["sent"].ID}, []string{"$seen"})
	if err != nil {
		giveBack()
		return engineErr(err, errMessageNotFound)
	}
	if _, err := s.engine.Submit(ctx, w.opened.EngineID, identity.ID, made.ID, nil); err != nil {
		var me *mailhost.MethodError
		if errors.As(err, &me) || errors.Is(err, mailhost.ErrNotFound) {
			giveBack()
			if derr := s.engine.DestroyEmails(ctx, w.opened.EngineID, []string{made.ID}); derr != nil {
				s.logger.Warn().Err(derr).Msg("mail: could not delete a copy the engine did not send")
			}
		}
		return engineErr(err, errMessageNotFound)
	}
	return nil
}

// ── for calls ───────────────────────────────────────────────────────────

// MailAddress is a member's own main address when their mailbox is open,
// "" when their organization has no mailboxes or they have none; calls
// sends guests' invitations from it.
func (s *Service) MailAddress(ctx context.Context, orgID, userID uuid.UUID) (string, error) {
	if s.engine == nil {
		return "", nil
	}
	o, err := s.ownMailbox(ctx, orgID, userID)
	if err != nil || o == nil {
		return "", err
	}
	return strings.ToLower(o.Address), nil
}

// ownMailbox is the member's own open mailbox, nil when they have none.
func (s *Service) ownMailbox(ctx context.Context, orgID, userID uuid.UUID) (*mailbox.Opened, error) {
	list, err := s.boxes.Openable(ctx, orgID, userID, mailbox.PurposeSend)
	if err != nil {
		return nil, err
	}
	for _, o := range list {
		if o.Kind == mailbox.KindPersonal && o.Address != "" {
			return o, nil
		}
	}
	return nil, nil
}

// SendAs sends a message from a member's own main address, as theirs.
func (s *Service) SendAs(ctx context.Context, orgID, userID uuid.UUID, msg mail.Message) error {
	o, err := s.ownMailbox(ctx, orgID, userID)
	if err != nil {
		return err
	}
	if o == nil {
		return errors.New("webmail: the member has no mailbox to send from")
	}
	w, err := s.writer(ctx, orgID, userID, o.ID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(msg.FromName) == "" {
		msg.FromName = w.name
	}
	return s.sendRaw(ctx, w, userID, strings.ToLower(o.Address), msg)
}
