package websocket

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/teamup/teamup/pkg/protocol"
)

// Who is online, without it costing everybody times everybody.
//
// Three rules, all here (docs/PRESENCE.md says why):
//
//  1. A change is announced once per person, not once per socket: online when
//     they first become reachable, offline when their last socket anywhere has
//     been gone for offlineGrace. A second tab, a reconnect at token expiry or
//     a network blip announces nothing.
//  2. An announcement carries the person's whole status, worked out by the
//     presence service, so a client puts it straight into what it shows
//     instead of reading the whole organization again.
//  3. A socket that has said which people it shows (presence.subscribe) is
//     sent changes of those people only, gathered into one presence.batch
//     frame per presenceBatchWindow. A socket that never subscribed is an
//     older client and is sent every change in its organization as before,
//     one presence.changed frame each.

const (
	// DefaultOfflineGrace is how long somebody with no socket left stays shown
	// as they were. Long enough to cover a reconnect at access-token expiry, a
	// page reload and a short network blip; short enough that somebody who
	// closed their laptop reads as away within seconds.
	DefaultOfflineGrace = 10 * time.Second

	// DefaultPresenceBatchWindow is how long changes are gathered before they
	// go to a subscribed socket as one frame.
	DefaultPresenceBatchWindow = 300 * time.Millisecond

	// maxPresenceWatch is the most people one socket may ask for. Above the
	// size this product is built for, so only a broken or hostile client
	// reaches it; the rest of its list is ignored.
	maxPresenceWatch = 5000
)

// PresenceDescriber works out what to show for somebody right now: the same
// answer the availability list gives for them.
//
// Optional, like PresenceSessions: without it an announcement says only
// "online" or "offline" and the client asks for the person again.
type PresenceDescriber interface {
	DescribePresence(ctx context.Context, orgID, userID string) (*protocol.PresenceChangedPayload, error)
}

// PresenceConnector marks somebody connected and says whether that changed
// what the others see.
//
// first is this being their only socket anywhere, which is when a call they
// were in on a socket that has gone no longer counts. Optional: without it
// the hub writes SetOnline and announces on the first local socket.
type PresenceConnector interface {
	Connect(userID, orgID string, first bool) (changed bool, err error)
}

// presenceState is the hub's presence bookkeeping, kept apart from the
// connection maps so subscription churn does not contend with delivery.
type presenceState struct {
	mu sync.Mutex
	// watchers is subject user id -> the subscribed sockets showing them.
	watchers map[string]map[*Connection]struct{}
	// goingOffline is org:user -> the timer that will announce them gone.
	goingOffline map[string]*time.Timer

	grace  time.Duration
	window time.Duration

	// shuttingDown stops the last socket of a departing process from being
	// announced: the client reconnects to whoever is next within seconds, and
	// announcing them gone and back would flap every dot in the company. They
	// are still recorded offline at once, with no grace period (this process
	// will not be here when it ends), so nobody who never comes back stays
	// recorded online; viewers catch up at their next read.
	shuttingDown atomic.Bool

	// onDelta is told about every change that passes through, local or from
	// another replica, so a cache of the list can be dropped.
	onDelta func(orgID string)
}

func newPresenceState() presenceState {
	return presenceState{
		watchers:     map[string]map[*Connection]struct{}{},
		goingOffline: map[string]*time.Timer{},
		grace:        DefaultOfflineGrace,
		window:       DefaultPresenceBatchWindow,
	}
}

// connPresence is one socket's subscription.
type connPresence struct {
	// subscribed is whether this socket ever sent presence.subscribe. One that
	// never did is an older client, served the organization-wide broadcast.
	subscribed atomic.Bool

	mu      sync.Mutex
	watch   map[string]struct{}
	pending map[string]protocol.PresenceChangedPayload
	timer   *time.Timer
}

// SetOfflineGrace sets how long somebody with no socket left is still shown as
// connected. Zero announces at once.
func (h *Hub) SetOfflineGrace(d time.Duration) {
	h.presence.mu.Lock()
	h.presence.grace = d
	h.presence.mu.Unlock()
}

// SetPresenceBatchWindow sets how long changes are gathered for a subscribed
// socket. Zero sends each at once, still as a batch frame.
func (h *Hub) SetPresenceBatchWindow(d time.Duration) {
	h.presence.mu.Lock()
	h.presence.window = d
	h.presence.mu.Unlock()
}

// OnPresenceDelta wires a listener for every presence change this process
// sees, its own and the other replicas'.
func (h *Hub) OnPresenceDelta(f func(orgID string)) { h.presence.onDelta = f }

// BeginShutdown stops announcing people gone as their sockets close, for a
// process that is going away; they are recorded offline at once instead. See
// presenceState.shuttingDown.
func (h *Hub) BeginShutdown() {
	h.presence.shuttingDown.Store(true)
	h.presence.mu.Lock()
	for key, t := range h.presence.goingOffline {
		t.Stop()
		delete(h.presence.goingOffline, key)
	}
	h.presence.mu.Unlock()
}

func (h *Hub) graceAndWindow() (time.Duration, time.Duration) {
	h.presence.mu.Lock()
	defer h.presence.mu.Unlock()
	return h.presence.grace, h.presence.window
}

func offlineKey(orgID, userID string) string { return orgID + ":" + userID }

// cameOnline is Register's presence half: mark them connected and announce it
// if that changed anything. first is this being their only socket anywhere.
func (h *Hub) cameOnline(conn *Connection, first bool) {
	h.presence.mu.Lock()
	if t, ok := h.presence.goingOffline[offlineKey(conn.OrgID(), conn.UserID())]; ok {
		t.Stop()
		delete(h.presence.goingOffline, offlineKey(conn.OrgID(), conn.UserID()))
	}
	h.presence.mu.Unlock()

	if connector, ok := h.presenceService.(PresenceConnector); ok {
		changed, err := connector.Connect(conn.UserID(), conn.OrgID(), first)
		if err != nil {
			h.logger.Warn().Err(err).Str("user", conn.UserID()).Msg("could not mark a person online")
			return
		}
		if changed {
			h.announce(conn.OrgID(), conn.UserID(), "online")
		}
		return
	}

	if err := h.presenceService.SetOnline(conn.UserID(), conn.OrgID()); err != nil {
		h.logger.Warn().Err(err).Str("user", conn.UserID()).Msg("could not mark a person online")
	}
	if first {
		h.announce(conn.OrgID(), conn.UserID(), "online")
	}
}

// wentOffline is Unregister's presence half, for somebody whose last socket
// anywhere has just closed: after the grace period, if they are still gone,
// they are marked and announced offline.
func (h *Hub) wentOffline(orgID, userID string) {
	grace, _ := h.graceAndWindow()
	if grace <= 0 || h.presence.shuttingDown.Load() {
		h.offlineIfGone(orgID, userID)
		return
	}
	key := offlineKey(orgID, userID)
	h.presence.mu.Lock()
	defer h.presence.mu.Unlock()
	if t, ok := h.presence.goingOffline[key]; ok {
		t.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(grace, func() {
		h.presence.mu.Lock()
		if h.presence.goingOffline[key] != t {
			h.presence.mu.Unlock()
			return // cancelled or replaced
		}
		delete(h.presence.goingOffline, key)
		h.presence.mu.Unlock()
		h.offlineIfGone(orgID, userID)
	})
	h.presence.goingOffline[key] = t
}

// offlineIfGone announces somebody gone unless a socket of theirs has opened
// since, here or on another replica.
func (h *Hub) offlineIfGone(orgID, userID string) {
	if h.hasLocalConnectionsIn(orgID, userID) {
		return
	}
	if h.sessions != nil {
		if any, err := h.sessions.AnySession(sessionSubject(orgID, userID)); err == nil && any {
			return
		}
	}
	if err := h.presenceService.SetOffline(userID, orgID); err != nil {
		h.logger.Warn().Err(err).Str("user", userID).Msg("could not mark a person offline")
	}
	if h.presence.shuttingDown.Load() {
		return
	}
	h.announce(orgID, userID, "offline")
}

// AnnouncePresence tells whoever shows somebody that their status changed:
// a call started or ended, they chose a status, their leave changed.
func (h *Hub) AnnouncePresence(orgID, userID string) {
	h.announce(orgID, userID, "")
}

// announce works out somebody's status and sends it. legacy is what to say
// when it cannot be worked out: "online", "offline", or nothing, which a
// client reads as "ask again".
func (h *Hub) announce(orgID, userID, legacy string) {
	payload := &protocol.PresenceChangedPayload{UserID: userID, Status: legacy}
	if describer, ok := h.presenceService.(PresenceDescriber); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		described, err := describer.DescribePresence(ctx, orgID, userID)
		cancel()
		if err != nil {
			h.logger.Warn().Err(err).Str("user", userID).Msg("could not work out a status to announce")
		} else if described != nil {
			payload = described
		}
	}
	msg := protocol.NewMessage(protocol.TypePresenceChanged, payload)
	h.deliverPresence(orgID, msg)
	// As an organization broadcast, so replicas of the previous release still
	// deliver it to their own clients during a rolling upgrade. This build's
	// deliverToOrg sends presence through deliverPresence.
	h.publish(fanoutKindOrg, orgID, "", msg)
}

// broadcastPresence sends a bare online/offline announcement.
func (h *Hub) broadcastPresence(orgID, userID, status, customStatus string) {
	msg := protocol.NewMessage(protocol.TypePresenceChanged, protocol.PresenceChangedPayload{
		UserID:       userID,
		Status:       status,
		CustomStatus: customStatus,
	})
	h.deliverPresence(orgID, msg)
	h.publish(fanoutKindOrg, orgID, "", msg)
}

// deliverPresence hands one change to this process's sockets: each one sent
// the subscribing socket showing the person, and every socket in the
// organization that never subscribed.
func (h *Hub) deliverPresence(orgID string, msg *protocol.Message) {
	var p protocol.PresenceChangedPayload
	if err := json.Unmarshal(msg.Payload, &p); err != nil || p.UserID == "" {
		return
	}
	if h.presence.onDelta != nil {
		h.presence.onDelta(orgID)
	}

	h.mu.RLock()
	legacy := make([]*Connection, 0, len(h.connections))
	for _, conn := range h.connections {
		if conn.OrgID() == orgID && !conn.presence.subscribed.Load() {
			legacy = append(legacy, conn)
		}
	}
	h.mu.RUnlock()

	h.presence.mu.Lock()
	watching := make([]*Connection, 0, len(h.presence.watchers[p.UserID]))
	for conn := range h.presence.watchers[p.UserID] {
		if conn.OrgID() == orgID {
			watching = append(watching, conn)
		}
	}
	window := h.presence.window
	h.presence.mu.Unlock()

	for _, conn := range legacy {
		conn.Enqueue(msg)
	}
	for _, conn := range watching {
		conn.queuePresence(p, window)
	}
}

// watchPresence replaces the people a socket shows.
func (h *Hub) watchPresence(conn *Connection, ids []string) {
	next := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" || len(id) > 64 {
			continue
		}
		if len(next) >= maxPresenceWatch {
			break
		}
		next[id] = struct{}{}
	}

	h.presence.mu.Lock()
	conn.presence.mu.Lock()
	for id := range conn.presence.watch {
		if _, keep := next[id]; keep {
			continue
		}
		if set := h.presence.watchers[id]; set != nil {
			delete(set, conn)
			if len(set) == 0 {
				delete(h.presence.watchers, id)
			}
		}
		delete(conn.presence.pending, id)
	}
	for id := range next {
		set := h.presence.watchers[id]
		if set == nil {
			set = map[*Connection]struct{}{}
			h.presence.watchers[id] = set
		}
		set[conn] = struct{}{}
	}
	conn.presence.watch = next
	conn.presence.subscribed.Store(true)
	conn.presence.mu.Unlock()
	h.presence.mu.Unlock()
}

// forgetPresence drops a closed socket's subscription.
func (h *Hub) forgetPresence(conn *Connection) {
	h.presence.mu.Lock()
	conn.presence.mu.Lock()
	for id := range conn.presence.watch {
		if set := h.presence.watchers[id]; set != nil {
			delete(set, conn)
			if len(set) == 0 {
				delete(h.presence.watchers, id)
			}
		}
	}
	conn.presence.watch = nil
	conn.presence.pending = nil
	if conn.presence.timer != nil {
		conn.presence.timer.Stop()
		conn.presence.timer = nil
	}
	conn.presence.mu.Unlock()
	h.presence.mu.Unlock()
}

// handleSubscribe reads a presence.subscribe frame.
func (c *Connection) handleSubscribe(msg *protocol.Message) {
	var p protocol.PresenceSubscribePayload
	if err := json.Unmarshal(msg.Payload, &p); err != nil {
		c.logger.Debug().Err(err).Str("conn", c.ID).Msg("unreadable presence subscription")
		return
	}
	c.hub.watchPresence(c, p.UserIDs)
}

// queuePresence gathers a change for this socket, the latest per person, and
// makes sure a flush is coming.
func (c *Connection) queuePresence(p protocol.PresenceChangedPayload, window time.Duration) {
	select {
	case <-c.ctx.Done():
		return
	default:
	}
	c.presence.mu.Lock()
	if _, still := c.presence.watch[p.UserID]; !still {
		c.presence.mu.Unlock()
		return
	}
	if c.presence.pending == nil {
		c.presence.pending = map[string]protocol.PresenceChangedPayload{}
	}
	c.presence.pending[p.UserID] = p
	if c.presence.timer != nil {
		c.presence.mu.Unlock()
		return
	}
	if window <= 0 {
		c.presence.mu.Unlock()
		c.flushPresence()
		return
	}
	c.presence.timer = time.AfterFunc(window, c.flushPresence)
	c.presence.mu.Unlock()
}

// flushPresence sends whatever has gathered as one frame.
func (c *Connection) flushPresence() {
	c.presence.mu.Lock()
	pending := c.presence.pending
	c.presence.pending = nil
	c.presence.timer = nil
	c.presence.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	people := make([]protocol.PresenceChangedPayload, 0, len(pending))
	for _, p := range pending {
		people = append(people, p)
	}
	sort.Slice(people, func(i, j int) bool { return people[i].UserID < people[j].UserID })
	c.Enqueue(protocol.NewMessage(protocol.TypePresenceBatch, protocol.PresenceBatchPayload{People: people}))
}
