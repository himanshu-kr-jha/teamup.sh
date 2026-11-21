package calls

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func (h *handEnv) paused(identity string) string {
	h.media.mu.Lock()
	defer h.media.mu.Unlock()
	return h.media.attrs[h.call.RoomName+"/"+identity][VideoPausedAttribute]
}

func TestAMemberSaysWhyTheirOwnDevicesVideoIsPaused(t *testing.T) {
	h := newHandEnv(t)
	path := "/api/calls/" + h.call.ID.String() + "/video-paused"
	phone := h.asha.String() + ":phone-1234"
	h.media.present[h.call.RoomName+"/"+phone] = true
	asha := h.as(t, h.asha, "member")

	wantCode(t, doJSON(t, asha, http.MethodPut, path, `{"identity":"`+phone+`","reason":"weak"}`), http.StatusNoContent)
	if got := h.paused(phone); got != "weak" {
		t.Fatalf("the phone's attribute should say weak, got %q", got)
	}
	if got := h.paused(h.asha.String()); got != "" {
		t.Fatalf("her other device is not paused, got %q", got)
	}
	wantCode(t, doJSON(t, asha, http.MethodPut, path, `{"identity":"`+phone+`","reason":"audioOnly"}`), http.StatusNoContent)
	if got := h.paused(phone); got != "audioOnly" {
		t.Fatalf("audio only, got %q", got)
	}
	// Saying the same again is not a change, and clearing it removes it.
	wantCode(t, doJSON(t, asha, http.MethodPut, path, `{"identity":"`+phone+`","reason":"audioOnly"}`), http.StatusNoContent)
	wantCode(t, doJSON(t, asha, http.MethodPut, path, `{"identity":"`+phone+`","reason":""}`), http.StatusNoContent)
	if got := h.paused(phone); got != "" {
		t.Fatalf("video back should clear it, got %q", got)
	}
}

func TestNobodySaysItAboutSomebodyElseOrFromOutsideTheRoom(t *testing.T) {
	h := newHandEnv(t)
	path := "/api/calls/" + h.call.ID.String() + "/video-paused"
	ben := h.ben.String()

	// Not about another person's device, organizer or not.
	wantCode(t, doJSON(t, h.as(t, h.asha, "member"), http.MethodPut, path, `{"identity":"`+ben+`","reason":"weak"}`), http.StatusForbidden)
	wantCode(t, doJSON(t, h.as(t, h.organizer, "member"), http.MethodPut, path, `{"identity":"`+ben+`","reason":"weak"}`), http.StatusForbidden)
	if got := h.paused(ben); got != "" {
		t.Fatalf("nobody else writes Ben's reason, got %q", got)
	}
	// Not for a device that is not in the room.
	h.leave(h.ben)
	wantCode(t, doJSON(t, h.as(t, h.ben, "member"), http.MethodPut, path, `{"identity":"`+ben+`","reason":"weak"}`), http.StatusForbidden)
	// Only the reasons there are, and a reason has to be given.
	wantCode(t, doJSON(t, h.as(t, h.asha, "member"), http.MethodPut, path, `{"identity":"`+h.asha.String()+`","reason":"bored"}`), http.StatusBadRequest)
	wantCode(t, doJSON(t, h.as(t, h.asha, "member"), http.MethodPut, path, `{"identity":"`+h.asha.String()+`"}`), http.StatusBadRequest)
	// A call that is not this organization's is not there at all.
	wantCode(t, doJSON(t, h.as(t, h.asha, "member"), http.MethodPut, "/api/calls/"+uuid.NewString()+"/video-paused", `{"identity":"`+h.asha.String()+`","reason":"weak"}`), http.StatusNotFound)
}

func TestAGuestSaysWhyTheirVideoIsPaused(t *testing.T) {
	e := newLK(t)
	org := e.person(t, "Olga Organizer", "member")
	call := e.call(t, org)
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE calls SET status = 'active' WHERE id = $1`, call.ID); err != nil {
		t.Fatal(err)
	}
	media := &fakeMedia{present: map[string]bool{call.RoomName + "/" + org.String(): true}}
	e.svc.media = media
	link, err := e.svc.SetGuestLink(ctx, e.org.ID, call.ID, org, false, GuestLinkChange{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	guest := e.guestRouter(t)
	at := "/api/guest/" + strings.TrimPrefix(link.Path, "/join/")
	w := guestJoin(t, guest, at, `{"name":"Pat Partner"}`, "203.0.113.5")
	wantCode(t, w, http.StatusOK)
	var join GuestJoin
	_ = json.Unmarshal(w.Body.Bytes(), &join)

	// Not yet in the room.
	wantCode(t, guestRequest(t, guest, http.MethodPut, at+"/video-paused", `{"reason":"weak"}`, GuestKeyHeader, join.RejoinKey), http.StatusForbidden)
	media.present[call.RoomName+"/"+join.Identity] = true
	wantCode(t, guestRequest(t, guest, http.MethodPut, at+"/video-paused", `{"reason":"weak"}`), http.StatusForbidden)
	wantCode(t, guestRequest(t, guest, http.MethodPut, at+"/video-paused", `{"reason":"weak"}`, GuestKeyHeader, "not-the-key"), http.StatusForbidden)
	wantCode(t, guestRequest(t, guest, http.MethodPut, at+"/video-paused", `{"reason":"weak"}`, GuestKeyHeader, join.RejoinKey), http.StatusNoContent)
	media.mu.Lock()
	got := media.attrs[call.RoomName+"/"+join.Identity][VideoPausedAttribute]
	org0 := media.attrs[call.RoomName+"/"+org.String()][VideoPausedAttribute]
	media.mu.Unlock()
	if got != "weak" || org0 != "" {
		t.Fatalf("the guest's own connection says weak (%q), nobody else's (%q)", got, org0)
	}
}
