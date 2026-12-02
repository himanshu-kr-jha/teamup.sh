package calls

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/recurrence"
)

// sampleSeries is a fictional weekly meeting, Tuesday and Thursday at 16:00
// in Kolkata until the end of March, with the 10th of December cancelled and
// the 15th moved to 17:00.
func sampleSeries(t *testing.T) (*meetingFacts, uuid.UUID) {
	t.Helper()
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	until := recurrence.Date{Year: 2027, Month: time.March, Day: 31}
	seriesID := uuid.MustParse("9a1b2c3d-4e5f-4a6b-8c7d-0e1f2a3b4c5d")
	st := &recurrence.Stored{ID: seriesID, Title: "Design sync", Series: recurrence.Series{
		Rule: recurrence.Rule{Freq: recurrence.Weekly, Interval: 1, Weekdays: []time.Weekday{time.Tuesday, time.Thursday}, Until: &until},
		Zone: kolkata, First: recurrence.Date{Year: 2026, Month: time.December, Day: 8}, Hour: 16, Duration: 30 * time.Minute,
	}}
	first := st.StartOf(st.First)
	movedFrom := time.Date(2026, 12, 15, 16, 0, 0, 0, kolkata)
	movedTo := time.Date(2026, 12, 15, 17, 0, 0, 0, kolkata)
	f := sampleFacts()
	f.title, f.uidOf = "Design sync", seriesID
	f.start, f.end = &first, timePtr(first.Add(30*time.Minute))
	f.series = &seriesFacts{stored: st, start: first, end: first.Add(30 * time.Minute),
		cancelled: []time.Time{time.Date(2026, 12, 10, 16, 0, 0, 0, kolkata)},
		moved:     []movedOccurrence{{recurrenceID: movedFrom, start: movedTo, end: movedTo.Add(30 * time.Minute), title: "Design sync"}}}
	return f, seriesID
}

func timePtr(v time.Time) *time.Time { return &v }

// vevents reads the VEVENTs of an iCalendar object back, each as its
// properties by name with their parameters, unfolding lines as a calendar does.
func vevents(t *testing.T, ics string) (method string, events []map[string][2]string) {
	t.Helper()
	var cur map[string][2]string
	for _, l := range strings.Split(strings.ReplaceAll(strings.TrimSuffix(ics, "\r\n"), "\r\n ", ""), "\r\n") {
		name, value, ok := strings.Cut(l, ":")
		if !ok {
			t.Fatalf("no value in %q", l)
		}
		key, params, _ := strings.Cut(name, ";")
		switch {
		case l == "BEGIN:VEVENT":
			cur = map[string][2]string{}
		case l == "END:VEVENT":
			events = append(events, cur)
			cur = nil
		case key == "METHOD" && cur == nil:
			method = value
		case cur != nil:
			cur[key] = [2]string{params, value}
		}
	}
	return method, events
}

func TestASeriesInvitationCarriesTheRuleAndSaysHowItRepeats(t *testing.T) {
	f, seriesID := sampleSeries(t)
	msg, ok := emailService().guestEmail(f, mailInvited, "pat@northwind.example.test", "Asia/Kolkata", 0, nil)
	if !ok {
		t.Fatal("nothing to send")
	}
	if want := "Invitation: Design sync @ Every Tuesday and Thursday, 4:00 PM - 4:30 PM (IST)"; msg.Subject != want {
		t.Errorf("subject %q, want %q", msg.Subject, want)
	}
	for _, part := range []struct{ name, body string }{{"text", msg.Body}, {"html", msg.HTML}} {
		for _, want := range []string{
			"invites you to a recurring meeting",
			"Every Tuesday and Thursday, 4:00 PM - 4:30 PM IST, until 31 March 2027",
			"Tuesday 8 December 2026",
		} {
			if !strings.Contains(part.body, want) {
				t.Errorf("the %s lacks %q", part.name, want)
			}
		}
	}
	if !strings.Contains(msg.Body, "Repeats:   Every Tuesday") || !strings.Contains(msg.Body, "Next:      Tuesday 8 December 2026") {
		t.Errorf("text rows:\n%s", msg.Body)
	}

	method, events := vevents(t, msg.Calendar.ICS)
	if method != "REQUEST" || msg.Calendar.Method != "REQUEST" || len(events) != 2 {
		t.Fatalf("method %s, %d events", method, len(events))
	}
	if !strings.Contains(msg.Calendar.ICS, "BEGIN:VTIMEZONE\r\nTZID:Asia/Kolkata\r\n") {
		t.Error("the zone is written for the local times")
	}
	master, moved := events[0], events[1]
	uid := seriesID.String() + "@teamup.example.test"
	for name, want := range map[string][2]string{
		"UID":     {"", uid},
		"DTSTART": {"TZID=Asia/Kolkata", "20261208T160000"},
		"DTEND":   {"TZID=Asia/Kolkata", "20261208T163000"},
		"RRULE":   {"", "FREQ=WEEKLY;BYDAY=TU,TH;UNTIL=20270331T103000Z;WKST=MO"},
		"EXDATE":  {"TZID=Asia/Kolkata", "20261210T160000"},
		"SUMMARY": {"", "Design sync"},
		"STATUS":  {"", "CONFIRMED"},
	} {
		if got := master[name]; got != want {
			t.Errorf("series %s = %v, want %v", name, got, want)
		}
	}
	if !strings.Contains(master["DESCRIPTION"][1], `Repeats: Every Tuesday and Thursday\, 4:00 PM - 4:30 PM IST\, until 31 March 2027.`) {
		t.Errorf("description %q", master["DESCRIPTION"][1])
	}
	for name, want := range map[string][2]string{
		"UID":           {"", uid},
		"RECURRENCE-ID": {"TZID=Asia/Kolkata", "20261215T160000"},
		"DTSTART":       {"TZID=Asia/Kolkata", "20261215T170000"},
		"DTEND":         {"TZID=Asia/Kolkata", "20261215T173000"},
	} {
		if got := moved[name]; got != want {
			t.Errorf("moved %s = %v, want %v", name, got, want)
		}
	}
	if _, repeats := moved["RRULE"]; repeats {
		t.Error("an occurrence does not repeat")
	}
}

func TestOneOccurrenceMovedOrCancelledIsSentAlone(t *testing.T) {
	f, _ := sampleSeries(t)
	kolkata := f.series.stored.Zone
	rid := time.Date(2026, 12, 17, 16, 0, 0, 0, kolkata)
	start := time.Date(2026, 12, 18, 9, 30, 0, 0, kolkata)
	f.start, f.end = &start, timePtr(start.Add(30*time.Minute))
	s := emailService()

	moved, _ := s.guestEmail(f, mailUpdated, "pat@northwind.example.test", "Asia/Kolkata", 3, &occurrenceNews{recurrenceID: rid})
	if want := "Updated: Design sync @ Fri 18 Dec 2026, 9:30 AM - 10:00 AM (IST)"; moved.Subject != want {
		t.Errorf("subject %q", moved.Subject)
	}
	if !strings.Contains(moved.Body, "The others in the series are as they were.") {
		t.Errorf("body:\n%s", moved.Body)
	}
	method, events := vevents(t, moved.Calendar.ICS)
	if method != "REQUEST" || len(events) != 1 {
		t.Fatalf("method %s, %d events", method, len(events))
	}
	for name, want := range map[string][2]string{
		"SEQUENCE":      {"", "3"},
		"RECURRENCE-ID": {"TZID=Asia/Kolkata", "20261217T160000"},
		"DTSTART":       {"TZID=Asia/Kolkata", "20261218T093000"},
	} {
		if got := events[0][name]; got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}

	gone, _ := s.guestEmail(f, mailCancelled, "pat@northwind.example.test", "Asia/Kolkata", 4, &occurrenceNews{recurrenceID: rid})
	method, events = vevents(t, gone.Calendar.ICS)
	if method != "CANCEL" || gone.Calendar.Method != "CANCEL" || len(events) != 1 {
		t.Fatalf("method %s, %d events", method, len(events))
	}
	if events[0]["RECURRENCE-ID"][1] != "20261217T160000" || events[0]["STATUS"][1] != "CANCELLED" {
		t.Errorf("cancel %v", events[0])
	}
	if !strings.Contains(gone.Body, "The others in the series go ahead.") {
		t.Errorf("body:\n%s", gone.Body)
	}
}

func TestCancellingTheSeriesTakesTheWholeEventAway(t *testing.T) {
	f, _ := sampleSeries(t)
	msg, ok := emailService().guestEmail(f, mailCancelled, "pat@northwind.example.test", "Asia/Kolkata", 5, nil)
	if !ok {
		t.Fatal("nothing to send")
	}
	method, events := vevents(t, msg.Calendar.ICS)
	if method != "CANCEL" || len(events) != 1 {
		t.Fatalf("method %s, %d events", method, len(events))
	}
	e := events[0]
	if _, one := e["RECURRENCE-ID"]; one || e["RRULE"][1] == "" || e["STATUS"][1] != "CANCELLED" || e["SEQUENCE"][1] != "5" {
		t.Errorf("cancel %v", e)
	}
	if !strings.HasPrefix(msg.Subject, "Cancelled: Design sync @ Every Tuesday and Thursday") {
		t.Errorf("subject %q", msg.Subject)
	}
}

// TestRenderTheSeriesEmails writes a recurring meeting's emails next to the
// others, to look at in a browser.
func TestRenderTheSeriesEmails(t *testing.T) {
	dir := os.Getenv("TEAMUP_RENDER_EMAILS")
	if dir == "" {
		dir = t.TempDir()
	}
	f, _ := sampleSeries(t)
	s := emailService()
	for name, kind := range map[string]guestMailKind{"series-invitation": mailInvited, "series-updated": mailUpdated, "series-cancelled": mailCancelled} {
		msg, _ := s.guestEmail(f, kind, "pat@northwind.example.test", "Asia/Kolkata", 0, nil)
		for ext, body := range map[string]string{".html": msg.HTML, ".txt": msg.Subject + "\n\n" + msg.Body, ".ics": msg.Calendar.ICS} {
			if err := os.WriteFile(filepath.Join(dir, name+ext), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}
