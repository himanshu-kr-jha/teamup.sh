package mail

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// unfold reads an iCalendar object back into its content lines, as a calendar
// does: CRLF followed by a space continues the line before.
func unfold(t *testing.T, ics string) []string {
	t.Helper()
	if !strings.HasSuffix(ics, "\r\n") {
		t.Error("the object does not end with CRLF")
	}
	for _, l := range strings.Split(strings.TrimSuffix(ics, "\r\n"), "\r\n") {
		if len(l) > 75 {
			t.Errorf("a line is %d octets: %q", len(l), l)
		}
		if strings.Contains(l, "\n") {
			t.Errorf("a bare line feed in %q", l)
		}
	}
	return strings.Split(strings.ReplaceAll(strings.TrimSuffix(ics, "\r\n"), "\r\n ", ""), "\r\n")
}

// prop is a content line split into its parameters and value.
type prop struct {
	params map[string]string
	value  string
}

// props parses an event's content lines by name. BEGIN and END keep the last.
func props(t *testing.T, ics string) map[string]prop {
	t.Helper()
	out := map[string]prop{}
	for _, l := range unfold(t, ics) {
		// The value starts after the first colon outside a quoted parameter.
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
		p := prop{params: map[string]string{}, value: l[at+1:]}
		for _, kv := range head[1:] {
			k, v, _ := strings.Cut(kv, "=")
			p.params[k] = strings.Trim(v, `"`)
		}
		name := head[0]
		if _, seen := out[name]; seen && name != "BEGIN" && name != "END" {
			t.Errorf("%s twice", name)
		}
		out[name] = p
	}
	return out
}

func unescape(s string) string {
	return strings.NewReplacer(`\\`, `\`, `\;`, ";", `\,`, ",", `\n`, "\n", `\N`, "\n").Replace(s)
}

func TestAnInvitationReadsBackAsTheMeeting(t *testing.T) {
	start := time.Date(2026, 12, 2, 16, 0, 0, 0, time.FixedZone("IST", 5*3600+1800))
	ev := Event{
		UID: "1b4e28ba-2fa1-11d2-883f-0016d3cca427@teamup.example.test", Sequence: 3,
		Stamp: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Start: start, End: start.Add(30 * time.Minute),
		Summary:     `Quarterly review; budget, hiring \ next steps - ` + strings.Repeat("très long ", 8),
		Description: "Olivia Owner from Acme invites you.\n\nJoin: https://teamup.example.test/join/abc",
		URL:         "https://teamup.example.test/join/abc",
		Organizer:   Person{Name: "Owner, Olivia", Email: "olivia@acme.example.test"},
		Attendee:    Person{Email: "pat@outside.example.test"},
	}
	p := props(t, ev.ICS())

	checks := map[string]string{
		"METHOD": "REQUEST", "VERSION": "2.0", "SEQUENCE": "3", "STATUS": "CONFIRMED",
		"UID":     ev.UID,
		"DTSTART": "20261202T103000Z", "DTEND": "20261202T110000Z", "DTSTAMP": "20261201T090000Z",
		"URL": ev.URL, "LOCATION": ev.URL,
	}
	for name, want := range checks {
		if got := p[name].value; got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if got := unescape(p["SUMMARY"].value); got != ev.Summary {
		t.Errorf("SUMMARY came back as %q", got)
	}
	if got := unescape(p["DESCRIPTION"].value); got != ev.Description {
		t.Errorf("DESCRIPTION came back as %q", got)
	}
	if o := p["ORGANIZER"]; o.value != "mailto:olivia@acme.example.test" || o.params["CN"] != "Owner, Olivia" {
		t.Errorf("ORGANIZER %+v", o)
	}
	a := p["ATTENDEE"]
	if a.value != "mailto:pat@outside.example.test" || a.params["RSVP"] != "TRUE" || a.params["PARTSTAT"] != "NEEDS-ACTION" {
		t.Errorf("ATTENDEE %+v", a)
	}
}

func TestACancellationTakesTheSameEventAway(t *testing.T) {
	ev := Event{UID: "x@y", Sequence: 4, Cancelled: true, Start: time.Now(), End: time.Now().Add(time.Hour), Summary: "Pitch"}
	p := props(t, ev.ICS())
	if p["METHOD"].value != "CANCEL" || p["STATUS"].value != "CANCELLED" || p["SEQUENCE"].value != "4" || p["UID"].value != "x@y" {
		t.Errorf("cancel: %+v", p)
	}
}

// Folding never cuts a character in two, so a long title in any script survives.
func TestFoldingKeepsCharactersWhole(t *testing.T) {
	long := "SUMMARY:" + strings.Repeat("会議の議題", 30)
	folded := fold(long)
	for _, l := range strings.Split(strings.TrimSuffix(folded, "\r\n"), "\r\n") {
		if len(l) > 75 {
			t.Errorf("line of %d octets", len(l))
		}
		if !strings.HasPrefix(l, "SUMMARY") && !strings.HasPrefix(l, " ") {
			t.Errorf("continuation without a space: %q", l)
		}
		if !utf8.ValidString(strings.TrimPrefix(l, " ")) {
			t.Errorf("a character was cut: %q", l)
		}
	}
	if strings.ReplaceAll(strings.TrimSuffix(folded, "\r\n"), "\r\n ", "") != long {
		t.Error("unfolding does not give the line back")
	}
}
