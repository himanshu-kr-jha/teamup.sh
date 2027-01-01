package webmail

// Calendar invitations by mail (spec section 7, stage 7).
//
// Invitations from outside: when the engine says it took a message (the
// stage 3 delivery event) for a person's own mailbox and the message has a
// text/calendar part with a METHOD, a REQUEST puts the event on their
// calendar (mail_calendar_invites, which the calendar reads as items with
// source "mail"), a later REQUEST with a higher SEQUENCE moves it, a lower
// one changes nothing, and a CANCEL takes it off. Accept, Maybe and Decline
// send the iMIP REPLY from the person's own address through the engine, as
// any message of theirs goes, and record the answer.
//
// Answers from outside guests: a REPLY that arrives in the mailbox of the
// organizer of a TeamUp meeting is handed to the calls service, which
// records it on the guest's row when the UID is one TeamUp gave that
// organizer's meeting and the address is one invited to it.
//
// What is trusted (owner's decisions, 26 December 2026): only the
// recipient's own mailbox's invitations are put on their calendar; a shared
// inbox's never are, and spam, a message in Junk or Trash, and a message
// whose DMARC check failed are never read for one. A REQUEST or a CANCEL
// counts only when the message's From (or its Sender, for a delegate) is
// the invitation's ORGANIZER and the engine vouches for the sender
// (senderVerified); a first REQUEST that fails that shows its card with a
// warning and goes on nobody's calendar, and a later one changes nothing.
// A REPLY counts only when its sender is vouched for and is the attendee it
// answers for, and its ORGANIZER is the mailbox's own address.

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

// SentenceUnverifiedInvite is the card's warning on an invitation whose
// sender the engine cannot vouch for.
func SentenceUnverifiedInvite(organizer string) string {
	return "We could not check that this invitation is from " + organizer + "."
}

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
	// shared inbox's, a guest's REPLY, one whose sender is not vouched for,
	// one in Spam or Trash).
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
	// Repeats says the event repeats; RepeatsUnsupported that it has a rule
	// TeamUp does not repeat, so only its first time is on the calendar.
	Repeats            bool   `json:"repeats"`
	RepeatsUnsupported bool   `json:"repeatsUnsupported,omitempty"`
	Organizer          Person `json:"organizer"`
	// RepliedBy is, on a REPLY, the guest who answered.
	RepliedBy *Person `json:"repliedBy,omitempty"`
	// State is invited, accepted, tentative, declined or cancelled; on a
	// REPLY, what the guest answered.
	State string `json:"state"`
	// Stale says a newer version of the invitation came since this message;
	// Updated that this message changed an earlier version; AnswerCleared
	// that the change of time cleared the answer given before.
	Stale         bool `json:"stale,omitempty"`
	Updated       bool `json:"updated,omitempty"`
	AnswerCleared bool `json:"answerCleared,omitempty"`
	// Unverified says the engine could not vouch that the invitation is from
	// its organizer; Warning says so in words.
	Unverified bool   `json:"unverified,omitempty"`
	Warning    string `json:"warning,omitempty"`
	// CanAnswer says Accept, Maybe and Decline may be pressed.
	CanAnswer bool `json:"canAnswer"`
}

// inviteRow is an invitation as kept.
type inviteRow struct {
	id, org, user, mailbox  uuid.UUID
	uid                     string
	sequence, firstSequence int
	organizer, orgName      string
	attendee                string
	title, location, desc   string
	start, end              time.Time
	allDay                  bool
	zone, rrule             string
	cancelled               bool
	response                string
	answerCleared           bool
}

const inviteColumns = `id, org_id, user_id, mailbox_id, ical_uid, sequence, first_sequence, organizer, organizer_name, attendee,
	title, location, description, starts_at, ends_at, all_day, time_zone, rrule, cancelled_at IS NOT NULL, COALESCE(response, ''), answer_cleared`

func scanInvite(row pgx.Row) (*inviteRow, error) {
	var r inviteRow
	err := row.Scan(&r.id, &r.org, &r.user, &r.mailbox, &r.uid, &r.sequence, &r.firstSequence, &r.organizer, &r.orgName, &r.attendee,
		&r.title, &r.location, &r.desc, &r.start, &r.end, &r.allDay, &r.zone, &r.rrule, &r.cancelled, &r.response, &r.answerCleared)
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

// fromOrganizer says the message comes from the invitation's organizer:
// its From, or its Sender for a delegate, is the ORGANIZER, and the engine
// vouches for the sender.
func fromOrganizer(e *mailhost.Email, inv *Invitation, host string) bool {
	if inv.Organizer.Address == "" || !senderVerified(e, host) || dmarcFailed(e) {
		return false
	}
	for _, list := range [][]mailhost.MailAddress{e.From, e.Sender} {
		for _, a := range list {
			if strings.EqualFold(strings.TrimSpace(a.Email), inv.Organizer.Address) {
				return true
			}
		}
	}
	return false
}

// untrustedPlace says the message is where no invitation is acted on:
// marked spam, or in Junk or Trash, or its DMARC check failed.
func untrustedPlace(e *mailhost.Email, byRole map[string]mailhost.Folder) bool {
	if dmarcFailed(e) || e.Keywords["$junk"] {
		return true
	}
	for _, role := range []string{"junk", "trash"} {
		if f, ok := byRole[role]; ok && e.MailboxIDs[f.ID] {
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
	s.takeInvitation(ctx, d, head.ID)
}

// takeInvitation reads one message of d for an invitation and acts on it,
// with every check of a fresh arrival: where it is, who vouches for its
// sender, and that its From is the organizer.
func (s *Service) takeInvitation(ctx context.Context, d *mailbox.Delivered, emailID string) {
	bodies, err := s.engine.EmailBodies(ctx, d.EngineID, []string{emailID})
	if err != nil || len(bodies) == 0 {
		return
	}
	e := &bodies[0]
	part := calendarPart(e)
	if part == nil {
		return
	}
	byRole, err := s.folders(ctx, d.EngineID)
	if err != nil || untrustedPlace(e, byRole) {
		return
	}
	inv, err := s.readCalendar(ctx, d.EngineID, part)
	if err != nil {
		s.logger.Info().Err(err).Msg("mail: a calendar part could not be read")
		return
	}
	user := d.Readers[0]
	addresses, err := s.boxAddresses(ctx, d.ID)
	if err != nil || len(addresses) == 0 {
		if err != nil {
			s.logger.Warn().Err(err).Msg("mail: could not read a mailbox's addresses")
		}
		return
	}
	switch inv.Method {
	case MethodRequest:
		if fromOrganizer(e, inv, s.mailHost) {
			err = s.takeRequest(ctx, d, user, addresses, inv)
		}
	case MethodCancel:
		if fromOrganizer(e, inv, s.mailHost) {
			err = s.takeCancel(ctx, user, inv)
		}
	case MethodReply:
		err = s.takeReply(ctx, d, user, addresses, e, inv)
	}
	if err != nil {
		s.logger.Warn().Err(err).Str("method", inv.Method).Msg("mail: could not act on an invitation")
	}
}

// outOfSpam takes in the invitations among messages the mailbox's owner
// just moved out of Spam (found on the first real install, 27 December
// 2026): the engine announced them as spam, so they were never read for
// one, and the owner's Not spam or Move to Inbox is what a fresh arrival
// would have been. Each still passes every check of a fresh arrival. In the
// background, as arrivals are, so a large move answers at once.
func (s *Service) outOfSpam(o *mailbox.Opened, owner uuid.UUID, ids []string) {
	if o.Kind != mailbox.KindPersonal || len(ids) == 0 {
		return
	}
	d := &mailbox.Delivered{Opened: *o, Readers: []uuid.UUID{owner}, Watchers: []uuid.UUID{owner}}
	s.pending.Add(1)
	go func() {
		defer s.pending.Done()
		for _, id := range ids {
			s.takeInvitationSafely(d, id)
		}
	}()
}

// takeInvitationSafely is takeInvitation with its own deadline, a panic in
// it logged rather than taking the server down.
func (s *Service) takeInvitationSafely(d *mailbox.Delivered, emailID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error().Interface("panic", r).Str("email_id", emailID).Msg("mail: reading a message moved out of Spam panicked")
		}
	}()
	s.takeInvitation(ctx, d, emailID)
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

func exdates(list []time.Time) []time.Time {
	if list == nil {
		return []time.Time{}
	}
	if len(list) > maxExDates {
		return list[:maxExDates]
	}
	return list
}

func repeatUntil(inv *Invitation) *time.Time {
	if inv.RRule == "" {
		return &inv.Start
	}
	if inv.RepeatEnd.IsZero() {
		return nil
	}
	t := inv.RepeatEnd
	return &t
}

// takeRequest puts a REQUEST on the person's calendar, or moves the one
// there: a lower SEQUENCE than the kept one, a REQUEST from another
// organizer, and one of the person's own (they organize it) change nothing.
// The row is locked while it is compared and changed, so two deliveries at
// once cannot leave the older version.
func (s *Service) takeRequest(ctx context.Context, d *mailbox.Delivered, user uuid.UUID, addresses []string, inv *Invitation) error {
	// Two first versions at once: the one that loses the insert goes again,
	// as an update of the row the other made.
	for attempt := 0; ; attempt++ {
		again, err := s.takeRequestOnce(ctx, d, user, addresses, inv)
		if !again || attempt == 1 {
			return err
		}
	}
}

func (s *Service) takeRequestOnce(ctx context.Context, d *mailbox.Delivered, user uuid.UUID, addresses []string, inv *Invitation) (bool, error) {
	if inv.RecurrenceID != nil || inv.Start.IsZero() || inv.Organizer.Address == "" || isOneOf(inv.Organizer.Address, addresses) {
		// One occurrence moved on its own is not shown in v1; a REQUEST with
		// no time or no organizer is nothing to answer.
		return false, nil
	}
	attendee := addresses[0]
	if me, ok := inv.Attendee(addresses); ok {
		attendee = me.Address
	}
	zone := "UTC"
	if inv.Zone != nil {
		if _, err := time.LoadLocation(inv.Zone.String()); err == nil {
			zone = inv.Zone.String()
		}
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	existing, err := scanInvite(tx.QueryRow(ctx, `SELECT `+inviteColumns+` FROM mail_calendar_invites WHERE user_id = $1 AND ical_uid = $2 FOR UPDATE`, user, inv.UID))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		tag, err := tx.Exec(ctx, `
			INSERT INTO mail_calendar_invites (org_id, user_id, mailbox_id, ical_uid, sequence, first_sequence, organizer, organizer_name, attendee,
			                                   title, location, description, starts_at, ends_at, all_day, time_zone, rrule, repeat_until, exdates)
			VALUES ($1, $2, $3, $4, $5, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
			ON CONFLICT (user_id, ical_uid) DO NOTHING`,
			d.OrgID, user, d.ID, inv.UID, inv.Sequence, inv.Organizer.Address, OneLine(inv.Organizer.Name), attendee,
			OneLine(inv.Title), OneLine(inv.Location), inv.Description, inv.Start, inv.End, inv.AllDay, zone, inv.RRule,
			repeatUntil(inv), exdates(inv.ExDates))
		if err != nil {
			return false, err
		}
		if tag.RowsAffected() == 0 {
			return true, nil
		}
		return false, tx.Commit(ctx)
	case err != nil:
		return false, err
	}
	if !strings.EqualFold(existing.organizer, inv.Organizer.Address) || inv.Sequence < existing.sequence ||
		(existing.cancelled && inv.Sequence <= existing.sequence) {
		return false, nil
	}
	// A new time asks again: the answer given was to the old one.
	cleared := (!existing.start.Equal(inv.Start) || !existing.end.Equal(inv.End)) && inv.Sequence > existing.sequence && existing.response != ""
	if _, err := tx.Exec(ctx, `
		UPDATE mail_calendar_invites SET sequence = $2, organizer_name = $3, attendee = $4, title = $5, location = $6, description = $7,
		       starts_at = $8, ends_at = $9, all_day = $10, time_zone = $11, rrule = $12, repeat_until = $13, exdates = $14, cancelled_at = NULL,
		       response = CASE WHEN $15 THEN NULL ELSE response END,
		       responded_at = CASE WHEN $15 THEN NULL ELSE responded_at END,
		       answer_cleared = CASE WHEN $15 THEN TRUE WHEN $2 > sequence THEN FALSE ELSE answer_cleared END, updated_at = NOW()
		WHERE id = $1 AND sequence <= $2`,
		existing.id, inv.Sequence, OneLine(inv.Organizer.Name), attendee, OneLine(inv.Title), OneLine(inv.Location), inv.Description,
		inv.Start, inv.End, inv.AllDay, zone, inv.RRule, repeatUntil(inv), exdates(inv.ExDates), cleared); err != nil {
		return false, err
	}
	return false, tx.Commit(ctx)
}

// takeCancel takes an invitation off the calendar, when its organizer sent
// the CANCEL and it is not older than what is kept; a CANCEL of one
// occurrence takes that occurrence alone.
func (s *Service) takeCancel(ctx context.Context, user uuid.UUID, inv *Invitation) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	existing, err := scanInvite(tx.QueryRow(ctx, `SELECT `+inviteColumns+` FROM mail_calendar_invites WHERE user_id = $1 AND ical_uid = $2 FOR UPDATE`, user, inv.UID))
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
		rid := *inv.RecurrenceID
		if existing.allDay {
			rid = time.Date(rid.Year(), rid.Month(), rid.Day(), 0, 0, 0, 0, time.UTC)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE mail_calendar_invites SET exdates = array_append(exdates, $2), updated_at = NOW()
			WHERE id = $1 AND cardinality(exdates) < $3`, existing.id, rid, maxExDates); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `UPDATE mail_calendar_invites SET cancelled_at = NOW(), sequence = $2, updated_at = NOW() WHERE id = $1`,
		existing.id, inv.Sequence); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// takeReply hands a guest's answer, arrived in the organizer's own mailbox,
// to the calls service: only from a sender the engine vouches for, who is
// the attendee answering. An answer to one occurrence (a RECURRENCE-ID) is
// not taken: TeamUp keeps one answer for a whole series, and one occurrence's
// is not it.
func (s *Service) takeReply(ctx context.Context, d *mailbox.Delivered, user uuid.UUID, addresses []string, e *mailhost.Email, inv *Invitation) error {
	if s.guestReplies == nil || len(e.From) == 0 || !isOneOf(inv.Organizer.Address, addresses) || !senderVerified(e, s.mailHost) || inv.RecurrenceID != nil {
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
// nil when it carries none or it is no invitation (no METHOD, unreadable).
func (s *Service) inviteCard(ctx context.Context, opened *mailbox.Opened, userID uuid.UUID, e *mailhost.Email, byRole map[string]mailhost.Folder) *InviteCard {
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
		Link: firstWebLink(inv.Location, inv.Description), Repeats: inv.RRule != "", RepeatsUnsupported: inv.RepeatsUnsupported,
		Organizer: Person{Name: inv.Organizer.Name, Address: inv.Organizer.Address}, State: "invited",
	}
	if inv.Zone != nil && inv.Zone != time.UTC && !inv.AllDay {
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
			a := inv.Attendees[0]
			card.State = ResponseOf(a.Status)
			card.RepliedBy = &Person{Name: a.Name, Address: a.Address}
		}
		return card
	}
	// Spam, Junk, Trash and a failed DMARC check are never answered from.
	if untrustedPlace(e, byRole) {
		return card
	}
	if !fromOrganizer(e, inv, s.mailHost) {
		card.Unverified = true
		card.Warning = SentenceUnverifiedInvite(inv.Organizer.Address)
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
	card.Stale = inv.Sequence < r.sequence
	card.Updated = !card.Stale && inv.Sequence > r.firstSequence
	card.AnswerCleared = card.Updated && r.answerCleared
	if card.Method == MethodRequest {
		card.State = r.stateOf()
		card.CanAnswer = !r.cancelled
	}
	if card.Stale || card.Method == MethodCancel {
		// The card shows the invitation as it now is.
		card.Title, card.Location = r.title, r.location
		card.Start, card.End = cardTimes(r.start, r.end, r.allDay)
		card.AllDay = r.allDay
		card.State = r.stateOf()
	}
	return card
}

// cardTimes writes an invitation's times for the card: instants in UTC, or
// for an event of whole days its dates, kept at midnight UTC, whatever the
// server's own zone.
func cardTimes(start, end time.Time, allDay bool) (string, string) {
	if allDay {
		return start.UTC().Format("2006-01-02"), end.UTC().Format("2006-01-02")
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
	if r.zone != "UTC" && !r.allDay {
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
	if _, err := s.db.Exec(ctx, `UPDATE mail_calendar_invites SET response = $2, responded_at = $3, answer_cleared = FALSE, updated_at = NOW() WHERE id = $1`,
		r.id, response, now); err != nil {
		return nil, fmt.Errorf("webmail: record the answer: %w", err)
	}
	r.response = response
	return r.card(), nil
}

// notSent is a send the engine definitely did not make: callers may send
// the message another way without it going twice (mail.ErrNotSent).
type notSent struct{ err error }

func (n *notSent) Error() string   { return n.err.Error() }
func (n *notSent) Unwrap() []error { return []error{mail.ErrNotSent, n.err} }

// sendRaw sends a message TeamUp shapes itself (an invitation, a REPLY)
// from one of the mailbox's addresses, as the stage 4 send path sends a
// draft: through the address's identity, so the engine signs it with the
// domain's key; under the daily cap, its place given back only when the
// engine definitely refused; and kept in Sent. An error that wraps
// mail.ErrNotSent says nothing went; any other leaves it unknown.
func (s *Service) sendRaw(ctx context.Context, w *author, userID uuid.UUID, from string, msg mail.Message) error {
	if err := w.folders(ctx, s); err != nil {
		return &notSent{err}
	}
	identity, err := s.engine.IdentityFor(ctx, w.opened.EngineID, from)
	if err != nil {
		if errors.Is(err, mailhost.ErrNotFound) {
			return &notSent{apperrors.New(apperrors.CodeForbidden, "You cannot send from "+from+" just now. Try again in a minute.")}
		}
		return &notSent{engineErr(err, errMessageNotFound)}
	}
	now := s.Now().UTC()
	place, err := s.takePlace(ctx, w, userID, now)
	if err != nil {
		return &notSent{err}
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
		return &notSent{engineErr(err, errMessageNotFound)}
	}
	made, err := s.engine.ImportEmail(ctx, w.opened.EngineID, up.BlobID, []string{w.byRole["sent"].ID}, []string{"$seen"})
	if err != nil {
		giveBack()
		return &notSent{engineErr(err, errMessageNotFound)}
	}
	if _, err := s.engine.Submit(ctx, w.opened.EngineID, identity.ID, made.ID, nil); err != nil {
		var me *mailhost.MethodError
		if errors.As(err, &me) || errors.Is(err, mailhost.ErrNotFound) {
			giveBack()
			if derr := s.engine.DestroyEmails(ctx, w.opened.EngineID, []string{made.ID}); derr != nil {
				s.logger.Warn().Err(derr).Msg("mail: could not delete a copy the engine did not send")
			}
			// The virus scanner in front of the engine refused it or did
			// not answer: said in its words (spec, section 11).
			if words := s.sendRefusal(ctx, w, nil, me); words != nil {
				return &notSent{words}
			}
			return &notSent{engineErr(err, errMessageNotFound)}
		}
		// The engine did not answer: whether it sent is not known.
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

// SendAs sends a message from a member's own main address, as theirs. An
// error wrapping mail.ErrNotSent says it definitely did not go.
func (s *Service) SendAs(ctx context.Context, orgID, userID uuid.UUID, msg mail.Message) error {
	o, err := s.ownMailbox(ctx, orgID, userID)
	if err != nil {
		return err
	}
	if o == nil {
		return &notSent{errors.New("webmail: the member has no mailbox to send from")}
	}
	w, err := s.writer(ctx, orgID, userID, o.ID)
	if err != nil {
		return &notSent{err}
	}
	if strings.TrimSpace(msg.FromName) == "" {
		msg.FromName = w.name
	}
	return s.sendRaw(ctx, w, userID, strings.ToLower(o.Address), msg)
}
