package calls

// Mute everyone (the owner's decision of 2 January 2027): only the meeting's
// host and the organization's administrators may do it, and it only mutes.
// Everybody can turn their own microphone back on afterwards.

import (
	"encoding/json"
	"net/http"
	"sort"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

func (h *handEnv) muteAll(t *testing.T, who uuid.UUID, role string) (int, map[string]any) {
	t.Helper()
	w := doJSON(t, h.as(t, who, role), http.MethodPost, "/api/calls/"+h.call.ID.String()+"/mute-everyone", "")
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (f *fakeMedia) mutedMics() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]string{}, f.muted...)
	sort.Strings(out)
	return out
}

func TestTheHostMutesEveryoneButThemselves(t *testing.T) {
	h := newHandEnv(t)
	// The note-taker and a guest are in the room too: the guest is muted, the
	// note-taker has no microphone to mute.
	h.media.present[h.call.RoomName+"/notes-abc"] = true
	h.media.present[h.call.RoomName+"/guest-"+uuid.NewString()] = true

	code, body := h.muteAll(t, h.organizer, "member")
	if code != http.StatusOK {
		t.Fatalf("the host muting everyone: %d %v", code, body)
	}
	muted := h.media.mutedMics()
	if len(muted) != 3 {
		t.Fatalf("want Asha, Ben and the guest muted, got %v", muted)
	}
	for _, m := range muted {
		if m == h.call.RoomName+"/"+h.organizer.String() {
			t.Error("the host must not mute themselves")
		}
		if m == h.call.RoomName+"/notes-abc" {
			t.Error("the note-taker has no microphone to mute")
		}
	}
	if body["muted"] != float64(3) {
		t.Errorf("the answer says how many were muted: %v", body)
	}

	// The room is told, so everybody muted sees who did it and that they may
	// turn their microphone back on.
	sent := h.media.packets(MutedTopic)
	if len(sent) != 1 {
		t.Fatalf("want one packet on %s, got %d", MutedTopic, len(sent))
	}
	var packet struct {
		ByID     string `json:"byId"`
		By       string `json:"by"`
		Everyone bool   `json:"everyone"`
	}
	if err := json.Unmarshal(sent[0].data, &packet); err != nil {
		t.Fatal(err)
	}
	if packet.ByID != h.organizer.String() || packet.By != "Olga Organizer" || !packet.Everyone {
		t.Errorf("packet: %+v", packet)
	}
}

func TestAnAdministratorMayMuteEveryone(t *testing.T) {
	h := newHandEnv(t)
	h.enter(h.ad)
	if code, body := h.muteAll(t, h.ad, "admin"); code != http.StatusOK {
		t.Fatalf("an administrator muting everyone: %d %v", code, body)
	}
	if got := len(h.media.mutedMics()); got != 3 {
		t.Errorf("want the host, Asha and Ben muted, got %d", got)
	}
}

func TestSomebodyWhoIsNotTheHostCannotMuteEveryone(t *testing.T) {
	h := newHandEnv(t)
	if code, _ := h.muteAll(t, h.asha, "member"); code != http.StatusForbidden {
		t.Fatalf("a member who is not the host: got %d, want 403", code)
	}
	if got := h.media.mutedMics(); len(got) != 0 {
		t.Errorf("nobody should have been muted, got %v", got)
	}
	if got := h.media.packets(MutedTopic); len(got) != 0 {
		t.Errorf("the room should hear nothing, got %d packets", len(got))
	}
}

func TestMuteEveryoneInAnotherOrganizationsCallIsNotFound(t *testing.T) {
	h := newHandEnv(t)
	other := testsupport.SeedOrg(t, h.pool)
	r := routerFor(t, h.svc, other.ID, other.OwnerID, "owner")
	w := doJSON(t, r, http.MethodPost, "/api/calls/"+h.call.ID.String()+"/mute-everyone", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("another organization's owner: got %d, want 404", w.Code)
	}
	if got := h.media.mutedMics(); len(got) != 0 {
		t.Errorf("nobody should have been muted, got %v", got)
	}
}

func TestTheHostMustBeInTheCallToMuteEveryone(t *testing.T) {
	h := newHandEnv(t)
	h.leave(h.organizer)
	if code, _ := h.muteAll(t, h.organizer, "member"); code != http.StatusForbidden {
		t.Fatalf("a host who left: got %d, want 403", code)
	}
}

// One device the media server will not mute does not leave everybody else
// talking: the rest are muted and the answer counts them.
func TestOneMicThatWillNotMuteDoesNotStopTheRest(t *testing.T) {
	h := newHandEnv(t)
	stuck := h.call.RoomName + "/guest-" + uuid.NewString()
	h.media.present[stuck] = true
	h.media.muteRefused = map[string]bool{stuck: true}

	code, body := h.muteAll(t, h.organizer, "member")
	if code != http.StatusOK {
		t.Fatalf("the host muting everyone with one stuck device: %d %v", code, body)
	}
	if muted := h.media.mutedMics(); len(muted) != 2 {
		t.Errorf("want Asha and Ben muted, got %v", muted)
	}
	if body["muted"] != float64(2) {
		t.Errorf("the answer counts who was muted: %v", body)
	}
}
