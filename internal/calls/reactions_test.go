package calls

// Reactions in a call: a quick emoji that floats over the sender's tile for
// everybody. They are sent over LiveKit from the server, which checks who sent
// them and how often, and are never stored.

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

func (h *handEnv) react(t *testing.T, who uuid.UUID, role, emoji string) int {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"emoji": emoji})
	w := doJSON(t, h.as(t, who, role), http.MethodPost, "/api/calls/"+h.call.ID.String()+"/reactions", string(body))
	return w.Code
}

func TestAReactionReachesTheRoomWithWhoSentIt(t *testing.T) {
	h := newHandEnv(t)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	h.svc.SetClock(func() time.Time { return now })

	if code := h.react(t, h.asha, "member", "🎉"); code != http.StatusNoContent {
		t.Fatalf("reacting: got %d, want 204", code)
	}
	sent := h.media.packets(ReactionTopic)
	if len(sent) != 1 {
		t.Fatalf("want one packet on %s, got %d", ReactionTopic, len(sent))
	}
	var packet Reaction
	if err := json.Unmarshal(sent[0].data, &packet); err != nil {
		t.Fatal(err)
	}
	if packet.UserID != h.asha.String() || packet.Emoji != "🎉" || packet.Name != "Asha Asker" {
		t.Errorf("packet: %+v", packet)
	}

	// Nothing is kept: there is no table of reactions to read back.
	var tables int
	if err := h.pool.QueryRow(t.Context(), `SELECT count(*) FROM information_schema.tables WHERE table_name ILIKE '%call_reaction%'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 0 {
		t.Error("reactions are not stored")
	}
}

func TestOnlyTheOfferedReactionsAreSent(t *testing.T) {
	h := newHandEnv(t)
	for _, bad := range []string{"", "hello", "<script>", "🦄🦄"} {
		if code := h.react(t, h.asha, "member", bad); code != http.StatusBadRequest {
			t.Errorf("%q: got %d, want 400", bad, code)
		}
	}
	if got := len(h.media.packets(ReactionTopic)); got != 0 {
		t.Errorf("nothing should have been sent, got %d", got)
	}
}

func TestSomebodyNotInTheRoomCannotReact(t *testing.T) {
	h := newHandEnv(t)
	h.leave(h.ben)
	if code := h.react(t, h.ben, "member", "👍"); code != http.StatusForbidden {
		t.Fatalf("out of the room: got %d, want 403", code)
	}
}

func TestReactionsInAnotherOrganizationsCallAreNotFound(t *testing.T) {
	h := newHandEnv(t)
	other := testsupport.SeedOrg(t, h.pool)
	r := routerFor(t, h.svc, other.ID, other.OwnerID, "owner")
	w := doJSON(t, r, http.MethodPost, "/api/calls/"+h.call.ID.String()+"/reactions", `{"emoji":"👍"}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("another organization: got %d, want 404", w.Code)
	}
}

func TestReactionsAreRateLimitedPerPerson(t *testing.T) {
	h := newHandEnv(t)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	h.svc.SetClock(func() time.Time { return now })

	for i := 0; i < reactionBurst; i++ {
		if code := h.react(t, h.asha, "member", "👏"); code != http.StatusNoContent {
			t.Fatalf("reaction %d: got %d", i+1, code)
		}
	}
	if code := h.react(t, h.asha, "member", "👏"); code != http.StatusTooManyRequests {
		t.Fatalf("one too many: got %d, want 429", code)
	}
	// Somebody else is not held up by Asha.
	if code := h.react(t, h.ben, "member", "👏"); code != http.StatusNoContent {
		t.Fatalf("Ben: got %d", code)
	}
	// After the window, Asha may again.
	now = now.Add(reactionWindow + time.Second)
	if code := h.react(t, h.asha, "member", "👏"); code != http.StatusNoContent {
		t.Fatalf("after the window: got %d", code)
	}
}
