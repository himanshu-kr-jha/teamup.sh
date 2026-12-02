package recurrence

import (
	"strings"
	"testing"
	"time"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func date(t *testing.T, s string) Date {
	t.Helper()
	d, err := ParseDate(s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func dates(occ []Occurrence) string {
	out := make([]string, len(occ))
	for i, o := range occ {
		out[i] = o.Date.String()
	}
	return strings.Join(out, " ")
}

// all is every occurrence up to a far limit.
func all(s Series) []Occurrence {
	return s.Between(time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC))
}

func TestTenOClockStaysTenOClockAcrossDaylightSaving(t *testing.T) {
	ny := zone(t, "America/New_York")
	// Clocks go back on Sunday 1 November 2026 in New York.
	s := Series{Rule: Rule{Freq: Weekly, Interval: 1, Weekdays: []time.Weekday{time.Tuesday}, Count: 3},
		Zone: ny, First: date(t, "2026-10-27"), Hour: 10, Duration: 30 * time.Minute}
	occ := all(s)
	if got := dates(occ); got != "2026-10-27 2026-11-03 2026-11-10" {
		t.Fatalf("dates: %s", got)
	}
	for _, o := range occ {
		if l := o.Start.In(ny); l.Hour() != 10 || l.Minute() != 0 {
			t.Errorf("%s starts at %s local", o.Date, l.Format("15:04"))
		}
	}
	// The same local time is a different instant once the offset changes.
	if gap := occ[1].Start.Sub(occ[0].Start); gap != 7*24*time.Hour+time.Hour {
		t.Errorf("a week across the change is %v", gap)
	}
	if occ[0].End.Sub(occ[0].Start) != 30*time.Minute {
		t.Error("each occurrence lasts the duration")
	}
}

func TestATimeSkippedWhenClocksGoForwardComesOutAnHourLater(t *testing.T) {
	london := zone(t, "Europe/London")
	// 01:30 does not exist in London on Sunday 28 March 2027.
	s := Series{Rule: Rule{Freq: Daily, Interval: 1, Count: 3}, Zone: london, First: date(t, "2027-03-27"), Hour: 1, Minute: 30, Duration: time.Hour}
	occ := all(s)
	got := []string{}
	for _, o := range occ {
		got = append(got, o.Start.In(london).Format("2006-01-02 15:04 MST"))
	}
	want := "2027-03-27 01:30 GMT|2027-03-28 02:30 BST|2027-03-29 01:30 BST"
	if strings.Join(got, "|") != want {
		t.Errorf("got %v", got)
	}
}

func TestEveryWeekdayIsMondayToFriday(t *testing.T) {
	s := Series{Rule: Rule{Freq: Weekly, Interval: 1, Weekdays: []time.Weekday{time.Friday, time.Monday, time.Tuesday, time.Wednesday, time.Thursday}},
		Zone: time.UTC, First: date(t, "2026-12-04"), Hour: 9, Duration: 15 * time.Minute}
	occ := s.Between(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC))
	if got := dates(occ); got != "2026-12-04 2026-12-07 2026-12-08 2026-12-09 2026-12-10 2026-12-11" {
		t.Errorf("dates: %s", got)
	}
	if p := s.Pattern(); p != "Every weekday (Monday to Friday)" {
		t.Errorf("pattern %q", p)
	}
	if r := s.RRULE(); r != "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR;WKST=MO" {
		t.Errorf("rrule %q", r)
	}
}

func TestEveryTwoWeeksCountsWeeksFromTheFirst(t *testing.T) {
	s := Series{Rule: Rule{Freq: Weekly, Interval: 2, Weekdays: []time.Weekday{time.Tuesday, time.Thursday}, Count: 5},
		Zone: time.UTC, First: date(t, "2026-12-03"), Hour: 16, Duration: 30 * time.Minute}
	// The Tuesday of the first week is before the first date, so not counted.
	if got := dates(all(s)); got != "2026-12-03 2026-12-15 2026-12-17 2026-12-29 2026-12-31" {
		t.Errorf("dates: %s", got)
	}
	if p := s.Summary(); p != "Every 2 weeks on Tuesday and Thursday, 5 times" {
		t.Errorf("summary %q", p)
	}
	if r := s.RRULE(); r != "FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,TH;COUNT=5;WKST=MO" {
		t.Errorf("rrule %q", r)
	}
}

func TestMonthlyOnThe31stSkipsShortMonths(t *testing.T) {
	s := Series{Rule: Rule{Freq: Monthly, Interval: 1, MonthlyBy: ByDay, Count: 4}, Zone: time.UTC, First: date(t, "2027-01-31"), Hour: 11, Duration: time.Hour}
	// RFC 5545: a date a month does not have is no occurrence; Google does the same.
	if got := dates(all(s)); got != "2027-01-31 2027-03-31 2027-05-31 2027-07-31" {
		t.Errorf("dates: %s", got)
	}
	if p := s.Pattern(); p != "Monthly on the 31st" {
		t.Errorf("pattern %q", p)
	}
	if r := s.RRULE(); r != "FREQ=MONTHLY;BYMONTHDAY=31;COUNT=4" {
		t.Errorf("rrule %q", r)
	}
}

func TestMonthlyOnTheSecondTuesdayAndTheLastFriday(t *testing.T) {
	second := Series{Rule: Rule{Freq: Monthly, Interval: 1, MonthlyBy: ByWeekday, Count: 3}, Zone: time.UTC, First: date(t, "2026-12-08"), Hour: 10, Duration: time.Hour}
	if got := dates(all(second)); got != "2026-12-08 2027-01-12 2027-02-09" {
		t.Errorf("second Tuesday: %s", got)
	}
	if p := second.Pattern(); p != "Monthly on the second Tuesday" {
		t.Errorf("pattern %q", p)
	}
	if r := second.RRULE(); r != "FREQ=MONTHLY;BYDAY=2TU;COUNT=3" {
		t.Errorf("rrule %q", r)
	}
	last := Series{Rule: Rule{Freq: Monthly, Interval: 1, MonthlyBy: ByLastWeekday, Count: 3}, Zone: time.UTC, First: date(t, "2026-12-25"), Hour: 10, Duration: time.Hour}
	if got := dates(all(last)); got != "2026-12-25 2027-01-29 2027-02-26" {
		t.Errorf("last Friday: %s", got)
	}
	if r := last.RRULE(); r != "FREQ=MONTHLY;BYDAY=-1FR;COUNT=3" {
		t.Errorf("rrule %q", r)
	}
	if p := last.Pattern(); p != "Monthly on the last Friday" {
		t.Errorf("pattern %q", p)
	}
}

func TestUntilIncludesTheLastDateAndIsWrittenInUTC(t *testing.T) {
	kolkata := zone(t, "Asia/Kolkata")
	until := date(t, "2026-12-17")
	s := Series{Rule: Rule{Freq: Weekly, Interval: 1, Weekdays: []time.Weekday{time.Tuesday, time.Thursday}, Until: &until},
		Zone: kolkata, First: date(t, "2026-12-08"), Hour: 16, Duration: 30 * time.Minute}
	if got := dates(all(s)); got != "2026-12-08 2026-12-10 2026-12-15 2026-12-17" {
		t.Errorf("dates: %s", got)
	}
	// 16:00 IST is 10:30 UTC.
	if r := s.RRULE(); r != "FREQ=WEEKLY;BYDAY=TU,TH;UNTIL=20261217T103000Z;WKST=MO" {
		t.Errorf("rrule %q", r)
	}
	if got := s.Sentence(); got != "Every Tuesday and Thursday, 4:00 PM - 4:30 PM IST, until 17 December 2026" {
		t.Errorf("sentence %q", got)
	}
}

func TestNormalizeStartsOnTheFirstDateTheRuleFallsOn(t *testing.T) {
	s := Series{Rule: Rule{Freq: Weekly, Interval: 1, Weekdays: []time.Weekday{time.Tuesday, time.Thursday}}, Zone: time.UTC, First: date(t, "2026-12-02"), Hour: 9}
	n, ok := s.Normalize()
	if !ok || n.First != date(t, "2026-12-03") {
		t.Errorf("a Wednesday pick starts on the Thursday: %v %v", n.First, ok)
	}
	until := date(t, "2026-12-02")
	s.Until = &until
	if _, ok := s.Normalize(); ok {
		t.Error("a rule that ends before its first day has no occurrence")
	}
	never := Series{Rule: Rule{Freq: Monthly, Interval: 12, MonthlyBy: ByDay}, Zone: time.UTC, First: Date{2027, time.February, 30}, Hour: 9}
	if _, ok := never.Normalize(); ok {
		t.Error("the 30th of February every year never happens, and searching for it ends")
	}
}

func TestIndexOfAndIsOccurrence(t *testing.T) {
	s := Series{Rule: Rule{Freq: Weekly, Interval: 1, Weekdays: []time.Weekday{time.Monday, time.Wednesday}}, Zone: time.UTC, First: date(t, "2026-12-07"), Hour: 9}
	if i := s.IndexOf(date(t, "2026-12-16")); i != 3 {
		t.Errorf("index %d", i)
	}
	if s.IndexOf(date(t, "2026-12-15")) != -1 || s.IsOccurrence(date(t, "2026-12-15")) {
		t.Error("a Tuesday is not an occurrence")
	}
	if !s.IsOccurrence(date(t, "2026-12-09")) {
		t.Error("a Wednesday is")
	}
}

func TestEachStopsAtTheLimitAndTheCount(t *testing.T) {
	s := Series{Rule: Rule{Freq: Daily, Interval: 3}, Zone: time.UTC, First: date(t, "2026-12-01"), Hour: 8, Duration: time.Hour}
	var got []string
	s.Each(time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC), func(o Occurrence) bool {
		got = append(got, o.Date.String())
		return true
	})
	// A start exactly at the limit is included.
	if strings.Join(got, " ") != "2026-12-01 2026-12-04 2026-12-07 2026-12-10" {
		t.Errorf("got %v", got)
	}
	if p := s.Pattern(); p != "Every 3 days" {
		t.Errorf("pattern %q", p)
	}
	if r := s.RRULE(); r != "FREQ=DAILY;INTERVAL=3" {
		t.Errorf("rrule %q", r)
	}
}

func TestValidate(t *testing.T) {
	until := date(t, "2027-01-01")
	for _, tc := range []struct {
		rule Rule
		ok   bool
	}{
		{Rule{Freq: Daily, Interval: 1}, true},
		{Rule{Freq: Weekly, Interval: 1}, false},
		{Rule{Freq: Weekly, Interval: 1, Weekdays: []time.Weekday{time.Monday, time.Monday}}, false},
		{Rule{Freq: Monthly, Interval: 1, MonthlyBy: "year"}, false},
		{Rule{Freq: Daily, Interval: 0}, false},
		{Rule{Freq: Daily, Interval: 13}, false},
		{Rule{Freq: "yearly", Interval: 1}, false},
		{Rule{Freq: Daily, Interval: 1, Until: &until, Count: 3}, false},
		{Rule{Freq: Daily, Interval: 1, Count: 1000}, false},
		{Rule{Freq: Monthly, Interval: 1, MonthlyBy: ByLastWeekday, Count: 999}, true},
	} {
		if err := tc.rule.Validate(); (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc.rule, err)
		}
	}
}

func TestWordsForDaysAndLists(t *testing.T) {
	for n, want := range map[int]string{1: "1st", 2: "2nd", 3: "3rd", 4: "4th", 11: "11th", 12: "12th", 13: "13th", 21: "21st", 22: "22nd", 23: "23rd", 31: "31st"} {
		if got := DayOfMonth(n); got != want {
			t.Errorf("%d: %s", n, got)
		}
	}
	if List([]string{"Monday", "Wednesday", "Friday"}) != "Monday, Wednesday and Friday" {
		t.Error("three days")
	}
	s := Series{Rule: Rule{Freq: Daily, Interval: 1, Count: 1}, Zone: time.UTC}
	if s.Summary() != "Every day, once" {
		t.Errorf("summary %q", s.Summary())
	}
}
