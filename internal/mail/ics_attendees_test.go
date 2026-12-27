package mail

import (
	"strings"
	"testing"
	"time"
)

// attendeeLines is every ATTENDEE of an event, unfolded, in order.
func attendeeLines(t *testing.T, ics string) []string {
	t.Helper()
	var out []string
	for _, l := range unfold(t, ics) {
		if strings.HasPrefix(l, "ATTENDEE;") || strings.HasPrefix(l, "ATTENDEE:") {
			out = append(out, l)
		}
	}
	return out
}

// An invitation can name everybody taking part, each with what is known of
// their answer: the organizer as having accepted, as Google Calendar writes
// it, the others as invited or as they answered.
func TestAnEventListsEveryAttendeeWithTheirAnswer(t *testing.T) {
	start := time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)
	ev := Event{
		UID: "m1@teamup.example", Stamp: start, Start: start, End: start.Add(30 * time.Minute), Summary: "Pitch",
		Organizer: Person{Name: "Olga Organizer", Email: "olga@acme.test"},
		Attendees: []Attendee{
			{Person: Person{Name: "Olga Organizer", Email: "olga@acme.test"}, PartStat: PartStatAccepted},
			{Person: Person{Name: "Mia Member, Sales", Email: "mia@acme.test"}},
			{Person: Person{Email: "pat@client.test"}, PartStat: PartStatDeclined, RSVP: true},
			{Person: Person{Email: "lee@agency.test"}, PartStat: PartStatTentative, RSVP: true},
			{Person: Person{Name: `Sam "the" Guest`, Email: "sam@else.test"}, RSVP: true},
		},
	}
	got := attendeeLines(t, ev.ICS())
	want := []string{
		"ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=ACCEPTED;RSVP=FALSE;CN=Olga Organizer:mailto:olga@acme.test",
		`ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=FALSE;CN="Mia Member, Sales":mailto:mia@acme.test`,
		"ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=DECLINED;RSVP=TRUE;CN=pat@client.test:mailto:pat@client.test",
		"ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=TENTATIVE;RSVP=TRUE;CN=lee@agency.test:mailto:lee@agency.test",
		"ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE;CN=Sam 'the' Guest:mailto:sam@else.test",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("attendees:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// A cancellation names the same people.
	ev.Cancelled = true
	if c := attendeeLines(t, ev.ICS()); strings.Join(c, "\n") != strings.Join(want, "\n") {
		t.Errorf("the cancellation names other people:\n%s", strings.Join(c, "\n"))
	}
}

// An event given the one person it is for, and no list, names that person
// alone, as every invitation did before the list.
func TestAnEventForOnePersonStillNamesThemAlone(t *testing.T) {
	start := time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)
	ev := Event{UID: "m1@teamup.example", Stamp: start, Start: start, End: start.Add(time.Hour), Summary: "Pitch",
		Organizer: Person{Name: "Olga", Email: "olga@acme.test"}, Attendee: Person{Email: "pat@client.test"}}
	got := attendeeLines(t, ev.ICS())
	if len(got) != 1 || got[0] != "ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE;CN=pat@client.test:mailto:pat@client.test" {
		t.Errorf("one attendee: %q", got)
	}
}

// PartStatOf reads TeamUp's stored answer words.
func TestPartStatOfAStoredAnswer(t *testing.T) {
	for word, want := range map[string]string{"accepted": "ACCEPTED", "declined": "DECLINED", "tentative": "TENTATIVE", "": "NEEDS-ACTION", "odd": "NEEDS-ACTION"} {
		if got := PartStatOf(word); got != want {
			t.Errorf("%q: %q, want %q", word, got, want)
		}
	}
}
