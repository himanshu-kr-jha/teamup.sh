package calls

// The email somebody from outside gets when invited to a meeting, when it
// changes and when it is cancelled: one design for all three, as plain text,
// HTML and a calendar event (internal/mail), each written for the one person
// it goes to.
//
// Each names everybody taking part (.scratch/mail/spec.md, "Invitations
// list everyone"): the organizer, the members invited and the other guests,
// with what is known of their answers, unless the organizer hides the guest
// list, when it names only the organizer and the reader.
//
// The HTML is built for mail programs rather than browsers: tables for layout,
// every style inline, nothing fetched but the organization's logo, and a width
// that reads on a phone. Everything a member typed (the title, names) goes
// through html/template, which escapes it.

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/callname"
	"github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/recurrence"
)

// meetingFacts is what every guest's email about one meeting says.
type meetingFacts struct {
	callID    uuid.UUID
	title     string
	org       string
	organizer mail.Person
	// organizerID is the member who organizes it: whose own address sends
	// the emails when the organization has mailboxes on.
	organizerID uuid.UUID
	start, end  *time.Time
	// join is the link that needs nothing more; fallback and passcode are the
	// other one, for when that cannot be used. Empty when the link is off.
	join, fallback, passcode string
	// members is who from the organization is invited, organizer left out:
	// each by name and by the address TeamUp's messages about their work go
	// to (their work address when they have one, never then their personal
	// email; mail.ContactSQL).
	members []mail.Person
	// guestList is everybody from outside invited by email, the reader
	// among them, in the order they were invited, with their answers.
	guestList []invitedGuest
	// hideGuests is the organizer's Hide guest list: each guest's emails
	// then name only the organizer and that guest.
	hideGuests bool
	// notes says the note-taker will transcribe the meeting; recording, that it is being recorded.
	notes, recording bool
	logoURL          string
	colour           string
	// series is set for a recurring meeting, whose emails are about the whole
	// series (or one occurrence of it), with the event's UID its id, uidOf.
	series *seriesFacts
	uidOf  uuid.UUID
}

// invitedGuest is one guest from outside as the emails list them: their
// address, and their answer as stored ("" while none came).
type invitedGuest struct {
	email, response string
}

// guestMailKind is which of the emails.
type guestMailKind string

const (
	mailInvited   guestMailKind = "invited"
	mailUpdated   guestMailKind = "moved"
	mailCancelled guestMailKind = "cancelled"
	// mailPrivate is the quiet update sent when the organizer hides the
	// guest list after invitations went out: nothing else changed.
	mailPrivate guestMailKind = "private"
)

// defaultButton is TeamUp's own indigo, a shade darker than on screen so white
// text on it is easy to read.
const defaultButton = "#4f46e5"

var hexColour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// meetingFactsFor reads the meeting once for all of its guests.
func (s *Service) meetingFactsFor(ctx context.Context, orgID, callID uuid.UUID) (*meetingFacts, error) {
	f := &meetingFacts{callID: callID, uidOf: callID}
	var recording bool
	var seriesID *uuid.UUID
	if err := s.db.QueryRow(ctx, `
		SELECT COALESCE(NULLIF(c.title, ''), 'Meeting'), o.name, u.id, u.name, COALESCE(`+mail.ShareableAddressSQL("u")+`, u.email), c.scheduled_start, c.scheduled_end,
		       EXISTS (SELECT 1 FROM call_recordings r WHERE r.call_id = c.id AND r.status IN ('starting', 'recording')),
		       c.series_id
		FROM calls c JOIN organizations o ON o.id = c.org_id JOIN users u ON u.id = c.created_by
		WHERE c.id = $1 AND c.org_id = $2`, callID, orgID).
		Scan(&f.title, &f.org, &f.organizerID, &f.organizer.Name, &f.organizer.Email, &f.start, &f.end, &recording, &seriesID); err != nil {
		return nil, fmt.Errorf("read the meeting: %w", err)
	}
	// An ad hoc call nobody named is "Call with" whoever invited the guest.
	if name, err := callname.ForGuest(ctx, s.db, orgID, callID); err == nil {
		f.title = name
	}
	home, err := s.guestHomeOf(ctx, &CallModel{ID: callID, SeriesID: seriesID})
	if err != nil {
		return nil, err
	}
	link, found, err := s.readLink(ctx, home)
	if err != nil {
		return nil, err
	}
	var token string
	var direct, passcode *string
	if found && link.enabled {
		token, direct, passcode = link.token, link.direct, link.passcode
	}
	if token != "" {
		if direct != nil {
			f.join = s.baseURL + guestPath(*direct)
			if passcode != nil {
				f.fallback, f.passcode = s.baseURL+guestPath(token), *passcode
			}
		} else {
			f.join = s.baseURL + guestPath(token)
			if passcode != nil {
				f.passcode = *passcode
			}
		}
	}
	f.recording = recording
	if st, err := s.notesOf(ctx, nil, orgID, callID); err == nil {
		f.notes = st.Available && st.On
	}

	// Members by an address safe to show to somebody outside: their work
	// address, or the TeamUp email of somebody who never had a mailbox; a
	// member with neither is named without one, so a personal (recovery)
	// email is never passed on. Nobody deactivated or deleted is listed.
	rows, err := s.db.Query(ctx, `
		SELECT u.name, COALESCE(`+mail.ShareableAddressSQL("u")+`, '') FROM call_participants p JOIN users u ON u.id = p.user_id
		JOIN calls c ON c.id = p.call_id
		WHERE p.call_id = $1 AND p.user_id <> c.created_by AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE)
		ORDER BY u.name, u.id`, callID)
	if err != nil {
		return nil, fmt.Errorf("read who is invited: %w", err)
	}
	if f.members, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (mail.Person, error) {
		var p mail.Person
		return p, r.Scan(&p.Name, &p.Email)
	}); err != nil {
		return nil, fmt.Errorf("read who is invited: %w", err)
	}
	table, column, key := home.invites()
	rows, err = s.db.Query(ctx, fmt.Sprintf(`SELECT email, COALESCE(response, '') FROM %s WHERE %s = $1 ORDER BY created_at, email`, table, column), key)
	if err != nil {
		return nil, fmt.Errorf("read the guests: %w", err)
	}
	if f.guestList, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (invitedGuest, error) {
		var g invitedGuest
		return g, r.Scan(&g.email, &g.response)
	}); err != nil {
		return nil, fmt.Errorf("read the guests: %w", err)
	}
	if f.hideGuests, err = s.guestListHidden(ctx, home); err != nil {
		return nil, err
	}

	var hasLogo bool
	var colour string
	_ = s.db.QueryRow(ctx, `
		SELECT COALESCE(value->>'logo', '') <> '', COALESCE(value->>'color', '')
		FROM org_configs WHERE org_id = $1 AND key = 'branding'`, orgID).Scan(&hasLogo, &colour)
	if hasLogo && strings.HasPrefix(s.baseURL, "http") {
		f.logoURL = s.baseURL + "/api/branding/logo"
	}
	f.colour = defaultButton
	if hexColour.MatchString(colour) {
		f.colour = strings.ToLower(colour)
	}
	return f, nil
}

// eventUID is the same for every email about one meeting: its id, at the
// address TeamUp is on.
func (s *Service) eventUID(callID uuid.UUID) string {
	return callID.String() + "@" + s.ownHost()
}

// guestEmail is one email to one guest. ok is false when there is nothing to
// send: an invitation with the link turned off has nothing to join with. occ
// is set when the email is about one occurrence of a recurring meeting.
func (s *Service) guestEmail(f *meetingFacts, kind guestMailKind, to, zone string, sequence int, occ *occurrenceNews) (mail.Message, bool) {
	if kind != mailCancelled && f.join == "" {
		return mail.Message{}, false
	}
	w := whenIn(f.start, f.end, zone)
	names, more := people(f, to)
	v := emailView{
		Kind: string(kind), Title: f.title, Org: f.org, Organizer: f.organizer.Name, To: to,
		Join: f.join, Fallback: f.fallback, Passcode: f.passcode,
		LogoURL: f.logoURL, Button: f.colour, ButtonText: textOn(f.colour),
		Date: w.date, Time: w.time, Zone: w.zone, Duration: w.duration, WhenLabel: "When",
		Notice: consent(f.notes, f.recording),
	}
	// The reader alone is no list: "Invited: You" would read like a status.
	if len(names) > 1 || more > 0 {
		v.People = names
		if more > 0 {
			v.More = fmt.Sprintf("and %d more", more)
		}
	}
	whole := f.series != nil && occ == nil
	if f.series != nil {
		v.Repeats = f.series.stored.Sentence()
	}
	if whole {
		v.Title = f.series.stored.Title
		v.WhenLabel = "Next"
		if kind == mailCancelled {
			// The first meeting that is not to happen.
			v.WhenLabel = "From"
		}
	}
	// One opening line says what happened; only a cancellation has a banner
	// besides, in red, as it is the one email nobody should miss.
	switch {
	case kind == mailCancelled && whole:
		v.Lead = fmt.Sprintf("%s from %s has cancelled this recurring meeting.", f.organizer.Name, f.org)
		v.Banner = "This recurring meeting has been cancelled"
	case kind == mailCancelled && occ != nil:
		v.Lead = fmt.Sprintf("%s from %s has cancelled one meeting in this series.", f.organizer.Name, f.org)
		v.Banner = "This meeting is cancelled. The others in the series go ahead."
	case kind == mailCancelled:
		v.Lead = fmt.Sprintf("%s from %s has cancelled this meeting.", f.organizer.Name, f.org)
		v.Banner = "This meeting has been cancelled"
	case kind == mailPrivate:
		v.Lead = fmt.Sprintf("%s from %s has made the guest list private. Nothing else has changed.", f.organizer.Name, f.org)
	case kind == mailUpdated && whole:
		v.Lead = fmt.Sprintf("%s from %s has changed this recurring meeting. The new details are below.", f.organizer.Name, f.org)
	case kind == mailUpdated && occ != nil:
		v.Lead = fmt.Sprintf("%s from %s has changed one meeting in this series. The others in the series are as they were.", f.organizer.Name, f.org)
	case kind == mailUpdated:
		v.Lead = fmt.Sprintf("%s from %s has changed this meeting. The new details are below.", f.organizer.Name, f.org)
	case whole:
		v.Lead = fmt.Sprintf("%s from %s invites you to a recurring meeting", f.organizer.Name, f.org)
	default:
		v.Lead = fmt.Sprintf("%s from %s invites you to a meeting", f.organizer.Name, f.org)
	}
	prefix := map[guestMailKind]string{mailInvited: "Invitation", mailUpdated: "Updated", mailPrivate: "Updated", mailCancelled: "Cancelled"}[kind]
	subject := prefix + ": " + v.Title
	switch {
	case whole:
		subject += " @ " + seriesSubject(f.series.stored)
	case w.subject != "":
		subject += " @ " + w.subject
	}
	v.Subject = subject
	v.Preheader = w.subject
	if kind != mailCancelled {
		v.Preheader = strings.TrimPrefix(v.Preheader+". Join from your browser, no account needed.", ". ")
	}

	var html bytes.Buffer
	if err := guestEmailHTML.Execute(&html, v); err != nil {
		s.logger.Warn().Err(err).Msg("could not write a guest's email")
		return mail.Message{}, false
	}
	msg := mail.Message{
		To: to, Subject: subject, Body: v.text(), HTML: html.String(),
		FromName: f.organizer.Name + " via " + f.org,
		ReplyTo:  f.organizer.Email,
	}
	if f.start != nil {
		end := f.start.Add(30 * time.Minute)
		if f.end != nil {
			end = *f.end
		}
		desc := sentence(v.Lead)
		if v.Repeats != "" {
			desc += "\n\nRepeats: " + v.Repeats + "."
		}
		if kind != mailCancelled {
			desc += "\n\nJoin from your browser, no account needed:\n" + f.join
			if f.passcode != "" && f.fallback != "" {
				desc += "\n\nIf that link does not work, open " + f.fallback + " and enter the passcode " + f.passcode + "."
			} else if f.passcode != "" {
				desc += "\n\nThe passcode is " + f.passcode + "."
			}
		}
		ev := mail.Event{
			UID: s.eventUID(f.uidOf), Sequence: sequence, Cancelled: kind == mailCancelled,
			Stamp: s.clock(), Start: *f.start, End: end,
			Summary: f.title, Description: desc,
			URL:       f.join,
			Organizer: f.organizer, Attendees: attendeesFor(f, to),
		}
		events := []mail.Event{ev}
		if f.series != nil {
			events = seriesEvents(ev, f.series, occ)
		}
		msg.Calendar = &mail.Calendar{Method: ev.Method(), ICS: mail.ICS(ev.Method(), events...)}
	}
	return msg, true
}

// seriesSubject is how a recurring meeting reads in a subject line: "Every
// Tuesday, 4:00 PM - 4:30 PM (IST)", in the series' own zone.
func seriesSubject(st *recurrence.Stored) string {
	start := st.StartOf(st.First)
	return st.Pattern() + ", " + clock(start) + " - " + clock(start.Add(st.Duration)) + " (" + recurrence.ZoneName(start) + ")"
}

// seriesEvents is what a recurring meeting's email carries for a calendar.
// For the whole series: the event with its rule, the occurrences cancelled
// as EXDATEs, and each occurrence moved as an event of its own with the same
// UID. For one occurrence: that one, named by its RECURRENCE-ID. The times
// are local to the series' zone, so they follow its daylight saving.
func seriesEvents(base mail.Event, sf *seriesFacts, occ *occurrenceNews) []mail.Event {
	st := sf.stored
	base.Zone = st.Zone
	if occ != nil {
		rid := occ.recurrenceID
		base.RecurrenceID = &rid
		if !base.Cancelled && retimed(rid, base.Start, base.End, st.Duration) {
			base.Attendees = askAgain(base.Attendees)
		}
		return []mail.Event{base}
	}
	master := base
	master.Summary = st.Title
	master.Start, master.End = sf.start, sf.end
	master.RRule = st.RRULE()
	if base.Cancelled {
		return []mail.Event{master}
	}
	master.ExDates = sf.cancelled
	events := []mail.Event{master}
	for _, m := range sf.moved {
		o := base
		rid := m.recurrenceID
		o.RecurrenceID = &rid
		o.Start, o.End = m.start, m.end
		if m.title != "" {
			o.Summary = m.title
		}
		if retimed(rid, m.start, m.end, st.Duration) {
			o.Attendees = askAgain(base.Attendees)
		}
		events = append(events, o)
	}
	return events
}

// retimed says whether an occurrence is no longer at the time its series'
// rule gives it (start at the RECURRENCE-ID, the series' length).
func retimed(recurrenceID, start, end time.Time, length time.Duration) bool {
	return !start.Equal(recurrenceID) || end.Sub(start) != length
}

// askAgain is the list for a new time: every guest's answer was to the old
// one (RFC 5546 section 2.1.4), so each is asked again, as Google Calendar,
// Outlook and TeamUp's own intake of invitations do. TeamUp keeps answers for
// a whole series, not for one occurrence, so it has none for this one.
func askAgain(list []mail.Attendee) []mail.Attendee {
	out := make([]mail.Attendee, len(list))
	for i, a := range list {
		if a.RSVP {
			a.PartStat = mail.PartStatNeedsAction
		}
		out[i] = a
	}
	return out
}

// when is a meeting's time as one guest reads it.
type when struct {
	// date is "Wednesday 2 December 2026"; time "4:00 PM - 4:30 PM";
	// zone "IST, Asia/Kolkata"; duration "30 minutes"; subject the short
	// form for a subject line, "Wed 2 Dec 2026, 4:00 PM - 4:30 PM (IST)".
	date, time, zone, duration, subject string
}

func whenIn(start, end *time.Time, zone string) when {
	if start == nil {
		return when{}
	}
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" {
		loc, zone = time.UTC, "UTC"
	}
	s := start.In(loc)
	w := when{date: s.Format("Monday 2 January 2006"), time: clock(s)}
	abbr := zoneName(s)
	short := s.Format("Mon 2 Jan 2006") + ", " + clock(s)
	if end != nil {
		e := end.In(loc)
		if e.YearDay() == s.YearDay() && e.Year() == s.Year() {
			w.time += " - " + clock(e)
			short += " - " + clock(e)
		} else {
			w.time += " - " + e.Format("Mon 2 Jan") + ", " + clock(e)
			short += " - " + e.Format("Mon 2 Jan") + ", " + clock(e)
		}
		w.duration = duration(e.Sub(s))
	}
	w.zone = abbr
	if zone != "UTC" && zone != abbr {
		w.zone += ", " + strings.ReplaceAll(zone, "_", " ")
	}
	w.subject = short + " (" + abbr + ")"
	return w
}

// clock is "4:00 PM".
func clock(t time.Time) string { return t.Format("3:04 PM") }

// zoneName is the zone's short name, "IST" or "CET", or "GMT+4" where the
// zone has no name of its own and Go writes "+04".
func zoneName(t time.Time) string {
	name, offset := t.Zone()
	if name != "" && name[0] != '+' && name[0] != '-' {
		return name
	}
	sign := "+"
	if offset < 0 {
		sign, offset = "-", -offset
	}
	out := "GMT" + sign + strconv.Itoa(offset/3600)
	if m := offset % 3600 / 60; m != 0 {
		out += fmt.Sprintf(":%02d", m)
	}
	return out
}

// duration is "30 minutes", "1 hour", "1 hour 30 minutes".
func duration(d time.Duration) string {
	mins := int(d.Round(time.Minute) / time.Minute)
	if mins <= 0 {
		return ""
	}
	plural := func(n int, one string) string {
		if n == 1 {
			return "1 " + one
		}
		return strconv.Itoa(n) + " " + one + "s"
	}
	h, m := mins/60, mins%60
	switch {
	case h == 0:
		return plural(m, "minute")
	case m == 0:
		return plural(h, "hour")
	}
	return plural(h, "hour") + " " + plural(m, "minute")
}

// maxNamed is as many people besides the reader as an email's words name;
// the calendar part names everybody.
const maxNamed = 20

// people is who is invited, as the email's words list them: the reader as
// "You", then the members by name and the other guests by address, the
// organizer left out (named on a line of their own), at most maxNamed
// besides the reader; more is how many are left out. With the guest list
// hidden, the reader alone.
func people(f *meetingFacts, to string) (names []string, more int) {
	names = []string{"You"}
	if f.hideGuests {
		return names, 0
	}
	var others []string
	for _, m := range f.members {
		name := m.Name
		if name == "" {
			name = m.Email
		}
		if name != "" {
			others = append(others, name)
		}
	}
	for _, g := range f.guestList {
		if !strings.EqualFold(g.email, to) && !strings.EqualFold(g.email, f.organizer.Email) {
			others = append(others, g.email)
		}
	}
	if len(others) > maxNamed {
		more = len(others) - maxNamed
		others = others[:maxNamed]
	}
	return append(names, others...), more
}

// attendeesFor is everybody one guest's calendar event names (RFC 5545
// ATTENDEE), each with what is known of their answer: the organizer, as
// accepted, as Google Calendar lists the organizer; the members invited, by
// their work address when they have one, as invited (they answer in TeamUp,
// not by mail); and the guests, each as they answered and asked to answer by
// mail. With the guest list hidden, the organizer and the reader alone.
func attendeesFor(f *meetingFacts, to string) []mail.Attendee {
	var list []mail.Attendee
	at := map[string]int{}
	add := func(a mail.Attendee) {
		key := strings.ToLower(strings.TrimSpace(a.Email))
		if key == "" {
			return
		}
		if i, seen := at[key]; seen {
			// A guest who is also a member invited is still asked; a guest at
			// the organizer's own address leaves the organizer's line alone.
			if i > 0 && a.RSVP && !list[i].RSVP {
				list[i].RSVP, list[i].PartStat = true, a.PartStat
			}
			return
		}
		at[key] = len(list)
		list = append(list, a)
	}
	add(mail.Attendee{Person: f.organizer, PartStat: mail.PartStatAccepted})
	if !f.hideGuests {
		for _, m := range f.members {
			add(mail.Attendee{Person: m, PartStat: mail.PartStatNeedsAction})
		}
	}
	for _, g := range f.guestList {
		if f.hideGuests && !strings.EqualFold(g.email, to) {
			continue
		}
		add(mail.Attendee{Person: mail.Person{Email: g.email}, PartStat: mail.PartStatOf(g.response), RSVP: true})
	}
	add(mail.Attendee{Person: mail.Person{Email: to}, PartStat: mail.PartStatNeedsAction, RSVP: true})
	return list
}

// consent is what the guest should know before joining about what is kept of
// the meeting, or "" when nothing is.
func consent(notes, recording bool) string {
	switch {
	case notes && recording:
		return "This meeting is being recorded, and TeamUp's note-taker transcribes what is said to write the minutes."
	case notes:
		return "TeamUp's note-taker transcribes what is said in this meeting to write the minutes."
	case recording:
		return "This meeting is being recorded."
	}
	return ""
}

// textOn is the colour for text on a button of this colour: white, unless the
// colour is so light that dark text reads better.
func textOn(hex string) string {
	r, _ := strconv.ParseUint(hex[1:3], 16, 8)
	g, _ := strconv.ParseUint(hex[3:5], 16, 8)
	b, _ := strconv.ParseUint(hex[5:7], 16, 8)
	// Perceived brightness (ITU-R BT.601).
	if (299*r+587*g+114*b)/1000 > 165 {
		return "#111827"
	}
	return "#ffffff"
}

// sentence ends s with a full stop, if it has none.
func sentence(s string) string {
	if strings.HasSuffix(s, ".") {
		return s
	}
	return s + "."
}

// emailView is what the template is given.
type emailView struct {
	Kind, Subject, Preheader, Banner, Lead, Title, Org, Organizer, To string
	Join, Fallback, Passcode                                          string
	LogoURL, Button, ButtonText                                       string
	Date, Time, Zone, Duration                                        string
	People                                                            []string
	// More is "and 7 more" when the list was cut short.
	More   string
	Notice string
	// Repeats is how a recurring meeting repeats; WhenLabel names the date
	// shown, "When", or "Next" for a whole series.
	Repeats, WhenLabel string
}

// text is the plain-text email, for mail programs that do not show HTML.
func (v emailView) text() string {
	var b strings.Builder
	if v.Banner != "" {
		b.WriteString(strings.ToUpper(v.Banner[:1]) + v.Banner[1:] + "\n\n")
	}
	fmt.Fprintf(&b, "%s\n\n%s\n%s\n\n", sentence(v.Lead), v.Title, strings.Repeat("=", min(len([]rune(v.Title)), 60)))
	row := func(label, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%-11s%s\n", label, value)
		}
	}
	row("Repeats:", v.Repeats)
	if v.Date != "" {
		row(v.WhenLabel+":", v.Date)
		t := v.Time + " (" + v.Zone + ")"
		if v.Duration != "" {
			t += ", " + v.Duration
		}
		row("", t)
	}
	row("Organizer:", v.Organizer)
	// One person a line, under one another, so a name with a comma in it
	// reads as one person.
	for i, p := range v.People {
		label := ""
		if i == 0 {
			label = "Invited:"
		}
		row(label, p)
	}
	if len(v.People) > 0 {
		row("", v.More)
	}
	b.WriteString("\n")
	if v.Kind == string(mailCancelled) {
		b.WriteString("You do not need to do anything. If you added the meeting to your calendar, it is taken off.\n\n")
	} else {
		fmt.Fprintf(&b, "Join from your browser, no account needed:\n%s\n\n", v.Join)
		if v.Fallback != "" {
			fmt.Fprintf(&b, "If that link does not work, open\n%s\nand enter the passcode %s.\n\n", v.Fallback, v.Passcode)
		} else if v.Passcode != "" {
			fmt.Fprintf(&b, "The passcode is %s.\n\n", v.Passcode)
		}
		b.WriteString("You can open the link early: it lets you in as soon as the meeting starts.\n\n")
		if v.Notice != "" {
			b.WriteString(v.Notice + "\n\n")
		}
	}
	fmt.Fprintf(&b, "-- \nSent by TeamUp on behalf of %s. You received this because %s invited %s.\n", v.Org, v.Organizer, v.To)
	return b.String()
}

var guestEmailHTML = template.Must(template.New("guest").Parse(guestEmailTemplate))

// The design: a quiet grey page, one white card. Colours are repeated as
// classes so a mail program in dark mode that reads <style> (Apple Mail,
// Outlook on the web and on phones) gets a dark card instead of a glaring one.
// Others invert the light design themselves, which these colours survive.
const guestEmailTemplate = `<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light dark">
<meta name="supported-color-schemes" content="light dark">
<title>{{.Subject}}</title>
<style>
  body { margin: 0; padding: 0; width: 100% !important; -webkit-text-size-adjust: 100%; }
  a { color: inherit; }
  @media (max-width: 620px) {
    .card-pad { padding: 24px 20px !important; }
    .title { font-size: 22px !important; line-height: 28px !important; }
    .label { width: 84px !important; }
    .banner { padding: 12px 20px !important; }
  }
  @media (prefers-color-scheme: dark) {
    .page { background: #0b1120 !important; }
    .card { background: #111827 !important; border-color: #1f2937 !important; }
    .ink { color: #f3f4f6 !important; }
    .soft { color: #9ca3af !important; }
    .rule { border-color: #1f2937 !important; }
    .panel { background: #0f172a !important; border-color: #1f2937 !important; }
    .info { background: #1e1b4b !important; color: #c7d2fe !important; }
    .stop { background: #450a0a !important; color: #fecaca !important; }
  }
  [data-ogsc] .card { background: #111827 !important; }
  [data-ogsc] .ink { color: #f3f4f6 !important; }
  [data-ogsc] .soft { color: #9ca3af !important; }
</style>
</head>
<body class="page" style="margin:0;padding:0;background:#f3f4f6;">
<div style="display:none;max-height:0;overflow:hidden;mso-hide:all;font-size:1px;line-height:1px;color:#f3f4f6;opacity:0;">{{.Preheader}}</div>
<table role="presentation" class="page" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:#f3f4f6;">
<tr><td align="center" style="padding:32px 12px;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="max-width:600px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">

<tr><td style="padding:0 4px 16px;">
  <table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr>
    {{if .LogoURL}}<td style="padding-right:10px;vertical-align:middle;"><img src="{{.LogoURL}}" alt="" height="32" style="display:block;height:32px;width:auto;max-width:160px;border:0;border-radius:4px;"></td>{{end}}
    <td class="ink" style="vertical-align:middle;font-size:17px;line-height:24px;font-weight:700;color:#111827;">{{.Org}}</td>
  </tr></table>
</td></tr>

<tr><td class="card" style="background:#ffffff;border:1px solid #e5e7eb;border-radius:12px;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0">
{{if .Banner}}<tr><td class="banner {{if eq .Kind "cancelled"}}stop{{else}}info{{end}}" style="padding:12px 32px;border-radius:12px 12px 0 0;font-size:14px;line-height:20px;font-weight:600;{{if eq .Kind "cancelled"}}background:#fef2f2;color:#991b1b;{{else}}background:#eef2ff;color:#3730a3;{{end}}">{{.Banner}}</td></tr>{{end}}
<tr><td class="card-pad" style="padding:32px 32px 28px;">

  <p class="soft" style="margin:0 0 6px;font-size:14px;line-height:20px;color:#6b7280;">{{.Lead}}</p>
  <h1 class="title ink" style="margin:0 0 24px;font-size:26px;line-height:32px;font-weight:700;color:#111827;">{{.Title}}</h1>

  <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" class="rule" style="border-top:1px solid #e5e7eb;">
    {{if .Repeats}}<tr>
      <td class="label soft" valign="top" style="width:104px;padding:14px 12px 14px 0;font-size:13px;line-height:20px;color:#6b7280;">Repeats</td>
      <td class="ink" style="padding:14px 0;font-size:15px;line-height:22px;color:#111827;"><strong>{{.Repeats}}</strong></td>
    </tr>{{end}}
    {{if .Date}}<tr>
      <td class="label soft{{if .Repeats}} rule{{end}}" valign="top" style="width:104px;padding:14px 12px 14px 0;{{if .Repeats}}border-top:1px solid #e5e7eb;{{end}}font-size:13px;line-height:20px;color:#6b7280;">{{.WhenLabel}}</td>
      <td class="ink{{if .Repeats}} rule{{end}}" style="padding:14px 0;{{if .Repeats}}border-top:1px solid #e5e7eb;{{end}}font-size:15px;line-height:22px;color:#111827;">
        <strong>{{.Date}}</strong><br>{{.Time}} <span class="soft" style="color:#6b7280;">({{.Zone}})</span>{{if .Duration}}<br><span class="soft" style="color:#6b7280;font-size:13px;">{{.Duration}}</span>{{end}}
      </td>
    </tr>{{end}}
    <tr>
      <td class="label soft rule" valign="top" style="width:104px;padding:14px 12px 14px 0;border-top:1px solid #e5e7eb;font-size:13px;line-height:20px;color:#6b7280;">Organizer</td>
      <td class="ink rule" style="padding:14px 0;border-top:1px solid #e5e7eb;font-size:15px;line-height:22px;color:#111827;">{{.Organizer}}</td>
    </tr>
    {{if .People}}<tr>
      <td class="label soft rule" valign="top" style="width:104px;padding:14px 12px 14px 0;border-top:1px solid #e5e7eb;font-size:13px;line-height:20px;color:#6b7280;">Invited</td>
      <td class="ink rule" style="padding:14px 0;border-top:1px solid #e5e7eb;font-size:15px;line-height:22px;color:#111827;word-break:break-word;overflow-wrap:anywhere;">{{range $i, $p := .People}}{{if $i}}<br>{{end}}{{$p}}{{end}}{{if .More}}<br><span class="soft" style="color:#6b7280;">{{.More}}</span>{{end}}</td>
    </tr>{{end}}
  </table>

  {{if eq .Kind "cancelled"}}
  <p class="soft rule" style="margin:0;padding-top:20px;border-top:1px solid #e5e7eb;font-size:14px;line-height:22px;color:#4b5563;">You do not need to do anything. If you added the meeting to your calendar, it is taken off.</p>
  {{else}}
  <table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:24px 0 12px;">
    <tr><td align="center" bgcolor="{{.Button}}" style="border-radius:8px;background:{{.Button}};">
      <a href="{{.Join}}" target="_blank" style="display:inline-block;padding:14px 28px;font-size:16px;line-height:20px;font-weight:600;color:{{.ButtonText}};text-decoration:none;border-radius:8px;">Join meeting</a>
    </td></tr>
  </table>
  <p class="soft" style="margin:0 0 20px;font-size:14px;line-height:20px;color:#4b5563;">No account or download needed. Join from your browser.</p>

  {{if .Passcode}}
  <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" class="panel" style="background:#f9fafb;border:1px solid #e5e7eb;border-radius:8px;">
    <tr><td class="soft" style="padding:12px 16px;font-size:13px;line-height:20px;color:#4b5563;">
      {{if .Fallback}}If the button does not work, open <a class="soft" href="{{.Fallback}}" style="color:#4b5563;word-break:break-all;">{{.Fallback}}</a> and enter the passcode{{else}}The passcode is{{end}}
      <strong class="ink" style="font-family:'SFMono-Regular',Menlo,Consolas,monospace;font-size:15px;letter-spacing:1px;color:#111827;">{{.Passcode}}</strong>
    </td></tr>
  </table>
  {{end}}

  {{if .Notice}}<p class="soft" style="margin:20px 0 0;font-size:13px;line-height:20px;color:#6b7280;">{{.Notice}}</p>{{end}}
  <p class="soft" style="margin:12px 0 0;font-size:13px;line-height:20px;color:#6b7280;">You can open the link early: it lets you in as soon as the meeting starts.</p>
  {{end}}

</td></tr>
</table>
</td></tr>

<tr><td style="padding:20px 8px 0;">
  <p class="soft" style="margin:0;font-size:12px;line-height:18px;color:#9ca3af;text-align:center;word-break:break-word;overflow-wrap:anywhere;">Sent by TeamUp on behalf of {{.Org}}. You received this because {{.Organizer}} invited {{.To}}.</p>
</td></tr>

</table>
</td></tr>
</table>
</body>
</html>
`
