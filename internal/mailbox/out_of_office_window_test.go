package mailbox

// The automatic reply's days are the person's days: leave from 22 to 26
// December in Kolkata starts at midnight there on the 22nd and ends at the
// last second of the 26th there, not at UTC's midnights, which for an IST
// company would start the reply at 05:30 and stop it at 05:29 the day after.

import (
	"testing"
	"time"
	// The zones are in the test binary, so the test runs the same anywhere.
	_ "time/tzdata"
)

func TestOutOfOfficeDaysAreThePersonsDays(t *testing.T) {
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	from, to := vacationWindow("2026-12-22", "2026-12-26", kolkata)
	if want := time.Date(2026, 12, 21, 18, 30, 0, 0, time.UTC); !from.Equal(want) {
		t.Errorf("starts at midnight in Kolkata on the 22nd: %s, want %s", from.UTC(), want)
	}
	if want := time.Date(2026, 12, 26, 18, 29, 59, 0, time.UTC); !to.Equal(want) {
		t.Errorf("ends at the last second of the 26th in Kolkata: %s, want %s", to.UTC(), want)
	}

	from, to = vacationWindow("2026-12-22", "2026-12-26", nil)
	if !from.Equal(time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)) || !to.Equal(time.Date(2026, 12, 26, 23, 59, 59, 0, time.UTC)) {
		t.Errorf("a person with no time zone has UTC's days: %s to %s", from, to)
	}

	// A day the clocks change on is still the whole day.
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	_, to = vacationWindow("2026-03-28", "2026-03-29", london)
	if want := time.Date(2026, 3, 29, 22, 59, 59, 0, time.UTC); !to.Equal(want) {
		t.Errorf("the day summer time starts ends at 23:59:59 local: %s, want %s", to.UTC(), want)
	}
}
