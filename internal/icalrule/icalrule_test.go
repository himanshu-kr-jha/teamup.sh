package icalrule

// The bounded RRULE reader: what calendars send repeats as they mean it,
// across daylight saving, and what an attacker sends is refused or answered
// quickly, never hanging or crashing a calendar read.

import (
	"errors"
	"testing"
	"time"
)

func must(t *testing.T, loc *time.Location, rule string) *Rule {
	t.Helper()
	r, err := Parse(rule, loc)
	if err != nil {
		t.Fatalf("parse %q: %v", rule, err)
	}
	return r
}

func days(list []time.Time) []string {
	out := make([]string, len(list))
	for i, t := range list {
		out[i] = t.Format("2006-01-02 15:04 MST")
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Google's weekly meeting keeps 10:00 in New York across the change to
// daylight saving on 14 March 2027.
func TestWeeklyKeepsTheHourAcrossDaylightSaving(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	r := must(t, ny, "FREQ=WEEKLY;BYDAY=TH")
	start := time.Date(2027, 3, 4, 10, 0, 0, 0, ny)
	got := days(r.Between(start, ny, time.Hour, start, start.AddDate(0, 0, 21), 0))
	want := []string{"2027-03-04 10:00 EST", "2027-03-11 10:00 EST", "2027-03-18 10:00 EDT"}
	if !equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Outlook's "second Tuesday of every month", in London across the change
// back from summer time.
func TestMonthlyOrdinalWeekday(t *testing.T) {
	ldn, _ := time.LoadLocation("Europe/London")
	r := must(t, ldn, "FREQ=MONTHLY;INTERVAL=1;BYDAY=2TU;WKST=SU")
	start := time.Date(2027, 9, 14, 9, 30, 0, 0, ldn)
	got := days(r.Between(start, ldn, time.Hour, start, time.Date(2027, 12, 1, 0, 0, 0, 0, ldn), 0))
	want := []string{"2027-09-14 09:30 BST", "2027-10-12 09:30 BST", "2027-11-09 09:30 GMT"}
	if !equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// The last Friday, a day of the month that some months lack, COUNT and
// UNTIL, every other week, and a yearly birthday.
func TestRulesCalendarsSend(t *testing.T) {
	utc := time.UTC
	cases := []struct {
		rule  string
		start time.Time
		to    time.Time
		want  []string
	}{
		{"FREQ=MONTHLY;BYDAY=-1FR", time.Date(2027, 1, 29, 8, 0, 0, 0, utc), time.Date(2027, 4, 1, 0, 0, 0, 0, utc),
			[]string{"2027-01-29 08:00 UTC", "2027-02-26 08:00 UTC", "2027-03-26 08:00 UTC"}},
		{"FREQ=MONTHLY;BYMONTHDAY=31;COUNT=3", time.Date(2027, 1, 31, 8, 0, 0, 0, utc), time.Date(2028, 1, 1, 0, 0, 0, 0, utc),
			[]string{"2027-01-31 08:00 UTC", "2027-03-31 08:00 UTC", "2027-05-31 08:00 UTC"}},
		{"FREQ=DAILY;UNTIL=20270103", time.Date(2027, 1, 1, 8, 0, 0, 0, utc), time.Date(2027, 2, 1, 0, 0, 0, 0, utc),
			[]string{"2027-01-01 08:00 UTC", "2027-01-02 08:00 UTC", "2027-01-03 08:00 UTC"}},
		{"FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE", time.Date(2027, 1, 4, 8, 0, 0, 0, utc), time.Date(2027, 1, 25, 0, 0, 0, 0, utc),
			[]string{"2027-01-04 08:00 UTC", "2027-01-06 08:00 UTC", "2027-01-18 08:00 UTC", "2027-01-20 08:00 UTC"}},
		{"FREQ=YEARLY", time.Date(2024, 2, 29, 0, 0, 0, 0, utc), time.Date(2029, 1, 1, 0, 0, 0, 0, utc),
			[]string{"2024-02-29 00:00 UTC", "2028-02-29 00:00 UTC"}},
		{"FREQ=YEARLY;BYMONTH=11;BYDAY=4TH", time.Date(2027, 11, 25, 12, 0, 0, 0, utc), time.Date(2029, 12, 1, 0, 0, 0, 0, utc),
			[]string{"2027-11-25 12:00 UTC", "2028-11-23 12:00 UTC", "2029-11-22 12:00 UTC"}},
	}
	for _, c := range cases {
		r := must(t, utc, c.rule)
		if got := days(r.Between(c.start, utc, time.Hour, c.start, c.to, 0)); !equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.rule, got, c.want)
		}
	}
}

// A window long after the start is reached without walking every day.
func TestAFarWindowIsReachedQuickly(t *testing.T) {
	r := must(t, time.UTC, "FREQ=DAILY")
	start := time.Date(1950, 1, 1, 9, 0, 0, 0, time.UTC)
	from := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	got := r.Between(start, time.UTC, time.Hour, from, from.AddDate(0, 0, 3), 0)
	if len(got) != 3 || got[0].Format("2006-01-02") != "2027-01-01" {
		t.Errorf("got %v", days(got))
	}
}

// Every hostile rule from the review is refused at intake or answered in a
// moment, and none panics.
func TestHostileRulesAreRefusedOrBounded(t *testing.T) {
	refused := []string{
		"FREQ=MINUTELY", "FREQ=SECONDLY", "FREQ=HOURLY;INTERVAL=1",
		"FREQ=YEARLY;BYEASTER=0", "FREQ=YEARLY;BYSETPOS=1;BYDAY=MO", "FREQ=YEARLY;BYWEEKNO=20",
		"FREQ=DAILY;BYHOUR=1,2,3", "FREQ=YEARLY;BYYEARDAY=100", "FREQ=MONTHLY;BYDAY=9MO",
		"FREQ=WEEKLY;BYMONTHDAY=1", "FREQ=YEARLY;BYDAY=20MO", "RSCALE=GREGORIAN;FREQ=YEARLY",
	}
	for _, rule := range refused {
		if _, err := Parse(rule, time.UTC); err == nil {
			t.Errorf("%s was accepted", rule)
		} else if rule != "FREQ=MONTHLY;BYDAY=9MO" && !errors.Is(err, ErrUnsupported) {
			t.Logf("%s: %v", rule, err)
		}
	}
	bad := []string{"", "FREQ=DAILY;INTERVAL=0", "FREQ=DAILY;INTERVAL=-1", "FREQ=DAILY;COUNT=99999999",
		"FREQ=DAILY;COUNT=2;UNTIL=20270101", "FREQ=DAILY;FREQ=WEEKLY", "FREQ=MONTHLY;BYMONTHDAY=0", "FREQ=DAILY;BYMONTH=13"}
	for _, rule := range bad {
		if _, err := Parse(rule, time.UTC); err == nil {
			t.Errorf("%q was accepted", rule)
		}
	}
	// Accepted, but never true: February 30th, every day for 40 years.
	slow := []struct {
		rule  string
		start time.Time
	}{
		{"FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30", time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"FREQ=MONTHLY;BYMONTHDAY=30;BYMONTH=2", time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=30", time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"FREQ=DAILY;COUNT=10000", time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"FREQ=DAILY", time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"FREQ=DAILY", time.Date(-5, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"FREQ=YEARLY;INTERVAL=1000", time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)},
	}
	from := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, s := range slow {
		r := must(t, time.UTC, s.rule)
		begun := time.Now()
		got := r.Between(s.start, time.UTC, time.Hour, from, from.AddDate(0, 3, 0), 0)
		if took := time.Since(begun); took > 200*time.Millisecond {
			t.Errorf("%s took %v", s.rule, took)
		}
		if len(got) > MaxResults {
			t.Errorf("%s gave %d", s.rule, len(got))
		}
		_ = r.End(s.start, time.UTC)
	}
	if Repeatable(time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC)) || Repeatable(time.Date(2201, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Error("a start before 1900 or after 2200 does not repeat")
	}
}

// End is UNTIL, the COUNT-th start, or nothing for a rule that never ends.
func TestEnd(t *testing.T) {
	start := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	if e := must(t, time.UTC, "FREQ=WEEKLY;COUNT=3").End(start, time.UTC); !e.Equal(start.AddDate(0, 0, 14)) {
		t.Errorf("count: %v", e)
	}
	if e := must(t, time.UTC, "FREQ=WEEKLY").End(start, time.UTC); !e.IsZero() {
		t.Errorf("never: %v", e)
	}
	if e := must(t, time.UTC, "FREQ=DAILY;UNTIL=20270105T090000Z").End(start, time.UTC); !e.Equal(time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("until: %v", e)
	}
}
