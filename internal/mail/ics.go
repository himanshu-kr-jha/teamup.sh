package mail

// An invitation as iCalendar (RFC 5545), sent the way RFC 6047 says (iMIP), so
// a mail program shows it as an event: Gmail and Outlook with Yes, No and
// Maybe, Apple Mail with a button to add it. A change is the same event, the
// same UID, with a higher SEQUENCE; a cancellation is METHOD:CANCEL with
// STATUS:CANCELLED, which takes it off the calendar it was added to.
//
// A recurring meeting is one event with an RRULE, its times local to its own
// zone (with a VTIMEZONE) so they follow daylight saving. One occurrence moved
// is a second VEVENT with the same UID and a RECURRENCE-ID naming the one it
// replaces; one occurrence cancelled is METHOD:CANCEL with that RECURRENCE-ID,
// or an EXDATE when the whole series is sent again.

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
	// Attendee is the one person this copy is for, named alone as invited
	// and asked to answer, when Attendees is empty.
	Attendee Person
	// Attendees, when set, is everybody the event names, in order, each with
	// what is known of their answer; Attendee is then not written.
	Attendees []Attendee

	// Zone, when set, writes the times as local times in that zone, with the
	// zone itself (VTIMEZONE) in the calendar. A repeating event needs it, so
	// that 10:00 stays 10:00 when the clocks change.
	Zone *time.Location
	// RRule repeats the event: a whole RFC 5545 RRULE value, without its name.
	RRule string
	// ExDates are occurrences of a repeating event that are not happening, by
	// the start the rule gives them.
	ExDates []time.Time
	// RecurrenceID makes this one occurrence of a repeating event with the
	// same UID, the one the rule starts at this instant: moved, renamed or,
	// with Cancelled, called off on its own.
	RecurrenceID *time.Time
}

// Attendee is one person an event names: who they are, what is known of
// their answer, and whether they are asked to answer by mail.
type Attendee struct {
	Person
	// PartStat is PARTSTAT: NEEDS-ACTION (also when empty), ACCEPTED,
	// DECLINED or TENTATIVE.
	PartStat string
	// RSVP asks them to answer with an iMIP REPLY.
	RSVP bool
}

// The answers an attendee's PARTSTAT can say (RFC 5545 section 3.2.12).
const (
	PartStatNeedsAction = "NEEDS-ACTION"
	PartStatAccepted    = "ACCEPTED"
	PartStatDeclined    = "DECLINED"
	PartStatTentative   = "TENTATIVE"
)

// PartStatOf is the PARTSTAT for an answer as TeamUp stores it (accepted,
// declined, tentative); anything else, no answer included, is NEEDS-ACTION.
func PartStatOf(response string) string {
	switch response {
	case "accepted":
		return PartStatAccepted
	case "declined":
		return PartStatDeclined
	case "tentative":
		return PartStatTentative
	}
	return PartStatNeedsAction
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
func (e Event) ICS() string { return ICS(e.Method(), e) }

// ICS is several events as one VCALENDAR sent with one method: a repeating
// event and the occurrences of it that differ from the rule, which share its
// UID. Every zone the events use is written once, before them.
func ICS(method string, events ...Event) string {
	var b strings.Builder
	line := func(s string) { b.WriteString(fold(s)) }

	line("BEGIN:VCALENDAR")
	line("PRODID:-//TeamUp//Meetings//EN")
	line("VERSION:2.0")
	line("CALSCALE:GREGORIAN")
	line("METHOD:" + method)
	written := map[string]bool{}
	for _, e := range events {
		if e.Zone == nil || written[e.Zone.String()] {
			continue
		}
		written[e.Zone.String()] = true
		for _, l := range vtimezone(e.Zone, e.Start) {
			line(l)
		}
	}
	for _, e := range events {
		e.write(line)
	}
	line("END:VCALENDAR")
	return b.String()
}

// when writes an instant as a property: in UTC, or as local time with its
// zone named.
func (e Event) when(name string, times ...time.Time) string {
	list := make([]string, len(times))
	for i, t := range times {
		if e.Zone == nil {
			list[i] = t.UTC().Format("20060102T150405Z")
		} else {
			list[i] = t.In(e.Zone).Format("20060102T150405")
		}
	}
	if e.Zone != nil {
		name += ";TZID=" + tzid(e.Zone)
	}
	return name + ":" + strings.Join(list, ",")
}

func (e Event) write(line func(string)) {
	line("BEGIN:VEVENT")
	line("UID:" + text(e.UID))
	line("SEQUENCE:" + fmt.Sprint(e.Sequence))
	line("DTSTAMP:" + e.Stamp.UTC().Format("20060102T150405Z"))
	if e.RecurrenceID != nil {
		line(e.when("RECURRENCE-ID", *e.RecurrenceID))
	}
	line(e.when("DTSTART", e.Start))
	line(e.when("DTEND", e.End))
	if e.RRule != "" {
		line("RRULE:" + e.RRule)
		if len(e.ExDates) > 0 {
			line(e.when("EXDATE", e.ExDates...))
		}
	}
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
	list := e.Attendees
	if len(list) == 0 && e.Attendee.Email != "" {
		list = []Attendee{{Person: e.Attendee, RSVP: true}}
	}
	for _, a := range list {
		if a.Email == "" {
			continue
		}
		name := a.Name
		if name == "" {
			name = a.Email
		}
		partstat := a.PartStat
		switch partstat {
		case PartStatAccepted, PartStatDeclined, PartStatTentative:
		default:
			partstat = PartStatNeedsAction
		}
		rsvp := "FALSE"
		if a.RSVP {
			rsvp = "TRUE"
		}
		line("ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=" + partstat + ";RSVP=" + rsvp +
			cn(name) + ":mailto:" + uri(a.Email))
	}
	if e.Cancelled {
		line("STATUS:CANCELLED")
	} else {
		line("STATUS:CONFIRMED")
	}
	line("TRANSP:OPAQUE")
	line("END:VEVENT")
}

// tzid is the zone's IANA name as a parameter value, quoted if it must be.
func tzid(loc *time.Location) string {
	name := loc.String()
	if strings.ContainsAny(name, ";:,") {
		return `"` + strings.ReplaceAll(name, `"`, "") + `"`
	}
	return name
}

// vtimezone describes a zone as RFC 5545 needs it for times given in it: its
// offsets, and when it changes between them, as yearly rules worked out from
// the changes in the year of around. Calendars that know the IANA name (Google,
// Apple, Outlook) go by their own rules for it; this is for any that do not.
func vtimezone(loc *time.Location, around time.Time) []string {
	year := around.In(loc).Year()
	from := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(year+1, 1, 1, 0, 0, 0, 0, time.UTC)
	offsetAt := func(t time.Time) int { _, o := t.In(loc).Zone(); return o }

	// Each change in the year, to the second: found by the day, then halved.
	var changes []time.Time
	for day := from; day.Before(to); day = day.Add(24 * time.Hour) {
		next := day.Add(24 * time.Hour)
		if offsetAt(day) == offsetAt(next) {
			continue
		}
		lo, hi := day, next
		for hi.Sub(lo) > time.Second {
			mid := lo.Add(hi.Sub(lo) / 2)
			if offsetAt(mid) == offsetAt(lo) {
				lo = mid
			} else {
				hi = mid
			}
		}
		changes = append(changes, hi)
	}

	out := []string{"BEGIN:VTIMEZONE", "TZID:" + tzid(loc)}
	if len(changes) == 0 {
		name, offset := around.In(loc).Zone()
		out = append(out, "BEGIN:STANDARD", "DTSTART:19700101T000000",
			"TZOFFSETFROM:"+offsetText(offset), "TZOFFSETTO:"+offsetText(offset), "TZNAME:"+text(name), "END:STANDARD")
		return append(out, "END:VTIMEZONE")
	}
	for _, c := range changes {
		before, after := offsetAt(c.Add(-time.Second)), offsetAt(c)
		kind := "STANDARD"
		if c.In(loc).IsDST() {
			kind = "DAYLIGHT"
		}
		// The local time the change happens at, on the clock before it.
		local := c.UTC().Add(time.Duration(before) * time.Second)
		nth := (local.Day()-1)/7 + 1
		if local.Day()+7 > time.Date(local.Year(), local.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day() {
			nth = -1
		}
		name, _ := c.In(loc).Zone()
		out = append(out, "BEGIN:"+kind,
			"DTSTART:"+local.Format("20060102T150405"),
			fmt.Sprintf("RRULE:FREQ=YEARLY;BYMONTH=%d;BYDAY=%d%s", int(local.Month()), nth, strings.ToUpper(local.Weekday().String()[:2])),
			"TZOFFSETFROM:"+offsetText(before), "TZOFFSETTO:"+offsetText(after), "TZNAME:"+text(name),
			"END:"+kind)
	}
	return append(out, "END:VTIMEZONE")
}

// offsetText is a UTC offset as RFC 5545 writes it: +0530, -0400.
func offsetText(seconds int) string {
	sign := "+"
	if seconds < 0 {
		sign, seconds = "-", -seconds
	}
	return fmt.Sprintf("%s%02d%02d", sign, seconds/3600, seconds%3600/60)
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
// quote at all, nor a control character (RFC 5545 section 3.1: a tab, a line
// break or any other below space, and DEL), which become spaces; it is quoted
// when it holds ; : or ,.
func cn(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r == '"':
			return '\''
		case r < 0x20 || r == 0x7f:
			return ' '
		}
		return r
	}, strings.ReplaceAll(name, "\r\n", " "))
	name = strings.TrimSpace(name)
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
