package calls

// Invitations list everyone (.scratch/mail/spec.md, "Invitations list
// everyone"): every guest's invitation names the organizer, the members
// invited and the other guests, each with what is known of their answer,
// unless the organizer hides the guest list, when it names only the
// organizer and that guest, and guests see nobody else in TeamUp either.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/calendar"
	"github.com/teamup/teamup/internal/mail"
)

// icsAttendees is every ATTENDEE line of a calendar object, unfolded, in order.
func icsAttendees(t *testing.T, ics string) []string {
	t.Helper()
	var out []string
	for _, l := range strings.Split(unfoldICS(ics), "\r\n") {
		if strings.HasPrefix(l, "ATTENDEE;") {
			out = append(out, l)
		}
	}
	return out
}

// icsAttendee is the ATTENDEE line for one address, "" when there is none.
func icsAttendee(t *testing.T, ics, address string) string {
	t.Helper()
	for _, l := range icsAttendees(t, ics) {
		if strings.HasSuffix(strings.ToLower(l), ":mailto:"+strings.ToLower(address)) {
			return l
		}
	}
	return ""
}

// wantAttendee is how the ics package writes one attendee.
func wantAttendee(partstat string, rsvp bool, cn, address string) string {
	r := "FALSE"
	if rsvp {
		r = "TRUE"
	}
	return "ATTENDEE;CUTYPE=INDIVIDUAL;ROLE=REQ-PARTICIPANT;PARTSTAT=" + partstat + ";RSVP=" + r + ";CN=" + cn + ":mailto:" + address
}

// The invitation's calendar lists every participant with their name, their
// address and their answer: the organizer as accepted, the members invited,
// and the guests, the reader among them, as they answered.
func TestTheInvitationListsEveryParticipant(t *testing.T) {
	msg, ok := emailService().guestEmail(sampleFacts(), mailInvited, "pat@northwind.example.test", "UTC", 0, nil)
	if !ok {
		t.Fatal("nothing to send")
	}
	got := icsAttendees(t, msg.Calendar.ICS)
	want := []string{
		wantAttendee("ACCEPTED", false, "Olivia Owner", "olivia@acme.example.test"),
		wantAttendee("NEEDS-ACTION", false, "Alice Adams", "alice@acme.example.test"),
		wantAttendee("NEEDS-ACTION", false, "Bob Brown", "bob@acme.example.test"),
		wantAttendee("NEEDS-ACTION", true, "pat@northwind.example.test", "pat@northwind.example.test"),
		wantAttendee("ACCEPTED", true, "quinn@northwind.example.test", "quinn@northwind.example.test"),
		wantAttendee("DECLINED", true, "rae@fabrikam.example.test", "rae@fabrikam.example.test"),
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("attendees:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(unfoldICS(msg.Calendar.ICS), "ORGANIZER;CN=Olivia Owner:mailto:olivia@acme.example.test") {
		t.Errorf("ORGANIZER:\n%s", msg.Calendar.ICS)
	}
	// The body names them too: the text in one row, the HTML one a line.
	if !strings.Contains(msg.Body, "Invited:   You\n           Alice Adams\n           Bob Brown\n           quinn@northwind.example.test\n           rae@fabrikam.example.test\n") {
		t.Errorf("the text does not list everybody:\n%s", msg.Body)
	}
	if !strings.Contains(msg.HTML, "You<br>Alice Adams<br>Bob Brown<br>quinn@northwind.example.test<br>rae@fabrikam.example.test") {
		t.Errorf("the html does not list everybody:\n%s", msg.HTML)
	}

	// A guest's own answer is theirs in their own copy too.
	msg, _ = emailService().guestEmail(sampleFacts(), mailUpdated, "quinn@northwind.example.test", "UTC", 1, nil)
	if l := icsAttendee(t, msg.Calendar.ICS, "quinn@northwind.example.test"); l != wantAttendee("ACCEPTED", true, "quinn@northwind.example.test", "quinn@northwind.example.test") {
		t.Errorf("Quinn's own line: %q", l)
	}
	if !strings.Contains(msg.Body, "Invited:   You\n           Alice Adams\n           Bob Brown\n           pat@northwind.example.test\n           rae@fabrikam.example.test\n") {
		t.Errorf("Quinn's copy:\n%s", msg.Body)
	}
}

// With the guest list hidden, each guest's invitation names only the
// organizer and that guest, in the calendar and in the words.
func TestHideGuestListNamesOnlyTheOrganizerAndTheGuest(t *testing.T) {
	f := sampleFacts()
	f.hideGuests = true
	for _, kind := range []guestMailKind{mailInvited, mailUpdated, mailCancelled} {
		msg, ok := emailService().guestEmail(f, kind, "quinn@northwind.example.test", "UTC", 1, nil)
		if !ok {
			t.Fatalf("%s: nothing to send", kind)
		}
		got := icsAttendees(t, msg.Calendar.ICS)
		want := []string{
			wantAttendee("ACCEPTED", false, "Olivia Owner", "olivia@acme.example.test"),
			wantAttendee("ACCEPTED", true, "quinn@northwind.example.test", "quinn@northwind.example.test"),
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s attendees:\n%s", kind, strings.Join(got, "\n"))
		}
		for _, other := range []string{"Alice Adams", "alice@acme", "Bob Brown", "pat@northwind", "rae@fabrikam"} {
			if strings.Contains(msg.Body, other) || strings.Contains(msg.HTML, other) || strings.Contains(msg.Calendar.ICS, other) {
				t.Errorf("%s: a hidden list names %q", kind, other)
			}
		}
		if strings.Contains(msg.Body, "Invited:") || !strings.Contains(msg.Body, "Organizer: Olivia Owner") {
			t.Errorf("%s text:\n%s", kind, msg.Body)
		}
	}
}

// A recurring meeting's invitation, each of its occurrences, and every
// cancellation carry the same list. An occurrence moved to another time asks
// every guest again (NEEDS-ACTION), as an answer to the old time does not
// hold for the new one (RFC 5546 section 2.1.4); the series' own event keeps
// the answers.
func TestRecurringMeetingsAndCancelsCarryTheSameList(t *testing.T) {
	f, _ := sampleSeries(t)
	members := []string{
		wantAttendee("ACCEPTED", false, "Olivia Owner", "olivia@acme.example.test"),
		wantAttendee("NEEDS-ACTION", false, "Alice Adams", "alice@acme.example.test"),
		wantAttendee("NEEDS-ACTION", false, "Bob Brown", "bob@acme.example.test"),
	}
	answered := append(append([]string{}, members...),
		wantAttendee("NEEDS-ACTION", true, "pat@northwind.example.test", "pat@northwind.example.test"),
		wantAttendee("ACCEPTED", true, "quinn@northwind.example.test", "quinn@northwind.example.test"),
		wantAttendee("DECLINED", true, "rae@fabrikam.example.test", "rae@fabrikam.example.test"))
	askedAgain := append(append([]string{}, members...),
		wantAttendee("NEEDS-ACTION", true, "pat@northwind.example.test", "pat@northwind.example.test"),
		wantAttendee("NEEDS-ACTION", true, "quinn@northwind.example.test", "quinn@northwind.example.test"),
		wantAttendee("NEEDS-ACTION", true, "rae@fabrikam.example.test", "rae@fabrikam.example.test"))
	moved := f.series.moved[0]
	occ := &occurrenceNews{recurrenceID: moved.recurrenceID}
	for _, c := range []struct {
		name string
		kind guestMailKind
		occ  *occurrenceNews
		// want is each VEVENT's list, in order.
		want [][]string
	}{
		// The series, and its occurrence moved from 16:00 to 17:00.
		{"series", mailInvited, nil, [][]string{answered, askedAgain}},
		{"one occurrence moved", mailUpdated, occ, [][]string{askedAgain}},
		{"one cancelled", mailCancelled, occ, [][]string{answered}},
		{"series cancelled", mailCancelled, nil, [][]string{answered}},
	} {
		g := *f
		if c.occ != nil {
			// The email about one occurrence is read from that occurrence.
			g.start, g.end = timePtr(moved.start), timePtr(moved.end)
		}
		msg, ok := emailService().guestEmail(&g, c.kind, "pat@northwind.example.test", "UTC", 2, c.occ)
		if !ok {
			t.Fatalf("%s: nothing to send", c.name)
		}
		blocks := strings.Split(unfoldICS(msg.Calendar.ICS), "BEGIN:VEVENT")[1:]
		if len(blocks) != len(c.want) {
			t.Fatalf("%s: %d events, want %d", c.name, len(blocks), len(c.want))
		}
		for i, block := range blocks {
			if got := icsAttendees(t, block); strings.Join(got, "\n") != strings.Join(c.want[i], "\n") {
				t.Errorf("%s, event %d:\n%s", c.name, i, strings.Join(got, "\n"))
			}
		}
	}

	// Renamed only, an occurrence keeps the answers.
	g := *f
	g.series = &seriesFacts{stored: f.series.stored, start: f.series.start, end: f.series.end,
		moved: []movedOccurrence{{recurrenceID: moved.recurrenceID, start: moved.recurrenceID, end: moved.recurrenceID.Add(30 * time.Minute), title: "Design sync, renamed"}}}
	msg, _ := emailService().guestEmail(&g, mailUpdated, "pat@northwind.example.test", "UTC", 2, nil)
	blocks := strings.Split(unfoldICS(msg.Calendar.ICS), "BEGIN:VEVENT")[1:]
	if len(blocks) != 2 || strings.Join(icsAttendees(t, blocks[1]), "\n") != strings.Join(answered, "\n") {
		t.Errorf("a renamed occurrence:\n%s", msg.Calendar.ICS)
	}
}

// A guest invited at the organizer's own address leaves the organizer's
// line as it is (accepted, not asked to answer), and the address is listed
// once.
func TestAGuestAtTheOrganizersAddressLeavesTheOrganizerLine(t *testing.T) {
	f := sampleFacts()
	f.guestList = append(f.guestList, invitedGuest{email: "Olivia@Acme.Example.Test", response: "declined"})
	msg, _ := emailService().guestEmail(f, mailInvited, "pat@northwind.example.test", "UTC", 0, nil)
	got := icsAttendees(t, msg.Calendar.ICS)
	if got[0] != wantAttendee("ACCEPTED", false, "Olivia Owner", "olivia@acme.example.test") {
		t.Errorf("the organizer's line: %q", got[0])
	}
	n := 0
	for _, l := range got {
		if strings.Contains(strings.ToLower(l), "mailto:olivia@acme.example.test") {
			n++
		}
	}
	if n != 1 || len(got) != 6 {
		t.Errorf("the organizer's address is listed once:\n%s", strings.Join(got, "\n"))
	}
}

// scheduled makes call a meeting two days from now with this title.
func (e *lkEnv) scheduled(t *testing.T, call *Call, title string) {
	t.Helper()
	start := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Minute)
	e.exec(t, `UPDATE calls SET title = $2, status = 'scheduled', scheduled_start = $3, scheduled_end = $4 WHERE id = $1`,
		call.ID, title, start, start.Add(30*time.Minute))
}

// last is the newest message to an address.
func (m *sentMail) last(t *testing.T, addr string) mail.Message {
	t.Helper()
	got := m.to(addr)
	if len(got) == 0 {
		t.Fatalf("nothing sent to %s", addr)
	}
	return got[len(got)-1]
}

// An organization without mailboxes: the members invited are listed with
// their TeamUp email, the organizer as accepted with theirs, and every guest
// with the answer recorded for them.
func TestAnInvitationListsTheMeetingAsItIs(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	olga := e.person(t, "Olga Organizer", "member")
	ivan := e.person(t, "Ivan Invited", "member")
	mailer := &sentMail{configured: true}
	e.svc.SetGuestMailer(mailer, "https://teamup.example")
	call := e.call(t, olga, ivan)
	e.scheduled(t, call, "Pitch")
	if _, err := e.svc.InviteGuests(ctx, e.org.ID, call.ID, olga, false, []string{"pat@client.test"}, "UTC"); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE call_guest_invites SET response = 'accepted', responded_at = NOW() WHERE call_id = $1 AND email = 'pat@client.test'`, call.ID)
	if _, err := e.svc.InviteGuests(ctx, e.org.ID, call.ID, olga, false, []string{"lee@agency.test"}, "UTC"); err != nil {
		t.Fatal(err)
	}
	got := icsAttendees(t, mailer.last(t, "lee@agency.test").Calendar.ICS)
	want := []string{
		wantAttendee("ACCEPTED", false, "Olga Organizer", "olga.organizer@example.test"),
		wantAttendee("NEEDS-ACTION", false, "Ivan Invited", "ivan.invited@example.test"),
		wantAttendee("ACCEPTED", true, "pat@client.test", "pat@client.test"),
		wantAttendee("NEEDS-ACTION", true, "lee@agency.test", "lee@agency.test"),
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("attendees:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	link, err := e.svc.GuestLinkFor(ctx, e.org.ID, call.ID, olga, false)
	if err != nil || link.HideGuestList {
		t.Errorf("the guest list is shown by default: %+v %v", link, err)
	}
}

// Item 3 of the owner's decisions: a guest's answer is recorded and sent to
// nobody (no update to every other guest for each answer); the next
// invitation, change or cancellation that goes anyway carries it.
func TestAGuestsAnswerRidesOnTheNextMessageAndSendsNothingItself(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	olga := e.person(t, "Olga Organizer", "member")
	mailer := &sentMail{configured: true}
	e.svc.SetGuestMailer(mailer, "https://teamup.example")
	call := e.call(t, olga)
	e.scheduled(t, call, "Pitch")
	if _, err := e.svc.InviteGuests(ctx, e.org.ID, call.ID, olga, false, []string{"pat@client.test", "lee@agency.test"}, "UTC"); err != nil {
		t.Fatal(err)
	}
	before := len(mailer.sent)
	ok, err := e.svc.GuestReplied(ctx, e.org.ID, olga, call.ID.String()+"@teamup.example", "pat@client.test", "declined")
	if err != nil || !ok {
		t.Fatalf("the answer is recorded: %v %v", ok, err)
	}
	if len(mailer.sent) != before {
		t.Errorf("an answer sent %d messages", len(mailer.sent)-before)
	}
	e.svc.GuestsMeetingChanged(ctx, e.org.ID, call.ID, false)
	for _, to := range []string{"lee@agency.test", "pat@client.test"} {
		ics := mailer.last(t, to).Calendar.ICS
		if l := icsAttendee(t, ics, "pat@client.test"); !strings.Contains(l, ";PARTSTAT=DECLINED;") {
			t.Errorf("%s's update: Pat %q", to, l)
		}
		if !strings.Contains(ics, "SEQUENCE:1") {
			t.Errorf("%s's update is a newer version:\n%s", to, ics)
		}
	}
	e.svc.GuestsMeetingChanged(ctx, e.org.ID, call.ID, true)
	if l := icsAttendee(t, mailer.last(t, "lee@agency.test").Calendar.ICS, "pat@client.test"); !strings.Contains(l, ";PARTSTAT=DECLINED;") {
		t.Errorf("the cancellation: Pat %q", l)
	}
}

// Hide guest list: only the organizer or an administrator turns it on; the
// invitations then name only the organizer and the guest; the guest page
// names nobody invited; members still see every guest.
func TestHidingTheGuestList(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	olga := e.person(t, "Olga Organizer", "member")
	ivan := e.person(t, "Ivan Invited", "member")
	mailer := &sentMail{configured: true}
	e.svc.SetGuestMailer(mailer, "https://teamup.example")
	call := e.call(t, olga, ivan)
	e.scheduled(t, call, "Pitch")
	path := "/api/calls/" + call.ID.String() + "/guest-list"

	wantCode(t, doJSON(t, e.as(t, ivan, "member"), http.MethodPut, path, `{"hidden":true}`), http.StatusForbidden)
	stranger := e.person(t, "Sam Stranger", "member")
	wantCode(t, doJSON(t, e.as(t, stranger, "member"), http.MethodPut, path, `{"hidden":true}`), http.StatusNotFound)
	w := doJSON(t, e.as(t, olga, "member"), http.MethodPut, path, `{"hidden":true}`)
	wantCode(t, w, http.StatusOK)
	var link GuestLink
	_ = json.Unmarshal(w.Body.Bytes(), &link)
	if !link.HideGuestList {
		t.Fatalf("hidden: %+v", link)
	}

	if _, err := e.svc.InviteGuests(ctx, e.org.ID, call.ID, olga, false, []string{"pat@client.test", "lee@agency.test"}, "UTC"); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"pat@client.test", "lee@agency.test"} {
		msg := mailer.last(t, to)
		got := icsAttendees(t, msg.Calendar.ICS)
		if len(got) != 2 || got[0] != wantAttendee("ACCEPTED", false, "Olga Organizer", "olga.organizer@example.test") ||
			got[1] != wantAttendee("NEEDS-ACTION", true, to, to) {
			t.Errorf("%s's invitation:\n%s", to, strings.Join(got, "\n"))
		}
		for _, other := range []string{"Ivan Invited", "ivan.invited@", "pat@client.test", "lee@agency.test"} {
			if other == to {
				continue
			}
			if strings.Contains(msg.Body, other) || strings.Contains(msg.HTML, other) || strings.Contains(msg.Calendar.ICS, other) {
				t.Errorf("%s's invitation names %q", to, other)
			}
		}
	}

	// Members, and the organizer, still see every guest and their answers.
	for _, who := range []uuid.UUID{olga, ivan} {
		l, err := e.svc.GuestLinkFor(ctx, e.org.ID, call.ID, who, false)
		if err != nil || len(l.Invites) != 2 || !l.HideGuestList {
			t.Errorf("a member's view: %+v %v", l, err)
		}
	}
	// A guest sees nobody invited.
	current, err := e.svc.GuestLinkFor(ctx, e.org.ID, call.ID, olga, false)
	if err != nil {
		t.Fatal(err)
	}
	m, err := e.svc.GuestMeeting(ctx, token(current.DirectPath))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Invited) != 0 || m.InvitedMore != 0 || m.GuestsInvited != 0 {
		t.Errorf("the guest page names who is invited: %+v", m)
	}

	// Shown again, the guest page names the members and counts the guests,
	// as before, and the next change names everybody.
	if _, err := e.svc.SetGuestListHidden(ctx, e.org.ID, call.ID, olga, false, false); err != nil {
		t.Fatal(err)
	}
	m, _ = e.svc.GuestMeeting(ctx, token(current.DirectPath))
	if len(m.Invited) != 1 || m.Invited[0].Name != "Ivan Invited" || m.GuestsInvited != 2 {
		t.Errorf("the guest page with the list shown: %+v", m)
	}
	e.svc.GuestsMeetingChanged(ctx, e.org.ID, call.ID, false)
	if got := icsAttendees(t, mailer.last(t, "pat@client.test").Calendar.ICS); len(got) != 4 {
		t.Errorf("shown again, everybody:\n%s", strings.Join(got, "\n"))
	}
	// An administrator may hide it too.
	if _, err := e.svc.SetGuestListHidden(ctx, e.org.ID, call.ID, e.org.OwnerID, true, true); err != nil {
		t.Errorf("an administrator hides it: %v", err)
	}
}

// A recurring meeting's guest list is the series': hidden from any of its
// occurrences, for all of them, and carried on to the series that continues
// it when "this and the following" change.
func TestARecurringMeetingsGuestListIsTheSeries(t *testing.T) {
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
	occ := e.seriesOccurrences(t, *m.SeriesID)
	if _, err := e.svc.InviteGuests(ctx, e.org.ID, occ[0], olga, false, []string{"pat@client.test", "lee@agency.test"}, "Asia/Kolkata"); err != nil {
		t.Fatal(err)
	}
	ics := mailer.last(t, "pat@client.test").Calendar.ICS
	if got := icsAttendees(t, ics); len(got) != 4 || icsAttendee(t, ics, "ivan.invitee@example.test") == "" || icsAttendee(t, ics, "lee@agency.test") == "" {
		t.Errorf("the series' invitation names everybody:\n%s", strings.Join(got, "\n"))
	}

	if _, err := e.svc.SetGuestListHidden(ctx, e.org.ID, occ[3], olga, false, true); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{occ[0], occ[5]} {
		if l, err := e.svc.GuestLinkFor(ctx, e.org.ID, id, olga, false); err != nil || !l.HideGuestList {
			t.Errorf("every occurrence's list is hidden: %+v %v", l, err)
		}
	}
	// The series' guest link opens a page that names nobody invited.
	seriesLink, err := e.svc.GuestLinkFor(ctx, e.org.ID, occ[0], olga, false)
	if err != nil {
		t.Fatal(err)
	}
	page, err := e.svc.GuestMeeting(ctx, token(seriesLink.DirectPath))
	if err != nil || page.Repeats == "" || len(page.Invited) != 0 || page.InvitedMore != 0 || page.GuestsInvited != 0 {
		t.Errorf("the series' guest page with the list hidden: %+v %v", page, err)
	}
	e.svc.GuestsSeriesChanged(ctx, e.org.ID, *m.SeriesID, false)
	if got := icsAttendees(t, mailer.last(t, "lee@agency.test").Calendar.ICS); len(got) != 2 {
		t.Errorf("the series hidden:\n%s", strings.Join(got, "\n"))
	}

	// This and the following from the third: the new series is hidden too.
	third := start.AddDate(0, 0, 14)
	later := third.Add(time.Hour)
	laterEnd := later.Add(30 * time.Minute)
	res, _, err := cal.UpdateMeeting(ctx, e.org.ID, occ[2], olga, false, calendarPatch(&later, &laterEnd, nil, calendar.ScopeFollowing))
	if err != nil {
		t.Fatal(err)
	}
	var hidden bool
	if err := e.pool.QueryRow(ctx, `SELECT hide_guest_list FROM meeting_series WHERE id = $1`, *res.SeriesID).Scan(&hidden); err != nil || !hidden {
		t.Errorf("the series carrying it on hides the list too: %v %v", hidden, err)
	}
	if got := icsAttendees(t, mailer.last(t, "pat@client.test").Calendar.ICS); len(got) != 2 {
		t.Errorf("the new series' invitation:\n%s", strings.Join(got, "\n"))
	}
}
