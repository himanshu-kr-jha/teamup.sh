package calendar

// How the calendar places invitations by mail (stage 7): days of whole-day
// events on their person's clock, EXDATEs of whole-day series by date, and
// a hostile rule kept in the database read quickly as one occurrence.

import (
	"testing"
	"time"
)

// A repeating event of whole days: its EXDATE (a date) takes the right day
// out, and each day starts at midnight in Kolkata for a person there.
func TestAllDaySeriesSkipsItsExDatesByDate(t *testing.T) {
	start := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC) // Monday
	end := start.AddDate(0, 0, 1)
	ex := []time.Time{time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)}
	kolkata, _ := time.LoadLocation("Asia/Kolkata")
	from := time.Date(2027, 1, 1, 0, 0, 0, 0, kolkata)
	to := time.Date(2027, 1, 26, 0, 0, 0, 0, kolkata)
	got := occurrences(start, end, "UTC", "FREQ=WEEKLY", ex, true, "Asia/Kolkata", from, to)
	var days []string
	for _, oc := range got {
		if oc[0].Location().String() != "Asia/Kolkata" || oc[0].Hour() != 0 || oc[1].Sub(oc[0]) != 24*time.Hour {
			t.Errorf("a day from midnight in Kolkata: %v to %v", oc[0], oc[1])
		}
		days = append(days, oc[0].Format("2006-01-02"))
	}
	want := []string{"2027-01-04", "2027-01-18", "2027-01-25"}
	if len(days) != len(want) || days[0] != want[0] || days[1] != want[1] || days[2] != want[2] {
		t.Errorf("days %v, want %v", days, want)
	}
}

// A rule kept from before this code, or put in the database by hand, that
// this reader does not repeat is read at once as its first occurrence.
func TestAStoredHostileRuleIsOneOccurrence(t *testing.T) {
	start := time.Date(2027, 1, 15, 9, 0, 0, 0, time.UTC)
	from := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	for _, rule := range []string{"FREQ=SECONDLY", "FREQ=MINUTELY;INTERVAL=1", "FREQ=YEARLY;BYEASTER=0", "FREQ=DAILY;BYSETPOS=1", "garbage"} {
		begun := time.Now()
		got := occurrences(start, start.Add(time.Hour), "UTC", rule, nil, false, "", from, to)
		if len(got) != 1 || !got[0][0].Equal(start) {
			t.Errorf("%s: %v", rule, got)
		}
		if took := time.Since(begun); took > 100*time.Millisecond {
			t.Errorf("%s took %v", rule, took)
		}
	}
}
