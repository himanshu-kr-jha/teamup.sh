// Package recurrence is the rule a recurring meeting repeats by: which local
// dates it falls on, at what local time, in its own time zone, and how that
// reads to a person and to a calendar (an RFC 5545 RRULE).
//
// It is a deliberately small subset of RFC 5545, the one a person picks from a
// list: every day or every n days, weekly (or every n weeks) on chosen days,
// monthly on the same date or on the same weekday of the month (the second
// Tuesday, the last Friday). It ends never, on a date, or after a number of
// occurrences. Everything here is pure: no database, no clock.
package recurrence

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Freq is how often the rule repeats.
type Freq string

const (
	Daily   Freq = "daily"
	Weekly  Freq = "weekly"
	Monthly Freq = "monthly"
)

// How a monthly rule repeats.
const (
	// ByDay is the same date each month, the 14th. A month without that date,
	// February for the 30th, has no occurrence, as RFC 5545 says and Google
	// Calendar does.
	ByDay = "day"
	// ByWeekday is the same ordinal weekday, the second Tuesday.
	ByWeekday = "weekday"
	// ByLastWeekday is the last such weekday of the month, the last Friday.
	ByLastWeekday = "lastweekday"
)

const (
	// MaxInterval is the most periods between two occurrences.
	MaxInterval = 12
	// MaxCount is the most occurrences a rule that ends after a number may have.
	MaxCount = 999
)

// Date is a calendar date with no time and no zone.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// ParseDate reads "2006-01-02".
func ParseDate(s string) (Date, error) {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return Date{}, fmt.Errorf("not a date: %q", s)
	}
	return DateOf(t), nil
}

// DateOf is the date t falls on in its own location.
func DateOf(t time.Time) Date { return Date{t.Year(), t.Month(), t.Day()} }

func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day) }

func (d Date) t() time.Time { return time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC) }

// AddDays is the date n days later (or earlier).
func (d Date) AddDays(n int) Date { return DateOf(d.t().AddDate(0, 0, n)) }

func (d Date) Weekday() time.Weekday { return d.t().Weekday() }

func (d Date) Before(o Date) bool { return d.t().Before(o.t()) }

func (d Date) After(o Date) bool { return d.t().After(o.t()) }

// DaysUntil is how many days from d to o.
func (d Date) DaysUntil(o Date) int { return int(o.t().Sub(d.t()).Hours() / 24) }

func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// Rule is how a series repeats.
type Rule struct {
	Freq     Freq
	Interval int
	// Weekdays is the days of a weekly rule.
	Weekdays []time.Weekday
	// MonthlyBy is ByDay, ByWeekday or ByLastWeekday, for a monthly rule.
	MonthlyBy string
	// Until is the last local date an occurrence may fall on; Count is the most
	// occurrences. At most one of them is set; neither means it never ends.
	Until *Date
	Count int
}

// Series is a rule anchored at its first occurrence: a local date and time in
// a zone, and how long each occurrence lasts.
type Series struct {
	Rule
	Zone *time.Location
	// First is the date of the first occurrence, which always fits the rule
	// (see Normalize).
	First        Date
	Hour, Minute int
	Duration     time.Duration
}

// Occurrence is one time the series happens.
type Occurrence struct {
	// Index counts from 0 at the first occurrence.
	Index      int
	Date       Date
	Start, End time.Time
}

// Validate refuses a rule that cannot be followed, with a reason a person can read.
func (r Rule) Validate() error {
	if r.Interval < 1 || r.Interval > MaxInterval {
		return fmt.Errorf("repeat every 1 to %d periods", MaxInterval)
	}
	switch r.Freq {
	case Daily:
	case Weekly:
		if len(r.Weekdays) == 0 {
			return errors.New("pick at least one day of the week for it to repeat on")
		}
		seen := map[time.Weekday]bool{}
		for _, d := range r.Weekdays {
			if d < time.Sunday || d > time.Saturday || seen[d] {
				return errors.New("the days of the week are not right")
			}
			seen[d] = true
		}
	case Monthly:
		if r.MonthlyBy != ByDay && r.MonthlyBy != ByWeekday && r.MonthlyBy != ByLastWeekday {
			return errors.New("a monthly meeting repeats on the same date or the same weekday")
		}
	default:
		return errors.New("repeat daily, weekly or monthly")
	}
	if r.Until != nil && r.Count != 0 {
		return errors.New("end on a date or after a number of meetings, not both")
	}
	if r.Count < 0 || r.Count > MaxCount {
		return fmt.Errorf("a series can end after at most %d meetings", MaxCount)
	}
	return nil
}

// at is the instant a local date and the series' time of day name. A time
// that does not exist on that date, skipped when clocks go forward, comes out
// as the same wall-clock reading in the new offset, which is an hour later.
func (s Series) at(d Date) time.Time {
	return time.Date(d.Year, d.Month, d.Day, s.Hour, s.Minute, 0, 0, s.Zone)
}

// weekdaysSorted is a weekly rule's days from Monday, the RFC's default week start.
func (r Rule) weekdaysSorted() []time.Weekday {
	days := append([]time.Weekday(nil), r.Weekdays...)
	sort.Slice(days, func(i, j int) bool { return isoDay(days[i]) < isoDay(days[j]) })
	return days
}

func isoDay(d time.Weekday) int {
	if d == time.Sunday {
		return 7
	}
	return int(d)
}

// candidates calls yield with each date the rule falls on, in order, from the
// period containing first, until yield returns false or the dates pass last.
// first itself is not checked against the rule.
func (s Series) candidates(last Date, yield func(Date) bool) {
	switch s.Freq {
	case Daily:
		for d := s.First; !d.After(last); d = d.AddDays(s.Interval) {
			if !yield(d) {
				return
			}
		}
	case Weekly:
		monday := s.First.AddDays(-(isoDay(s.First.Weekday()) - 1))
		days := s.weekdaysSorted()
		for week := monday; !week.After(last); week = week.AddDays(7 * s.Interval) {
			for _, wd := range days {
				d := week.AddDays(isoDay(wd) - 1)
				if d.Before(s.First) {
					continue
				}
				if d.After(last) || !yield(d) {
					return
				}
			}
		}
	case Monthly:
		wd := s.First.Weekday()
		nth := (s.First.Day-1)/7 + 1
		for k := 0; ; k += s.Interval {
			y, m := s.First.Year, s.First.Month+time.Month(k)
			norm := time.Date(y, m, 1, 12, 0, 0, 0, time.UTC)
			y, m = norm.Year(), norm.Month()
			if (Date{y, m, 1}).After(last) {
				return
			}
			var day int
			switch s.MonthlyBy {
			case ByWeekday:
				first := int(wd-time.Date(y, m, 1, 12, 0, 0, 0, time.UTC).Weekday()+7)%7 + 1
				day = first + 7*(nth-1)
			case ByLastWeekday:
				end := daysIn(y, m)
				day = end - int(time.Date(y, m, end, 12, 0, 0, 0, time.UTC).Weekday()-wd+7)%7
			default:
				day = s.First.Day
			}
			if day > daysIn(y, m) {
				continue
			}
			d := Date{y, m, day}
			if d.Before(s.First) {
				continue
			}
			if d.After(last) || !yield(d) {
				return
			}
		}
	}
}

// farthest is as far as any search goes, so that a rule that never matches
// (the 31st every twelve months from April) cannot loop for ever.
func (s Series) farthest() Date { return s.First.AddDays(366 * 40) }

// Each calls yield with every occurrence in order, from the first, until yield
// returns false, the rule ends, or the occurrences pass limit (a start after
// limit is not given).
func (s Series) Each(limit time.Time, yield func(Occurrence) bool) {
	last := DateOf(limit.In(s.Zone)).AddDays(1)
	if s.Until != nil && s.Until.Before(last) {
		last = *s.Until
	}
	if f := s.farthest(); f.Before(last) {
		last = f
	}
	i := 0
	s.candidates(last, func(d Date) bool {
		if s.Count > 0 && i >= s.Count {
			return false
		}
		start := s.at(d)
		if start.After(limit) {
			return false
		}
		o := Occurrence{Index: i, Date: d, Start: start, End: start.Add(s.Duration)}
		i++
		return yield(o)
	})
}

// Between is every occurrence starting in [from, to).
func (s Series) Between(from, to time.Time) []Occurrence {
	var out []Occurrence
	s.Each(to, func(o Occurrence) bool {
		if !o.Start.Before(to) {
			return false
		}
		if !o.Start.Before(from) {
			out = append(out, o)
		}
		return true
	})
	return out
}

// Normalize moves First to the first date the rule really falls on, on or
// after it, as an iCalendar DTSTART must be: a weekly rule on Tuesday and
// Thursday picked on a Wednesday starts on the Thursday. ok is false when the
// rule never falls on any date (it ends before it begins).
func (s Series) Normalize() (Series, bool) {
	found := false
	s.candidates(s.farthest(), func(d Date) bool {
		if s.Until != nil && d.After(*s.Until) {
			return false
		}
		s.First, found = d, true
		return false
	})
	return s, found
}

// IsOccurrence says whether the rule falls on this date, ignoring Count.
func (s Series) IsOccurrence(d Date) bool {
	hit := false
	s.candidates(d, func(c Date) bool {
		if c == d {
			hit = true
			return false
		}
		return !c.After(d)
	})
	return hit
}

// IndexOf is how many occurrences come before the one on date d, or -1 when d
// is not an occurrence.
func (s Series) IndexOf(d Date) int {
	i, found := 0, -1
	s.candidates(d, func(c Date) bool {
		if c == d {
			found = i
			return false
		}
		i++
		return true
	})
	return found
}

// ── how it reads ─────────────────────────────────────────────────────────

var ordinals = map[int]string{1: "first", 2: "second", 3: "third", 4: "fourth", 5: "fifth"}

// nthOf is "the second Tuesday" of the first date, or "the last Tuesday".
func (s Series) nthOf() string {
	wd := s.First.Weekday().String()
	if s.MonthlyBy == ByLastWeekday {
		return "the last " + wd
	}
	return "the " + ordinals[(s.First.Day-1)/7+1] + " " + wd
}

// DayOfMonth is "1st", "2nd", "14th", "31st".
func DayOfMonth(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}

// List joins names as "a", "a and b", "a, b and c".
func List(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func isWorkweek(days []time.Weekday) bool {
	if len(days) != 5 {
		return false
	}
	for _, d := range days {
		if d == time.Saturday || d == time.Sunday {
			return false
		}
	}
	return true
}

// Pattern is how it repeats, without the time or the end: "Every Tuesday and
// Thursday", "Every weekday", "Every 2 weeks on Monday", "Monthly on the 14th".
func (s Series) Pattern() string {
	switch s.Freq {
	case Daily:
		if s.Interval == 1 {
			return "Every day"
		}
		return fmt.Sprintf("Every %d days", s.Interval)
	case Weekly:
		days := s.weekdaysSorted()
		if s.Interval == 1 && isWorkweek(days) {
			return "Every weekday (Monday to Friday)"
		}
		if s.Interval == 1 && len(days) == 7 {
			return "Every day"
		}
		names := make([]string, len(days))
		for i, d := range days {
			names[i] = d.String()
		}
		if s.Interval == 1 {
			return "Every " + List(names)
		}
		return fmt.Sprintf("Every %d weeks on %s", s.Interval, List(names))
	case Monthly:
		on := "the " + DayOfMonth(s.First.Day)
		if s.MonthlyBy != ByDay {
			on = s.nthOf()
		}
		if s.Interval == 1 {
			return "Monthly on " + on
		}
		return fmt.Sprintf("Every %d months on %s", s.Interval, on)
	}
	return ""
}

// Ending is ", until 31 March 2027", ", 10 times", or "".
func (s Series) Ending() string {
	switch {
	case s.Until != nil:
		return ", until " + s.Until.t().Format("2 January 2006")
	case s.Count == 1:
		return ", once"
	case s.Count > 1:
		return fmt.Sprintf(", %d times", s.Count)
	}
	return ""
}

// Summary is the pattern and the end: "Every Tuesday, until 31 March 2027".
func (s Series) Summary() string { return s.Pattern() + s.Ending() }

// Sentence is the whole of it as an email says it: "Every Tuesday and
// Thursday, 4:00 PM - 4:30 PM IST, until 31 March 2027". The time is the
// series' own, in its zone, named by its abbreviation on the first date.
func (s Series) Sentence() string {
	start := s.at(s.First)
	end := start.Add(s.Duration)
	span := start.Format("3:04 PM") + " - " + end.Format("3:04 PM")
	return s.Pattern() + ", " + span + " " + ZoneName(start) + s.Ending()
}

// ZoneName is the zone's short name at t, "IST" or "CET", or "GMT+4" where the
// zone has no name of its own and Go writes "+04".
func ZoneName(t time.Time) string {
	name, offset := t.Zone()
	if name != "" && name[0] != '+' && name[0] != '-' {
		return name
	}
	sign := "+"
	if offset < 0 {
		sign, offset = "-", -offset
	}
	out := "GMT" + sign + strconv.Itoa(offset/3600)
	if m := offset % 3600 / 60; m != 0 {
		out += fmt.Sprintf(":%02d", m)
	}
	return out
}

// ── as a calendar reads it ───────────────────────────────────────────────

var icalDay = map[time.Weekday]string{
	time.Monday: "MO", time.Tuesday: "TU", time.Wednesday: "WE", time.Thursday: "TH",
	time.Friday: "FR", time.Saturday: "SA", time.Sunday: "SU",
}

// RRULE is the rule as RFC 5545 writes it, without the "RRULE:" name. UNTIL is
// in UTC, as it must be when DTSTART has a TZID: the instant the last date's
// occurrence starts, so that date is included.
func (s Series) RRULE() string {
	parts := []string{"FREQ=" + strings.ToUpper(string(s.Freq))}
	if s.Interval > 1 {
		parts = append(parts, "INTERVAL="+strconv.Itoa(s.Interval))
	}
	switch s.Freq {
	case Weekly:
		days := s.weekdaysSorted()
		codes := make([]string, len(days))
		for i, d := range days {
			codes[i] = icalDay[d]
		}
		parts = append(parts, "BYDAY="+strings.Join(codes, ","))
	case Monthly:
		switch s.MonthlyBy {
		case ByWeekday:
			parts = append(parts, fmt.Sprintf("BYDAY=%d%s", (s.First.Day-1)/7+1, icalDay[s.First.Weekday()]))
		case ByLastWeekday:
			parts = append(parts, "BYDAY=-1"+icalDay[s.First.Weekday()])
		default:
			parts = append(parts, "BYMONTHDAY="+strconv.Itoa(s.First.Day))
		}
	}
	switch {
	case s.Until != nil:
		parts = append(parts, "UNTIL="+s.at(*s.Until).UTC().Format("20060102T150405Z"))
	case s.Count > 0:
		parts = append(parts, "COUNT="+strconv.Itoa(s.Count))
	}
	if s.Freq == Weekly {
		parts = append(parts, "WKST=MO")
	}
	return strings.Join(parts, ";")
}

// StartOf is the instant the occurrence on date d starts, by the rule.
func (s Series) StartOf(d Date) time.Time { return s.at(d) }
