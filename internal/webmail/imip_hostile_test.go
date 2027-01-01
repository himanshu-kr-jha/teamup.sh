package webmail

// Invitations nobody should trust, and invitations real clients write
// loosely (review of stage 7, 26 December 2026). Pure functions.

import (
	"os"
	"testing"
	"time"
)

// A hostile RRULE (every minute; Easter in year zero; every day since year
// zero) is kept as one occurrence, and the card says the repeats are not
// shown; reading it is instant.
func TestHostileRulesAreKeptAsOneOccurrence(t *testing.T) {
	for _, name := range []string{"hostile-rrule-minutely.ics", "hostile-rrule-easter.ics", "hostile-year-zero.ics"} {
		begun := time.Now()
		inv := readSample(t, name)
		if inv.RRule != "" || !inv.RepeatsUnsupported {
			t.Errorf("%s: rule %q, unsupported %v", name, inv.RRule, inv.RepeatsUnsupported)
		}
		if took := time.Since(begun); took > 100*time.Millisecond {
			t.Errorf("%s took %v", name, took)
		}
	}
}

// An ORGANIZER that is several addresses is not an invitation: TeamUp never
// writes its REPLY to a list somebody else chose.
func TestOrganizerMustBeOneAddress(t *testing.T) {
	raw, err := os.ReadFile("testdata/hostile-organizer-list.ics")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadInvitation(raw); err == nil {
		t.Error("an ORGANIZER of three addresses was read")
	}
}

// A calendar with no METHOD is a file of events, not an invitation.
func TestNoMethodIsNoInvitation(t *testing.T) {
	raw, err := os.ReadFile("testdata/no-method.ics")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReadInvitation(raw); err == nil {
		t.Error("a calendar without METHOD was read as an invitation")
	}
}

// A title with a comma nobody escaped is kept whole, as calendars show it;
// a Windows zone CLDR knows is read by its IANA name.
func TestLenientTextAndWindowsZones(t *testing.T) {
	inv := readSample(t, "lenient-summary.ics")
	if inv.Title != "Lunch, then planning; bring numbers" || inv.Location != "Room 4, second floor" {
		t.Errorf("title %q location %q", inv.Title, inv.Location)
	}
	if inv.Zone.String() != "Europe/Warsaw" || !inv.Start.Equal(time.Date(2027, 1, 15, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("Central European Standard Time: %v %v", inv.Zone, inv.Start.UTC())
	}
}

// A zone known only by its VTIMEZONE keeps its daylight saving: a weekly
// meeting at 10:00 stays at 10:00 after the clocks change on 28 March 2027.
func TestZoneFromVTimezoneKeepsDaylightSaving(t *testing.T) {
	inv := readSample(t, "vtimezone-only.ics")
	_, jan := time.Date(2027, 1, 15, 12, 0, 0, 0, inv.Zone).Zone()
	_, jul := time.Date(2027, 7, 15, 12, 0, 0, 0, inv.Zone).Zone()
	if jan != 3600 || jul != 7200 {
		t.Fatalf("the zone %v has offsets %d and %d", inv.Zone, jan, jul)
	}
	if !inv.Start.Equal(time.Date(2027, 3, 18, 9, 0, 0, 0, time.UTC)) || inv.RRule != "FREQ=WEEKLY;COUNT=3" {
		t.Errorf("start %v rule %q", inv.Start.UTC(), inv.RRule)
	}
	if want := time.Date(2027, 4, 1, 8, 0, 0, 0, time.UTC); !inv.RepeatEnd.Equal(want) {
		t.Errorf("the third start is 10:00 summer time, %v; got %v", want, inv.RepeatEnd.UTC())
	}
}

// An event of whole days reads as its dates, at midnight UTC, wherever the
// server is.
func TestAllDayReadsAsDates(t *testing.T) {
	inv := readSample(t, "apple-request.ics")
	if inv.Start.Location() != time.UTC || inv.Start.Format("2006-01-02T15:04") != "2027-01-20T00:00" || inv.End.Format("2006-01-02") != "2027-01-22" {
		t.Errorf("dates %v to %v", inv.Start, inv.End)
	}
}

// A name with a double quote (which a parameter cannot carry) still answers.
func TestReplyFromANameWithQuotes(t *testing.T) {
	inv := readSample(t, "google-request.ics")
	out, err := WriteReply(inv, Party{Name: `Asha "Ash" Patel`, Address: "asha@teamup.test"}, PartDeclined, time.Now())
	if err != nil {
		t.Fatalf("the reply: %v", err)
	}
	back, err := ReadInvitation([]byte(out))
	if err != nil || len(back.Attendees) != 1 || back.Attendees[0].Name != "Asha 'Ash' Patel" || back.Attendees[0].Status != PartDeclined {
		t.Errorf("read back: %+v %v", back, err)
	}
}
