package websocket

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/pkg/protocol"
)

// describedPresence is a presence store that knows who is connected and says
// what to show, as the Redis one does: connected reads as available, gone as
// away. It shares sessions like clusterPresence, so several hubs on it are
// several replicas.
type describedPresence struct {
	*clusterPresence
	cmu       sync.Mutex
	connected map[string]bool
}

func newDescribedPresence() *describedPresence {
	return &describedPresence{clusterPresence: newClusterPresence(), connected: map[string]bool{}}
}

func (p *describedPresence) Connect(userID, _ string, _ bool) (bool, error) {
	p.cmu.Lock()
	defer p.cmu.Unlock()
	was := p.connected[userID]
	p.connected[userID] = true
	return !was, nil
}

func (p *describedPresence) SetOffline(userID, orgID string) error {
	p.cmu.Lock()
	p.connected[userID] = false
	p.cmu.Unlock()
	return p.clusterPresence.SetOffline(userID, orgID)
}

func (p *describedPresence) DescribePresence(_ context.Context, _, userID string) (*protocol.PresenceChangedPayload, error) {
	p.cmu.Lock()
	defer p.cmu.Unlock()
	status := "away"
	if p.connected[userID] {
		status = "available"
	}
	return &protocol.PresenceChangedPayload{UserID: userID, Status: status, Today: "2027-01-01"}, nil
}

// presenceHub is a hub on its own described store with a window short enough
// for tests and a grace period of its own choosing.
func presenceHub(t *testing.T, grace, window time.Duration) (*Hub, *describedPresence) {
	t.Helper()
	pres := newDescribedPresence()
	hub := NewHub(nil, pres, nil, zerolog.Nop())
	hub.SetOfflineGrace(grace)
	hub.SetPresenceBatchWindow(window)
	return hub, pres
}

// watcher opens a socket that listens, subscribed to ids, or never subscribed
// when ids is nil (an older client).
func watcher(t *testing.T, hub *Hub, id, userID, orgID string, ids []string) *Connection {
	t.Helper()
	conn := join(t, hub, id, userID, orgID)
	if ids != nil {
		hub.watchPresence(conn, ids)
	}
	drain(conn)
	return conn
}

// presenceFrames gathers every presence frame for a while, as the people each
// one says changed.
func presenceFrames(conn *Connection, within time.Duration) (frames int, people []protocol.PresenceChangedPayload) {
	deadline := time.After(within)
	for {
		select {
		case msg := <-conn.SendCh:
			switch msg.Type {
			case protocol.TypePresenceChanged:
				var p protocol.PresenceChangedPayload
				_ = json.Unmarshal(msg.Payload, &p)
				frames++
				people = append(people, p)
			case protocol.TypePresenceBatch:
				var b protocol.PresenceBatchPayload
				_ = json.Unmarshal(msg.Payload, &b)
				frames++
				people = append(people, b.People...)
			}
		case <-deadline:
			return frames, people
		}
	}
}

func about(people []protocol.PresenceChangedPayload, userID string) []protocol.PresenceChangedPayload {
	var out []protocol.PresenceChangedPayload
	for _, p := range people {
		if p.UserID == userID {
			out = append(out, p)
		}
	}
	return out
}

// Every socket used to announce "online" to the whole organization, a
// person's second to fifth tab included, so N sockets cost N times N frames
// and filled the send queues until the server closed them as too slow.
func TestASecondTabAnnouncesNothing(t *testing.T) {
	hub, _ := presenceHub(t, time.Hour, 0)
	a := watcher(t, hub, "conn-a", "user-a", "org-1", nil)

	join(t, hub, "conn-b1", "user-b", "org-1")
	if _, got := presenceFrames(a, 100*time.Millisecond); len(about(got, "user-b")) != 1 {
		t.Fatalf("B's first tab: want one announcement, got %+v", got)
	}

	join(t, hub, "conn-b2", "user-b", "org-1")
	if frames, got := presenceFrames(a, 100*time.Millisecond); frames != 0 {
		t.Fatalf("B's second tab announced again: %+v", got)
	}
}

// An announcement is the status to show, not just "something changed": the
// client puts it in place instead of reading the whole organization again.
func TestAnAnnouncementCarriesTheStatusToShow(t *testing.T) {
	hub, _ := presenceHub(t, 0, 0)
	a := watcher(t, hub, "conn-a", "user-a", "org-1", []string{"user-b"})

	b := join(t, hub, "conn-b", "user-b", "org-1")
	_, got := presenceFrames(a, 100*time.Millisecond)
	if len(got) != 1 || got[0].Status != "available" || got[0].Today == "" {
		t.Fatalf("want B available with the date it was judged on, got %+v", got)
	}

	hub.Unregister(b)
	_, got = presenceFrames(a, 100*time.Millisecond)
	if len(got) != 1 || got[0].Status != "away" {
		t.Fatalf("want B away once gone, got %+v", got)
	}
}

// The last socket going is announced only once the grace period has passed.
func TestOfflineWaitsOutTheGracePeriod(t *testing.T) {
	hub, pres := presenceHub(t, 150*time.Millisecond, 0)
	a := watcher(t, hub, "conn-a", "user-a", "org-1", []string{"user-b"})
	b := join(t, hub, "conn-b", "user-b", "org-1")
	presenceFrames(a, 50*time.Millisecond)

	hub.Unregister(b)
	if frames, _ := presenceFrames(a, 80*time.Millisecond); frames != 0 {
		t.Fatal("B was announced gone before the grace period was over")
	}
	if pres.wasMarkedOffline("user-b") {
		t.Fatal("B was marked offline before the grace period was over")
	}
	_, got := presenceFrames(a, 300*time.Millisecond)
	if len(got) != 1 || got[0].Status != "away" {
		t.Fatalf("want B announced away after the grace period, got %+v", got)
	}
	if !pres.wasMarkedOffline("user-b") {
		t.Fatal("B was never marked offline")
	}
}

// Every socket closes when its access token expires, every fifteen minutes,
// and opens again at once. That used to be "offline" and "online" to the whole
// organization, each time, for everybody.
func TestAReconnectInsideTheGracePeriodAnnouncesNothing(t *testing.T) {
	hub, pres := presenceHub(t, 200*time.Millisecond, 0)
	a := watcher(t, hub, "conn-a", "user-a", "org-1", nil)
	b := join(t, hub, "conn-b1", "user-b", "org-1")
	presenceFrames(a, 50*time.Millisecond)

	hub.Unregister(b)
	join(t, hub, "conn-b2", "user-b", "org-1")

	if frames, got := presenceFrames(a, 400*time.Millisecond); frames != 0 {
		t.Fatalf("a reconnect inside the grace period was announced: %+v", got)
	}
	if pres.wasMarkedOffline("user-b") {
		t.Fatal("B was marked offline although they came back in time")
	}
}

// A reconnect to another replica is the same: the replica that lost the
// socket finds it elsewhere when the grace period ends.
func TestAReconnectToAnotherReplicaInsideTheGracePeriodAnnouncesNothing(t *testing.T) {
	pres := newDescribedPresence()
	one, two := NewHub(nil, pres, nil, zerolog.Nop()), NewHub(nil, pres, nil, zerolog.Nop())
	for _, h := range []*Hub{one, two} {
		h.SetOfflineGrace(100 * time.Millisecond)
		h.SetPresenceBatchWindow(0)
	}
	a := watcher(t, one, "conn-a", "user-a", "org-1", nil)
	b := join(t, one, "conn-b1", "user-b", "org-1")
	presenceFrames(a, 50*time.Millisecond)

	one.Unregister(b)
	join(t, two, "conn-b2", "user-b", "org-1")

	if frames, got := presenceFrames(a, 300*time.Millisecond); frames != 0 {
		t.Fatalf("B moved to another replica and was announced: %+v", got)
	}
	if pres.wasMarkedOffline("user-b") {
		t.Fatal("B was marked offline while connected to another replica")
	}
}

// A socket that said whom it shows hears about those people and nobody else.
func TestASubscribedSocketHearsOnlyThePeopleItShows(t *testing.T) {
	hub, _ := presenceHub(t, 0, 0)
	a := watcher(t, hub, "conn-a", "user-a", "org-1", []string{"user-b"})

	join(t, hub, "conn-c", "user-c", "org-1")
	if frames, got := presenceFrames(a, 100*time.Millisecond); frames != 0 {
		t.Fatalf("A does not show C and was told about them: %+v", got)
	}

	join(t, hub, "conn-b", "user-b", "org-1")
	if _, got := presenceFrames(a, 100*time.Millisecond); len(about(got, "user-b")) != 1 {
		t.Fatalf("A shows B and was not told: %+v", got)
	}

	// A new subscription replaces the old one.
	hub.watchPresence(a, []string{"user-c"})
	hub.AnnouncePresence("org-1", "user-b")
	hub.AnnouncePresence("org-1", "user-c")
	_, got := presenceFrames(a, 100*time.Millisecond)
	if len(about(got, "user-b")) != 0 || len(about(got, "user-c")) != 1 {
		t.Fatalf("after resubscribing to C only, got %+v", got)
	}
}

// Changes arriving together go out together: one frame per window, the latest
// per person.
func TestChangesAreGatheredIntoOneFrame(t *testing.T) {
	hub, _ := presenceHub(t, 0, 150*time.Millisecond)
	a := watcher(t, hub, "conn-a", "user-a", "org-1", []string{"user-b", "user-c"})

	b := join(t, hub, "conn-b", "user-b", "org-1")
	join(t, hub, "conn-c", "user-c", "org-1")
	hub.Unregister(b) // B arrives and goes inside the window

	frames, got := presenceFrames(a, 400*time.Millisecond)
	if frames != 1 {
		t.Fatalf("want one batch frame, got %d: %+v", frames, got)
	}
	if len(got) != 2 {
		t.Fatalf("want the latest of B and of C, got %+v", got)
	}
	if bs := about(got, "user-b"); len(bs) != 1 || bs[0].Status != "away" {
		t.Fatalf("want B's latest, away, got %+v", bs)
	}
}

// A tab opened before the deploy runs the previous release, which never
// subscribes: it still hears every change in its organization, as before.
func TestASocketThatNeverSubscribedStillHearsTheOrganization(t *testing.T) {
	hub, _ := presenceHub(t, 0, time.Hour)
	old := watcher(t, hub, "conn-old", "user-a", "org-1", nil)

	join(t, hub, "conn-c", "user-c", "org-1")
	msg := expect(t, old, protocol.TypePresenceChanged)
	var p protocol.PresenceChangedPayload
	_ = json.Unmarshal(msg.Payload, &p)
	if p.UserID != "user-c" {
		t.Fatalf("want C's change, got %+v", p)
	}
}

// Subscribing to somebody of another organization reaches nothing.
func TestASubscriptionCannotReachAnotherOrganization(t *testing.T) {
	hub, _ := presenceHub(t, 0, 0)
	spy := watcher(t, hub, "conn-spy", "user-spy", "org-a", []string{"user-theirs"})
	join(t, hub, "conn-theirs", "user-theirs", "org-b")
	if frames, got := presenceFrames(spy, 100*time.Millisecond); frames != 0 {
		t.Fatalf("another organization's presence leaked: %+v", got)
	}
}

// A process going away closes every socket it holds. Those people reconnect
// elsewhere within seconds; announcing them gone and back would flap every dot.
func TestAShuttingDownProcessAnnouncesNobodyGone(t *testing.T) {
	hub, pres := presenceHub(t, time.Hour, 0)
	a := watcher(t, hub, "conn-a", "user-a", "org-1", []string{"user-b"})
	b := join(t, hub, "conn-b", "user-b", "org-1")
	presenceFrames(a, 50*time.Millisecond)

	hub.BeginShutdown()
	hub.Unregister(b)
	if frames, got := presenceFrames(a, 100*time.Millisecond); frames != 0 {
		t.Fatalf("a departing process announced B gone: %+v", got)
	}
	// But B is recorded offline at once, not after a grace period this
	// process will not live to see: if B never comes back, nobody is left
	// recorded online by a process that is gone.
	if !pres.wasMarkedOffline("user-b") {
		t.Fatal("a departing process left B recorded online")
	}
}

// A closed socket's subscription goes with it.
func TestAClosedSocketIsNoLongerSentPresence(t *testing.T) {
	hub, _ := presenceHub(t, 0, 0)
	a := watcher(t, hub, "conn-a", "user-a", "org-1", []string{"user-b"})
	hub.Unregister(a)

	hub.presence.mu.Lock()
	left := len(hub.presence.watchers["user-b"])
	hub.presence.mu.Unlock()
	if left != 0 {
		t.Fatalf("a closed socket is still watching B")
	}
}

// One socket cannot make the server keep an unbounded list.
func TestASubscriptionIsBounded(t *testing.T) {
	hub, _ := presenceHub(t, 0, 0)
	a := watcher(t, hub, "conn-a", "user-a", "org-1", nil)
	ids := make([]string, maxPresenceWatch+100)
	for i := range ids {
		ids[i] = uuid.NewString()
	}
	hub.watchPresence(a, ids)
	if n := len(a.presence.watch); n != maxPresenceWatch {
		t.Fatalf("want at most %d people watched, got %d", maxPresenceWatch, n)
	}
}

// The subscription arrives as a frame from the client.
func TestTheSubscriptionFrameIsRead(t *testing.T) {
	hub, _ := presenceHub(t, 0, 0)
	a := join(t, hub, "conn-a", "user-a", "org-1")
	a.handleMessage(protocol.NewMessage(protocol.TypePresenceSubscribe, protocol.PresenceSubscribePayload{UserIDs: []string{"user-b"}}))
	drain(a)

	join(t, hub, "conn-b", "user-b", "org-1")
	expect(t, a, protocol.TypePresenceBatch)
}

// Across replicas: a change on one reaches a subscribed socket on the other,
// batched there like a local one.
func TestAChangeOnOneReplicaReachesASubscriberOnAnother(t *testing.T) {
	one, two := twoProcesses(t)
	two.SetPresenceBatchWindow(50 * time.Millisecond)
	a := watcher(t, two, "conn-a", "user-a", "org-1", []string{"user-b"})

	join(t, one, "conn-b", "user-b", "org-1")
	msg := expect(t, a, protocol.TypePresenceBatch)
	var b protocol.PresenceBatchPayload
	_ = json.Unmarshal(msg.Payload, &b)
	if len(b.People) != 1 || b.People[0].UserID != "user-b" {
		t.Fatalf("want B's change from the other replica, got %+v", b)
	}

	// And one that does not show them hears nothing from over there.
	c := watcher(t, two, "conn-c", "user-c", "org-1", []string{"user-d"})
	join(t, one, "conn-e", "user-e", "org-1")
	expectNothing(t, c, protocol.TypePresenceBatch, 300*time.Millisecond)
	expectNothing(t, c, protocol.TypePresenceChanged, 10*time.Millisecond)
}

// Every change that passes through drops the cached list, the other replicas'
// included.
func TestEveryChangeIsReportedToTheCache(t *testing.T) {
	hub, _ := presenceHub(t, 0, 0)
	var mu sync.Mutex
	var orgs []string
	hub.OnPresenceDelta(func(org string) {
		mu.Lock()
		orgs = append(orgs, org)
		mu.Unlock()
	})
	join(t, hub, "conn-b", "user-b", "org-1")
	hub.deliverEnvelope(&fanoutEnvelope{Kind: fanoutKindOrg, Target: "org-2",
		Msg: protocol.NewMessage(protocol.TypePresenceChanged, protocol.PresenceChangedPayload{UserID: "user-x", Status: "online"})})

	mu.Lock()
	defer mu.Unlock()
	if len(orgs) != 2 || orgs[0] != "org-1" || orgs[1] != "org-2" {
		t.Fatalf("want both changes reported, got %v", orgs)
	}
}
