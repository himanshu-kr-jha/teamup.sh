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
	netmail "net/mail"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"

	"github.com/teamup/teamup/internal/icalrule"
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
	// RepeatsUnsupported says the event has an RRULE TeamUp does not repeat
	// (a part it does not read, or a start before 1900), so it is kept as
	// one occurrence.
	RepeatsUnsupported bool
	// RepeatEnd is the last start the rule can give (UNTIL, or the COUNT-th
	// start), zero when it never ends or does not repeat.
	RepeatEnd time.Time
	// RecurrenceID names the one occurrence of a repeating event this is
	// about, when the calendar carries no master: one occurrence moved or
	// cancelled.
	RecurrenceID *time.Time
}

// errNoEvent is a calendar with no event TeamUp can read.
var errNoEvent = errors.New("webmail: the calendar has no event")

// errNoMethod is a calendar with no METHOD: a file of events to save, not
// an invitation (iTIP, RFC 5546, needs one).
var errNoMethod = errors.New("webmail: the calendar has no METHOD, so it is no invitation")

// maxExDates is the most EXDATEs kept of one event.
const maxExDates = 500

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
	if inv.Method == "" {
		return nil, errNoMethod
	}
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
		// Exactly one address: the REPLY goes to it, and nothing in an
		// invitation may make TeamUp write to several.
		if inv.Organizer.Address != "" {
			a, err := netmail.ParseAddress(inv.Organizer.Address)
			if err != nil || a.Name != "" || !strings.EqualFold(a.Address, inv.Organizer.Address) {
				return nil, errors.New("webmail: the event's ORGANIZER is not one address")
			}
		}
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
	inv.AllDay = start.ValueType() == ical.ValueDate || len(strings.TrimSpace(start.Value)) == len("20060102")
	inv.Zone = zoneOf(start, zones)
	if inv.AllDay {
		// A day is a date, not an instant: kept at midnight UTC, and placed
		// on each reader's own clock when read.
		inv.Zone = time.UTC
	}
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
		rule, err := icalrule.Parse(r.Value, inv.Zone)
		if err != nil || !icalrule.Repeatable(inv.Start) {
			inv.RepeatsUnsupported = true
		} else {
			inv.RRule = strings.TrimSpace(r.Value)
			inv.RepeatEnd = rule.End(inv.Start, inv.Zone)
		}
	}
	for _, ex := range p.Values(ical.PropExceptionDates) {
		loc := zoneOf(&ex, zones)
		for _, v := range strings.Split(ex.Value, ",") {
			one := ex
			one.Value = strings.TrimSpace(v)
			t, err := when(&one, loc)
			if err != nil {
				continue
			}
			if inv.AllDay {
				t = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
			}
			if len(inv.ExDates) < maxExDates {
				inv.ExDates = append(inv.ExDates, t)
			}
		}
	}
	if st := p.Get(ical.PropDateTimeStamp); st != nil {
		inv.Stamp, _ = when(st, time.UTC)
	}
	return inv, nil
}

// propText is a property's whole text value, unescaped, or "". It is
// lenient as calendars are: a comma that should have been escaped is kept
// as part of the text rather than cutting it there.
func propText(p ical.Props, name string) string {
	prop := p.Get(name)
	if prop == nil {
		return ""
	}
	return unescapeText(prop.Value)
}

// unescapeText undoes iCalendar's TEXT escapes (RFC 5545, 3.3.11).
func unescapeText(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c != '\\' || i == len(v)-1 {
			b.WriteByte(c)
			continue
		}
		i++
		switch v[i] {
		case 'n', 'N':
			b.WriteByte('\n')
		default:
			b.WriteByte(v[i])
		}
	}
	return b.String()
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

// legacyZones are old IANA names CLDR still gives, and the names the
// zone database now uses for them.
var legacyZones = map[string]string{
	"Asia/Calcutta": "Asia/Kolkata", "Asia/Katmandu": "Asia/Kathmandu", "Asia/Rangoon": "Asia/Yangon",
	"Asia/Saigon": "Asia/Ho_Chi_Minh", "Etc/UTC": "UTC",
}

// zoneOf is where a time property's value is local: its TZID by IANA name,
// by Windows name (the CLDR table), or failing both the IANA zone whose
// standard and daylight offsets are the ones the object's own VTIMEZONE
// gives, so a repeating event still follows its daylight saving; a fixed
// offset only when no zone matches; UTC when it names no zone.
func zoneOf(p *ical.Prop, zones map[string]*ical.Component) *time.Location {
	tzid := strings.Trim(strings.TrimSpace(p.Params.Get(ical.ParamTimezoneID)), `"`)
	if tzid == "" {
		return time.UTC
	}
	if loc, err := time.LoadLocation(tzid); err == nil {
		return loc
	}
	if name, ok := windowsZones[tzid]; ok {
		if alias, ok := legacyZones[name]; ok {
			name = alias
		}
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	vt, ok := zones[tzid]
	if !ok {
		return time.UTC
	}
	std, dst, hasStd, hasDst := 0, 0, false, false
	for _, part := range vt.Children {
		off, ok := parseOffset(propText(part.Props, ical.PropTimezoneOffsetTo))
		if !ok {
			continue
		}
		switch part.Name {
		case ical.CompTimezoneStandard:
			std, hasStd = off, true
		case ical.CompTimezoneDaylight:
			dst, hasDst = off, true
		}
	}
	if !hasStd {
		return time.UTC
	}
	if !hasDst {
		dst = std
	}
	if loc := zoneWithOffsets(std, dst); loc != nil {
		return loc
	}
	return time.FixedZone(tzid, std)
}

// zoneWithOffsets is a zone of the CLDR table whose offsets in January and
// July are a VTIMEZONE's standard and daylight ones, or nil. A northern
// zone has daylight saving in July, a southern one in January.
func zoneWithOffsets(std, dst int) *time.Location {
	names := make([]string, 0, len(windowsZones))
	for _, n := range windowsZones {
		if alias, ok := legacyZones[n]; ok {
			n = alias
		}
		names = append(names, n)
	}
	sort.Strings(names)
	year := time.Now().Year()
	for _, n := range names {
		loc, err := time.LoadLocation(n)
		if err != nil {
			continue
		}
		_, jan := time.Date(year, 1, 15, 12, 0, 0, 0, loc).Zone()
		_, jul := time.Date(year, 7, 15, 12, 0, 0, 0, loc).Zone()
		if (jan == std && jul == dst) || (std != dst && jan == dst && jul == std) {
			return loc
		}
	}
	return nil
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
		// A date names a day wherever it is read.
		t, err = time.ParseInLocation("20060102", v, time.UTC)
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
		org.Params.Set(ical.ParamCommonName, paramText(inv.Organizer.Name))
	}
	ev.Props.Set(org)
	att := ical.NewProp(ical.PropAttendee)
	att.Value = "mailto:" + attendee.Address
	att.Params.Set(ical.ParamParticipationStatus, partstat)
	if attendee.Name != "" {
		att.Params.Set(ical.ParamCommonName, paramText(attendee.Name))
	}
	ev.Props.Set(att)
	cal.Children = append(cal.Children, ev.Component)

	var b bytes.Buffer
	if err := ical.NewEncoder(&b).Encode(cal); err != nil {
		return "", fmt.Errorf("webmail: write the reply: %w", err)
	}
	return b.String(), nil
}

// paramText is a name as a parameter value can carry it: one line, and no
// double quote, which iCalendar has no way to escape in a parameter.
func paramText(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(OneLine(s), `"`, "'"))
}
