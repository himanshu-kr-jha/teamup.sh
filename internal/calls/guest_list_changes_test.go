package calls

// Invitations list everyone: what changing a meeting does to the list and to
// the answers on it, and whom the list may name (review of 28 December 2026).

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/calendar"
	"github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/testsupport"
)

// guestWorld is an organizer, one member, a mail server catching every guest
// email, and the real calendar telling the guests of each change.
type guestWorld struct {
	*lkEnv
	olga, ivan uuid.UUID
	mailer     *sentMail
	cal        *calendar.Service
}

func newGuestWorld(t *testing.T) *guestWorld {
	t.Helper()
	e := newLK(t)
	g := &guestWorld{lkEnv: e, olga: e.person(t, "Olga Organizer", "member"), ivan: e.person(t, "Ivan Invited", "member"),
		mailer: &sentMail{configured: true}, cal: calendar.NewService(e.pool)}
	e.svc.SetGuestMailer(g.mailer, "https://teamup.example")
	g.cal.SetGuestNotifier(e.svc)
	return g
}

// meeting is a meeting of Olga's two days from now, with Ivan, and Pat and
// Lee invited from outside and emailed.
func (g *guestWorld) meeting(t *testing.T) *Call {
	t.Helper()
	call := g.call(t, g.olga, g.ivan)
	g.scheduled(t, call, "Pitch")
	if _, err := g.svc.InviteGuests(context.Background(), g.org.ID, call.ID, g.olga, false, []string{"pat@client.test", "lee@agency.test"}, "UTC"); err != nil {
		t.Fatal(err)
	}
	return call
}

// series is a weekly meeting of Olga's from two days from now at 16:00 in
// Kolkata, with Ivan, and Pat and Lee invited from outside and emailed.
func (g *guestWorld) series(t *testing.T) (seriesID uuid.UUID, occ []uuid.UUID, start time.Time) {
	t.Helper()
	ctx := context.Background()
	kolkata, _ := time.LoadLocation("Asia/Kolkata")
	day := time.Now().In(kolkata).AddDate(0, 0, 2)
	start = time.Date(day.Year(), day.Month(), day.Day(), 16, 0, 0, 0, kolkata)
	iso := int(start.Weekday())
	if iso == 0 {
		iso = 7
	}
	m, _, err := g.cal.ScheduleSeries(ctx, g.org.ID, g.olga, "Design sync", start, start.Add(30*time.Minute), []uuid.UUID{g.ivan},
		calendar.Repeat{Freq: "weekly", Weekdays: []int{iso}}, "Asia/Kolkata", nil)
	if err != nil {
		t.Fatal(err)
	}
	occ = g.seriesOccurrences(t, *m.SeriesID)
	if _, err := g.svc.InviteGuests(ctx, g.org.ID, occ[0], g.olga, false, []string{"pat@client.test", "lee@agency.test"}, "Asia/Kolkata"); err != nil {
		t.Fatal(err)
	}
	return *m.SeriesID, occ, start
}

// onlyOrganizerAnd says the message names only the organizer and to, and
// nobody else of the meeting anywhere in it.
func onlyOrganizerAnd(t *testing.T, what string, msg mail.Message, to string) {
	t.Helper()
	got := icsAttendees(t, msg.Calendar.ICS)
	if len(got) != 2 || !strings.HasSuffix(got[0], ":mailto:olga.organizer@example.test") || !strings.HasSuffix(got[1], ":mailto:"+to) {
		t.Errorf("%s names others:\n%s", what, strings.Join(got, "\n"))
	}
	for _, other := range []string{"Ivan Invited", "ivan.invited@", "pat@client.test", "lee@agency.test"} {
		if other == to {
			continue
		}
		if strings.Contains(msg.Body, other) || strings.Contains(msg.HTML, other) || strings.Contains(msg.Calendar.ICS, other) {
			t.Errorf("%s names %q", what, other)
		}
	}
}

func yes() *bool { v := true; return &v }

// Review item 1: Hide guest list turned on in the same Save as a new time
// (or a new name) is in force before any email about the change is written:
// one update each, naming only the organizer and that guest.
func TestOneSaveThatHidesAndMovesNamesNobodyElse(t *testing.T) {
	g := newGuestWorld(t)
	ctx := context.Background()

	call := g.meeting(t)
	var start time.Time
	if err := g.pool.QueryRow(ctx, `SELECT scheduled_start FROM calls WHERE id = $1`, call.ID).Scan(&start); err != nil {
		t.Fatal(err)
	}
	moved, movedEnd := start.Add(time.Hour), start.Add(90*time.Minute)
	if _, _, err := g.cal.UpdateMeeting(ctx, g.org.ID, call.ID, g.olga, false,
		calendar.MeetingPatch{StartsAt: &moved, EndsAt: &movedEnd, HideGuestList: yes()}); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"pat@client.test", "lee@agency.test"} {
		got := g.mailer.to(to)
		if len(got) != 2 || !strings.HasPrefix(got[1].Subject, "Updated: Pitch") {
			t.Fatalf("%s: the invitation and one update: %d", to, len(got))
		}
		onlyOrganizerAnd(t, to+"'s update", got[1], to)
	}
	if l, err := g.svc.GuestLinkFor(ctx, g.org.ID, call.ID, g.olga, false); err != nil || !l.HideGuestList {
		t.Errorf("the list is hidden: %+v %v", l, err)
	}

	// The whole of a series, moved and hidden in one Save.
	_, occ, sStart := g.series(t)
	before := len(g.mailer.to("lee@agency.test"))
	later, laterEnd := sStart.AddDate(0, 0, 7).Add(time.Hour), sStart.AddDate(0, 0, 7).Add(90*time.Minute)
	if _, _, err := g.cal.UpdateMeeting(ctx, g.org.ID, occ[1], g.olga, false,
		calendar.MeetingPatch{StartsAt: &later, EndsAt: &laterEnd, Scope: calendar.ScopeAll, HideGuestList: yes()}); err != nil {
		t.Fatal(err)
	}
	got := g.mailer.to("lee@agency.test")
	if len(got) != before+1 {
		t.Fatalf("one update for the series: %d", len(got)-before)
	}
	onlyOrganizerAnd(t, "the series' update", got[len(got)-1], "lee@agency.test")

	// One occurrence renamed on its own, hiding the list: the series' list.
	_, occ2, _ := g.series(t)
	before = len(g.mailer.to("pat@client.test"))
	renamed := "Design sync, the second"
	if _, _, err := g.cal.UpdateMeeting(ctx, g.org.ID, occ2[1], g.olga, false,
		calendar.MeetingPatch{Title: &renamed, Scope: calendar.ScopeOne, HideGuestList: yes()}); err != nil {
		t.Fatal(err)
	}
	got = g.mailer.to("pat@client.test")
	if len(got) != before+1 {
		t.Fatalf("one update for the occurrence: %d", len(got)-before)
	}
	onlyOrganizerAnd(t, "the occurrence's update", got[len(got)-1], "pat@client.test")
	if l, err := g.svc.GuestLinkFor(ctx, g.org.ID, occ2[3], g.olga, false); err != nil || !l.HideGuestList {
		t.Errorf("the series' list is hidden: %+v %v", l, err)
	}

	// This and the following, moved and hidden: the old series ending and the
	// new one's invitation both name only the organizer and the guest.
	_, occ3, s3 := g.series(t)
	before = len(g.mailer.to("lee@agency.test"))
	third, thirdEnd := s3.AddDate(0, 0, 14).Add(2*time.Hour), s3.AddDate(0, 0, 14).Add(150*time.Minute)
	if _, _, err := g.cal.UpdateMeeting(ctx, g.org.ID, occ3[2], g.olga, false,
		calendar.MeetingPatch{StartsAt: &third, EndsAt: &thirdEnd, Scope: calendar.ScopeFollowing, HideGuestList: yes()}); err != nil {
		t.Fatal(err)
	}
	got = g.mailer.to("lee@agency.test")
	if len(got) != before+2 {
		t.Fatalf("the old series ending and the new one: %d", len(got)-before)
	}
	for _, msg := range got[before:] {
		onlyOrganizerAnd(t, msg.Subject, msg, "lee@agency.test")
	}
}

// Review item 7: turning Hide guest list on after invitations went out sends
// each guest already emailed one quiet update (the same UID, a higher
// SEQUENCE, the organizer and that guest alone, saying the list is now
// private), so their calendars drop the others; turning it off sends nothing.
func TestHidingAfterInvitationsSendsEachGuestAQuietUpdate(t *testing.T) {
	g := newGuestWorld(t)
	ctx := context.Background()
	call := g.meeting(t)
	if _, err := g.svc.SetGuestListHidden(ctx, g.org.ID, call.ID, g.olga, false, true); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"pat@client.test", "lee@agency.test"} {
		got := g.mailer.to(to)
		if len(got) != 2 {
			t.Fatalf("%s: one update when the list was hidden: %d", to, len(got))
		}
		msg := got[1]
		onlyOrganizerAnd(t, to+"'s private update", msg, to)
		ics := unfoldICS(msg.Calendar.ICS)
		if msg.Calendar.Method != "REQUEST" || !strings.Contains(ics, "UID:"+call.ID.String()+"@teamup.example") || !strings.Contains(ics, "SEQUENCE:1") {
			t.Errorf("%s: a newer version of the same event:\n%s", to, ics)
		}
		if !strings.HasPrefix(msg.Subject, "Updated: Pitch") || !strings.Contains(msg.Body, "has made the guest list private. Nothing else has changed.") {
			t.Errorf("%s: it says what changed:\n%s\n%s", to, msg.Subject, msg.Body)
		}
	}
	// Off again: nothing is sent; the next change names everybody.
	if _, err := g.svc.SetGuestListHidden(ctx, g.org.ID, call.ID, g.olga, false, false); err != nil {
		t.Fatal(err)
	}
	if n := len(g.mailer.to("pat@client.test")); n != 2 {
		t.Errorf("showing the list sent %d", n-2)
	}
	// Hidden already: asking again sends nothing.
	if _, err := g.svc.SetGuestListHidden(ctx, g.org.ID, call.ID, g.olga, false, true); err != nil {
		t.Fatal(err)
	}
	before := len(g.mailer.to("pat@client.test"))
	if _, err := g.svc.SetGuestListHidden(ctx, g.org.ID, call.ID, g.olga, false, true); err != nil {
		t.Fatal(err)
	}
	if n := len(g.mailer.to("pat@client.test")); n != before {
		t.Errorf("hiding a hidden list sent %d", n-before)
	}

	// Hidden from the meeting's Edit with nothing else changed: the same
	// quiet update, once.
	other := g.meeting(t)
	title := "Pitch"
	if _, _, err := g.cal.UpdateMeeting(ctx, g.org.ID, other.ID, g.olga, false,
		calendar.MeetingPatch{Title: &title, HideGuestList: yes()}); err != nil {
		t.Fatal(err)
	}
	got := g.mailer.to("lee@agency.test")
	last := got[len(got)-1]
	if !strings.Contains(last.Body, "has made the guest list private") || !strings.Contains(unfoldICS(last.Calendar.ICS), "UID:"+other.ID.String()+"@") {
		t.Errorf("the Edit's quiet update: %q\n%s", last.Subject, last.Body)
	}
	onlyOrganizerAnd(t, "the Edit's quiet update", last, "lee@agency.test")

	// A meeting nobody was emailed about yet sends nothing.
	quiet := g.call(t, g.olga)
	g.scheduled(t, quiet, "Quiet")
	sent := len(g.mailer.sent)
	if _, err := g.svc.SetGuestListHidden(ctx, g.org.ID, quiet.ID, g.olga, false, true); err != nil {
		t.Fatal(err)
	}
	if len(g.mailer.sent) != sent {
		t.Errorf("hiding a list with no guests sent %d", len(g.mailer.sent)-sent)
	}
}

// response is the stored answer of a guest on a meeting's list.
func (g *guestWorld) response(t *testing.T, callID uuid.UUID, email string) string {
	t.Helper()
	l, err := g.svc.GuestLinkFor(context.Background(), g.org.ID, callID, g.olga, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range l.Invites {
		if i.Email == email {
			return i.Response
		}
	}
	t.Fatalf("%s is not invited", email)
	return ""
}

// Review item 5: a new start or end asks the guests again: the answers given
// to the old time are cleared, and the update says NEEDS-ACTION, as RFC 5546,
// Google Calendar, Outlook and TeamUp's own intake of invitations do. A new
// name keeps them. One occurrence moved on its own asks again for that
// occurrence and keeps the series' answers.
func TestANewTimeAsksTheGuestsAgain(t *testing.T) {
	g := newGuestWorld(t)
	ctx := context.Background()

	call := g.meeting(t)
	g.exec(t, `UPDATE call_guest_invites SET response = 'accepted', responded_at = NOW() WHERE call_id = $1 AND email = 'pat@client.test'`, call.ID)
	renamed := "Pitch, renamed"
	if _, _, err := g.cal.UpdateMeeting(ctx, g.org.ID, call.ID, g.olga, false, calendar.MeetingPatch{Title: &renamed}); err != nil {
		t.Fatal(err)
	}
	if l := icsAttendee(t, g.mailer.last(t, "lee@agency.test").Calendar.ICS, "pat@client.test"); !strings.Contains(l, ";PARTSTAT=ACCEPTED;") {
		t.Errorf("a new name keeps Pat's answer: %q", l)
	}
	if r := g.response(t, call.ID, "pat@client.test"); r != "accepted" {
		t.Errorf("stored after a rename: %q", r)
	}
	var start time.Time
	if err := g.pool.QueryRow(ctx, `SELECT scheduled_start FROM calls WHERE id = $1`, call.ID).Scan(&start); err != nil {
		t.Fatal(err)
	}
	later, laterEnd := start.Add(time.Hour), start.Add(90*time.Minute)
	if _, _, err := g.cal.UpdateMeeting(ctx, g.org.ID, call.ID, g.olga, false, calendar.MeetingPatch{StartsAt: &later, EndsAt: &laterEnd}); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{"lee@agency.test", "pat@client.test"} {
		if l := icsAttendee(t, g.mailer.last(t, to).Calendar.ICS, "pat@client.test"); !strings.Contains(l, ";PARTSTAT=NEEDS-ACTION;") {
			t.Errorf("%s's update after a new time: Pat %q", to, l)
		}
	}
	if r := g.response(t, call.ID, "pat@client.test"); r != "" {
		t.Errorf("a new time clears the answer: %q", r)
	}

	// A series: one occurrence moved on its own.
	seriesID, occ, start := g.series(t)
	g.exec(t, `UPDATE meeting_series_guest_invites SET response = 'accepted', responded_at = NOW() WHERE series_id = $1 AND email = 'pat@client.test'`, seriesID)
	second := start.AddDate(0, 0, 7)
	moved, movedEnd := second.Add(time.Hour), second.Add(90*time.Minute)
	if _, _, err := g.cal.UpdateMeeting(ctx, g.org.ID, occ[1], g.olga, false, calendarPatch(&moved, &movedEnd, nil, calendar.ScopeOne)); err != nil {
		t.Fatal(err)
	}
	if l := icsAttendee(t, g.mailer.last(t, "pat@client.test").Calendar.ICS, "pat@client.test"); !strings.Contains(l, ";PARTSTAT=NEEDS-ACTION;") {
		t.Errorf("the moved occurrence asks Pat again: %q", l)
	}
	if r := g.response(t, occ[0], "pat@client.test"); r != "accepted" {
		t.Errorf("the series' answer stays: %q", r)
	}
	// The series renamed: its event keeps Pat's answer, the moved occurrence asks again.
	renamedSeries := "Design review"
	if _, _, err := g.cal.UpdateMeeting(ctx, g.org.ID, occ[2], g.olga, false, calendarPatch(nil, nil, &renamedSeries, calendar.ScopeAll)); err != nil {
		t.Fatal(err)
	}
	blocks := strings.Split(unfoldICS(g.mailer.last(t, "lee@agency.test").Calendar.ICS), "BEGIN:VEVENT")[1:]
	if len(blocks) < 2 || !strings.Contains(icsAttendee(t, blocks[0], "pat@client.test"), ";PARTSTAT=ACCEPTED;") ||
		!strings.Contains(icsAttendee(t, blocks[1], "pat@client.test"), ";PARTSTAT=NEEDS-ACTION;") {
		t.Errorf("the series' event and its moved occurrence:\n%s", strings.Join(blocks, "\n---\n"))
	}
	// The whole series at a new time: the answers go.
	occ = g.seriesOccurrences(t, seriesID)
	third := start.AddDate(0, 0, 14).Add(2 * time.Hour)
	thirdEnd := third.Add(30 * time.Minute)
	if _, _, err := g.cal.UpdateMeeting(ctx, g.org.ID, occ[2], g.olga, false, calendarPatch(&third, &thirdEnd, nil, calendar.ScopeAll)); err != nil {
		t.Fatal(err)
	}
	if r := g.response(t, g.seriesOccurrences(t, seriesID)[0], "pat@client.test"); r != "" {
		t.Errorf("a series at a new time clears the answer: %q", r)
	}
	if l := icsAttendee(t, g.mailer.last(t, "lee@agency.test").Calendar.ICS, "pat@client.test"); !strings.Contains(l, ";PARTSTAT=NEEDS-ACTION;") {
		t.Errorf("the series at a new time asks Pat again: %q", l)
	}
}

// Review item 2: a member is listed to guests by an address safe to show:
// their work address, or their TeamUp email when they never had a mailbox;
// one who had a mailbox and has no work address now (mailboxes turned off,
// a closed mailbox) is named in the words and left out of the calendar part,
// so a personal (recovery) email is never passed on; and somebody
// deactivated, a leaver or deleted, is not listed at all.
func TestMembersAreListedOnlyByAnAddressSafeToShow(t *testing.T) {
	g := newGuestWorld(t)
	ctx := context.Background()
	mona := g.person(t, "Mona Mailbox", "member") // her organization turned mailboxes off
	cara := g.person(t, "Cara Closed", "member")  // her mailbox was closed
	leo := g.person(t, "Leo Leaver", "member")
	dee := g.person(t, "Dee Deactivated", "member")
	del := g.person(t, "Del Deleted", "member")
	call := g.call(t, g.olga, g.ivan, mona, cara, leo, dee, del)
	g.scheduled(t, call, "Pitch")
	for who, state := range map[uuid.UUID]string{mona: "active", cara: "closed", leo: "leaver"} {
		g.exec(t, `INSERT INTO mailboxes (org_id, kind, user_id, name, state) VALUES ($1, 'personal', $2, 'a mailbox', $3)`, g.org.ID, who, state)
	}
	g.exec(t, `UPDATE users SET is_active = FALSE WHERE id = ANY($1)`, []uuid.UUID{leo, dee})
	g.exec(t, `UPDATE users SET deleted_at = NOW() WHERE id = $1`, del)
	if _, err := g.svc.InviteGuests(ctx, g.org.ID, call.ID, g.olga, false, []string{"pat@client.test"}, "UTC"); err != nil {
		t.Fatal(err)
	}
	msg := g.mailer.last(t, "pat@client.test")
	ics := unfoldICS(msg.Calendar.ICS)
	if icsAttendee(t, ics, "ivan.invited@example.test") == "" {
		t.Errorf("a member who never had a mailbox is listed by their TeamUp email:\n%s", ics)
	}
	everything := msg.Body + msg.HTML + ics
	for _, personal := range []string{"mona.mailbox@", "cara.closed@", "leo.leaver@", "dee.deactivated@", "del.deleted@"} {
		if strings.Contains(everything, personal) {
			t.Errorf("the invitation carries %s", personal)
		}
	}
	for _, named := range []string{"Mona Mailbox", "Cara Closed"} {
		if !strings.Contains(msg.Body, named) || strings.Contains(ics, named) {
			t.Errorf("%s is named in the words and left out of the calendar part", named)
		}
	}
	for _, gone := range []string{"Leo Leaver", "Dee Deactivated", "Del Deleted"} {
		if strings.Contains(everything, gone) {
			t.Errorf("%s is listed", gone)
		}
	}
}

// Review item 10: Hide guest list is not reachable from another organization,
// even by its administrator, nor without a session.
func TestTheGuestListRouteStaysInItsOrganization(t *testing.T) {
	g := newGuestWorld(t)
	call := g.meeting(t)
	path := "/api/calls/" + call.ID.String() + "/guest-list"
	other := testsupport.SeedOrg(t, g.pool)
	admin := testsupport.SeedUser(t, g.pool, other, "ada.elsewhere@example.test", "admin")
	wantCode(t, doJSON(t, routerFor(t, g.svc, other.ID, admin, "admin"), http.MethodPut, path, `{"hidden":true}`), http.StatusNotFound)

	gin.SetMode(gin.TestMode)
	bare := gin.New()
	RegisterRoutes(bare.Group("/api"), g.svc)
	wantCode(t, doJSON(t, bare, http.MethodPut, path, `{"hidden":true}`), http.StatusUnauthorized)

	if l, err := g.svc.GuestLinkFor(context.Background(), g.org.ID, call.ID, g.olga, false); err != nil || l.HideGuestList {
		t.Errorf("nothing changed: %+v %v", l, err)
	}
}

// A recurring meeting cancelled altogether tells its guests from when: the
// first meeting that is not to happen, not the last one made.
func TestACancelledSeriesSaysFromWhen(t *testing.T) {
	g := newGuestWorld(t)
	ctx := context.Background()
	_, occ, start := g.series(t)
	if err := g.cal.CancelMeeting(ctx, g.org.ID, occ[0], g.olga, false, calendar.ScopeAll); err != nil {
		t.Fatal(err)
	}
	msg := g.mailer.last(t, "pat@client.test")
	if msg.Calendar == nil || msg.Calendar.Method != "CANCEL" {
		t.Fatalf("the cancellation: %q", msg.Subject)
	}
	first := start.Format("Monday 2 January 2006")
	if !strings.Contains(msg.Body, "From:      "+first+"\n") {
		t.Errorf("the cancellation says it is off from %s:\n%s", first, msg.Body)
	}
	if strings.Contains(msg.Body, "Next:") {
		t.Errorf("a cancelled series has no next meeting:\n%s", msg.Body)
	}
}
