package mail

import (
	"strings"
	"testing"
	"time"
)

// component is one BEGIN ... END block of a parsed iCalendar object.
type component struct {
	name  string
	props []struct {
		name   string
		params map[string]string
		value  string
	}
	children []*component
}

func (c *component) get(name string) (string, map[string]string, bool) {
	for _, p := range c.props {
		if p.name == name {
			return p.value, p.params, true
		}
	}
	return "", nil, false
}

func (c *component) all(name string) []*component {
	var out []*component
	for _, k := range c.children {
		if k.name == name {
			out = append(out, k)
		}
	}
	return out
}

// parseCalendar reads an iCalendar object back into its components, as a calendar
// program does, failing on anything malformed.
func parseCalendar(t *testing.T, ics string) *component {
	t.Helper()
	root := &component{name: "ROOT"}
	stack := []*component{root}
	for _, l := range unfold(t, ics) {
		inQuote, at := false, -1
		for i, r := range l {
			if r == '"' {
				inQuote = !inQuote
			}
			if r == ':' && !inQuote {
				at = i
				break
			}
		}
		if at < 0 {
			t.Fatalf("no value in %q", l)
		}
		head := strings.Split(l[:at], ";")
		value := l[at+1:]
		top := stack[len(stack)-1]
		switch head[0] {
		case "BEGIN":
			c := &component{name: value}
			top.children = append(top.children, c)
			stack = append(stack, c)
			continue
		case "END":
			if top.name != value {
				t.Fatalf("END:%s closes %s", value, top.name)
			}
			stack = stack[:len(stack)-1]
			continue
		}
		params := map[string]string{}
		for _, kv := range head[1:] {
			k, v, _ := strings.Cut(kv, "=")
			params[k] = strings.Trim(v, `"`)
		}
		top.props = append(top.props, struct {
			name   string
			params map[string]string
			value  string
		}{head[0], params, value})
	}
	if len(stack) != 1 || len(root.children) != 1 || root.children[0].name != "VCALENDAR" {
		t.Fatalf("not one VCALENDAR: %d open, %d top", len(stack), len(root.children))
	}
	return root.children[0]
}

func load(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// A weekly series sent with one occurrence moved and one cancelled: one
// VCALENDAR, the zone once, the series with its rule and the cancelled one
// excluded, and the moved one as its own event with the same UID.
func TestASeriesReadsBackWithItsRuleExceptionsAndOverride(t *testing.T) {
	ny := load(t, "America/New_York")
	first := time.Date(2026, 10, 27, 10, 0, 0, 0, ny)
	cancelled := time.Date(2026, 11, 3, 10, 0, 0, 0, ny)
	movedFrom := time.Date(2026, 11, 10, 10, 0, 0, 0, ny)
	movedTo := time.Date(2026, 11, 10, 14, 30, 0, 0, ny)
	base := Event{UID: "series-1@teamup.example.test", Sequence: 2, Stamp: time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC),
		Summary: "Design review", URL: "https://teamup.example.test/join/abc", Zone: ny,
		Organizer: Person{Name: "Olivia Owner", Email: "olivia@acme.example.test"}, Attendee: Person{Email: "pat@outside.example.test"}}
	series := base
	series.Start, series.End = first, first.Add(30*time.Minute)
	series.RRule = "FREQ=WEEKLY;BYDAY=TU;COUNT=10;WKST=MO"
	series.ExDates = []time.Time{cancelled}
	override := base
	override.RecurrenceID = &movedFrom
	override.Start, override.End = movedTo, movedTo.Add(45*time.Minute)

	cal := parseCalendar(t, ICS("REQUEST", series, override))
	if m, _, _ := cal.get("METHOD"); m != "REQUEST" {
		t.Errorf("method %q", m)
	}

	zones := cal.all("VTIMEZONE")
	if len(zones) != 1 {
		t.Fatalf("%d zones", len(zones))
	}
	if id, _, _ := zones[0].get("TZID"); id != "America/New_York" {
		t.Errorf("TZID %q", id)
	}
	want := map[string][4]string{
		// kind: DTSTART, RRULE, from, to
		"DAYLIGHT": {"20260308T020000", "FREQ=YEARLY;BYMONTH=3;BYDAY=2SU", "-0500", "-0400"},
		"STANDARD": {"20261101T020000", "FREQ=YEARLY;BYMONTH=11;BYDAY=1SU", "-0400", "-0500"},
	}
	for kind, w := range want {
		obs := zones[0].all(kind)
		if len(obs) != 1 {
			t.Fatalf("%d %s", len(obs), kind)
		}
		for i, name := range []string{"DTSTART", "RRULE", "TZOFFSETFROM", "TZOFFSETTO"} {
			if got, _, _ := obs[0].get(name); got != w[i] {
				t.Errorf("%s %s = %q, want %q", kind, name, got, w[i])
			}
		}
	}

	events := cal.all("VEVENT")
	if len(events) != 2 {
		t.Fatalf("%d events", len(events))
	}
	master, moved := events[0], events[1]
	for _, e := range events {
		if uid, _, _ := e.get("UID"); uid != base.UID {
			t.Errorf("UID %q", uid)
		}
		if seq, _, _ := e.get("SEQUENCE"); seq != "2" {
			t.Errorf("SEQUENCE %q", seq)
		}
	}
	check := func(e *component, name, value string) {
		t.Helper()
		got, params, ok := e.get(name)
		if !ok || got != value || params["TZID"] != "America/New_York" {
			t.Errorf("%s = %q %v, want %q in New York time", name, got, params, value)
		}
	}
	check(master, "DTSTART", "20261027T100000")
	check(master, "DTEND", "20261027T103000")
	check(master, "EXDATE", "20261103T100000")
	if r, _, _ := master.get("RRULE"); r != series.RRule {
		t.Errorf("RRULE %q", r)
	}
	if _, _, ok := master.get("RECURRENCE-ID"); ok {
		t.Error("the series itself has no RECURRENCE-ID")
	}
	check(moved, "RECURRENCE-ID", "20261110T100000")
	check(moved, "DTSTART", "20261110T143000")
	check(moved, "DTEND", "20261110T151500")
	if _, _, ok := moved.get("RRULE"); ok {
		t.Error("an occurrence does not repeat")
	}
}

// One occurrence called off on its own is a CANCEL naming it, and nothing else.
func TestCancellingOneOccurrenceNamesItByItsRecurrenceID(t *testing.T) {
	kolkata := load(t, "Asia/Kolkata")
	at := time.Date(2026, 12, 15, 16, 0, 0, 0, kolkata)
	ev := Event{UID: "s@t", Sequence: 5, Cancelled: true, Zone: kolkata, RecurrenceID: &at, Start: at, End: at.Add(30 * time.Minute), Summary: "Sync"}
	cal := parseCalendar(t, ev.ICS())
	if m, _, _ := cal.get("METHOD"); m != "CANCEL" {
		t.Errorf("method %q", m)
	}
	zone := cal.all("VTIMEZONE")[0]
	std := zone.all("STANDARD")
	if len(std) != 1 || len(zone.all("DAYLIGHT")) != 0 {
		t.Fatalf("India has one offset all year")
	}
	if off, _, _ := std[0].get("TZOFFSETTO"); off != "+0530" {
		t.Errorf("offset %q", off)
	}
	if name, _, _ := std[0].get("TZNAME"); name != "IST" {
		t.Errorf("name %q", name)
	}
	e := cal.all("VEVENT")[0]
	if v, p, _ := e.get("RECURRENCE-ID"); v != "20261215T160000" || p["TZID"] != "Asia/Kolkata" {
		t.Errorf("RECURRENCE-ID %q %v", v, p)
	}
	if s, _, _ := e.get("STATUS"); s != "CANCELLED" {
		t.Errorf("status %q", s)
	}
}

func TestAnEventWithoutAZoneStaysInUTC(t *testing.T) {
	ev := Event{UID: "x@y", Start: time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC), End: time.Date(2026, 12, 2, 11, 0, 0, 0, time.UTC)}
	cal := parseCalendar(t, ev.ICS())
	if len(cal.all("VTIMEZONE")) != 0 {
		t.Error("no zone needed")
	}
	if v, p, _ := cal.all("VEVENT")[0].get("DTSTART"); v != "20261202T103000Z" || len(p) != 0 {
		t.Errorf("DTSTART %q %v", v, p)
	}
}

func TestOffsetsAreWrittenAsRFC5545Does(t *testing.T) {
	for secs, want := range map[int]string{19800: "+0530", -14400: "-0400", 0: "+0000", 20700: "+0545", -34200: "-0930"} {
		if got := offsetText(secs); got != want {
			t.Errorf("%d: %s", secs, got)
		}
	}
}
