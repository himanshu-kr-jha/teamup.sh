package calendar

// Yes / Maybe / No to a TeamUp meeting (the owner's decisions of 2 January
// 2027): each invitee's answer is kept, everybody sees the counts ("3 going"),
// the organizer gets an Activity item only when somebody answers No or Maybe,
// and the answer reaches Google Calendar for whoever linked it.

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/testsupport"
)

type rsvpItem struct {
	Title      string      `json:"title"`
	Source     string      `json:"source"`
	Rsvp       string      `json:"rsvp"`
	Going      *RsvpCounts `json:"going"`
	NotesOn    bool        `json:"notesOn"`
	NotesReady bool        `json:"notesReady"`
}

func (e *env) rsvpItems(t *testing.T, as, who uuid.UUID, role string) []rsvpItem {
	t.Helper()
	return itemsFrom(t, e.as(t, as, role), who)
}

// asNotesReader is somebody given "Read minutes of their meetings" under Roles.
func (e *env) asNotesReader(t *testing.T, user uuid.UUID) *gin.Engine {
	t.Helper()
	svc := NewService(e.pool)
	svc.SetNotifier(e.notifier)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", e.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{"member"})
		c.Set("user_permissions", []string{auth.PermNotesReadOwn})
		c.Next()
	})
	RegisterRoutes(api, svc)
	return r
}

func itemsFrom(t *testing.T, r *gin.Engine, who uuid.UUID) []rsvpItem {
	t.Helper()
	w := call(t, r, http.MethodGet, "/api/calendar?userId="+who.String()+"&"+window(), nil)
	want(t, w, http.StatusOK)
	var body struct {
		Items []rsvpItem `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Items
}

func findRsvp(items []rsvpItem, title string) (rsvpItem, bool) {
	for _, i := range items {
		if i.Title == title {
			return i, true
		}
	}
	return rsvpItem{}, false
}

func (e *env) answer(t *testing.T, who uuid.UUID, role, meetingID, answer string) (int, RsvpCounts) {
	t.Helper()
	w := call(t, e.as(t, who, role), http.MethodPut, "/api/meetings/"+meetingID+"/rsvp", map[string]string{"answer": answer})
	var body struct {
		Going RsvpCounts `json:"going"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body.Going
}

func (e *env) rsvpNotes(t *testing.T, who uuid.UUID) []string {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT title FROM notifications WHERE user_id = $1 AND type = 'meeting.rsvp' ORDER BY created_at`, who)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func TestInviteesAnswerAndEverybodySeesTheCounts(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	asha := e.person(t, "Asha Asker", "member")
	ben := e.person(t, "Ben Bystander", "member")
	cara := e.person(t, "Cara Carter", "member")
	m := e.mustSchedule(t, olga, "member", "Release check", at(11, 0), at(12, 0), asha, ben, cara)

	// The organizer is going unless they say otherwise.
	if code, going := e.answer(t, asha, "member", m.meeting.ID, "yes"); code != http.StatusOK || going.Yes != 2 {
		t.Fatalf("Asha says yes: %d %+v", code, going)
	}
	e.answer(t, ben, "member", m.meeting.ID, "maybe")
	code, going := e.answer(t, cara, "member", m.meeting.ID, "no")
	if code != http.StatusOK || going != (RsvpCounts{Yes: 2, Maybe: 1, No: 1}) {
		t.Fatalf("counts after three answers: %d %+v", code, going)
	}

	// On Asha's calendar: her own answer and the counts.
	it, ok := findRsvp(e.rsvpItems(t, asha, asha, "member"), "Release check")
	if !ok {
		t.Fatal("the meeting is on Asha's calendar")
	}
	if it.Rsvp != "yes" || it.Going == nil || *it.Going != (RsvpCounts{Yes: 2, Maybe: 1, No: 1}) {
		t.Errorf("Asha's entry: %+v", it)
	}
	// The organizer sees the same counts, and is going without saying so.
	it, _ = findRsvp(e.rsvpItems(t, olga, olga, "member"), "Release check")
	if it.Going == nil || it.Going.Yes != 2 || it.Rsvp != "yes" {
		t.Errorf("the organizer's entry: %+v", it)
	}

	// Changing your mind changes the counts rather than adding to them.
	if _, going := e.answer(t, asha, "member", m.meeting.ID, "no"); going != (RsvpCounts{Yes: 1, Maybe: 1, No: 2}) {
		t.Errorf("after Asha changes her mind: %+v", going)
	}
	// And an empty answer takes it back.
	if _, going := e.answer(t, asha, "member", m.meeting.ID, ""); going != (RsvpCounts{Yes: 1, Maybe: 1, No: 1}) {
		t.Errorf("after Asha takes her answer back: %+v", going)
	}
}

func TestTheOrganizerHearsOnlyAboutNoAndMaybe(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	asha := e.person(t, "Asha Asker", "member")
	ben := e.person(t, "Ben Bystander", "member")
	m := e.mustSchedule(t, olga, "member", "Release check", at(11, 0), at(12, 0), asha, ben)

	e.answer(t, asha, "member", m.meeting.ID, "yes")
	if got := e.rsvpNotes(t, olga); len(got) != 0 {
		t.Fatalf("a yes tells the organizer nothing, got %v", got)
	}
	e.answer(t, asha, "member", m.meeting.ID, "no")
	e.answer(t, ben, "member", m.meeting.ID, "maybe")
	got := e.rsvpNotes(t, olga)
	if len(got) != 2 || got[0] != "Asha Asker can't come to Release check" || got[1] != "Ben Bystander might come to Release check" {
		t.Fatalf("the organizer's Activity: %v", got)
	}
	// The same answer again is not news.
	e.answer(t, ben, "member", m.meeting.ID, "maybe")
	if got := e.rsvpNotes(t, olga); len(got) != 2 {
		t.Errorf("answering the same again tells nobody, got %v", got)
	}
	// Invitees are not told about each other's answers.
	if got := e.rsvpNotes(t, asha); len(got) != 0 {
		t.Errorf("Asha is told nothing, got %v", got)
	}
}

func TestOnlyAnInviteeAnswers(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	asha := e.person(t, "Asha Asker", "member")
	stranger := e.person(t, "Sam Stranger", "member")
	m := e.mustSchedule(t, olga, "member", "Release check", at(11, 0), at(12, 0), asha)

	// Somebody else's meeting: not theirs to answer.
	if code, _ := e.answer(t, stranger, "member", m.meeting.ID, "yes"); code != http.StatusNotFound {
		t.Errorf("somebody not invited: got %d, want 404", code)
	}
	// An administrator who is not invited has no answer to give either.
	if code, _ := e.answer(t, e.org.OwnerID, "owner", m.meeting.ID, "yes"); code != http.StatusNotFound {
		t.Errorf("an owner not invited: got %d, want 404", code)
	}
	// Another organization.
	other := testsupport.SeedOrg(t, e.pool)
	w := call(t, buildRouter(t, e.pool, e.notifier, other.ID, other.OwnerID, []string{"owner"}), http.MethodPut,
		"/api/meetings/"+m.meeting.ID+"/rsvp", map[string]string{"answer": "yes"})
	if w.Code != http.StatusNotFound {
		t.Errorf("another organization: got %d, want 404", w.Code)
	}
	// Nonsense.
	if code, _ := e.answer(t, asha, "member", m.meeting.ID, "perhaps"); code != http.StatusBadRequest {
		t.Errorf("an answer that is not yes, maybe or no: got %d, want 400", code)
	}
	if code, _ := e.answer(t, asha, "member", uuid.NewString(), "yes"); code != http.StatusNotFound {
		t.Errorf("a meeting that does not exist: got %d, want 404", code)
	}
}

func TestAnAnswerNudgesGoogleCalendar(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	asha := e.person(t, "Asha Asker", "member")
	m := e.mustSchedule(t, olga, "member", "Release check", at(11, 0), at(12, 0), asha)

	svc := NewService(e.pool)
	var nudged []uuid.UUID
	svc.OnMeetingsChanged(func(people []uuid.UUID) { nudged = append(nudged, people...) })
	if _, err := svc.Respond(context.Background(), e.org.ID, uuid.MustParse(m.meeting.ID), asha, "no"); err != nil {
		t.Fatal(err)
	}
	if len(nudged) == 0 || nudged[0] != asha {
		t.Errorf("Asha's Google Calendar should be brought up to date, nudged %v", nudged)
	}
}

func TestMeetingsSayWhetherNotesAreOnAndReady(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	m := e.mustSchedule(t, olga, "member", "Release check", at(11, 0), at(12, 0))
	plain := e.mustSchedule(t, olga, "member", "Coffee", at(14, 0), at(14, 30))
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE calls SET notes_on = TRUE WHERE id = $1`, m.meeting.ID); err != nil {
		t.Fatal(err)
	}

	items := e.rsvpItems(t, olga, olga, "member")
	it, _ := findRsvp(items, "Release check")
	if !it.NotesOn || it.NotesReady {
		t.Errorf("notes chosen for the meeting, none written yet: %+v", it)
	}
	if c, _ := findRsvp(items, "Coffee"); c.NotesOn || c.NotesReady {
		t.Errorf("no notes for coffee: %+v", c)
	}

	if _, err := e.pool.Exec(ctx, `INSERT INTO meeting_notes (call_id, org_id, status, minutes) VALUES ($1, $2, 'ready', '{"summary":"ok"}')`, m.meeting.ID, e.org.ID); err != nil {
		t.Fatal(err)
	}
	// Olga was in both, so their minutes are hers to read.
	if _, err := e.pool.Exec(ctx, `UPDATE call_participants SET joined_at = scheduled.s, left_at = scheduled.s + interval '10 minutes'
		FROM (SELECT id, scheduled_start AS s FROM calls WHERE id = ANY($1::uuid[])) scheduled
		WHERE call_id = scheduled.id AND user_id = $2`, []string{m.meeting.ID, plain.meeting.ID}, olga); err != nil {
		t.Fatal(err)
	}
	// Minutes still being written are not ready.
	if _, err := e.pool.Exec(ctx, `INSERT INTO meeting_notes (call_id, org_id, status) VALUES ($1, $2, 'writing')`, plain.meeting.ID, e.org.ID); err != nil {
		t.Fatal(err)
	}
	items = itemsFrom(t, e.asNotesReader(t, olga), olga)
	if it, _ := findRsvp(items, "Release check"); !it.NotesReady {
		t.Errorf("minutes written: %+v", it)
	}
	if c, _ := findRsvp(items, "Coffee"); c.NotesReady {
		t.Errorf("minutes being written are not ready: %+v", c)
	}
}

func TestTheOrganizationsDefaultDecidesNotesOn(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	e.mustSchedule(t, olga, "member", "Release check", at(11, 0), at(12, 0))

	svc := NewService(e.pool)
	svc.SetNotesDefault(func(context.Context, uuid.UUID) (bool, bool) { return true, true })
	items, err := svc.Calendar(context.Background(), e.org.ID, olga, olga, false, at(0, 0), at(23, 59))
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, it := range items {
		if it.Title == "Release check" {
			found = true
			if !it.NotesOn {
				t.Errorf("notes in every call by default: %+v", it)
			}
		}
	}
	if !found {
		t.Fatal("the meeting is on the calendar")
	}
}

// "Notes ready" is only for somebody who may open those minutes: an
// administrator of notes, or somebody who was in the call. Anybody else would
// be shown a badge that leads nowhere.
func TestNotesReadyOnlyForWhoMayReadTheMinutes(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	asha := e.person(t, "Asha Asker", "member")
	m := e.mustSchedule(t, olga, "member", "Release check", at(11, 0), at(12, 0), asha)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO meeting_notes (call_id, org_id, status, minutes) VALUES ($1, $2, 'ready', '{"summary":"ok"}')`, m.meeting.ID, e.org.ID); err != nil {
		t.Fatal(err)
	}

	// Asha never came, so the minutes are not hers to read.
	if it, _ := findRsvp(itemsFrom(t, e.asNotesReader(t, asha), asha), "Release check"); it.NotesReady {
		t.Errorf("somebody who was not in the call is not told of minutes they cannot open: %+v", it)
	}
	// An administrator of notes reads every meeting's, there or not.
	if it, _ := findRsvp(e.rsvpItems(t, e.org.OwnerID, asha, "owner"), "Release check"); !it.NotesReady {
		t.Errorf("the owner may read every meeting's minutes: %+v", it)
	}
	// Once she was in it, they are.
	if _, err := e.pool.Exec(ctx, `UPDATE call_participants SET joined_at = $3, left_at = $4 WHERE call_id = $1 AND user_id = $2`, m.meeting.ID, asha, at(11, 0), at(11, 30)); err != nil {
		t.Fatal(err)
	}
	// Somebody not given meeting notes at all is never told of them.
	if it, _ := findRsvp(e.rsvpItems(t, asha, asha, "member"), "Release check"); it.NotesReady {
		t.Errorf("a member without meeting notes is not told of minutes: %+v", it)
	}
	found := false
	after := itemsFrom(t, e.asNotesReader(t, asha), asha)
	for _, it := range after {
		if it.Title == "Release check" && it.NotesReady {
			found = true
		}
	}
	if !found {
		t.Errorf("somebody who was in the call sees the minutes are ready: %+v", after)
	}
}

// Two answers at once, as a double press or two servers would send them, tell
// the organizer once.
func TestAnswersAtOnceTellTheOrganizerOnce(t *testing.T) {
	e := newEnv(t)
	olga := e.person(t, "Olga Organizer", "member")
	asha := e.person(t, "Asha Asker", "member")
	m := e.mustSchedule(t, olga, "member", "Release check", at(11, 0), at(12, 0), asha)

	svc := NewService(e.pool)
	svc.SetNotifier(e.notifier)
	id := uuid.MustParse(m.meeting.ID)
	const n = 8
	done := make(chan error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func() {
			<-start
			_, err := svc.Respond(context.Background(), e.org.ID, id, asha, "no")
			done <- err
		}()
	}
	close(start)
	for i := 0; i < n; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if got := e.rsvpNotes(t, olga); len(got) != 1 {
		t.Errorf("one No, however many times it arrived at once, got %v", got)
	}
}
