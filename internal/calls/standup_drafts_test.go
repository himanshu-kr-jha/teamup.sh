package calls

// A stand-up that writes itself (Idea 14): before each day's call everybody a
// stand-up is for gets a draft of their update, written from their own
// activity, which they edit and post or skip.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/notetaker"
	"github.com/teamup/teamup/internal/testsupport"
)

type standupDayBody struct {
	Date        string `json:"date"`
	DraftsOn    bool   `json:"draftsOn"`
	CanPost     bool   `json:"canPost"`
	AIAvailable bool   `json:"aiAvailable"`
	Mine        *struct {
		Yesterday string `json:"yesterday"`
		Today     string `json:"today"`
		Blocked   string `json:"blocked"`
		State     string `json:"state"`
		WrittenBy string `json:"writtenBy"`
		Sources   []struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		} `json:"sources"`
	} `json:"mine"`
	Team []struct {
		UserID string `json:"userId"`
		Name   string `json:"name"`
		Status string `json:"status"`
		Update *struct {
			Yesterday string `json:"yesterday"`
			Today     string `json:"today"`
			Blocked   string `json:"blocked"`
		} `json:"update"`
	} `json:"team"`
}

// fakeModel answers as the note-taker's model would.
type fakeModel struct {
	mu      sync.Mutex
	answer  string
	err     error
	prompts []string
}

func (f *fakeModel) AskModel(_ context.Context, _ uuid.UUID, _, prompt string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, prompt)
	return f.answer, f.err
}

func (f *fakeModel) ModelAvailable(context.Context, uuid.UUID) bool { return f.err == nil }

func (e *lkEnv) standupDay(t *testing.T, as uuid.UUID, role, meetingID, date string) (int, standupDayBody) {
	t.Helper()
	path := "/api/standing-meetings/" + meetingID + "/updates"
	if date != "" {
		path += "?date=" + date
	}
	w := doJSON(t, e.as(t, as, role), http.MethodGet, path, "")
	var d standupDayBody
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatalf("decode day %q: %v", w.Body.String(), err)
		}
	}
	return w.Code, d
}

// standupScene is a 09:00 UTC stand-up for everybody made long ago, with Ann
// and Bob in it, at 08:40 on Tuesday 3 March 2026.
type standupScene struct {
	meeting  standingMeeting
	ann, bob uuid.UUID
	now      time.Time
}

func (e *lkEnv) standupScene(t *testing.T) standupScene {
	t.Helper()
	ctx := context.Background()
	m := e.mustCreateStanding(t, "Platform stand-up", "09:00", "UTC")
	for _, q := range []string{
		`UPDATE standing_meetings SET created_at = '2026-01-01'`,
		`UPDATE users SET created_at = '2026-01-01'`,
	} {
		if _, err := e.pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	s := standupScene{meeting: m, ann: e.person(t, "Ann Archer", "member"), bob: e.person(t, "Bob Baker", "member"),
		now: time.Date(2026, 3, 3, 8, 40, 0, 0, time.UTC)}
	e.svc.SetClock(func() time.Time { return s.now })
	return s
}

func (e *lkEnv) seedTask(t *testing.T, key, title, status string, assignee *uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO tasks (org_id, reporter_id, assignee_id, title, status, task_key)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, e.org.ID, e.org.OwnerID, assignee, title, status, key).Scan(&id); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	return id
}

func (e *lkEnv) notificationsOf(t *testing.T, user uuid.UUID, kind string) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM notifications WHERE user_id = $1 AND type = $2`, user, kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestADraftIsWrittenShortlyBeforeTheCallFromThePersonsOwnActivityOnly(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	s := e.standupScene(t)
	yesterday := time.Date(2026, 3, 2, 15, 0, 0, 0, time.UTC)

	// What Ann did since yesterday's stand-up.
	moved := e.seedTask(t, "PHO-208", "Reconnect loops", "in_review", &s.ann)
	e.exec(t, `INSERT INTO task_activities (task_id, user_id, field, old_value, new_value, created_at) VALUES ($1, $2, 'status', 'in_progress', 'in_review', $3)`, moved, s.ann, yesterday)
	done := e.seedTask(t, "PHO-199", "Search speed-up", "done", &s.ann)
	e.exec(t, `INSERT INTO task_activities (task_id, user_id, field, old_value, new_value, created_at) VALUES ($1, $2, 'status', 'in_review', 'done', $3)`, done, s.ann, yesterday)
	e.exec(t, `INSERT INTO task_comments (task_id, user_id, content, created_at) VALUES ($1, $2, 'Looks good', $3)`, moved, s.ann, yesterday)
	due := e.seedTask(t, "PHO-212", "Fix 2G reconnect", "todo", &s.ann)
	e.exec(t, `UPDATE tasks SET due_date = $2 WHERE id = $1`, due, time.Date(2026, 3, 3, 17, 0, 0, 0, time.UTC))
	blocked := e.seedTask(t, "PHO-220", "Release notes", "blocked", &s.ann)
	e.exec(t, `UPDATE tasks SET blocked_note = 'Waiting on legal' WHERE id = $1`, blocked)
	platform := testsupport.SeedChannel(t, e.pool, e.org, "platform", s.ann, s.bob)
	e.exec(t, `INSERT INTO messages (org_id, channel_id, user_id, content, created_at) VALUES ($1, $2, $3, 'Agreed to ship 2.14 at 4 PM', $4)`, e.org.ID, platform, s.ann, yesterday)

	// What Ann may not see, or did not do, is left out.
	secret := testsupport.SeedChannel(t, e.pool, e.org, "secret", s.ann)
	e.exec(t, `INSERT INTO messages (org_id, channel_id, user_id, content, created_at) VALUES ($1, $2, $3, 'Secret plans', $4)`, e.org.ID, secret, s.ann, yesterday)
	e.exec(t, `DELETE FROM channel_members WHERE channel_id = $1 AND user_id = $2`, secret, s.ann)
	dm := testsupport.SeedChannel(t, e.pool, e.org, "", s.ann, s.bob)
	e.exec(t, `UPDATE channels SET type = 'dm' WHERE id = $1`, dm)
	e.exec(t, `INSERT INTO messages (org_id, channel_id, user_id, content, created_at) VALUES ($1, $2, $3, 'Private words', $4)`, e.org.ID, dm, s.ann, yesterday)
	bobs := e.seedTask(t, "PHO-300", "Bob's own task", "in_progress", &s.bob)
	e.exec(t, `INSERT INTO task_activities (task_id, user_id, field, old_value, new_value, created_at) VALUES ($1, $2, 'status', 'todo', 'in_progress', $3)`, bobs, s.bob, yesterday)

	// Too early: nothing yet.
	if n, err := e.svc.SweepStandupDrafts(ctx, time.Date(2026, 3, 3, 7, 0, 0, 0, time.UTC)); err != nil || n != 0 {
		t.Fatalf("two hours before the call nothing is drafted, got %d (%v)", n, err)
	}
	if n, err := e.svc.SweepStandupDrafts(ctx, s.now); err != nil || n == 0 {
		t.Fatalf("twenty minutes before the call the drafts are written, got %d (%v)", n, err)
	}

	code, day := e.standupDay(t, s.ann, "member", s.meeting.ID, "")
	if code != http.StatusOK || day.Mine == nil {
		t.Fatalf("Ann reads her draft, got %d %+v", code, day)
	}
	if day.Date != "2026-03-03" || !day.CanPost || day.Mine.State != "draft" || day.Mine.WrittenBy != "list" {
		t.Errorf("a draft for today written as a plain list without a model, got %+v", day)
	}
	all := day.Mine.Yesterday + "\n" + day.Mine.Today + "\n" + day.Mine.Blocked
	for _, want := range []string{"PHO-208", "In review", "PHO-199", "Agreed to ship 2.14"} {
		if !strings.Contains(day.Mine.Yesterday, want) {
			t.Errorf("yesterday mentions %q, got %q", want, day.Mine.Yesterday)
		}
	}
	if !strings.Contains(day.Mine.Today, "PHO-212") {
		t.Errorf("today has the task due today, got %q", day.Mine.Today)
	}
	if !strings.Contains(day.Mine.Blocked, "Waiting on legal") {
		t.Errorf("blocked has the blocked task's note, got %q", day.Mine.Blocked)
	}
	for _, never := range []string{"Secret plans", "Private words", "PHO-300"} {
		if strings.Contains(all, never) {
			t.Errorf("the draft must not hold %q, got %q", never, all)
		}
	}
	if len(day.Mine.Sources) == 0 {
		t.Error("the draft says what it was built from")
	}

	// She is told once, however many sweeps or servers.
	if got := e.notificationsOf(t, s.ann, "standup.draft"); got != 1 {
		t.Errorf("Ann is told her draft is ready once, got %d", got)
	}
	if n, _ := e.svc.SweepStandupDrafts(ctx, s.now.Add(time.Minute)); n != 0 {
		t.Errorf("a second sweep writes nothing, got %d", n)
	}
	if got := e.notificationsOf(t, s.ann, "standup.draft"); got != 1 {
		t.Errorf("still told once, got %d", got)
	}
}

func TestADraftIsOnlyItsWritersUntilPostedAndThenTheStandUpsAudiences(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	s := e.standupScene(t)
	if _, err := e.svc.SweepStandupDrafts(ctx, s.now); err != nil {
		t.Fatal(err)
	}

	// Bob sees that Ann has not posted, and nothing of her draft.
	_, bobsView := e.standupDay(t, s.bob, "member", s.meeting.ID, "")
	for _, p := range bobsView.Team {
		if p.UserID == s.ann.String() && (p.Status != "notYet" || p.Update != nil) {
			t.Errorf("Ann's draft is hers alone, Bob sees %+v", p)
		}
	}

	body := `{"date":"2026-03-03","yesterday":"Merged the search speed-up.","today":"Fix PHO-212.","blocked":""}`
	if w := doJSON(t, e.as(t, s.ann, "member"), http.MethodPost, "/api/standing-meetings/"+s.meeting.ID+"/updates/mine/post", body); w.Code != http.StatusOK {
		t.Fatalf("Ann posts her update, got %d %s", w.Code, w.Body.String())
	}
	_, bobsView = e.standupDay(t, s.bob, "member", s.meeting.ID, "")
	found := false
	for _, p := range bobsView.Team {
		if p.UserID == s.ann.String() {
			found = true
			if p.Status != "posted" || p.Update == nil || p.Update.Yesterday != "Merged the search speed-up." || p.Update.Blocked != "" {
				t.Errorf("Bob reads what Ann posted, got %+v", p)
			}
		}
	}
	if !found {
		t.Error("Ann is in the team list")
	}

	// Somebody the stand-up is not for does not even know of it.
	teamOnly := e.person(t, "Cat Outside", "member")
	code, m := e.createStanding(t, e.org.OwnerID, "owner",
		`{"name":"Ann's team","timeOfDay":"09:00","timeZone":"UTC","weekdays":[1,2,3,4,5,6,7],"personIds":["`+s.ann.String()+`"]}`)
	if code != http.StatusCreated {
		t.Fatalf("create a stand-up for Ann alone, got %d", code)
	}
	if code, _ := e.standupDay(t, teamOnly, "member", m.ID, ""); code != http.StatusNotFound {
		t.Errorf("a stand-up Cat is not in is not found, got %d", code)
	}
	if w := doJSON(t, e.as(t, teamOnly, "member"), http.MethodPost, "/api/standing-meetings/"+m.ID+"/updates/mine/post", body); w.Code != http.StatusNotFound {
		t.Errorf("Cat cannot post to it, got %d", w.Code)
	}
	// Nor anybody from another organization.
	other := testsupport.SeedOrg(t, e.pool)
	if code, _ := e.standupDayIn(t, other, s.meeting.ID); code != http.StatusNotFound {
		t.Errorf("another organization's owner does not find it, got %d", code)
	}
}

func (e *lkEnv) standupDayIn(t *testing.T, org *testsupport.Org, meetingID string) (int, string) {
	t.Helper()
	w := doJSON(t, routerFor(t, e.svc, org.ID, org.OwnerID, "owner"), http.MethodGet, "/api/standing-meetings/"+meetingID+"/updates", "")
	return w.Code, w.Body.String()
}

func TestTheNoteTakersModelWritesTheDraftAndAPlainListStandsInWhenItFails(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	s := e.standupScene(t)
	task := e.seedTask(t, "PHO-208", "Reconnect loops", "in_review", &s.ann)
	e.exec(t, `INSERT INTO task_activities (task_id, user_id, field, old_value, new_value, created_at) VALUES ($1, $2, 'status', 'in_progress', 'in_review', $3)`, task, s.ann, s.now.Add(-6*time.Hour))

	model := &fakeModel{answer: "Sure.\n{\"yesterday\": \"Moved PHO-208 to In review.\", \"today\": \"Review Alice's PR.\", \"blocked\": \"Nothing\"}"}
	e.svc.SetStandupModel(model)
	if _, err := e.svc.SweepStandupDrafts(ctx, s.now); err != nil {
		t.Fatal(err)
	}
	_, day := e.standupDay(t, s.ann, "member", s.meeting.ID, "")
	if day.Mine == nil || day.Mine.WrittenBy != "ai" || day.Mine.Yesterday != "Moved PHO-208 to In review." || day.Mine.Today != "Review Alice's PR." {
		t.Fatalf("the model's draft, got %+v", day.Mine)
	}
	if !day.AIAvailable {
		t.Error("the page says a model writes the drafts")
	}
	model.mu.Lock()
	var annsPrompt string
	for _, p := range model.prompts {
		if strings.Contains(p, "PHO-208") {
			annsPrompt = p
		}
	}
	model.mu.Unlock()
	if annsPrompt == "" {
		t.Error("the model is asked with Ann's activity")
	}

	// Written again with the model failing: the plain list.
	model.err = errors.New("the service is not available")
	model.answer = ""
	w := doJSON(t, e.as(t, s.ann, "member"), http.MethodPost, "/api/standing-meetings/"+s.meeting.ID+"/updates/mine/draft", `{"again":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("Ann asks for her draft again, got %d %s", w.Code, w.Body.String())
	}
	_, day = e.standupDay(t, s.ann, "member", s.meeting.ID, "")
	if day.Mine == nil || day.Mine.WrittenBy != "list" || !strings.Contains(day.Mine.Yesterday, "PHO-208") {
		t.Errorf("a plain list when the model fails, got %+v", day.Mine)
	}

	// Switched off by the administrator: the note-taker says there is no
	// model, and the draft is the plain list.
	model.err = notetaker.ErrNoModel
	doJSON(t, e.as(t, s.ann, "member"), http.MethodPost, "/api/standing-meetings/"+s.meeting.ID+"/updates/mine/draft", `{"again":true}`)
	_, day = e.standupDay(t, s.ann, "member", s.meeting.ID, "")
	if day.Mine == nil || day.Mine.WrittenBy != "list" || day.AIAvailable {
		t.Errorf("no model: a plain list, and the page says so, got %+v", day)
	}
}

func TestSkippingAndEditingADraftAndTheSwitchInTheStandUpDialog(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	s := e.standupScene(t)

	// Drafts are switched off for this stand-up by whoever manages it.
	w := doJSON(t, e.asOwner(t), http.MethodPatch, "/api/standing-meetings/"+s.meeting.ID, `{"draftsOn":false}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"draftsOn":false`) {
		t.Fatalf("the owner switches drafts off, got %d %s", w.Code, w.Body.String())
	}
	if n, _ := e.svc.SweepStandupDrafts(ctx, s.now); n != 0 {
		t.Errorf("no drafts for a stand-up with them off, got %d", n)
	}
	_, day := e.standupDay(t, s.ann, "member", s.meeting.ID, "")
	if day.DraftsOn || day.Mine != nil {
		t.Errorf("the day says drafts are off, got %+v", day)
	}
	if w := doJSON(t, e.as(t, s.ann, "member"), http.MethodPost, "/api/standing-meetings/"+s.meeting.ID+"/updates/mine/draft", `{}`); w.Code != http.StatusConflict {
		t.Errorf("no draft while they are off, got %d", w.Code)
	}
	// A member cannot switch them back on.
	if w := doJSON(t, e.as(t, s.ann, "member"), http.MethodPatch, "/api/standing-meetings/"+s.meeting.ID, `{"draftsOn":true}`); w.Code != http.StatusForbidden {
		t.Errorf("only whoever manages it switches drafts, got %d", w.Code)
	}
	doJSON(t, e.asOwner(t), http.MethodPatch, "/api/standing-meetings/"+s.meeting.ID, `{"draftsOn":true}`)

	// Ann opens the page before the sweep: her draft is written then.
	if w := doJSON(t, e.as(t, s.ann, "member"), http.MethodPost, "/api/standing-meetings/"+s.meeting.ID+"/updates/mine/draft", `{}`); w.Code != http.StatusOK {
		t.Fatalf("Ann's draft is written when she asks, got %d %s", w.Code, w.Body.String())
	}
	// She edits it; it stays hers.
	if w := doJSON(t, e.as(t, s.ann, "member"), http.MethodPut, "/api/standing-meetings/"+s.meeting.ID+"/updates/mine",
		`{"date":"2026-03-03","yesterday":"Edited","today":"Plans","blocked":"Nothing"}`); w.Code != http.StatusOK {
		t.Fatalf("Ann saves her edit, got %d %s", w.Code, w.Body.String())
	}
	_, day = e.standupDay(t, s.ann, "member", s.meeting.ID, "")
	if day.Mine == nil || day.Mine.Yesterday != "Edited" || day.Mine.State != "draft" {
		t.Errorf("the edit is kept as a draft, got %+v", day.Mine)
	}
	// And skips today: Bob sees she skipped, with nothing of it.
	if w := doJSON(t, e.as(t, s.ann, "member"), http.MethodPost, "/api/standing-meetings/"+s.meeting.ID+"/updates/mine/skip", `{"date":"2026-03-03"}`); w.Code != http.StatusOK {
		t.Fatalf("Ann skips, got %d %s", w.Code, w.Body.String())
	}
	_, bobsView := e.standupDay(t, s.bob, "member", s.meeting.ID, "")
	for _, p := range bobsView.Team {
		if p.UserID == s.ann.String() && (p.Status != "skipped" || p.Update != nil) {
			t.Errorf("Bob sees Ann skipped and nothing more, got %+v", p)
		}
	}
	// The sweep does not write her a new one, nor tell her.
	if _, err := e.svc.SweepStandupDrafts(ctx, s.now); err != nil {
		t.Fatal(err)
	}
	if got := e.notificationsOf(t, s.ann, "standup.draft"); got != 0 {
		t.Errorf("Ann, who skipped, is not told, got %d", got)
	}
	// A day that is over cannot be posted to.
	if w := doJSON(t, e.as(t, s.bob, "member"), http.MethodPost, "/api/standing-meetings/"+s.meeting.ID+"/updates/mine/post",
		`{"date":"2026-03-01","yesterday":"x","today":"y","blocked":""}`); w.Code != http.StatusBadRequest {
		t.Errorf("only today's update can be posted, got %d", w.Code)
	}
}

func TestACallShowsTheUpdatesPostedForItsDay(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	s := e.standupScene(t)
	if _, err := e.svc.SweepStandupDrafts(ctx, s.now); err != nil {
		t.Fatal(err)
	}
	doJSON(t, e.as(t, s.ann, "member"), http.MethodPost, "/api/standing-meetings/"+s.meeting.ID+"/updates/mine/post",
		`{"date":"2026-03-03","yesterday":"Shipped","today":"Testing","blocked":""}`)
	e.svc.SetClock(func() time.Time { return s.now.Add(25 * time.Minute) })
	j := e.mustJoinStanding(t, s.bob, "member", s.meeting.ID)

	w := doJSON(t, e.as(t, s.bob, "member"), http.MethodGet, "/api/calls/"+j.CallID+"/standup-updates", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Shipped") || !strings.Contains(w.Body.String(), s.ann.String()) {
		t.Fatalf("Bob sees Ann's posted update in the call, got %d %s", w.Code, w.Body.String())
	}
	// Only what was posted: Bob's own draft is not in the call's list.
	if strings.Contains(w.Body.String(), `"userId":"`+s.bob.String()+`"`) {
		t.Errorf("a draft is not shown in the call, got %s", w.Body.String())
	}
	outsider := testsupport.SeedOrg(t, e.pool)
	w = doJSON(t, routerFor(t, e.svc, outsider.ID, outsider.OwnerID, "owner"), http.MethodGet, "/api/calls/"+j.CallID+"/standup-updates", "")
	if w.Code != http.StatusNotFound {
		t.Errorf("another organization does not find the call, got %d", w.Code)
	}
	// The attendance view reads posted updates over a range.
	w = doJSON(t, e.asOwner(t), http.MethodGet, "/api/standing-meetings/"+s.meeting.ID+"/updates/posted?from=2026-03-01&to=2026-03-03", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Shipped") || !strings.Contains(w.Body.String(), "2026-03-03") {
		t.Errorf("the posted updates by day, got %d %s", w.Code, w.Body.String())
	}
}

// A server that claimed a draft and stopped before writing it does not leave
// the person without one: another server takes the claim over after a while,
// and never while it is fresh.
func TestADraftAServerClaimedAndNeverWroteIsTakenOver(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	s := e.standupScene(t)
	claim := func(age string) {
		e.exec(t, `DELETE FROM standup_updates`)
		e.exec(t, `INSERT INTO standup_updates (org_id, standing_meeting_id, occurrence_date, user_id, state, since, updated_at)
			VALUES ($1, $2, '2026-03-03', $3, 'drafting', now(), now() - $4::interval)`, e.org.ID, s.meeting.ID, s.ann, age)
	}
	state := func() string {
		var st string
		if err := e.pool.QueryRow(ctx, `SELECT state FROM standup_updates WHERE user_id = $1`, s.ann).Scan(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	claim("1 minute")
	if _, err := e.svc.SweepStandupDrafts(ctx, s.now); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != "drafting" {
		t.Errorf("a fresh claim is left to the server that has it, got %s", got)
	}
	claim("11 minutes")
	if _, err := e.svc.SweepStandupDrafts(ctx, s.now); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != "draft" {
		t.Errorf("a stale claim is taken over and the draft written, got %s", got)
	}
}

// The push that says a draft is ready opens the stand-up's page when tapped:
// the service worker goes where the notification's url says.
func TestTheDraftReadyNotificationOpensTheStandUpsPage(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	s := e.standupScene(t)
	if _, err := e.svc.SweepStandupDrafts(ctx, s.now); err != nil {
		t.Fatal(err)
	}
	var url string
	if err := e.pool.QueryRow(ctx, `SELECT COALESCE(data->>'url', '') FROM notifications WHERE user_id = $1 AND type = 'standup.draft'`, s.ann).Scan(&url); err != nil {
		t.Fatal(err)
	}
	if want := "/meetings/standups/" + s.meeting.ID; url != want {
		t.Errorf("the notification opens %q, got %q", want, url)
	}
}

// When the model fails for one person, the rest of that stand-up's drafts in
// the same sweep are plain lists at once, so one slow or broken model cannot
// hold every other stand-up's drafts back past their calls.
func TestAFailingModelIsAskedOnceASweepForAStandUp(t *testing.T) {
	e := newLK(t)
	ctx := context.Background()
	s := e.standupScene(t)
	for i, who := range []uuid.UUID{s.ann, s.bob} {
		task := e.seedTask(t, "PHO-"+string(rune('1'+i)), "Work", "in_progress", &who)
		e.exec(t, `INSERT INTO task_activities (task_id, user_id, field, old_value, new_value, created_at) VALUES ($1, $2, 'status', 'todo', 'in_progress', $3)`, task, who, s.now.Add(-6*time.Hour))
	}
	model := &fakeModel{err: context.DeadlineExceeded}
	e.svc.SetStandupModel(model)
	n, err := e.svc.SweepStandupDrafts(ctx, s.now)
	if err != nil || n < 2 {
		t.Fatalf("everybody still gets a draft, got %d (%v)", n, err)
	}
	model.mu.Lock()
	asked := len(model.prompts)
	model.mu.Unlock()
	if asked != 1 {
		t.Errorf("the failing model is asked once, got %d", asked)
	}
}

// An archived stand-up can still be read, but nobody writes to it.
func TestAnArchivedStandUpTakesNoUpdates(t *testing.T) {
	e := newLK(t)
	s := e.standupScene(t)
	e.exec(t, `UPDATE standing_meetings SET archived_at = NOW() WHERE id = $1`, s.meeting.ID)
	code, day := e.standupDay(t, s.ann, "member", s.meeting.ID, "")
	if code == http.StatusOK && day.CanPost {
		t.Errorf("an archived stand-up does not offer to post, got %+v", day)
	}
}
