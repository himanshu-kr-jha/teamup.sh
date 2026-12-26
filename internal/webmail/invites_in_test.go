package webmail

// MC-1 and MC-2: invitations from outside, delivered over SMTP to a TeamUp
// mailbox, put on the recipient's calendar (the real calendar service), and
// answered from their own address (.scratch/mail/stage-7-test-contract.md).

import (
	"bytes"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/calendar"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// sent is one change to a sample invitation.
type sent struct {
	method    string // REQUEST unless set
	sequence  int
	start     string // DTSTART's local value, "" to keep the sample's
	end       string
	uid       string
	organizer string // the organizer's address, which also sends it
}

var (
	uidLine      = regexp.MustCompile(`(?m)^UID:.*\r\n( .*\r\n)*`)
	sequenceLine = regexp.MustCompile(`(?m)^SEQUENCE:\d+\r\n`)
	methodLine   = regexp.MustCompile(`(?m)^METHOD:.*\r\n`)
	startValue   = regexp.MustCompile(`(?m)^(DTSTART;TZID=[^:]*):\d{8}T\d{6}\r\n`)
	endValue     = regexp.MustCompile(`(?m)^(DTEND;TZID=[^:]*):\d{8}T\d{6}\r\n`)
)

// invitation is a sample .ics as one test sends it to user: their own
// address in place of the sample's attendee, its own UID and organizer,
// and the sequence, method and times asked for.
func (w *world) invitation(user uuid.UUID, sample string, s sent) string {
	w.t.Helper()
	raw, err := os.ReadFile("testdata/" + sample)
	if err != nil {
		w.t.Fatal(err)
	}
	ics := string(raw)
	addr := w.address(user)
	for _, old := range []string{"Asha@TeamUp.test", "asha@teamup.test"} {
		ics = strings.ReplaceAll(ics, old, addr)
	}
	for _, old := range []string{"Ravi.Kumar@Contoso.com", "priya.sharma@gmail.com", "lee.chen@icloud.com"} {
		ics = strings.ReplaceAll(ics, old, s.organizer)
	}
	ics = strings.ReplaceAll(ics, "lee.chen@icloud\r\n .com", s.organizer)
	ics = uidLine.ReplaceAllString(ics, "UID:"+s.uid+"\r\n")
	ics = sequenceLine.ReplaceAllString(ics, "SEQUENCE:"+strconv.Itoa(s.sequence)+"\r\n")
	method := s.method
	if method == "" {
		method = MethodRequest
	}
	ics = methodLine.ReplaceAllString(ics, "METHOD:"+method+"\r\n")
	if s.start != "" {
		ics = startValue.ReplaceAllString(ics, "${1}:"+s.start+"\r\n")
		ics = endValue.ReplaceAllString(ics, "${1}:"+s.end+"\r\n")
	}
	if method == MethodCancel {
		ics = strings.Replace(ics, "STATUS:CONFIRMED", "STATUS:CANCELLED", 1)
	}
	return ics
}

// sendInvitation delivers the invitation to user from its organizer, posts
// the engine's event for it, and answers the message as it arrived.
func (w *world) sendInvitation(user uuid.UUID, sample string, s sent) mailhost.Email {
	w.t.Helper()
	method := s.method
	if method == "" {
		method = MethodRequest
	}
	subj := subject("Invitation " + method)
	mailtest.DeliverInvite(w.t, mailtest.Invite{
		From: s.organizer, To: w.address(user), Subject: subj, Method: method,
		ICS: w.invitation(user, sample, s),
	})
	e := w.arrived(user, subj)
	w.event(e, w.address(user), false)
	return e
}

// mailItems is the invitations by mail on a person's calendar in January 2027.
func (w *world) mailItems(cal *calendar.Service, user uuid.UUID) []calendar.Item {
	w.t.Helper()
	items, err := cal.Calendar(w.ctx(), w.org.ID, user, user, false,
		time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		w.t.Fatal(err)
	}
	var out []calendar.Item
	for _, it := range items {
		if it.Source == "mail" {
			out = append(out, it)
		}
	}
	return out
}

// busyAt says whether availability shows the person taken at t.
func (w *world) busyAt(cal *calendar.Service, user uuid.UUID, t time.Time) bool {
	w.t.Helper()
	people, err := cal.Availability(w.ctx(), w.org.ID, []uuid.UUID{user}, t.Add(-time.Hour), t.Add(time.Hour))
	if err != nil {
		w.t.Fatal(err)
	}
	for _, p := range people {
		for _, it := range p.Items {
			if !t.Before(it.StartsAt) && t.Before(it.EndsAt) {
				return true
			}
		}
	}
	return false
}

// MC-1: a REQUEST from outside is an "Invited" event on the recipient's
// calendar, with its organizer and place, that does not take their time
// yet; the message shows it as an invitation card; the invitation's UID,
// SEQUENCE and organizer are kept.
func TestRequestMakesEvent(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	organizer := outside("priya")
	uid := uuid.NewString() + "@google.com"
	e := w.sendInvitation(w.asha, "google-request.ics", sent{uid: uid, organizer: organizer})

	items := w.mailItems(cal, w.asha)
	if len(items) == 0 {
		t.Fatal("the invitation is on Asha's calendar")
	}
	first := items[0]
	if first.Title != "Quarterly planning" || first.InviteState != "Invited" || first.InviteID == nil ||
		first.Location != "Board room 4, Bengaluru" || first.Organizer != organizer {
		t.Errorf("the event: %+v", first)
	}
	if want := time.Date(2027, 1, 15, 9, 30, 0, 0, time.UTC); !first.StartsAt.Equal(want) {
		t.Errorf("it starts at 15:00 in Kolkata: %v", first.StartsAt)
	}
	// Weekly on Fridays: the 15th, 22nd and 29th of January.
	if len(items) != 3 {
		t.Errorf("a weekly invitation repeats: %d items", len(items))
	}
	if w.busyAt(cal, w.asha, first.StartsAt.Add(10*time.Minute)) {
		t.Error("an invitation not yet accepted does not take Asha's time")
	}
	if got := w.mailItems(cal, w.ravi); len(got) != 0 {
		t.Errorf("nobody else's calendar has it: %+v", got)
	}

	var row struct {
		uid, organizer string
		sequence       int
	}
	if err := w.pool.QueryRow(w.ctx(), `SELECT ical_uid, organizer, sequence FROM mail_calendar_invites WHERE user_id = $1`, w.asha).
		Scan(&row.uid, &row.organizer, &row.sequence); err != nil {
		t.Fatal(err)
	}
	if row.uid != uid || row.organizer != organizer || row.sequence != 0 {
		t.Errorf("the invitation row: %+v", row)
	}

	var conv Conversation
	w.must(http.StatusOK, w.asha, http.MethodGet, w.boxPath(w.asha)+"/threads/"+e.ThreadID, nil, &conv)
	card := conv.Messages[0].Invite
	if card == nil || card.ID == nil || *card.ID != *first.InviteID || card.Title != "Quarterly planning" || card.State != "invited" ||
		!card.Repeats || !card.CanAnswer || card.Organizer.Address != organizer || card.Start != "2027-01-15T09:30:00Z" {
		t.Errorf("the message shows the invitation: %+v", card)
	}
}

// MC-1: Accept sends a REPLY with PARTSTAT=ACCEPTED from Asha's own address,
// DKIM-signed, to the organizer; the event is then accepted and takes her
// time.
func TestAcceptSendsReplyFromOwnAddress(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	organizer := outside("ravi")
	uid := "040000008200E00074C5B7101A82E008" + strings.ReplaceAll(uuid.NewString(), "-", "")
	w.sendInvitation(w.asha, "outlook-request.ics", sent{uid: uid, organizer: organizer, sequence: 1})
	items := w.mailItems(cal, w.asha)
	if len(items) != 1 {
		t.Fatalf("one event: %+v", items)
	}

	var card InviteCard
	w.must(http.StatusOK, w.asha, http.MethodPost, "/api/mail/invites/"+items[0].InviteID.String()+"/answer",
		map[string]string{"response": "accepted"}, &card)
	if card.State != "accepted" {
		t.Errorf("the answer: %+v", card)
	}

	raw := mailtest.Mailpit(t).RawTo(organizer, "Accepted: Vendor contract review")
	if !mailtest.HasDKIMSignature(t, raw, w.domainName) {
		t.Error("the reply is DKIM-signed for Asha's domain")
	}
	if !bytes.Contains(bytes.ToLower(raw), []byte("from: \"asha patel\" <"+strings.ToLower(w.address(w.asha))+">")) &&
		!bytes.Contains(bytes.ToLower(raw), []byte("from: asha patel <"+strings.ToLower(w.address(w.asha))+">")) {
		t.Errorf("the reply is from Asha's own address:\n%s", raw)
	}
	method, ics := mailtest.CalendarPart(t, raw)
	if method != "REPLY" {
		t.Errorf("the calendar part's method: %q", method)
	}
	parsed, err := ical.NewDecoder(strings.NewReader(ics)).Decode()
	if err != nil {
		t.Fatalf("the reply's calendar: %v", err)
	}
	ev := parsed.Events()[0]
	if got, _ := ev.Props.Text(ical.PropUID); got != uid {
		t.Errorf("uid %q", got)
	}
	att := ev.Props.Get(ical.PropAttendee)
	if att == nil || !strings.EqualFold(att.Value, "mailto:"+w.address(w.asha)) || att.Params.Get(ical.ParamParticipationStatus) != "ACCEPTED" {
		t.Errorf("attendee %+v", att)
	}
	if seq := ev.Props.Get(ical.PropSequence); seq == nil || seq.Value != "1" {
		t.Errorf("the reply answers sequence 1: %+v", seq)
	}

	items = w.mailItems(cal, w.asha)
	if len(items) != 1 || items[0].InviteState != "Accepted" {
		t.Fatalf("the event is accepted: %+v", items)
	}
	if !w.busyAt(cal, w.asha, items[0].StartsAt.Add(5*time.Minute)) {
		t.Error("an accepted invitation takes Asha's time")
	}
	var response string
	if err := w.pool.QueryRow(w.ctx(), `SELECT response FROM mail_calendar_invites WHERE user_id = $1`, w.asha).Scan(&response); err != nil || response != "accepted" {
		t.Errorf("the response is recorded: %q %v", response, err)
	}
	// Somebody else cannot answer Asha's invitation.
	if rec := w.raw(w.ravi, http.MethodPost, "/api/mail/invites/"+items[0].InviteID.String()+"/answer", map[string]string{"response": "declined"}); rec.Code != http.StatusNotFound {
		t.Errorf("Ravi answering Asha's invitation: %d", rec.Code)
	}
}

// MC-2: a REQUEST with a higher SEQUENCE moves the event.
func TestHigherSequenceMovesEvent(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	organizer := outside("ravi")
	uid := uuid.NewString()
	w.sendInvitation(w.asha, "outlook-request.ics", sent{uid: uid, organizer: organizer, sequence: 1})
	w.sendInvitation(w.asha, "outlook-request.ics", sent{uid: uid, organizer: organizer, sequence: 2,
		start: "20270118T140000", end: "20270118T150000"})
	items := w.mailItems(cal, w.asha)
	// 14:00 India Standard Time is 08:30 UTC.
	if len(items) != 1 || !items[0].StartsAt.Equal(time.Date(2027, 1, 18, 8, 30, 0, 0, time.UTC)) ||
		!items[0].EndsAt.Equal(time.Date(2027, 1, 18, 9, 30, 0, 0, time.UTC)) {
		t.Errorf("the event moved: %+v", items)
	}
	var seq int
	if err := w.pool.QueryRow(w.ctx(), `SELECT sequence FROM mail_calendar_invites WHERE user_id = $1`, w.asha).Scan(&seq); err != nil || seq != 2 {
		t.Errorf("sequence %d %v", seq, err)
	}
}

// MC-2: a REQUEST with a lower SEQUENCE than the one kept changes nothing.
func TestLowerSequenceIgnored(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	organizer := outside("ravi")
	uid := uuid.NewString()
	w.sendInvitation(w.asha, "outlook-request.ics", sent{uid: uid, organizer: organizer, sequence: 3})
	w.sendInvitation(w.asha, "outlook-request.ics", sent{uid: uid, organizer: organizer, sequence: 2,
		start: "20270118T170000", end: "20270118T180000"})
	items := w.mailItems(cal, w.asha)
	if len(items) != 1 || !items[0].StartsAt.Equal(time.Date(2027, 1, 18, 6, 0, 0, 0, time.UTC)) {
		t.Errorf("the older version is ignored: %+v", items)
	}
	// A REQUEST naming the same UID from somebody else is no change either.
	w.sendInvitation(w.asha, "outlook-request.ics", sent{uid: uid, organizer: outside("mallory"), sequence: 9,
		start: "20270118T170000", end: "20270118T180000"})
	if items := w.mailItems(cal, w.asha); len(items) != 1 || !items[0].StartsAt.Equal(time.Date(2027, 1, 18, 6, 0, 0, 0, time.UTC)) {
		t.Errorf("another organizer cannot move it: %+v", items)
	}
}

// MC-2: a CANCEL takes the event off the calendar.
func TestCancelRemovesEvent(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	organizer := outside("ravi")
	uid := uuid.NewString()
	w.sendInvitation(w.asha, "outlook-request.ics", sent{uid: uid, organizer: organizer, sequence: 1})
	if len(w.mailItems(cal, w.asha)) != 1 {
		t.Fatal("the event is on the calendar first")
	}
	w.sendInvitation(w.asha, "outlook-request.ics", sent{uid: uid, organizer: organizer, sequence: 2, method: MethodCancel})
	if items := w.mailItems(cal, w.asha); len(items) != 0 {
		t.Errorf("the cancelled event is gone: %+v", items)
	}
	// A late copy of the old REQUEST does not bring it back.
	w.sendInvitation(w.asha, "outlook-request.ics", sent{uid: uid, organizer: organizer, sequence: 1})
	if items := w.mailItems(cal, w.asha); len(items) != 0 {
		t.Errorf("an older REQUEST after the CANCEL: %+v", items)
	}
}
