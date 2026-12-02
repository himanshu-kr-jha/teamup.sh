package calendar

// Recurring meetings, over HTTP and SQL as production reaches them
// (docs/adr/0001-recurring-meetings.md).

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// occ is one occurrence row of a series, as stored.
type occ struct {
	id                 uuid.UUID
	series             uuid.UUID
	title, status      string
	start, end, ruleAt time.Time
	participants       int
}

// occurrences is every occurrence row of every series with this title, by
// rule start.
func (e *env) occurrences(t *testing.T, title string) []occ {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `
		SELECT c.id, c.series_id, COALESCE(c.title, ''), c.status, c.scheduled_start, c.scheduled_end, c.recurrence_id,
		       (SELECT COUNT(*) FROM call_participants p WHERE p.call_id = c.id)
		FROM calls c JOIN meeting_series s ON s.id = c.series_id
		WHERE s.title = $1 OR c.title = $1 ORDER BY c.recurrence_id`, title)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []occ
	for rows.Next() {
		var o occ
		if err := rows.Scan(&o.id, &o.series, &o.title, &o.status, &o.start, &o.end, &o.ruleAt, &o.participants); err != nil {
			t.Fatal(err)
		}
		out = append(out, o)
	}
	return out
}

func scheduled(list []occ) []occ {
	var out []occ
	for _, o := range list {
		if o.status == "scheduled" {
			out = append(out, o)
		}
	}
	return out
}

func repeatBody(title string, from, to time.Time, zone string, repeat map[string]any, invitees ...uuid.UUID) map[string]any {
	body := meetingBody(title, from, to, invitees...)
	body["repeat"], body["timeZone"] = repeat, zone
	return body
}

func (e *env) mustScheduleSeries(t *testing.T, as uuid.UUID, role string, body map[string]any) meetingResult {
	t.Helper()
	res := decodeMeeting(call(t, e.as(t, as, role), http.MethodPost, "/api/meetings", body))
	if res.code != http.StatusCreated || res.meeting.ID == "" {
		t.Fatalf("scheduling a series should succeed with 201, got %d: %s", res.code, res.raw)
	}
	return res
}

// nextWeekday is the first date on or after from that falls on day, at the
// local time in loc.
func nextWeekday(from time.Time, day time.Weekday, hour, minute int, loc *time.Location) time.Time {
	d := from.In(loc)
	for d.Weekday() != day {
		d = d.AddDate(0, 0, 1)
	}
	return time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, loc)
}

func zoneOf(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestAWeeklyMeetingIsOnEveryCalendarEveryWeekForAYear(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	ivan := e.person(t, "Ivan Invitee", "member")
	kolkata := zoneOf(t, "Asia/Kolkata")
	first := nextWeekday(time.Now().AddDate(0, 0, 2), time.Tuesday, 16, 0, kolkata)
	res := e.mustScheduleSeries(t, olga, "member", repeatBody("Design sync", first, first.Add(30*time.Minute), "Asia/Kolkata",
		map[string]any{"freq": "weekly", "weekdays": []int{2, 4}}, ivan))

	list := e.occurrences(t, "Design sync")
	// Tuesdays and Thursdays for a year: about 104.
	if len(list) < 100 || len(list) > 106 {
		t.Fatalf("%d occurrences", len(list))
	}
	if list[0].id.String() != res.meeting.ID || !list[0].start.Equal(first) {
		t.Errorf("the first occurrence is the one asked for: %v at %v", list[0].id, list[0].start)
	}
	for i, o := range list {
		l := o.start.In(kolkata)
		if (l.Weekday() != time.Tuesday && l.Weekday() != time.Thursday) || l.Hour() != 16 || l.Minute() != 0 || o.end.Sub(o.start) != 30*time.Minute {
			t.Fatalf("occurrence %d at %v", i, l)
		}
		if o.participants != 2 || o.status != "scheduled" || !o.ruleAt.Equal(o.start) {
			t.Fatalf("occurrence %d: %+v", i, o)
		}
	}

	// Ivan sees it every week, with how it repeats.
	r := e.as(t, ivan, "member")
	from, to := first.Add(-time.Hour).UTC(), first.AddDate(0, 0, 21).UTC()
	w := call(t, r, http.MethodGet, "/api/calendar?from="+from.Format(time.RFC3339)+"&to="+to.Format(time.RFC3339), nil)
	want(t, w, http.StatusOK)
	var body struct {
		Items []struct {
			Title, Repeats, SeriesID, TimeZone string
			Repeat                             Repeat
			StartsAt                           time.Time
		} `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 6 {
		t.Fatalf("three weeks of Tuesday and Thursday: %d items", len(body.Items))
	}
	for _, it := range body.Items {
		if it.Repeats != "Every Tuesday and Thursday" || it.SeriesID != list[0].series.String() || it.TimeZone != "Asia/Kolkata" ||
			it.Repeat.Freq != "weekly" || len(it.Repeat.Weekdays) != 2 {
			t.Errorf("item %+v", it)
		}
	}

	// Ivan was told once, not once an occurrence.
	if n := countContaining(e.notificationTypes(t, ivan), "invited"); n != 1 {
		t.Errorf("invited %d times", n)
	}
}

func TestTenOClockStaysTenOClockAcrossTheClocksChanging(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	ny := zoneOf(t, "America/New_York")
	first := nextWeekday(time.Now().AddDate(0, 0, 1), time.Monday, 10, 0, ny)
	e.mustScheduleSeries(t, olga, "member", repeatBody("Standup NY", first, first.Add(15*time.Minute), "America/New_York",
		map[string]any{"freq": "weekly", "weekdays": []int{1}}))
	list := e.occurrences(t, "Standup NY")
	offsets := map[int]bool{}
	for _, o := range list {
		l := o.start.In(ny)
		if l.Hour() != 10 || l.Minute() != 0 || l.Weekday() != time.Monday {
			t.Fatalf("an occurrence at %v", l)
		}
		_, off := l.Zone()
		offsets[off] = true
	}
	if len(offsets) != 2 {
		t.Errorf("a year of Mondays crosses both offsets: %v", offsets)
	}
}

func TestEndsAfterACountOrOnADateAndMonthEndsAreSkipped(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	start := day0.Add(9 * time.Hour)
	e.mustScheduleSeries(t, olga, "member", repeatBody("Three times", start, start.Add(time.Hour), "UTC",
		map[string]any{"freq": "daily", "count": 3}))
	if n := len(e.occurrences(t, "Three times")); n != 3 {
		t.Errorf("count 3 made %d", n)
	}
	until := start.AddDate(0, 0, 13).Format("2006-01-02")
	e.mustScheduleSeries(t, olga, "member", repeatBody("Two weeks", start, start.Add(time.Hour), "UTC",
		map[string]any{"freq": "daily", "until": until}))
	if n := len(e.occurrences(t, "Two weeks")); n != 14 {
		t.Errorf("until made %d", n)
	}
	// The 31st, monthly: only months that have one.
	thirtyFirst := time.Date(2027, 1, 31, 9, 0, 0, 0, time.UTC)
	if thirtyFirst.Before(time.Now()) {
		thirtyFirst = time.Date(time.Now().Year()+1, 1, 31, 9, 0, 0, 0, time.UTC)
	}
	e.mustScheduleSeries(t, olga, "member", repeatBody("Month end", thirtyFirst, thirtyFirst.Add(time.Hour), "UTC",
		map[string]any{"freq": "monthly", "monthlyBy": "day", "count": 4}))
	var got []string
	for _, o := range e.occurrences(t, "Month end") {
		got = append(got, o.start.Format("01-02"))
	}
	if strings.Join(got, " ") != "01-31 03-31 05-31 07-31" {
		t.Errorf("month ends: %v", got)
	}

	for name, repeat := range map[string]map[string]any{
		"no days":          {"freq": "weekly", "weekdays": []int{}},
		"a day too many":   {"freq": "weekly", "weekdays": []int{8}},
		"both ends":        {"freq": "daily", "count": 3, "until": until},
		"ends before":      {"freq": "daily", "until": start.AddDate(0, 0, -2).Format("2006-01-02")},
		"yearly":           {"freq": "yearly"},
		"monthly by month": {"freq": "monthly", "monthlyBy": "season"},
	} {
		w := call(t, e.as(t, olga, "member"), http.MethodPost, "/api/meetings", repeatBody("Bad "+name, start, start.Add(time.Hour), "UTC", repeat))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d %s", name, w.Code, w.Body.String())
		}
	}
	w := call(t, e.as(t, olga, "member"), http.MethodPost, "/api/meetings", repeatBody("No zone", start, start.Add(time.Hour), "Mars/Olympus",
		map[string]any{"freq": "daily"}))
	want(t, w, http.StatusBadRequest)
}

// One occurrence moved or cancelled leaves the others; this and following
// splits the series; all changes every one still to come.
func TestEditingAndCancellingOneFollowingOrAll(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	ivan := e.person(t, "Ivan Invitee", "member")
	nina := e.person(t, "Nina Newcomer", "member")
	guests := &toldGuests{}
	svc := NewService(e.pool)
	svc.SetGuestNotifier(guests)
	ctx := context.Background()
	start := nextWeekday(time.Now().AddDate(0, 0, 1), time.Wednesday, 9, 0, time.UTC)
	m, _, err := svc.ScheduleSeries(ctx, e.org.ID, olga, "Weekly", start, start.Add(30*time.Minute), []uuid.UUID{ivan},
		Repeat{Freq: "weekly", Weekdays: []int{3}}, "UTC", nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.SeriesID == nil || m.Repeats != "Every Wednesday" {
		t.Fatalf("meeting %+v", m)
	}
	seriesID := *m.SeriesID
	list := e.occurrences(t, "Weekly")

	// This meeting: the second moves to Thursday, nothing else does.
	second := list[1]
	moved := second.start.Add(25 * time.Hour)
	movedEnd := moved.Add(45 * time.Minute)
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, second.id, olga, false, MeetingPatch{StartsAt: &moved, EndsAt: &movedEnd, Scope: ScopeOne}); err != nil {
		t.Fatal(err)
	}
	after := e.occurrences(t, "Weekly")
	if !after[1].start.Equal(moved) || !after[1].ruleAt.Equal(second.start) || !after[2].start.Equal(list[2].start) {
		t.Errorf("only the one moved: %v %v", after[1], after[2])
	}

	// This meeting: the third is cancelled, the fourth stays.
	if err := svc.CancelMeeting(ctx, e.org.ID, list[2].id, olga, false, ScopeOne); err != nil {
		t.Fatal(err)
	}
	after = e.occurrences(t, "Weekly")
	if after[2].status != "cancelled" || after[3].status != "scheduled" {
		t.Errorf("only the one cancelled: %s %s", after[2].status, after[3].status)
	}

	// All of them, from the one moved, a new name and somebody new: every one
	// to come, the moved one keeping its time (and not dragging the others to
	// it) and the cancelled one staying cancelled.
	renamed := "Weekly review"
	people := []uuid.UUID{ivan, nina}
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, second.id, olga, false, MeetingPatch{Title: &renamed, InviteeIDs: &people, Scope: ScopeAll}); err != nil {
		t.Fatal(err)
	}
	after = e.occurrences(t, "Weekly review")
	if len(after) != len(list) || !after[1].start.Equal(moved) || after[2].status != "cancelled" {
		t.Fatalf("a new name keeps the exceptions: %d %v %s", len(after), after[1].start, after[2].status)
	}
	for _, o := range scheduled(after) {
		if o.title != renamed || o.participants != 3 {
			t.Fatalf("every one to come renamed, with Nina: %+v", o)
		}
	}

	// This and following from the fifth: an hour later from then on.
	fifth := after[4]
	later := fifth.start.Add(time.Hour)
	laterEnd := later.Add(30 * time.Minute)
	res, _, err := svc.UpdateMeeting(ctx, e.org.ID, fifth.id, olga, false, MeetingPatch{StartsAt: &later, EndsAt: &laterEnd, Scope: ScopeFollowing})
	if err != nil {
		t.Fatal(err)
	}
	if res.SeriesID == nil || *res.SeriesID == seriesID {
		t.Fatalf("a new series carries on: %+v", res)
	}
	after = e.occurrences(t, "Weekly review")
	var old, fresh []occ
	for _, o := range after {
		if o.series == seriesID {
			old = append(old, o)
		} else {
			fresh = append(fresh, o)
		}
	}
	if len(old) != 4 || !old[3].start.Equal(after[3].start) {
		t.Errorf("the old series keeps the four before: %d", len(old))
	}
	if len(fresh) < 40 || !fresh[0].start.Equal(later) || !fresh[1].start.Equal(later.AddDate(0, 0, 7)) {
		t.Errorf("the new one starts at the new time: %d, %v", len(fresh), fresh[0].start)
	}
	var until string
	if err := e.pool.QueryRow(ctx, `SELECT until_date::text FROM meeting_series WHERE id = $1`, seriesID).Scan(&until); err != nil {
		t.Fatal(err)
	}
	if until != fifth.ruleAt.AddDate(0, 0, -1).Format("2006-01-02") {
		t.Errorf("the old series ends the day before: %s", until)
	}

	// All of the new series, a new time: every one to come made again.
	newSeries := fresh[0].series
	earlier := fresh[2].start.Add(-2 * time.Hour)
	earlierEnd := earlier.Add(time.Hour)
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, fresh[2].id, olga, false, MeetingPatch{StartsAt: &earlier, EndsAt: &earlierEnd, Scope: ScopeAll}); err != nil {
		t.Fatal(err)
	}
	var replanned []occ
	for _, o := range e.occurrences(t, "Weekly review") {
		if o.series == newSeries {
			replanned = append(replanned, o)
		}
	}
	for _, o := range replanned {
		if o.start.Hour() != earlier.Hour() || o.end.Sub(o.start) != time.Hour {
			t.Fatalf("an occurrence still at the old time: %v", o.start)
		}
	}
	if !replanned[0].start.Equal(fresh[0].start.Add(-time.Hour * 2)) {
		t.Errorf("the series still starts the week it did: %v", replanned[0].start)
	}

	// This and following cancelled from the new series' third; then all.
	if err := svc.CancelMeeting(ctx, e.org.ID, replanned[2].id, olga, false, ScopeFollowing); err != nil {
		t.Fatal(err)
	}
	var left int
	for _, o := range e.occurrences(t, "Weekly review") {
		if o.series == newSeries && o.status == "scheduled" {
			left++
		}
	}
	if left != 2 {
		t.Errorf("two left before the cancelled ones: %d", left)
	}
	if err := svc.CancelMeeting(ctx, e.org.ID, replanned[0].id, olga, false, ScopeAll); err != nil {
		t.Fatal(err)
	}
	for _, o := range e.occurrences(t, "Weekly review") {
		if o.series == newSeries && o.status != "cancelled" {
			t.Errorf("all cancelled: %+v", o)
		}
	}
	if _, _, err := svc.UpdateMeeting(ctx, e.org.ID, replanned[0].id, olga, false, MeetingPatch{Title: &renamed, Scope: ScopeAll}); err == nil {
		t.Error("a cancelled series cannot be changed")
	}

	want := []string{
		second.id.String() + " moved",
		list[2].id.String() + " cancelled",
		seriesID.String() + " series changed",
		seriesID.String() + " split to " + newSeries.String(),
		newSeries.String() + " series changed",
		newSeries.String() + " series changed",
		newSeries.String() + " series cancelled",
	}
	if got := guests.list(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("guests told\n%v\nwant\n%v", got, want)
	}
}

func TestOnlyTheOrganizerOrAnAdminChangesASeries(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	ivan := e.person(t, "Ivan Invitee", "member")
	start := day0.Add(10 * time.Hour)
	res := e.mustScheduleSeries(t, olga, "member", repeatBody("Guarded", start, start.Add(time.Hour), "UTC",
		map[string]any{"freq": "daily", "count": 5}, ivan))
	w := call(t, e.as(t, ivan, "member"), http.MethodPatch, "/api/meetings/"+res.meeting.ID, map[string]any{"title": "Mine now", "scope": "all"})
	want(t, w, http.StatusForbidden)
	w = call(t, e.as(t, ivan, "member"), http.MethodDelete, "/api/meetings/"+res.meeting.ID+"?scope=all", nil)
	want(t, w, http.StatusForbidden)
	w = call(t, e.asOwner(t), http.MethodPatch, "/api/meetings/"+res.meeting.ID, map[string]any{"title": "Renamed by the owner", "scope": "all"})
	want(t, w, http.StatusOK)
	w = call(t, e.as(t, olga, "member"), http.MethodPatch, "/api/meetings/"+res.meeting.ID, map[string]any{"title": "x", "scope": "some"})
	want(t, w, http.StatusBadRequest)
	if n := len(scheduled(e.occurrences(t, "Renamed by the owner"))); n != 5 {
		t.Errorf("all five renamed: %d", n)
	}
	w = call(t, e.as(t, olga, "member"), http.MethodDelete, "/api/meetings/"+res.meeting.ID+"?scope=all", nil)
	want(t, w, http.StatusOK)
	if n := len(scheduled(e.occurrences(t, "Renamed by the owner"))); n != 0 {
		t.Errorf("all cancelled: %d left", n)
	}
}

// Occurrences are made a year ahead and kept that far ahead, once each,
// however many replicas sweep.
func TestTheSweepKeepsAYearAhead(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	start := day0.Add(8 * time.Hour)
	e.mustScheduleSeries(t, olga, "member", repeatBody("Daily", start, start.Add(15*time.Minute), "UTC", map[string]any{"freq": "daily"}))
	before := len(e.occurrences(t, "Daily"))
	if before < 360 || before > 366 {
		t.Fatalf("a year of days: %d", before)
	}
	svc := NewService(e.pool)
	ctx := context.Background()
	if made, err := svc.SweepSeries(ctx, time.Now()); err != nil || made != 0 {
		t.Errorf("nothing due yet: %d %v", made, err)
	}
	// A month on, two replicas at once.
	later := time.Now().AddDate(0, 1, 0)
	done := make(chan int, 2)
	for range 2 {
		go func() {
			made, err := NewService(e.pool).SweepSeries(ctx, later)
			if err != nil {
				t.Error(err)
			}
			done <- made
		}()
	}
	total := <-done + <-done
	after := len(e.occurrences(t, "Daily"))
	if after-before < 28 || after-before > 31 || total != after-before {
		t.Errorf("a month more, once: %d made, %d -> %d", total, before, after)
	}
}

// An occurrence is reminded like any meeting.
func TestAnOccurrenceIsReminded(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	ivan := e.person(t, "Ivan Invitee", "member")
	start := day0.Add(11 * time.Hour)
	e.mustScheduleSeries(t, olga, "member", repeatBody("Reminded", start, start.Add(time.Hour), "UTC",
		map[string]any{"freq": "weekly", "weekdays": []int{isoOf(start)}, "count": 2}, ivan))
	if sent := sweepReminders(t, e.pool, e.notifier, start.AddDate(0, 0, 7).Add(-3*time.Minute)); sent != 2 {
		t.Errorf("the second occurrence reminded to both: %d", sent)
	}
}

func isoOf(t time.Time) int {
	if t.Weekday() == time.Sunday {
		return 7
	}
	return int(t.Weekday())
}

// This and following moved to another day moves a weekly series' days with it.
func TestThisAndFollowingMovedToAnotherDayMovesTheDays(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	svc := NewService(e.pool)
	ctx := context.Background()
	start := nextWeekday(time.Now().AddDate(0, 0, 1), time.Monday, 9, 0, time.UTC)
	if _, _, err := svc.ScheduleSeries(ctx, e.org.ID, olga, "Mondays", start, start.Add(30*time.Minute), nil,
		Repeat{Freq: "weekly", Weekdays: []int{1}, Count: 6}, "UTC", nil); err != nil {
		t.Fatal(err)
	}
	list := e.occurrences(t, "Mondays")
	tuesday := list[2].start.AddDate(0, 0, 1)
	end := tuesday.Add(30 * time.Minute)
	res, _, err := svc.UpdateMeeting(ctx, e.org.ID, list[2].id, olga, false, MeetingPatch{StartsAt: &tuesday, EndsAt: &end, Scope: ScopeFollowing})
	if err != nil {
		t.Fatal(err)
	}
	var days []string
	for _, o := range e.occurrences(t, "Mondays") {
		if o.series == *res.SeriesID {
			days = append(days, o.start.Weekday().String())
		}
	}
	if strings.Join(days, " ") != "Tuesday Tuesday Tuesday Tuesday" {
		t.Errorf("the four left, on Tuesdays: %v", days)
	}
	if res.Repeats != "Every Tuesday, 4 times" {
		t.Errorf("repeats %q", res.Repeats)
	}
}
