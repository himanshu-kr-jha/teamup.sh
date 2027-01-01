package webmail

// MC-1 and MC-2: invitations put on the recipient's calendar (the real
// calendar service) and answered from their own address
// (.scratch/mail/stage-7-test-contract.md), and the owner's rules on whom
// an invitation is trusted from (26 December 2026).
//
// An invitation counts only when the engine vouches for its sender, and the
// test engine can vouch only for its own accounts (it scores mail from
// outside by real DNS, which a test domain has none of), so the organizer
// here is Ravi, a person of the same server, whose calendar sends the
// invitation through the engine as his account (mailtest.SubmitAs); what an
// outside sender may not do is delivered over SMTP from outside.

import (
	"context"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-ical"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/calendar"
	"github.com/teamup/teamup/internal/mailbox"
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
	organizer string // the organizer's address, as the .ics names it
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
	ics = strings.ReplaceAll(ics, "lee.chen@icloud\r\n .com", "lee.chen@icloud.com")
	for _, old := range []string{"Ravi.Kumar@Contoso.com", "priya.sharma@gmail.com", "lee.chen@icloud.com"} {
		ics = strings.ReplaceAll(ics, old, s.organizer)
	}
	ics = uidLine.ReplaceAllString(ics, "UID:"+s.uid+"\r\n")
	ics = sequenceLine.ReplaceAllString(ics, "SEQUENCE:"+strconv.Itoa(s.sequence)+"\r\n")
	ics = methodLine.ReplaceAllString(ics, "METHOD:"+s.methodOr()+"\r\n")
	if s.start != "" {
		ics = startValue.ReplaceAllString(ics, "${1}:"+s.start+"\r\n")
		ics = endValue.ReplaceAllString(ics, "${1}:"+s.end+"\r\n")
	}
	if s.method == MethodCancel {
		ics = strings.Replace(ics, "STATUS:CONFIRMED", "STATUS:CANCELLED", 1)
	}
	return ics
}

func (s sent) methodOr() string {
	if s.method == "" {
		return MethodRequest
	}
	return s.method
}

// fromRavi sends the invitation to user from Ravi's own mailbox, as his
// calendar would, posts the engine's event for it, and answers the message
// as it arrived. The organizer is Ravi unless s says otherwise.
func (w *world) fromRavi(user uuid.UUID, sample string, s sent) mailhost.Email {
	w.t.Helper()
	ravi := w.address(w.ravi)
	if s.organizer == "" {
		s.organizer = ravi
	}
	subj := subject("Invitation " + s.methodOr())
	raw := mailtest.InviteMessage(mailtest.Invite{From: "Ravi Kumar <" + ravi + ">", To: w.address(user), Subject: subj,
		Method: s.methodOr(), ICS: w.invitation(user, sample, s)})
	mailtest.SubmitAs(w.t, w.engine, w.accountID(w.ravi), ravi, raw)
	e := w.arrived(user, subj)
	w.event(e, w.address(user), false)
	return e
}

// fromOutside delivers the invitation to user over SMTP from outside, from
// the address given (which may claim to be anybody), and posts its event.
func (w *world) fromOutside(user uuid.UUID, from, sample string, s sent) mailhost.Email {
	w.t.Helper()
	subj := subject("Outside " + s.methodOr())
	mailtest.DeliverInvite(w.t, mailtest.Invite{From: from, Envelope: "bounces@outside.test", To: w.address(user), Subject: subj, Method: s.methodOr(),
		ICS: w.invitation(user, sample, s)})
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

// card is the invitation card of a message, as the conversation shows it.
func (w *world) card(user uuid.UUID, e mailhost.Email) *InviteCard {
	w.t.Helper()
	var conv Conversation
	w.must(http.StatusOK, user, http.MethodGet, w.boxPath(user)+"/threads/"+e.ThreadID+"?peek=1", nil, &conv)
	for _, m := range conv.Messages {
		if m.ID == e.ID {
			return m.Invite
		}
	}
	w.t.Fatalf("message %s is not in its conversation", e.ID)
	return nil
}

// rawOf is a message's whole text as the engine keeps it.
func (w *world) rawOf(user uuid.UUID, e mailhost.Email) []byte {
	w.t.Helper()
	blob, err := w.engine.Download(w.ctx(), w.accountID(user), e.BlobID, "message.eml", "message/rfc822")
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = blob.Body.Close() }()
	raw, err := io.ReadAll(blob.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	return raw
}

// MC-1: a REQUEST is an "Invited" event on the recipient's calendar, with
// its organizer and place, that does not take their time yet; the message
// shows it as an invitation card; the invitation's UID, SEQUENCE and
// organizer are kept.
func TestRequestMakesEvent(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	uid := uuid.NewString() + "@google.com"
	e := w.fromRavi(w.asha, "google-request.ics", sent{uid: uid})
	organizer := w.address(w.ravi)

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

	card := w.card(w.asha, e)
	if card == nil || card.ID == nil || *card.ID != *first.InviteID || card.Title != "Quarterly planning" || card.State != "invited" ||
		!card.Repeats || !card.CanAnswer || card.Organizer.Address != organizer || card.Start != "2027-01-15T09:30:00Z" || card.Unverified {
		t.Errorf("the message shows the invitation: %+v", card)
	}
}

// MC-1: Accept sends a REPLY with PARTSTAT=ACCEPTED from Asha's own address
// to the organizer; the event is then accepted and takes her time.
func TestAcceptSendsReplyFromOwnAddress(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	uid := "040000008200E00074C5B7101A82E008" + strings.ReplaceAll(uuid.NewString(), "-", "")
	w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uid, sequence: 1})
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

	// The REPLY reaches the organizer's mailbox, from Asha's own address.
	reply := w.arrived(w.ravi, "Accepted: Vendor contract review")
	if len(reply.From) != 1 || !strings.EqualFold(reply.From[0].Email, w.address(w.asha)) || reply.From[0].Name != "Asha Patel" {
		t.Errorf("the reply is from Asha's own address: %+v", reply.From)
	}
	method, ics := mailtest.CalendarPart(t, w.rawOf(w.ravi, reply))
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

// A TeamUp meeting's invitation lists everybody taking part, with their
// answers (.scratch/mail/spec.md, "Invitations list everyone"): the reader's
// own line is the one taken, whatever its place, so the organizer's ACCEPTED
// and another guest's DECLINED are nobody's answer here, and answering names
// the reader alone.
func TestATeamUpInvitationListingEveryoneIsTakenForItsReader(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	uid := uuid.NewString() + "@teamup.example"
	e := w.fromRavi(w.asha, "teamup-request.ics", sent{uid: uid})
	items := w.mailItems(cal, w.asha)
	if len(items) != 1 || items[0].InviteState != "Invited" || items[0].Title != "Quarterly review with Northwind" {
		t.Fatalf("one invitation, not yet answered: %+v", items)
	}
	var attendee string
	if err := w.pool.QueryRow(w.ctx(), `SELECT attendee FROM mail_calendar_invites WHERE user_id = $1 AND ical_uid = $2`, w.asha, uid).Scan(&attendee); err != nil ||
		!strings.EqualFold(attendee, w.address(w.asha)) {
		t.Errorf("the invitation is Asha's: %q %v", attendee, err)
	}
	card := w.card(w.asha, e)
	if card == nil || card.State != "invited" || !card.CanAnswer || card.Organizer.Address != w.address(w.ravi) {
		t.Errorf("the card: %+v", card)
	}

	var answered InviteCard
	w.must(http.StatusOK, w.asha, http.MethodPost, "/api/mail/invites/"+items[0].InviteID.String()+"/answer",
		map[string]string{"response": "tentative"}, &answered)
	if answered.State != "tentative" {
		t.Errorf("the answer: %+v", answered)
	}
	reply := w.arrived(w.ravi, "Tentative: Quarterly review with Northwind")
	_, ics := mailtest.CalendarPart(t, w.rawOf(w.ravi, reply))
	parsed, err := ical.NewDecoder(strings.NewReader(ics)).Decode()
	if err != nil {
		t.Fatal(err)
	}
	atts := parsed.Events()[0].Props.Values(ical.PropAttendee)
	if len(atts) != 1 || !strings.EqualFold(atts[0].Value, "mailto:"+w.address(w.asha)) || atts[0].Params.Get(ical.ParamParticipationStatus) != "TENTATIVE" {
		t.Errorf("the reply names Asha alone: %+v", atts)
	}
}

// MC-2: a REQUEST with a higher SEQUENCE moves the event; the card of the
// older message says a newer version came, the newer one that it changed
// the invitation and cleared the answer given to the old time.
func TestHigherSequenceMovesEvent(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	uid := uuid.NewString()
	older := w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uid, sequence: 1})
	items := w.mailItems(cal, w.asha)
	w.must(http.StatusOK, w.asha, http.MethodPost, "/api/mail/invites/"+items[0].InviteID.String()+"/answer", map[string]string{"response": "accepted"}, nil)
	newer := w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uid, sequence: 2, start: "20270118T140000", end: "20270118T150000"})
	items = w.mailItems(cal, w.asha)
	// 14:00 India Standard Time is 08:30 UTC.
	if len(items) != 1 || !items[0].StartsAt.Equal(time.Date(2027, 1, 18, 8, 30, 0, 0, time.UTC)) ||
		!items[0].EndsAt.Equal(time.Date(2027, 1, 18, 9, 30, 0, 0, time.UTC)) || items[0].InviteState != "Invited" {
		t.Errorf("the event moved, and asks again: %+v", items)
	}
	var seq int
	if err := w.pool.QueryRow(w.ctx(), `SELECT sequence FROM mail_calendar_invites WHERE user_id = $1`, w.asha).Scan(&seq); err != nil || seq != 2 {
		t.Errorf("sequence %d %v", seq, err)
	}
	if c := w.card(w.asha, older); c == nil || !c.Stale || c.Updated {
		t.Errorf("the older message's card: %+v", c)
	}
	if c := w.card(w.asha, newer); c == nil || c.Stale || !c.Updated || !c.AnswerCleared {
		t.Errorf("the newer message's card: %+v", c)
	}
}

// MC-2: a REQUEST with a lower SEQUENCE than the one kept changes nothing.
func TestLowerSequenceIgnored(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	uid := uuid.NewString()
	w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uid, sequence: 3})
	w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uid, sequence: 2, start: "20270118T170000", end: "20270118T180000"})
	items := w.mailItems(cal, w.asha)
	if len(items) != 1 || !items[0].StartsAt.Equal(time.Date(2027, 1, 18, 6, 0, 0, 0, time.UTC)) {
		t.Errorf("the older version is ignored: %+v", items)
	}
}

// MC-2: a CANCEL takes the event off the calendar, and a late copy of the
// older REQUEST does not bring it back.
func TestCancelRemovesEvent(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	uid := uuid.NewString()
	w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uid, sequence: 1})
	if len(w.mailItems(cal, w.asha)) != 1 {
		t.Fatal("the event is on the calendar first")
	}
	w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uid, sequence: 2, method: MethodCancel})
	if items := w.mailItems(cal, w.asha); len(items) != 0 {
		t.Errorf("the cancelled event is gone: %+v", items)
	}
	w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uid, sequence: 1})
	if items := w.mailItems(cal, w.asha); len(items) != 0 {
		t.Errorf("an older REQUEST after the CANCEL: %+v", items)
	}
}

// A CANCEL or an update that claims to be from the organizer but comes from
// outside (the engine cannot vouch for it), or from somebody else naming the
// same UID, changes nothing, and its card says it could not be checked.
func TestForgedCancelAndUpdateChangeNothing(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	uid := uuid.NewString()
	ravi := w.address(w.ravi)
	w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uid, sequence: 1})
	forged := w.fromOutside(w.asha, "Ravi Kumar <"+ravi+">", "outlook-request.ics", sent{uid: uid, organizer: ravi, sequence: 5, method: MethodCancel})
	w.fromOutside(w.asha, "Ravi Kumar <"+ravi+">", "outlook-request.ics", sent{uid: uid, organizer: ravi, sequence: 6,
		start: "20270118T170000", end: "20270118T180000"})
	items := w.mailItems(cal, w.asha)
	if len(items) != 1 || !items[0].StartsAt.Equal(time.Date(2027, 1, 18, 6, 0, 0, 0, time.UTC)) {
		t.Errorf("neither the forged CANCEL nor the forged update counted: %+v", items)
	}
	if c := w.card(w.asha, forged); c == nil || !c.Unverified || c.ID != nil || c.CanAnswer ||
		c.Warning != "We could not check that this invitation is from "+ravi+"." {
		t.Errorf("the forged message's card: %+v", c)
	}
	// Ravi's own mailbox naming another organizer in the .ics: From is not
	// the ORGANIZER, so it is no update either.
	w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uid, organizer: outside("mallory"), sequence: 9,
		start: "20270118T170000", end: "20270118T180000"})
	if items := w.mailItems(cal, w.asha); len(items) != 1 || !items[0].StartsAt.Equal(time.Date(2027, 1, 18, 6, 0, 0, 0, time.UTC)) {
		t.Errorf("an invitation whose From is not its ORGANIZER: %+v", items)
	}
}

// A first invitation from outside that the engine cannot vouch for goes on
// nobody's calendar; its card warns and offers no answer.
func TestUnverifiedFirstRequestOnlyWarns(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	priya := outside("priya")
	e := w.fromOutside(w.asha, "Priya Sharma <"+priya+">", "google-request.ics", sent{uid: uuid.NewString(), organizer: priya})
	if items := w.mailItems(cal, w.asha); len(items) != 0 {
		t.Errorf("an unverified invitation is on nobody's calendar: %+v", items)
	}
	c := w.card(w.asha, e)
	if c == nil || !c.Unverified || c.ID != nil || c.CanAnswer || c.Title != "Quarterly planning" ||
		c.Warning != "We could not check that this invitation is from "+priya+"." {
		t.Errorf("the card warns: %+v", c)
	}
}

// An invitation in Spam has no answer buttons and names no invitation, even
// one that is on the calendar.
func TestInvitationInSpamHasNoButtons(t *testing.T) {
	w := newWorld(t)
	e := w.fromRavi(w.asha, "outlook-request.ics", sent{uid: uuid.NewString(), sequence: 1})
	if c := w.card(w.asha, e); c == nil || !c.CanAnswer {
		t.Fatalf("in the Inbox it can be answered: %+v", c)
	}
	w.move([]string{e.ID}, "junk")
	if c := w.card(w.asha, e); c == nil || c.CanAnswer || c.ID != nil {
		t.Errorf("in Spam it cannot: %+v", c)
	}
}

// An event of whole days is kept as its dates and shown on its person's own
// days: for Asha in India, from midnight in Kolkata, not a day early.
func TestAllDayInvitationIsThePersonsDays(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE users SET timezone = 'Asia/Kolkata' WHERE id = $1`, w.asha); err != nil {
		t.Fatal(err)
	}
	e := w.fromRavi(w.asha, "apple-request.ics", sent{uid: uuid.NewString(), sequence: 2})
	items := w.mailItems(cal, w.asha)
	kolkata, _ := time.LoadLocation("Asia/Kolkata")
	if len(items) != 1 || !items[0].AllDay || !items[0].StartsAt.Equal(time.Date(2027, 1, 20, 0, 0, 0, 0, kolkata)) ||
		!items[0].EndsAt.Equal(time.Date(2027, 1, 22, 0, 0, 0, 0, kolkata)) {
		t.Errorf("20 and 21 January, Asha's days: %+v", items)
	}
	if c := w.card(w.asha, e); c == nil || c.Start != "2027-01-20" || c.End != "2027-01-22" || !c.AllDay {
		t.Errorf("the card's dates: %+v", c)
	}
	var card InviteCard
	w.must(http.StatusOK, w.asha, http.MethodGet, "/api/mail/invites/"+items[0].InviteID.String(), nil, &card)
	if card.Start != "2027-01-20" || card.End != "2027-01-22" {
		t.Errorf("read back from the database: %+v", card)
	}
}

// Two versions of one invitation handled at once never leave the older.
func TestLowerSequenceNeverWinsAtOnce(t *testing.T) {
	w := newWorld(t)
	addrs := []string{w.address(w.asha)}
	var d *mailbox.Delivered
	boxes, err := w.boxes.DeliveredTo(w.ctx(), addrs)
	if err != nil || len(boxes) != 1 {
		t.Fatalf("Asha's mailbox: %v", err)
	}
	d = boxes[0]
	uid := uuid.NewString()
	version := func(seq int) *Invitation {
		start := time.Date(2027, 1, 18, 6, seq, 0, 0, time.UTC)
		return &Invitation{Method: MethodRequest, UID: uid, Sequence: seq, Organizer: Party{Address: "ravi@outside.test"},
			Title: "v" + strconv.Itoa(seq), Start: start, End: start.Add(time.Hour), Zone: time.UTC}
	}
	for round := 0; round < 10; round++ {
		var wg sync.WaitGroup
		for _, seq := range []int{2*round + 2, 2*round + 1} {
			wg.Add(1)
			go func(seq int) {
				defer wg.Done()
				if err := w.svc.takeRequest(context.Background(), d, w.asha, addrs, version(seq)); err != nil {
					t.Error(err)
				}
			}(seq)
		}
		wg.Wait()
		var seq int
		if err := w.pool.QueryRow(w.ctx(), `SELECT sequence FROM mail_calendar_invites WHERE user_id = $1 AND ical_uid = $2`, w.asha, uid).Scan(&seq); err != nil {
			t.Fatal(err)
		}
		if seq != 2*round+2 {
			t.Fatalf("round %d: the kept sequence is %d", round, seq)
		}
	}
}

// A panic while handling new mail is logged, not the end of the server.
func TestAPanicHandlingMailIsRecovered(t *testing.T) {
	s := NewService(nil, nil, downEngine())
	s.arriveSafely(arrival{to: []string{"nobody@example.test"}, messageID: "x"}) // boxes is nil: it panics inside
}

// inSpam is an invitation as it is once it arrived as spam: in Junk,
// marked $junk, and announced by the engine as spam, so it was never read
// for the calendar.
func (w *world) inSpam(user uuid.UUID, subj string) mailhost.Email {
	w.t.Helper()
	e := w.arrived(user, subj)
	w.move([]string{e.ID}, ToJunk)
	w.event(e, w.address(user), true)
	w.svc.settle()
	return e
}

// Found on the first real install (27 December 2026): a Google Calendar
// invitation that arrived in Spam and was moved to the Inbox showed
// "Invited" with no answer buttons and was on nobody's calendar, because
// only a fresh arrival was ever read for one. Moved out of Spam by the
// mailbox's owner, with Not spam or Move to Inbox, it goes through the same
// intake, with every check of a fresh arrival.
func TestTrustedInvitationMovedOutOfSpamIsTakenIn(t *testing.T) {
	for _, to := range []string{ToNotJunk, ToInbox} {
		t.Run(to, func(t *testing.T) {
			w := newWorld(t)
			cal := calendar.NewService(w.pool)
			ravi := w.address(w.ravi)
			subj := subject("Spam invitation " + to)
			raw := mailtest.InviteMessage(mailtest.Invite{From: "Ravi Kumar <" + ravi + ">", To: w.address(w.asha), Subject: subj,
				Method: MethodRequest, Verdict: mailtest.Spam, ICS: w.invitation(w.asha, "google-request.ics", sent{uid: uuid.NewString(), organizer: ravi})})
			mailtest.SubmitAs(t, w.engine, w.accountID(w.ravi), ravi, raw)
			e := w.inSpam(w.asha, subj)
			if items := w.mailItems(cal, w.asha); len(items) != 0 {
				t.Fatalf("an invitation in Spam is on nobody's calendar: %+v", items)
			}
			if c := w.card(w.asha, e); c == nil || c.CanAnswer || c.ID != nil {
				t.Fatalf("nor can it be answered there: %+v", c)
			}

			w.move([]string{e.ID}, to)
			w.svc.settle()
			items := w.mailItems(cal, w.asha)
			if len(items) == 0 || items[0].Title != "Quarterly planning" || items[0].InviteState != "Invited" || items[0].Organizer != ravi {
				t.Fatalf("moved out of Spam, it is on Asha's calendar: %+v", items)
			}
			c := w.card(w.asha, e)
			if c == nil || c.ID == nil || *c.ID != *items[0].InviteID || !c.CanAnswer || c.Unverified || c.State != "invited" {
				t.Errorf("and its card has Accept, Maybe and Decline: %+v", c)
			}
			if k := w.keywords(w.asha, e.ID); k["$junk"] {
				t.Errorf("it is not marked spam any more: %v", k)
			}
			// Moving it about again keeps one invitation.
			w.move([]string{e.ID}, ToArchive)
			w.move([]string{e.ID}, ToInbox)
			w.svc.settle()
			var n int
			if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM mail_calendar_invites WHERE user_id = $1`, w.asha).Scan(&n); err != nil || n != 1 {
				t.Errorf("one invitation row: %d %v", n, err)
			}
		})
	}
}

// One the engine cannot vouch for stays off the calendar when it is moved
// out of Spam: the move is no reason to trust it.
func TestUntrustedInvitationMovedOutOfSpamStaysOff(t *testing.T) {
	w := newWorld(t)
	cal := calendar.NewService(w.pool)
	priya := outside("priya")
	subj := subject("Outside spam invitation")
	mailtest.DeliverInvite(t, mailtest.Invite{From: "Priya Sharma <" + priya + ">", Envelope: "bounces@outside.test", To: w.address(w.asha),
		Subject: subj, Method: MethodRequest, Verdict: mailtest.Spam,
		ICS: w.invitation(w.asha, "google-request.ics", sent{uid: uuid.NewString(), organizer: priya})})
	e := w.inSpam(w.asha, subj)
	for _, to := range []string{ToNotJunk, ToInbox} {
		w.move([]string{e.ID}, to)
		w.svc.settle()
		if items := w.mailItems(cal, w.asha); len(items) != 0 {
			t.Errorf("%s: an invitation nobody vouches for is on nobody's calendar: %+v", to, items)
		}
		if c := w.card(w.asha, e); c == nil || !c.Unverified || c.ID != nil || c.CanAnswer {
			t.Errorf("%s: its card warns and offers no answer: %+v", to, c)
		}
		w.move([]string{e.ID}, ToJunk)
	}
}
