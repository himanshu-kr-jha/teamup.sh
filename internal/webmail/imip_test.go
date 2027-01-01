package webmail

// Reading the invitations Google Calendar, Outlook and Apple Calendar send,
// and writing the REPLY that answers one (.scratch/mail/stage-7-test-contract.md).
// Pure functions: no engine, no database.

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

func readSample(t *testing.T, name string) *Invitation {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := ReadInvitation(raw)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return inv
}

// Google: a TZID with its VTIMEZONE, folded ATTENDEE lines, a weekly RRULE,
// an escaped comma in LOCATION.
func TestReadRequestFromGoogle(t *testing.T) {
	inv := readSample(t, "google-request.ics")
	if inv.Method != MethodRequest {
		t.Errorf("method %q", inv.Method)
	}
	if inv.UID != "4k9v2q7l1m3n5p8r0s2t4u6w8y@google.com" || inv.Sequence != 0 {
		t.Errorf("uid %q sequence %d", inv.UID, inv.Sequence)
	}
	if inv.Organizer.Address != "priya.sharma@gmail.com" || inv.Organizer.Name != "Priya Sharma" {
		t.Errorf("organizer %+v", inv.Organizer)
	}
	if inv.Title != "Quarterly planning" || inv.Location != "Board room 4, Bengaluru" {
		t.Errorf("title %q location %q", inv.Title, inv.Location)
	}
	if !strings.Contains(inv.Description, "Join with Google Meet: https://meet.google.com/abc-defg-hij") {
		t.Errorf("the folded description is joined: %q", inv.Description)
	}
	// 15:00 in Kolkata is 09:30 UTC.
	if want := time.Date(2027, 1, 15, 9, 30, 0, 0, time.UTC); !inv.Start.Equal(want) || !inv.End.Equal(want.Add(time.Hour)) {
		t.Errorf("times %v to %v", inv.Start.UTC(), inv.End.UTC())
	}
	if inv.AllDay || inv.Zone.String() != "Asia/Kolkata" {
		t.Errorf("all day %v zone %v", inv.AllDay, inv.Zone)
	}
	if inv.RRule != "FREQ=WEEKLY;BYDAY=FR" {
		t.Errorf("rrule %q", inv.RRule)
	}
	me, ok := inv.Attendee([]string{"ASHA@teamup.test"})
	if !ok || me.Status != PartNeedsAction || me.Address != "asha@teamup.test" {
		t.Errorf("the folded attendee line: %+v %v", me, ok)
	}
	if len(inv.Attendees) != 2 {
		t.Errorf("attendees %+v", inv.Attendees)
	}
}

// Outlook: a Windows zone name, MAILTO: in capitals, quoted names with a
// comma, a UID folded over two lines.
func TestReadRequestFromOutlook(t *testing.T) {
	inv := readSample(t, "outlook-request.ics")
	if inv.Method != MethodRequest || inv.Sequence != 1 {
		t.Errorf("method %q sequence %d", inv.Method, inv.Sequence)
	}
	if !strings.HasPrefix(inv.UID, "040000008200E00074C5B7101A82E008") || !strings.HasSuffix(inv.UID, "E1C3D2B4A59687F6E5D4C3B2A1908172") || strings.ContainsAny(inv.UID, " \r\n") {
		t.Errorf("the folded UID is joined: %q", inv.UID)
	}
	if inv.Organizer.Address != "ravi.kumar@contoso.com" || inv.Organizer.Name != "Kumar, Ravi" {
		t.Errorf("organizer %+v", inv.Organizer)
	}
	if inv.Title != "Vendor contract review" || inv.Location != "Microsoft Teams Meeting" {
		t.Errorf("title %q location %q", inv.Title, inv.Location)
	}
	// 11:30 India Standard Time is 06:00 UTC.
	if want := time.Date(2027, 1, 18, 6, 0, 0, 0, time.UTC); !inv.Start.Equal(want) || !inv.End.Equal(want.Add(30*time.Minute)) {
		t.Errorf("times %v to %v", inv.Start.UTC(), inv.End.UTC())
	}
	if inv.RRule != "" {
		t.Errorf("a one-off has no rule: %q", inv.RRule)
	}
	me, ok := inv.Attendee([]string{"asha@teamup.test"})
	if !ok || me.Name != "Patel, Asha" || me.Address != "asha@teamup.test" {
		t.Errorf("the attendee in capitals: %+v %v", me, ok)
	}
}

// Apple: a whole-day event over two days, quoted parameters with EMAIL=,
// an organizer line folded inside its address.
func TestReadRequestFromApple(t *testing.T) {
	inv := readSample(t, "apple-request.ics")
	if inv.Method != MethodRequest || inv.Sequence != 2 || inv.UID != "5F3A2B1C-9D8E-4F7A-B6C5-D4E3F2A1B0C9" {
		t.Errorf("method %q sequence %d uid %q", inv.Method, inv.Sequence, inv.UID)
	}
	if inv.Organizer.Address != "lee.chen@icloud.com" || inv.Organizer.Name != "Lee Chen" {
		t.Errorf("organizer %+v", inv.Organizer)
	}
	if !inv.AllDay {
		t.Error("a VALUE=DATE event is all day")
	}
	if inv.Start.Format("2006-01-02") != "2027-01-20" || inv.End.Format("2006-01-02") != "2027-01-22" {
		t.Errorf("days %v to %v", inv.Start, inv.End)
	}
	if inv.Title != "Team offsite" || inv.Location != "Lake house" {
		t.Errorf("title %q location %q", inv.Title, inv.Location)
	}
	if me, ok := inv.Attendee([]string{"asha@teamup.test"}); !ok || me.Name != "Asha Patel" {
		t.Errorf("attendee %+v %v", me, ok)
	}
	if _, ok := inv.Attendee([]string{"nobody@teamup.test"}); ok {
		t.Error("an address not invited is no attendee")
	}
}

// A REPLY names the same event and its organizer, and the one attendee
// answering, with their PARTSTAT, and reads back as go-ical reads it.
func TestWriteReplyAccepted(t *testing.T) {
	inv := readSample(t, "google-request.ics")
	me := Party{Name: "Asha Patel", Address: "asha@teamup.test"}
	stamp := time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC)
	out, err := WriteReply(inv, me, PartAccepted, stamp)
	if err != nil {
		t.Fatal(err)
	}
	cal, err := ical.NewDecoder(bytes.NewReader([]byte(out))).Decode()
	if err != nil {
		t.Fatalf("the reply is iCalendar: %v\n%s", err, out)
	}
	if m := cal.Props.Get(ical.PropMethod); m == nil || m.Value != "REPLY" {
		t.Errorf("method %+v", m)
	}
	events := cal.Events()
	if len(events) != 1 {
		t.Fatalf("one event: %d", len(events))
	}
	ev := events[0]
	if uid, _ := ev.Props.Text(ical.PropUID); uid != inv.UID {
		t.Errorf("uid %q", uid)
	}
	if seq := ev.Props.Get(ical.PropSequence); seq == nil || seq.Value != "0" {
		t.Errorf("sequence %+v", seq)
	}
	if org := ev.Props.Get(ical.PropOrganizer); org == nil || !strings.EqualFold(org.Value, "mailto:priya.sharma@gmail.com") {
		t.Errorf("organizer %+v", org)
	}
	atts := ev.Props.Values(ical.PropAttendee)
	if len(atts) != 1 {
		t.Fatalf("only the one answering: %+v", atts)
	}
	if !strings.EqualFold(atts[0].Value, "mailto:asha@teamup.test") || atts[0].Params.Get(ical.ParamParticipationStatus) != "ACCEPTED" ||
		atts[0].Params.Get(ical.ParamCommonName) != "Asha Patel" {
		t.Errorf("attendee %+v", atts[0])
	}
	if st := ev.Props.Get(ical.PropDateTimeStamp); st == nil || st.Value != "20261226T110000Z" {
		t.Errorf("stamp %+v", st)
	}
	// What TeamUp writes it reads again as the same answer.
	back, err := ReadInvitation([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if back.Method != MethodReply || back.UID != inv.UID || len(back.Attendees) != 1 || back.Attendees[0].Status != PartAccepted {
		t.Errorf("read back: %+v", back)
	}
}
