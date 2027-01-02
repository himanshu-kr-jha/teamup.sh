package calls

// A standing meeting can be held without taking attendance (owner, 2 January
// 2027). The room, its ring, its notes and its schedule are as before; nobody is
// present or absent on a day it was off, and switching it on or off never
// rewrites the days before.

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

type standingWithAttendance struct {
	ID             string `json:"id"`
	TakeAttendance bool   `json:"takeAttendance"`
}

func (e *lkEnv) standingAttendanceSwitch(t *testing.T, method, path, body string) (int, standingWithAttendance) {
	t.Helper()
	w := doJSON(t, e.as(t, e.org.OwnerID, "owner"), method, path, body)
	var m standingWithAttendance
	if is2xx(w) {
		if err := json.Unmarshal(inner(w.Body.Bytes(), "standingMeeting"), &m); err != nil {
			t.Fatalf("decode standing meeting %q: %v", w.Body.String(), err)
		}
	}
	return w.Code, m
}

func (e *lkEnv) setTakeAttendance(t *testing.T, id string, on bool) {
	t.Helper()
	body := `{"takeAttendance":false}`
	if on {
		body = `{"takeAttendance":true}`
	}
	code, m := e.standingAttendanceSwitch(t, http.MethodPatch, "/api/standing-meetings/"+id, body)
	if code != http.StatusOK || m.TakeAttendance != on {
		t.Fatalf("switching attendance to %v: %d %+v", on, code, m)
	}
}

// attendanceWithFlag is the attendance answer with whether the meeting takes it now.
func (e *lkEnv) attendanceWithFlag(t *testing.T, meeting, query string) (bool, []attendanceDay) {
	t.Helper()
	w := doJSON(t, e.as(t, e.org.OwnerID, "owner"), http.MethodGet, "/api/standing-meetings/"+meeting+"/attendance?"+query, "")
	if w.Code != http.StatusOK {
		t.Fatalf("attendance: want 200, got %d %s", w.Code, w.Body.String())
	}
	var body struct {
		TakeAttendance *bool           `json:"takeAttendance"`
		Days           []attendanceDay `json:"days"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode attendance %q: %v", w.Body.String(), err)
	}
	if body.TakeAttendance == nil {
		t.Fatalf("the attendance answer says whether the meeting takes attendance: %s", w.Body.String())
	}
	return *body.TakeAttendance, body.Days
}

func TestAStandingMeetingTakesAttendanceUnlessSwitchedOff(t *testing.T) {
	e := newLK(t)
	code, on := e.standingAttendanceSwitch(t, http.MethodPost, "/api/standing-meetings", standingBody("Scrum", "09:00", "Asia/Kolkata", everyDay...))
	if code != http.StatusCreated || !on.TakeAttendance {
		t.Fatalf("a new meeting takes attendance unless told not to: %d %+v", code, on)
	}
	code, off := e.standingAttendanceSwitch(t, http.MethodPost, "/api/standing-meetings",
		`{"name":"Coffee","timeOfDay":"16:00","timeZone":"Asia/Kolkata","weekdays":[1,2,3,4,5],"takeAttendance":false}`)
	if code != http.StatusCreated || off.TakeAttendance {
		t.Fatalf("a meeting made with attendance off says so: %d %+v", code, off)
	}

	w := doJSON(t, e.as(t, e.org.OwnerID, "owner"), http.MethodGet, "/api/standing-meetings", "")
	var list struct {
		StandingMeetings []standingWithAttendance `json:"standingMeetings"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, m := range list.StandingMeetings {
		got[m.ID] = m.TakeAttendance
	}
	if !got[on.ID] || got[off.ID] {
		t.Errorf("the list carries each meeting's switch, got %+v", got)
	}

	// An edit that says nothing of it leaves it alone.
	code, kept := e.standingAttendanceSwitch(t, http.MethodPatch, "/api/standing-meetings/"+off.ID, `{"name":"Coffee break"}`)
	if code != http.StatusOK || kept.TakeAttendance {
		t.Errorf("renaming keeps attendance off: %d %+v", code, kept)
	}
	e.setTakeAttendance(t, off.ID, true)
	e.setTakeAttendance(t, off.ID, false)
}

func TestWithAttendanceOffADayHasNoAttendanceButTheRoomStillWorks(t *testing.T) {
	w := newScrumWorld(t)
	// Made the day before, as a switch is only ever thrown after the making:
	// the world's clock reads this morning.
	w.madeDaysAgo(t, w.meeting.ID, 1)
	w.setTakeAttendance(t, w.meeting.ID, false)

	takes, days := w.attendanceWithFlag(t, w.meeting.ID, "date="+w.date)
	if takes {
		t.Error("the answer says the meeting does not take attendance now")
	}
	if len(days) != 0 {
		t.Errorf("nobody is present or absent on a day attendance is off, got %+v", days)
	}

	// Joining, and so the ring and the notes that follow it, is as before.
	if code, _ := w.joinStanding(t, w.absent, "member", w.meeting.ID); code != http.StatusOK {
		t.Errorf("joining works with attendance off, got %d", code)
	}

	owner := w.as(t, w.org.OwnerID, "owner")
	exp := doJSON(t, owner, http.MethodGet, "/api/standing-meetings/"+w.meeting.ID+"/attendance/export?date="+w.date, "")
	if exp.Code != http.StatusConflict {
		t.Errorf("there is nothing to export from a stand-up that takes no attendance: want 409, got %d", exp.Code)
	}
	review := doJSON(t, owner, http.MethodPost, "/api/standing-meetings/"+w.meeting.ID+"/attendance/review",
		`{"date":"`+w.date+`","userId":"`+w.absent.String()+`","decision":"present"}`)
	if review.Code != http.StatusConflict {
		t.Errorf("there is no day to review with attendance off: want 409, got %d %s", review.Code, review.Body.String())
	}

	// Switched back on, that day counts again: nothing was thrown away.
	w.setTakeAttendance(t, w.meeting.ID, true)
	takes, days = w.attendanceWithFlag(t, w.meeting.ID, "date="+w.date)
	if !takes || len(days) != 1 {
		t.Fatalf("back on, the day is there again: %v %+v", takes, days)
	}
	if p, ok := days[0].person(w.late); !ok || p.Status != "present" {
		t.Errorf("who came is kept, got %+v", p)
	}
}

// madeDaysAgo moves a meeting's making back, so that it ran on the days before.
func (e *lkEnv) madeDaysAgo(t *testing.T, id string, days int) {
	t.Helper()
	at := time.Now().AddDate(0, 0, -days)
	if _, err := e.pool.Exec(context.Background(), `UPDATE standing_meetings SET created_at = $2 WHERE id = $1`, uuid.MustParse(id), at); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE standing_meeting_schedules SET effective_at = $2 WHERE standing_meeting_id = $1`, uuid.MustParse(id), at); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchingAttendanceNeverRewritesTheDaysBefore(t *testing.T) {
	e := newLK(t)
	_ = e.person(t, "Somebody", "member")
	zone := "Asia/Kolkata"
	loc, _ := time.LoadLocation(zone)
	now := time.Now().In(loc)
	from := now.AddDate(0, 0, -3).Format("2006-01-02")
	to := now.Format("2006-01-02")

	// On for three days, then switched off: those three days stay, today is gone.
	on := e.mustCreateStanding(t, "Scrum", "00:01", zone)
	e.madeDaysAgo(t, on.ID, 4)
	_, before := e.attendanceWithFlag(t, on.ID, "from="+from+"&to="+to)
	e.setTakeAttendance(t, on.ID, false)
	takes, after := e.attendanceWithFlag(t, on.ID, "from="+from+"&to="+to)
	if takes {
		t.Error("switched off, the answer says so")
	}
	dates := func(days []attendanceDay) map[string]bool {
		out := map[string]bool{}
		for _, d := range days {
			out[d.Date] = true
		}
		return out
	}
	was, is := dates(before), dates(after)
	if len(was) < 3 {
		t.Fatalf("the meeting ran on the days before: %v", was)
	}
	for d := range was {
		if d < to && !is[d] {
			t.Errorf("switching off kept %s, which took attendance", d)
		}
	}
	if is[to] {
		t.Errorf("from the day it is switched off, no attendance: %v", is)
	}

	// Off from the start and switched on today: nobody is absent from the days before.
	code, off := e.standingAttendanceSwitch(t, http.MethodPost, "/api/standing-meetings",
		`{"name":"Coffee","timeOfDay":"00:01","timeZone":"`+zone+`","weekdays":[1,2,3,4,5,6,7],"takeAttendance":false}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d", code)
	}
	e.madeDaysAgo(t, off.ID, 4)
	e.setTakeAttendance(t, off.ID, true)
	_, resumed := e.attendanceWithFlag(t, off.ID, "from="+from+"&to="+to)
	for _, d := range resumed {
		if d.Date < to {
			t.Errorf("switching on does not make anybody absent before today, got %s", d.Date)
		}
	}
}
