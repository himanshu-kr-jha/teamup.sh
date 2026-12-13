package calls

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

// dm is a direct message between two people, as the chat makes one: no name.
func (e *lkEnv) dm(t *testing.T, a, b uuid.UUID) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	if _, err := e.pool.Exec(ctx, `
		INSERT INTO channels (id, org_id, name, type, created_by, is_private) VALUES ($1, $2, NULL, 'dm', $3, true)`,
		id, e.org.ID, a); err != nil {
		t.Fatal(err)
	}
	for _, u := range []uuid.UUID{a, b} {
		if _, err := e.pool.Exec(ctx,
			`INSERT INTO channel_members (channel_id, user_id, role) VALUES ($1, $2, 'owner')`, id, u); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func decodeCall(t *testing.T, body []byte) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return out
}

func TestACallFromADirectMessageIsCalledAfterTheOtherPerson(t *testing.T) {
	e := newLK(t)
	olivia := e.person(t, "Olivia Owner", "member")
	bob := e.person(t, "Bob Builder", "member")
	dm := e.dm(t, olivia, bob)

	// A page opened before this change still sends the conversation's name.
	w := doJSON(t, e.as(t, olivia, "member"), http.MethodPost, "/api/calls",
		`{"channelId":"`+dm.String()+`","callType":"audio","title":"Bob Builder"}`)
	wantCode(t, w, http.StatusCreated)
	created := decodeCall(t, w.Body.Bytes())
	if created["title"] != nil {
		t.Errorf("the conversation's name is not kept as a title: %v", created["title"])
	}
	if created["displayTitle"] != "Call with Bob Builder" {
		t.Errorf("the caller is told %v", created["displayTitle"])
	}
	id := created["id"].(string)

	w = doJSON(t, e.as(t, bob, "member"), http.MethodGet, "/api/calls/"+id, "")
	wantCode(t, w, http.StatusOK)
	if got := decodeCall(t, w.Body.Bytes())["displayTitle"]; got != "Call with Olivia Owner" {
		t.Errorf("the person called sees %v, not their own name", got)
	}

	w = doJSON(t, e.as(t, bob, "member"), http.MethodGet, "/api/calls", "")
	wantCode(t, w, http.StatusOK)
	var list struct {
		Calls []map[string]any `json:"calls"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Calls) != 1 || list.Calls[0]["displayTitle"] != "Call with Olivia Owner" {
		t.Errorf("the calls list says %v", list.Calls)
	}
}

func TestTheRingSaysWhatThePersonRungCallsIt(t *testing.T) {
	e := newLK(t)
	olivia := e.person(t, "Olivia Owner", "member")
	bob := e.person(t, "Bob Builder", "member")
	dm := e.dm(t, olivia, bob)
	call, err := e.svc.CreateCall(context.Background(), e.org.ID, olivia, nil, "audio", &dm, []string{bob.String()})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Ring(context.Background(), call, olivia.String(), "Olivia Owner", []uuid.UUID{bob})

	e.frames.mu.Lock()
	defer e.frames.mu.Unlock()
	for _, f := range e.frames.frames {
		if f.To == bob.String() && f.Type == "call.invited" {
			if f.Payload["displayTitle"] != "Call with Olivia Owner" {
				t.Errorf("Bob's ring says %v", f.Payload["displayTitle"])
			}
			return
		}
	}
	t.Fatal("Bob was never rung")
}

func TestTheOrganizerRenamesACallAndEverybodyInItHears(t *testing.T) {
	h := newHandEnv(t)
	path := "/api/calls/" + h.call.ID.String() + "/title"
	h.frames.reset()

	w := doJSON(t, h.as(t, h.organizer, "member"), http.MethodPut, path, `{"title":"  Budget\n review  "}`)
	wantCode(t, w, http.StatusOK)
	if got := decodeCall(t, w.Body.Bytes())["displayTitle"]; got != "Budget review" {
		t.Fatalf("renamed to %v", got)
	}

	// Everybody in it, the organizer's other tabs too, hears the new name at once.
	for _, who := range []uuid.UUID{h.organizer, h.asha, h.ben} {
		found := false
		h.frames.mu.Lock()
		for _, f := range h.frames.frames {
			if f.To == who.String() && f.Type == "call.renamed" {
				found = f.Payload["title"] == "Budget review" && f.Payload["callId"] == h.call.ID.String() &&
					f.Payload["by"] == "Olga Organizer"
			}
		}
		h.frames.mu.Unlock()
		if !found {
			t.Errorf("%s did not hear the new name", who)
		}
	}

	// The new name is a typed title from now on, for everybody.
	w = doJSON(t, h.as(t, h.asha, "member"), http.MethodGet, "/api/calls/"+h.call.ID.String(), "")
	wantCode(t, w, http.StatusOK)
	got := decodeCall(t, w.Body.Bytes())
	if got["title"] != "Budget review" || got["displayTitle"] != "Budget review" {
		t.Errorf("Asha sees %v / %v", got["title"], got["displayTitle"])
	}

	// And it is on the call's log.
	log, err := h.svc.GetCallLog(context.Background(), h.org.ID, h.call.ID, h.organizer, false)
	if err != nil {
		t.Fatal(err)
	}
	renamed := false
	for _, ev := range log.Events {
		if ev.Type == "renamed" && ev.Detail == "Budget review" && ev.ActorName == "Olga Organizer" {
			renamed = true
		}
	}
	if !renamed {
		t.Errorf("the log has no rename: %+v", log.Events)
	}
}

func TestWhoMayRenameACallAndToWhat(t *testing.T) {
	h := newHandEnv(t)
	path := "/api/calls/" + h.call.ID.String() + "/title"

	// Somebody else in the call may not; somebody who runs meetings may.
	wantCode(t, doJSON(t, h.as(t, h.asha, "member"), http.MethodPut, path, `{"title":"Mine now"}`), http.StatusForbidden)
	wantCode(t, doJSON(t, h.as(t, h.ad, "admin"), http.MethodPut, path, `{"title":"Run by admin"}`), http.StatusOK)

	// What the bar offers follows the same rule.
	for who, want := range map[uuid.UUID]bool{h.organizer: true, h.asha: false} {
		w := doJSON(t, h.as(t, who, "member"), http.MethodGet, "/api/calls/"+h.call.ID.String(), "")
		if got := decodeCall(t, w.Body.Bytes())["canRename"]; got != want {
			t.Errorf("canRename for %s: %v, want %v", who, got, want)
		}
	}

	organizer := h.as(t, h.organizer, "member")
	for _, bad := range []string{`{"title":""}`, `{"title":"   "}`, `{"title":"` + strings.Repeat("x", 121) + `"}`, `{}`, `not json`} {
		wantCode(t, doJSON(t, organizer, http.MethodPut, path, bad), http.StatusBadRequest)
	}
	wantCode(t, doJSON(t, organizer, http.MethodPut, path, `{"title":"`+strings.Repeat("é", 120)+`"}`), http.StatusOK)

	// Somebody from another organization finds nothing there.
	stranger := routerFor(t, h.svc, uuid.New(), uuid.New(), "admin")
	wantCode(t, doJSON(t, stranger, http.MethodPut, path, `{"title":"Ours"}`), http.StatusNotFound)

	// Only while it is going on.
	if _, err := h.pool.Exec(context.Background(), `UPDATE calls SET status = 'ended' WHERE id = $1`, h.call.ID); err != nil {
		t.Fatal(err)
	}
	wantCode(t, doJSON(t, organizer, http.MethodPut, path, `{"title":"Too late"}`), http.StatusBadRequest)
}

func TestAStandUpIsNotRenamedFromItsCall(t *testing.T) {
	someone := uuid.New()
	standing := uuid.New()
	call := &CallModel{CreatedBy: someone, StandingMeetingID: &standing}
	if mayRename(call, someone, false) || mayRename(call, someone, true) {
		t.Error("a stand-up's day is renamed in the stand-up's settings")
	}
	if !mayRename(&CallModel{CreatedBy: someone}, someone, false) {
		t.Error("whoever started a call may rename it")
	}
}

// ── Product gaps, December: a guest in the call sees it renamed (section 6) ─

// callTitleTopic is the LiveKit data topic a rename goes out on for guests.
const callTitleTopic = "teamup.call-title"

// silentRoom is the media server failing to deliver a packet into a room.
type silentRoom struct{ *fakeMedia }

func (silentRoom) SendData(context.Context, string, string, []byte) error {
	return errors.New("the room did not answer")
}

// Section 6, criterion 1.
func TestARenameIsSentIntoTheRoomForGuests(t *testing.T) {
	h := newHandEnv(t)
	ctx := context.Background()
	link, err := h.svc.SetGuestLink(ctx, h.org.ID, h.call.ID, h.organizer, false, GuestLinkChange{Enabled: true})
	if err != nil {
		t.Fatalf("guest link: %v", err)
	}
	token := strings.TrimPrefix(link.Path, "/join/")

	w := doJSON(t, h.as(t, h.organizer, "member"), http.MethodPut, "/api/calls/"+h.call.ID.String()+"/title", `{"title":"  Budget   review "}`)
	wantCode(t, w, http.StatusOK)

	h.media.mu.Lock()
	var titles []sentData
	for _, s := range h.media.sent {
		if s.topic == callTitleTopic {
			titles = append(titles, s)
		}
	}
	h.media.mu.Unlock()
	if len(titles) != 1 {
		t.Fatalf("want one packet on %s, got %d", callTitleTopic, len(titles))
	}
	if titles[0].room != h.call.RoomName {
		t.Errorf("the packet went to room %q, want %q", titles[0].room, h.call.RoomName)
	}
	var payload struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(titles[0].data, &payload); err != nil {
		t.Fatalf("payload %s: %v", titles[0].data, err)
	}
	if payload.Title != "Budget review" {
		t.Errorf("payload title: got %q, want %q", payload.Title, "Budget review")
	}

	m, err := h.svc.GuestMeeting(ctx, token)
	if err != nil {
		t.Fatalf("guest meeting: %v", err)
	}
	if m.Title != payload.Title {
		t.Errorf("a guest reading the meeting sees %q, the packet said %q", m.Title, payload.Title)
	}
}

// Section 6, criterion 2.
func TestARenameSurvivesTheRoomNotHearingIt(t *testing.T) {
	h := newHandEnv(t)
	var logs bytes.Buffer
	h.svc.SetLogger(zerolog.New(&logs))
	h.svc.media = silentRoom{h.media}

	w := doJSON(t, h.as(t, h.organizer, "member"), http.MethodPut, "/api/calls/"+h.call.ID.String()+"/title", `{"title":"Still renamed"}`)
	wantCode(t, w, http.StatusOK)
	if got := decodeCall(t, w.Body.Bytes())["displayTitle"]; got != "Still renamed" {
		t.Errorf("renamed to %v", got)
	}

	warned := false
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if json.Unmarshal([]byte(line), &entry) != nil {
			continue
		}
		if entry["level"] == "warn" {
			warned = true
		}
	}
	if !warned {
		t.Errorf("a packet the room did not take should be logged as a warning; logs: %s", logs.String())
	}
}
