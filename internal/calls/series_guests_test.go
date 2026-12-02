package calls

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/calendar"
	"github.com/teamup/teamup/internal/mail"
)

// icsHas fails unless the calendar object has every one of these lines.
func icsHas(t *testing.T, msg mail.Message, lines ...string) {
	t.Helper()
	if msg.Calendar == nil {
		t.Fatalf("no calendar in %q", msg.Subject)
	}
	ics := "\r\n" + unfoldICS(msg.Calendar.ICS)
	for _, l := range lines {
		if !strings.Contains(ics, "\r\n"+l+"\r\n") {
			t.Errorf("%q lacks %q:\n%s", msg.Subject, l, ics)
		}
	}
}

func (e *lkEnv) seriesOccurrences(t *testing.T, seriesID uuid.UUID) []uuid.UUID {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT id FROM calls WHERE series_id = $1 ORDER BY recurrence_id`, seriesID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		_ = rows.Scan(&id)
		out = append(out, id)
	}
	return out
}

// A guest of a recurring meeting gets one invitation with the rule, one link
// that opens whichever occurrence is next, and hears of each change as a
// calendar does: an occurrence by its RECURRENCE-ID, the series by its UID.
func TestAGuestOfARecurringMeetingIsInvitedOnceAndFollowsItsChanges(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	olga := e.person(t, "Olga Organizer", "member")
	ivan := e.person(t, "Ivan Invitee", "member")
	mailer := &sentMail{configured: true}
	e.svc.SetGuestMailer(mailer, "https://teamup.example")
	cal := calendar.NewService(e.pool)
	cal.SetGuestNotifier(e.svc)

	kolkata, _ := time.LoadLocation("Asia/Kolkata")
	day := time.Now().In(kolkata).AddDate(0, 0, 2)
	start := time.Date(day.Year(), day.Month(), day.Day(), 16, 0, 0, 0, kolkata)
	iso := int(start.Weekday())
	if iso == 0 {
		iso = 7
	}
	m, _, err := cal.ScheduleSeries(ctx, e.org.ID, olga, "Design sync", start, start.Add(30*time.Minute), []uuid.UUID{ivan},
		calendar.Repeat{Freq: "weekly", Weekdays: []int{iso}}, "Asia/Kolkata", nil)
	if err != nil {
		t.Fatal(err)
	}
	seriesID := *m.SeriesID
	occ := e.seriesOccurrences(t, seriesID)
	uid := "UID:" + seriesID.String() + "@teamup.example"

	link, err := e.svc.InviteGuests(ctx, e.org.ID, occ[0], olga, false, []string{"pat@client.test"}, "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	if !link.Enabled || len(link.Invites) != 1 || link.Repeats == "" {
		t.Fatalf("link %+v", link)
	}
	var perCall, perSeries int
	_ = e.pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM call_guest_invites), (SELECT COUNT(*) FROM meeting_series_guest_invites WHERE series_id = $1)`, seriesID).
		Scan(&perCall, &perSeries)
	if perCall != 0 || perSeries != 1 {
		t.Errorf("the invitation is to the series: %d %d", perCall, perSeries)
	}

	// Any occurrence shows the same link and the same guests.
	other, err := e.svc.GuestLinkFor(ctx, e.org.ID, occ[5], olga, false)
	if err != nil || other.DirectPath != link.DirectPath || other.Path != link.Path || len(other.Invites) != 1 {
		t.Fatalf("one link for the series: %+v %v", other, err)
	}
	alice, err := e.svc.GuestLinkFor(ctx, e.org.ID, occ[3], ivan, false)
	if err != nil || alice.CanManage || alice.DirectPath != link.DirectPath {
		t.Errorf("an invitee sees the link to pass on: %+v %v", alice, err)
	}

	got := mailer.to("pat@client.test")
	if len(got) != 1 {
		t.Fatalf("one invitation, not one an occurrence: %d", len(got))
	}
	weekday := start.Weekday().String()
	if want := "Invitation: Design sync @ Every " + weekday + ", 4:00 PM - 4:30 PM (IST)"; got[0].Subject != want {
		t.Errorf("subject %q, want %q", got[0].Subject, want)
	}
	icsHas(t, got[0], "METHOD:REQUEST", uid, "SEQUENCE:0", "DTSTART;TZID=Asia/Kolkata:"+start.Format("20060102T150405"),
		"RRULE:FREQ=WEEKLY;BYDAY="+strings.ToUpper(weekday[:2])+";WKST=MO", "TZID:Asia/Kolkata")

	// The link opens the first occurrence, and says how it repeats.
	meeting, err := e.svc.GuestMeeting(ctx, token(link.DirectPath))
	if err != nil || meeting.StartsAt == nil || !meeting.StartsAt.Equal(start) || meeting.Repeats != "Every "+weekday {
		t.Fatalf("guest page: %+v %v", meeting, err)
	}

	// The first is cancelled on its own: that one alone, and the link moves on.
	if err := cal.CancelMeeting(ctx, e.org.ID, occ[0], olga, false, calendar.ScopeOne); err != nil {
		t.Fatal(err)
	}
	got = mailer.to("pat@client.test")
	if len(got) != 2 || got[1].Calendar.Method != "CANCEL" {
		t.Fatalf("a cancellation of one: %d", len(got))
	}
	icsHas(t, got[1], "METHOD:CANCEL", uid, "SEQUENCE:1", "RECURRENCE-ID;TZID=Asia/Kolkata:"+start.Format("20060102T150405"), "STATUS:CANCELLED")
	if strings.Contains(got[1].Calendar.ICS, "RRULE") {
		t.Error("one occurrence cancelled is not the series cancelled")
	}
	meeting, _ = e.svc.GuestMeeting(ctx, token(link.DirectPath))
	if !meeting.StartsAt.Equal(start.AddDate(0, 0, 7)) {
		t.Errorf("the link opens the next one: %v", meeting.StartsAt)
	}

	// The second is moved an hour later on its own.
	second := start.AddDate(0, 0, 7)
	moved := second.Add(time.Hour)
	movedEnd := moved.Add(30 * time.Minute)
	if _, _, err := cal.UpdateMeeting(ctx, e.org.ID, occ[1], olga, false, calendarPatch(&moved, &movedEnd, nil, calendar.ScopeOne)); err != nil {
		t.Fatal(err)
	}
	got = mailer.to("pat@client.test")
	icsHas(t, got[2], "METHOD:REQUEST", uid, "SEQUENCE:2", "RECURRENCE-ID;TZID=Asia/Kolkata:"+second.Format("20060102T150405"),
		"DTSTART;TZID=Asia/Kolkata:"+moved.Format("20060102T150405"))

	// All renamed: the whole series again, with both exceptions.
	renamed := "Design review"
	if _, _, err := cal.UpdateMeeting(ctx, e.org.ID, occ[2], olga, false, calendarPatch(nil, nil, &renamed, calendar.ScopeAll)); err != nil {
		t.Fatal(err)
	}
	got = mailer.to("pat@client.test")
	if len(got) != 4 || !strings.HasPrefix(got[3].Subject, "Updated: Design review @ Every ") {
		t.Fatalf("series updated: %d %q", len(got), got[len(got)-1].Subject)
	}
	icsHas(t, got[3], "METHOD:REQUEST", uid, "SEQUENCE:3", "SUMMARY:Design review",
		"EXDATE;TZID=Asia/Kolkata:"+start.Format("20060102T150405"),
		"RECURRENCE-ID;TZID=Asia/Kolkata:"+second.Format("20060102T150405"))

	// This and following from the fourth: the old series ends, a new one is
	// invited to, and the guest's link still works.
	fourth := start.AddDate(0, 0, 21)
	later := fourth.Add(2 * time.Hour)
	laterEnd := later.Add(30 * time.Minute)
	res, _, err := cal.UpdateMeeting(ctx, e.org.ID, occ[3], olga, false, calendarPatch(&later, &laterEnd, nil, calendar.ScopeFollowing))
	if err != nil {
		t.Fatal(err)
	}
	newSeries := *res.SeriesID
	got = mailer.to("pat@client.test")
	if len(got) != 6 {
		t.Fatalf("the old series ended and the new one invited: %d", len(got))
	}
	icsHas(t, got[4], uid, "SEQUENCE:4", "RRULE:FREQ=WEEKLY;BYDAY="+strings.ToUpper(weekday[:2])+";UNTIL="+fourth.AddDate(0, 0, -1).UTC().Format("20060102T150405Z")+";WKST=MO")
	icsHas(t, got[5], "METHOD:REQUEST", "UID:"+newSeries.String()+"@teamup.example", "SEQUENCE:0",
		"DTSTART;TZID=Asia/Kolkata:"+later.Format("20060102T150405"))
	if !strings.HasPrefix(got[5].Subject, "Invitation: Design review @ Every "+weekday+", 6:00 PM - 6:30 PM (IST)") {
		t.Errorf("new invitation %q", got[5].Subject)
	}
	fresh := e.seriesOccurrences(t, newSeries)
	carried, err := e.svc.GuestLinkFor(ctx, e.org.ID, fresh[0], olga, false)
	if err != nil || carried.DirectPath != link.DirectPath || len(carried.Invites) != 1 {
		t.Errorf("the link and the guest carry on: %+v %v", carried, err)
	}

	// The list of calls shows each series by its next occurrence only.
	listed, err := e.svc.ListCalls(ctx, e.org.ID, olga, "scheduled", nil)
	if err != nil {
		t.Fatal(err)
	}
	per := map[uuid.UUID]int{}
	for _, c := range listed {
		if c.SeriesID != nil {
			per[*c.SeriesID]++
			if c.Repeats == "" {
				t.Errorf("listed without how it repeats: %+v", c)
			}
		}
	}
	if per[seriesID] != 1 || per[newSeries] != 1 {
		t.Errorf("one each: %v", per)
	}
	// One opened early and closed again is still the one in its time: the
	// list of everything shows it and not the one after it as well.
	e.exec(t, `UPDATE calls SET status = 'ended', started_at = NOW(), ended_at = NOW() WHERE id = $1`, occ[1])
	everything, err := e.svc.ListCalls(ctx, e.org.ID, olga, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var shown []uuid.UUID
	for _, c := range everything {
		if c.SeriesID != nil && *c.SeriesID == seriesID {
			shown = append(shown, c.ID)
		}
	}
	if len(shown) != 1 || shown[0] != occ[1] {
		t.Errorf("the one in its time only: %v, want %v", shown, occ[1])
	}
	e.exec(t, `UPDATE calls SET status = 'scheduled', started_at = NULL, ended_at = NULL WHERE id = $1`, occ[1])

	// The occurrence on now is the one the link lets the guest into.
	e.exec(t, `UPDATE calls SET status = 'active' WHERE id = $1`, occ[2])
	join, err := e.svc.JoinAsGuest(ctx, token(link.DirectPath), "Pat Partner", "", "", "203.0.113.9")
	if err != nil {
		t.Fatal(err)
	}
	var room string
	_ = e.pool.QueryRow(ctx, `SELECT room_name FROM calls WHERE id = $1`, occ[2]).Scan(&room)
	if join.RoomName != room {
		t.Errorf("joined %s, want the occurrence on now %s", join.RoomName, room)
	}
	e.exec(t, `UPDATE calls SET status = 'ended' WHERE id = $1`, occ[2])

	// Turned off, the link stops for every occurrence.
	if _, err := e.svc.SetGuestLink(ctx, e.org.ID, fresh[2], olga, false, GuestLinkChange{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.GuestMeeting(ctx, token(link.DirectPath)); err == nil {
		t.Error("a link turned off does not work")
	}
	if _, err := e.svc.SetGuestLink(ctx, e.org.ID, fresh[2], olga, false, GuestLinkChange{Enabled: true}); err != nil {
		t.Fatal(err)
	}

	// The new series cancelled: it is taken off the guest's calendar.
	if err := cal.CancelMeeting(ctx, e.org.ID, fresh[0], olga, false, calendar.ScopeAll); err != nil {
		t.Fatal(err)
	}
	got = mailer.to("pat@client.test")
	last := got[len(got)-1]
	icsHas(t, last, "METHOD:CANCEL", "UID:"+newSeries.String()+"@teamup.example", "SEQUENCE:1", "STATUS:CANCELLED")
	if !strings.Contains(last.Calendar.ICS, "RRULE:") || strings.Contains(last.Calendar.ICS, "RECURRENCE-ID") {
		t.Errorf("the whole series is cancelled:\n%s", last.Calendar.ICS)
	}
}

// calendarPatch is an edit as the calendar's HTTP handler would make it.
func calendarPatch(start, end *time.Time, title *string, scope string) calendar.MeetingPatch {
	return calendar.MeetingPatch{StartsAt: start, EndsAt: end, Title: title, Scope: scope}
}
