// Package icalrule repeats an event that came by mail: a small, bounded
// reading of iCalendar's RRULE (RFC 5545, 3.3.10) for the rules calendars
// really send. FREQ is DAILY, WEEKLY, MONTHLY or YEARLY, with INTERVAL,
// COUNT, UNTIL, BYDAY (with an ordinal for MONTHLY and YEARLY), BYMONTHDAY,
// BYMONTH and WKST; any other part is refused, and the event is then kept as
// one occurrence.
//
// A rule arrives from anybody who can send mail, so nothing here trusts it:
// every expansion has a hard budget of steps and of results, a start before
// 1900 or after 2200 does not repeat, and a panic is recovered. It replaces
// a general RRULE library whose open bugs let one message hang or crash
// every read of somebody's calendar.
package icalrule

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrUnsupported is a rule that uses a part this package does not read.
var ErrUnsupported = errors.New("icalrule: the rule uses a part TeamUp does not repeat")

// Limits on what one rule may ask for, and one read may do.
const (
	maxInterval = 1000
	maxCount    = 10000
	maxList     = 62
	// maxSteps bounds the candidate days one expansion looks at.
	maxSteps = 20000
	// MaxResults is the most occurrences one expansion returns.
	MaxResults = 500
)

// Day is a BYDAY entry: a weekday, and for MONTHLY and YEARLY an ordinal
// (1 the first, -1 the last), 0 for every one.
type Day struct {
	N       int
	Weekday time.Weekday
}

// Rule is a parsed RRULE.
type Rule struct {
	Freq       string
	Interval   int
	Count      int
	Until      time.Time
	ByDay      []Day
	ByMonthDay []int
	ByMonth    []int
	Wkst       time.Weekday
}

var weekdays = map[string]time.Weekday{
	"SU": time.Sunday, "MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday,
	"TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday,
}

// Parse reads an RRULE value; UNTIL without a zone is local to loc, and an
// UNTIL date means to the end of that day.
func Parse(value string, loc *time.Location) (*Rule, error) {
	if loc == nil {
		loc = time.UTC
	}
	r := &Rule{Interval: 1, Wkst: time.Monday}
	seen := map[string]bool{}
	for _, part := range strings.Split(strings.TrimSpace(value), ";") {
		if part == "" {
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		key = strings.ToUpper(strings.TrimSpace(key))
		val = strings.ToUpper(strings.TrimSpace(val))
		if !ok || val == "" || seen[key] {
			return nil, fmt.Errorf("icalrule: %q is not a rule part", part)
		}
		seen[key] = true
		switch key {
		case "FREQ":
			switch val {
			case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
				r.Freq = val
			default:
				return nil, ErrUnsupported
			}
		case "INTERVAL":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > maxInterval {
				return nil, fmt.Errorf("icalrule: INTERVAL %q", val)
			}
			r.Interval = n
		case "COUNT":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 || n > maxCount {
				return nil, fmt.Errorf("icalrule: COUNT %q", val)
			}
			r.Count = n
		case "UNTIL":
			t, err := until(val, loc)
			if err != nil {
				return nil, err
			}
			r.Until = t
		case "BYDAY":
			for _, d := range strings.Split(val, ",") {
				day, err := parseDay(d)
				if err != nil {
					return nil, err
				}
				r.ByDay = append(r.ByDay, day)
			}
		case "BYMONTHDAY":
			list, err := ints(val, -31, 31)
			if err != nil {
				return nil, err
			}
			r.ByMonthDay = list
		case "BYMONTH":
			list, err := ints(val, 1, 12)
			if err != nil {
				return nil, err
			}
			r.ByMonth = list
		case "WKST":
			w, ok := weekdays[val]
			if !ok {
				return nil, fmt.Errorf("icalrule: WKST %q", val)
			}
			r.Wkst = w
		default:
			// BYSETPOS, BYYEARDAY, BYWEEKNO, BYHOUR, BYMINUTE, BYSECOND,
			// BYEASTER, RSCALE, SKIP and anything else.
			return nil, ErrUnsupported
		}
	}
	if r.Freq == "" {
		return nil, errors.New("icalrule: the rule has no FREQ")
	}
	if r.Count > 0 && !r.Until.IsZero() {
		return nil, errors.New("icalrule: a rule has COUNT or UNTIL, not both")
	}
	if len(r.ByDay) > maxList || len(r.ByMonthDay) > maxList || len(r.ByMonth) > maxList {
		return nil, errors.New("icalrule: a list in the rule is too long")
	}
	for _, d := range r.ByDay {
		if d.N != 0 && r.Freq != "MONTHLY" && r.Freq != "YEARLY" {
			return nil, ErrUnsupported
		}
	}
	if r.Freq == "WEEKLY" && len(r.ByMonthDay) > 0 {
		return nil, ErrUnsupported
	}
	if r.Freq == "YEARLY" && len(r.ByDay) > 0 && len(r.ByMonth) == 0 {
		// The Nth weekday of a whole year (or every Monday of it) is not read.
		return nil, ErrUnsupported
	}
	return r, nil
}

func until(val string, loc *time.Location) (time.Time, error) {
	switch {
	case len(val) == len("20060102"):
		d, err := time.ParseInLocation("20060102", val, loc)
		if err != nil {
			return time.Time{}, fmt.Errorf("icalrule: UNTIL %q", val)
		}
		return d.AddDate(0, 0, 1).Add(-time.Second), nil
	case strings.HasSuffix(val, "Z"):
		t, err := time.Parse("20060102T150405Z", val)
		if err != nil {
			return time.Time{}, fmt.Errorf("icalrule: UNTIL %q", val)
		}
		return t, nil
	default:
		t, err := time.ParseInLocation("20060102T150405", val, loc)
		if err != nil {
			return time.Time{}, fmt.Errorf("icalrule: UNTIL %q", val)
		}
		return t, nil
	}
}

func parseDay(s string) (Day, error) {
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return Day{}, fmt.Errorf("icalrule: BYDAY %q", s)
	}
	w, ok := weekdays[s[len(s)-2:]]
	if !ok {
		return Day{}, fmt.Errorf("icalrule: BYDAY %q", s)
	}
	d := Day{Weekday: w}
	if n := s[:len(s)-2]; n != "" {
		v, err := strconv.Atoi(n)
		if err != nil || v == 0 || v < -5 || v > 5 {
			return Day{}, ErrUnsupported
		}
		d.N = v
	}
	return d, nil
}

func ints(val string, lo, hi int) ([]int, error) {
	var out []int
	for _, p := range strings.Split(val, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < lo || n > hi || n == 0 {
			return nil, fmt.Errorf("icalrule: %q is out of range", val)
		}
		out = append(out, n)
	}
	return out, nil
}

// Repeatable says whether an event starting at dtstart may repeat at all:
// a start before 1900 or after 2200 is kept as one occurrence.
func Repeatable(dtstart time.Time) bool {
	return dtstart.Year() >= 1900 && dtstart.Year() <= 2200
}

// date is a calendar day.
type date struct {
	y int
	m time.Month
	d int
}

func (d date) t() time.Time { return time.Date(d.y, d.m, d.d, 12, 0, 0, 0, time.UTC) }

func daysIn(y int, m time.Month) int { return time.Date(y, m+1, 0, 12, 0, 0, 0, time.UTC).Day() }

// Between is when the event repeats: its starts, as the wall clock of
// dtstart in loc, whose occurrence of length overlaps [from, to), at most
// max of them (and never more than MaxResults). DTSTART is always the first
// occurrence. It never takes more than a fixed number of steps, and a panic
// answers what was found so far.
func (r *Rule) Between(dtstart time.Time, loc *time.Location, length time.Duration, from, to time.Time, max int) (out []time.Time) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	if max <= 0 || max > MaxResults {
		max = MaxResults
	}
	if loc == nil {
		loc = time.UTC
	}
	in := func(t time.Time) bool { return t.Before(to) && t.Add(length).After(from) }
	if !Repeatable(dtstart) {
		if in(dtstart) {
			return []time.Time{dtstart}
		}
		return nil
	}
	start := dtstart.In(loc)
	h, mi, s := start.Clock()
	n := 1
	if in(start) {
		out = append(out, start)
	}
	stop := func(t time.Time) bool {
		return (r.Count > 0 && n >= r.Count) || (!r.Until.IsZero() && t.After(r.Until)) || !t.Before(to)
	}
	steps := 0
	first := 0
	// With no COUNT, whole periods long before the window are skipped by
	// arithmetic, not walked.
	if r.Count == 0 {
		gap := from.Add(-length).Sub(start)
		switch r.Freq {
		case "DAILY":
			first = max0(int(gap.Hours()/24)/r.Interval - 2)
		case "WEEKLY":
			first = max0(int(gap.Hours()/(24*7))/r.Interval - 2)
		}
	}
	for k := first; steps < maxSteps; k++ {
		days := r.period(start, k)
		if days == nil {
			// A period with no day can still be followed by one that has.
			steps++
			if r.periodStart(start, k).After(to) {
				return out
			}
			continue
		}
		for _, d := range days {
			steps++
			t := time.Date(d.y, d.m, d.d, h, mi, s, 0, loc)
			if !t.After(start) {
				continue
			}
			if stop(t) {
				return out
			}
			n++
			if in(t) {
				out = append(out, t)
				if len(out) >= max {
					return out
				}
			}
		}
	}
	return out
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

// periodStart is the first day of the k-th period, for knowing when to stop
// looking.
func (r *Rule) periodStart(start time.Time, k int) time.Time {
	switch r.Freq {
	case "DAILY":
		return start.AddDate(0, 0, k*r.Interval)
	case "WEEKLY":
		return start.AddDate(0, 0, 7*k*r.Interval-7)
	case "MONTHLY":
		return time.Date(start.Year(), start.Month()+time.Month(k*r.Interval), 1, 0, 0, 0, 0, start.Location())
	default:
		return time.Date(start.Year()+k*r.Interval, 1, 1, 0, 0, 0, 0, start.Location())
	}
}

// period is the days of the k-th period that the rule picks, in order.
func (r *Rule) period(start time.Time, k int) []date {
	var out []date
	switch r.Freq {
	case "DAILY":
		t := start.AddDate(0, 0, k*r.Interval)
		d := date{t.Year(), t.Month(), t.Day()}
		if r.monthOK(d.m) && r.monthDayOK(d) && r.weekdayOK(d) {
			out = append(out, d)
		}
	case "WEEKLY":
		// The week (from WKST) that holds DTSTART, then every INTERVAL weeks.
		back := (int(start.Weekday()) - int(r.Wkst) + 7) % 7
		ws := start.AddDate(0, 0, -back+7*k*r.Interval)
		wanted := map[time.Weekday]bool{}
		for _, b := range r.ByDay {
			wanted[b.Weekday] = true
		}
		if len(wanted) == 0 {
			wanted[start.Weekday()] = true
		}
		for i := 0; i < 7; i++ {
			t := ws.AddDate(0, 0, i)
			d := date{t.Year(), t.Month(), t.Day()}
			if wanted[t.Weekday()] && r.monthOK(d.m) {
				out = append(out, d)
			}
		}
	case "MONTHLY":
		m := time.Date(start.Year(), start.Month()+time.Month(k*r.Interval), 1, 12, 0, 0, 0, time.UTC)
		if r.monthOK(m.Month()) {
			out = r.inMonth(m.Year(), m.Month(), start.Day())
		}
	case "YEARLY":
		y := start.Year() + k*r.Interval
		months := r.ByMonth
		if len(months) == 0 {
			if len(r.ByMonthDay) > 0 {
				months = []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
			} else {
				months = []int{int(start.Month())}
			}
		}
		sorted := append([]int(nil), months...)
		sort.Ints(sorted)
		for _, mo := range sorted {
			out = append(out, r.inMonth(y, time.Month(mo), start.Day())...)
		}
	}
	return out
}

// inMonth is the days of one month the rule picks: by BYMONTHDAY, by BYDAY
// (an ordinal counts within the month), both (BYDAY then filters), or the
// day of DTSTART when it names neither.
func (r *Rule) inMonth(y int, m time.Month, startDay int) []date {
	n := daysIn(y, m)
	pick := map[int]bool{}
	switch {
	case len(r.ByMonthDay) > 0:
		for _, md := range r.ByMonthDay {
			d := md
			if md < 0 {
				d = n + md + 1
			}
			if d >= 1 && d <= n {
				pick[d] = true
			}
		}
		if len(r.ByDay) > 0 {
			for d := range pick {
				if !r.dayMatches(date{y, m, d}, n) {
					delete(pick, d)
				}
			}
		}
	case len(r.ByDay) > 0:
		for d := 1; d <= n; d++ {
			if r.dayMatches(date{y, m, d}, n) {
				pick[d] = true
			}
		}
	default:
		if startDay <= n {
			pick[startDay] = true
		}
	}
	var out []date
	for d := 1; d <= n; d++ {
		if pick[d] {
			out = append(out, date{y, m, d})
		}
	}
	return out
}

// dayMatches says whether a day is one of BYDAY's, its ordinal counted in
// its month.
func (r *Rule) dayMatches(d date, n int) bool {
	wd := d.t().Weekday()
	for _, b := range r.ByDay {
		if b.Weekday != wd {
			continue
		}
		switch {
		case b.N == 0:
			return true
		case b.N > 0 && (d.d-1)/7+1 == b.N:
			return true
		case b.N < 0 && (n-d.d)/7+1 == -b.N:
			return true
		}
	}
	return false
}

func (r *Rule) monthOK(m time.Month) bool {
	if len(r.ByMonth) == 0 {
		return true
	}
	for _, b := range r.ByMonth {
		if time.Month(b) == m {
			return true
		}
	}
	return false
}

func (r *Rule) monthDayOK(d date) bool {
	if len(r.ByMonthDay) == 0 {
		return true
	}
	n := daysIn(d.y, d.m)
	for _, md := range r.ByMonthDay {
		if md == d.d || (md < 0 && n+md+1 == d.d) {
			return true
		}
	}
	return false
}

func (r *Rule) weekdayOK(d date) bool {
	if len(r.ByDay) == 0 {
		return true
	}
	wd := d.t().Weekday()
	for _, b := range r.ByDay {
		if b.Weekday == wd {
			return true
		}
	}
	return false
}

// End is the last moment the rule can repeat to: its UNTIL, the start of
// its COUNT-th occurrence, or zero when it never ends.
func (r *Rule) End(dtstart time.Time, loc *time.Location) time.Time {
	switch {
	case !r.Until.IsZero():
		return r.Until
	case r.Count > 0:
		all := r.Between(dtstart, loc, 0, dtstart.Add(-time.Second), time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC), MaxResults)
		if len(all) == 0 {
			return dtstart
		}
		if len(all) < r.Count && len(all) == MaxResults {
			// More than one read ever shows: treat as never ending.
			return time.Time{}
		}
		return all[len(all)-1]
	}
	return time.Time{}
}
