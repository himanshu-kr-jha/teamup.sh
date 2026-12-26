package webmail

// Calendar invitations as mail carries them (iMIP, RFC 6047; iTIP, RFC 5546):
// reading the text/calendar part of a message into the one event it is
// about, and writing the REPLY that answers it. Pure functions, so the
// samples Google Calendar, Outlook and Apple Calendar send are tested
// without an engine (testdata/*-request.ics).

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// iTIP methods TeamUp acts on.
const (
	MethodRequest = "REQUEST"
	MethodCancel  = "CANCEL"
	MethodReply   = "REPLY"
)

// Participation states, as iCalendar writes them (PARTSTAT).
const (
	PartAccepted    = "ACCEPTED"
	PartDeclined    = "DECLINED"
	PartTentative   = "TENTATIVE"
	PartNeedsAction = "NEEDS-ACTION"
)

// Party is somebody an event names: its organizer or an attendee.
type Party struct {
	Name    string
	Address string // lower case, without mailto:
	// Status is an attendee's PARTSTAT, upper case; "" for the organizer.
	Status string
}

// Invitation is the event an iMIP message is about.
type Invitation struct {
	Method      string
	UID         string
	Sequence    int
	Organizer   Party
	Attendees   []Party
	Title       string
	Location    string
	Description string
	Start, End  time.Time
	// AllDay is an event of whole days (DTSTART;VALUE=DATE); Start and End
	// are then midnight in Zone.
	AllDay bool
	// Zone is where the times are local: the TZID of DTSTART when it names
	// one, else UTC.
	Zone *time.Location
	// RRule is the event's RRULE value, "" for a one-off; ExDates the
	// occurrences it does not have.
	RRule   string
	ExDates []time.Time
	// Stamp is the event's DTSTAMP.
	Stamp time.Time
	// RecurrenceID names the one occurrence of a repeating event this is
	// about, when the calendar carries no master: one occurrence moved or
	// cancelled.
	RecurrenceID *time.Time
}

// errNoEvent is a calendar with no event TeamUp can read.
var errNoEvent = errors.New("webmail: the calendar has no event")

// ReadInvitation reads an iCalendar object: its METHOD and its one event,
// the master when a repeating event comes with moved occurrences. Times in
// a zone the system does not know by name (Outlook writes Windows names
// such as "India Standard Time") are read with the offset the object's own
// VTIMEZONE gives.
func ReadInvitation(raw []byte) (*Invitation, error) {
	cal, err := ical.NewDecoder(bytes.NewReader(raw)).Decode()
	if err != nil {
		return nil, fmt.Errorf("webmail: read the calendar: %w", err)
	}
	inv := &Invitation{Method: strings.ToUpper(strings.TrimSpace(propText(cal.Props, ical.PropMethod)))}
	zones := map[string]*ical.Component{}
	var event *ical.Component
	for _, c := range cal.Children {
		switch c.Name {
		case ical.CompTimezone:
			zones[propText(c.Props, ical.PropTimezoneID)] = c
		case ical.CompEvent:
			// The master, not a RECURRENCE-ID override, when there are both.
			if event == nil || (event.Props.Get(ical.PropRecurrenceID) != nil && c.Props.Get(ical.PropRecurrenceID) == nil) {
				event = c
			}
		}
	}
	if event == nil {
		return nil, errNoEvent
	}
	p := event.Props
	inv.UID = strings.TrimSpace(propText(p, ical.PropUID))
	if inv.UID == "" {
		return nil, errors.New("webmail: the event has no UID")
	}
	if seq := p.Get(ical.PropSequence); seq != nil {
		if n, err := strconv.Atoi(strings.TrimSpace(seq.Value)); err == nil && n >= 0 {
			inv.Sequence = n
		}
	}
	if rid := p.Get(ical.PropRecurrenceID); rid != nil {
		if t, err := when(rid, zoneOf(rid, zones)); err == nil {
			inv.RecurrenceID = &t
		}
	}
	inv.Title = strings.TrimSpace(propText(p, ical.PropSummary))
	inv.Location = strings.TrimSpace(propText(p, ical.PropLocation))
	inv.Description = strings.TrimSpace(propText(p, ical.PropDescription))
	if o := p.Get(ical.PropOrganizer); o != nil {
		inv.Organizer = party(o)
	}
	attendees := p.Values(ical.PropAttendee)
	for i := range attendees {
		pa := party(&attendees[i])
		if pa.Address != "" {
			inv.Attendees = append(inv.Attendees, pa)
		}
	}

	start := p.Get(ical.PropDateTimeStart)
	if start == nil {
		if inv.Method == MethodCancel || inv.Method == MethodReply {
			// A CANCEL or REPLY may name only the event; it needs no time.
			return inv, nil
		}
		return nil, errors.New("webmail: the event has no start")
	}
	inv.Zone = zoneOf(start, zones)
	inv.AllDay = start.ValueType() == ical.ValueDate || len(strings.TrimSpace(start.Value)) == len("20060102")
	if inv.Start, err = when(start, inv.Zone); err != nil {
		return nil, err
	}
	switch end := p.Get(ical.PropDateTimeEnd); {
	case end != nil:
		if inv.End, err = when(end, zoneOf(end, zones)); err != nil {
			return nil, err
		}
	case p.Get(ical.PropDuration) != nil:
		d, err := p.Get(ical.PropDuration).Duration()
		if err != nil {
			return nil, fmt.Errorf("webmail: the event's duration: %w", err)
		}
		inv.End = inv.Start.Add(d)
	case inv.AllDay:
		inv.End = inv.Start.AddDate(0, 0, 1)
	default:
		inv.End = inv.Start
	}
	if inv.End.Before(inv.Start) {
		inv.End = inv.Start
	}
	if r := p.Get(ical.PropRecurrenceRule); r != nil {
		inv.RRule = strings.TrimSpace(r.Value)
	}
	for _, ex := range p.Values(ical.PropExceptionDates) {
		loc := zoneOf(&ex, zones)
		for _, v := range strings.Split(ex.Value, ",") {
			one := ex
			one.Value = strings.TrimSpace(v)
			if t, err := when(&one, loc); err == nil {
				inv.ExDates = append(inv.ExDates, t)
			}
		}
	}
	if st := p.Get(ical.PropDateTimeStamp); st != nil {
		inv.Stamp, _ = when(st, time.UTC)
	}
	return inv, nil
}

// propText is a property's text, unescaped, or "".
func propText(p ical.Props, name string) string {
	prop := p.Get(name)
	if prop == nil {
		return ""
	}
	t, err := prop.Text()
	if err != nil {
		return prop.Value
	}
	return t
}

// party reads an ORGANIZER or ATTENDEE: its address from the mailto: value,
// whatever its case, and its name from CN.
func party(p *ical.Prop) Party {
	v := strings.TrimSpace(p.Value)
	if len(v) >= 7 && strings.EqualFold(v[:7], "mailto:") {
		v = v[7:]
	}
	if v == "" || !strings.Contains(v, "@") {
		if e := p.Params.Get(ical.ParamEmail); e != "" {
			v = e
		}
	}
	return Party{
		Name:    strings.TrimSpace(strings.Trim(p.Params.Get(ical.ParamCommonName), `"`)),
		Address: strings.ToLower(strings.TrimSpace(v)),
		Status:  strings.ToUpper(strings.TrimSpace(p.Params.Get(ical.ParamParticipationStatus))),
	}
}

// windowsZones are the Windows zone names Outlook and Exchange write as a
// TZID, for the zones TeamUp's people are most often in.
var windowsZones = map[string]string{
	"India Standard Time":          "Asia/Kolkata",
	"UTC":                          "UTC",
	"Coordinated Universal Time":   "UTC",
	"GMT Standard Time":            "Europe/London",
	"W. Europe Standard Time":      "Europe/Berlin",
	"Romance Standard Time":        "Europe/Paris",
	"Central Europe Standard Time": "Europe/Budapest",
	"Eastern Standard Time":        "America/New_York",
	"Central Standard Time":        "America/Chicago",
	"Mountain Standard Time":       "America/Denver",
	"Pacific Standard Time":        "America/Los_Angeles",
	"Singapore Standard Time":      "Asia/Singapore",
	"China Standard Time":          "Asia/Shanghai",
	"Tokyo Standard Time":          "Asia/Tokyo",
	"AUS Eastern Standard Time":    "Australia/Sydney",
	"Arabian Standard Time":        "Asia/Dubai",
	"Nepal Standard Time":          "Asia/Kathmandu",
	"Bangladesh Standard Time":     "Asia/Dhaka",
	"Sri Lanka Standard Time":      "Asia/Colombo",
}

// zoneOf is where a time property's value is local: its TZID by IANA name,
// by Windows name, or failing both as the fixed offset its VTIMEZONE gives
// (the STANDARD part's TZOFFSETTO); UTC when it names no zone.
func zoneOf(p *ical.Prop, zones map[string]*ical.Component) *time.Location {
	tzid := strings.Trim(strings.TrimSpace(p.Params.Get(ical.ParamTimezoneID)), `"`)
	if tzid == "" {
		return time.UTC
	}
	if loc, err := time.LoadLocation(tzid); err == nil {
		return loc
	}
	if name, ok := windowsZones[tzid]; ok {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	if vt, ok := zones[tzid]; ok {
		for _, part := range vt.Children {
			if part.Name != ical.CompTimezoneStandard {
				continue
			}
			if off, ok := parseOffset(propText(part.Props, ical.PropTimezoneOffsetTo)); ok {
				return time.FixedZone(tzid, off)
			}
		}
	}
	return time.UTC
}

// parseOffset reads a UTC offset as iCalendar writes it: "+0530", "-0800".
func parseOffset(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if len(s) != 5 && len(s) != 7 {
		return 0, false
	}
	sign := 1
	switch s[0] {
	case '-':
		sign = -1
	case '+':
	default:
		return 0, false
	}
	h, err1 := strconv.Atoi(s[1:3])
	m, err2 := strconv.Atoi(s[3:5])
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return sign * (h*3600 + m*60), true
}

// when reads a DATE or DATE-TIME value: a UTC time ending in Z as UTC, any
// other as local to loc.
func when(p *ical.Prop, loc *time.Location) (time.Time, error) {
	v := strings.TrimSpace(p.Value)
	var t time.Time
	var err error
	switch {
	case len(v) == len("20060102"):
		t, err = time.ParseInLocation("20060102", v, loc)
	case strings.HasSuffix(v, "Z"):
		t, err = time.ParseInLocation("20060102T150405Z", v, time.UTC)
	default:
		t, err = time.ParseInLocation("20060102T150405", v, loc)
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("webmail: the event's time %q: %w", v, err)
	}
	return t, nil
}

// Attendee is the attendee of the invitation who is one of addresses (any
// case), and false when none of them was invited by name (sent to a list,
// or as Bcc).
func (inv *Invitation) Attendee(addresses []string) (Party, bool) {
	for _, a := range inv.Attendees {
		for _, mine := range addresses {
			if strings.EqualFold(a.Address, strings.TrimSpace(mine)) {
				return a, true
			}
		}
	}
	return Party{}, false
}

// Partstat is the PARTSTAT of a response word: accepted, tentative or
// declined; "" for anything else.
func Partstat(response string) string {
	switch response {
	case ResponseAccepted:
		return PartAccepted
	case ResponseTentative:
		return PartTentative
	case ResponseDeclined:
		return PartDeclined
	}
	return ""
}

// ResponseOf is the response word of a PARTSTAT, "" for one that answers
// nothing (NEEDS-ACTION, DELEGATED).
func ResponseOf(partstat string) string {
	switch strings.ToUpper(partstat) {
	case PartAccepted:
		return ResponseAccepted
	case PartTentative:
		return ResponseTentative
	case PartDeclined:
		return ResponseDeclined
	}
	return ""
}

// Response words, as the routes and the database write them.
const (
	ResponseAccepted  = "accepted"
	ResponseTentative = "tentative"
	ResponseDeclined  = "declined"
)

// WriteReply is the iTIP REPLY by which attendee answers the invitation
// with partstat: the same UID and SEQUENCE, the organizer, the attendee
// alone with their answer, and the event's times so a calendar that
// matches on them finds it.
func WriteReply(inv *Invitation, attendee Party, partstat string, stamp time.Time) (string, error) {
	if inv.UID == "" || inv.Organizer.Address == "" || attendee.Address == "" {
		return "", errors.New("webmail: a reply needs the event's UID, its organizer and the attendee")
	}
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropProductID, "-//TeamUp//Mail//EN")
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropCalendarScale, "GREGORIAN")
	cal.Props.SetText(ical.PropMethod, MethodReply)

	ev := ical.NewEvent()
	ev.Props.SetText(ical.PropUID, inv.UID)
	seq := ical.NewProp(ical.PropSequence)
	seq.Value = strconv.Itoa(inv.Sequence)
	ev.Props.Set(seq)
	ev.Props.SetDateTime(ical.PropDateTimeStamp, stamp.UTC())
	if !inv.Start.IsZero() {
		if inv.AllDay {
			ev.Props.SetDate(ical.PropDateTimeStart, inv.Start)
			ev.Props.SetDate(ical.PropDateTimeEnd, inv.End)
		} else {
			ev.Props.SetDateTime(ical.PropDateTimeStart, inv.Start.UTC())
			ev.Props.SetDateTime(ical.PropDateTimeEnd, inv.End.UTC())
		}
	}
	if inv.Title != "" {
		ev.Props.SetText(ical.PropSummary, inv.Title)
	}
	org := ical.NewProp(ical.PropOrganizer)
	org.Value = "mailto:" + inv.Organizer.Address
	if inv.Organizer.Name != "" {
		org.Params.Set(ical.ParamCommonName, OneLine(inv.Organizer.Name))
	}
	ev.Props.Set(org)
	att := ical.NewProp(ical.PropAttendee)
	att.Value = "mailto:" + attendee.Address
	att.Params.Set(ical.ParamParticipationStatus, partstat)
	if attendee.Name != "" {
		att.Params.Set(ical.ParamCommonName, OneLine(attendee.Name))
	}
	ev.Props.Set(att)
	cal.Children = append(cal.Children, ev.Component)

	var b bytes.Buffer
	if err := ical.NewEncoder(&b).Encode(cal); err != nil {
		return "", fmt.Errorf("webmail: write the reply: %w", err)
	}
	return b.String(), nil
}
