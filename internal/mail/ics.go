package mail

// An invitation as iCalendar (RFC 5545), sent the way RFC 6047 says (iMIP), so
// a mail program shows it as an event: Gmail and Outlook with Yes, No and
// Maybe, Apple Mail with a button to add it. A change is the same event, the
// same UID, with a higher SEQUENCE; a cancellation is METHOD:CANCEL with
// STATUS:CANCELLED, which takes it off the calendar it was added to.

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Person is somebody named in an event.
type Person struct {
	Name  string
	Email string
}

// Event is one meeting as a calendar sees it.
type Event struct {
	// UID is the same for every version of one meeting, sent to one person.
	UID string
	// Sequence goes up with every change sent after the first.
	Sequence int
	// Cancelled sends METHOD:CANCEL, which takes the event off a calendar.
	Cancelled bool
	// Stamp is when this version was made.
	Stamp       time.Time
	Start, End  time.Time
	Summary     string
	Description string
	// URL is where to join; it is the LOCATION too, which is what most
	// calendars show and link.
	URL       string
	Organizer Person
	// Attendee is the one person this copy is for. Nobody else invited is
	// named, so a guest never learns another guest's address.
	Attendee Person
}

// Method is the iTIP method this event is sent with.
func (e Event) Method() string {
	if e.Cancelled {
		return "CANCEL"
	}
	return "REQUEST"
}

// ICS is the event as a whole VCALENDAR, with CRLF line endings and lines
// folded at 75 octets.
func (e Event) ICS() string {
	var b strings.Builder
	line := func(s string) { b.WriteString(fold(s)) }
	utc := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }

	line("BEGIN:VCALENDAR")
	line("PRODID:-//TeamUp//Meetings//EN")
	line("VERSION:2.0")
	line("CALSCALE:GREGORIAN")
	line("METHOD:" + e.Method())
	line("BEGIN:VEVENT")
	line("UID:" + text(e.UID))
	line("SEQUENCE:" + fmt.Sprint(e.Sequence))
	line("DTSTAMP:" + utc(e.Stamp))
	line("DTSTART:" + utc(e.Start))
	line("DTEND:" + utc(e.End))
	line("SUMMARY:" + text(e.Summary))
	if e.Description != "" {
		line("DESCRIPTION:" + text(e.Description))
	}
	if e.URL != "" {
		line("LOCATION:" + text(e.URL))
		line("URL:" + uri(e.URL))
	}
	if e.Organizer.Email != "" {
		line("ORGANIZER" + cn(e.Organizer.Name) + ":mailto:" + uri(e.Organizer.Email))
	}
	if e.Attendee.Email != "" {
		name := e.Attendee.Name
		if name == "" {
			name = e.Attendee.Email
		}
		line("ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE" +
			cn(name) + ":mailto:" + uri(e.Attendee.Email))
	}
	if e.Cancelled {
		line("STATUS:CANCELLED")
	} else {
		line("STATUS:CONFIRMED")
	}
	line("TRANSP:OPAQUE")
	line("END:VEVENT")
	line("END:VCALENDAR")
	return b.String()
}

// text escapes a TEXT value: backslash, semicolon, comma and line breaks.
func text(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\n", `\n`, "\r", `\n`).Replace(s)
}

// uri is a URI or address value, which is not escaped but must not break the
// line it is on.
func uri(s string) string {
	return strings.NewReplacer("\r", "", "\n", "", " ", "%20").Replace(s)
}

// cn is ";CN=name" as a parameter. A parameter value cannot hold a double
// quote at all, and is quoted when it holds ; : or ,.
func cn(name string) string {
	name = strings.TrimSpace(strings.NewReplacer(`"`, "'", "\r", "", "\n", " ").Replace(name))
	if name == "" {
		return ""
	}
	if strings.ContainsAny(name, ";:,") {
		name = `"` + name + `"`
	}
	return ";CN=" + name
}

// fold breaks a content line into lines of at most 75 octets, each one after
// the first starting with a space, without cutting a character in two, and
// ends it with CRLF.
func fold(s string) string {
	const max = 75
	var b strings.Builder
	limit := max
	for len(s) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		b.WriteString(s[:cut] + "\r\n ")
		s = s[cut:]
		limit = max - 1 // the leading space counts
	}
	b.WriteString(s + "\r\n")
	return b.String()
}
