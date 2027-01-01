package websocket

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"nhooyr.io/websocket"

	"github.com/teamup/teamup/pkg/protocol"
)

// Backend hardening, December 2026 (.scratch/backend-hardening-dec/spec.md).
//
// Several of the methods these tests need do not exist yet, or exist with a
// different signature. They are reached by reflection so the package keeps
// compiling and every other test in it keeps running; the failure says which
// method or signature is missing.

// lockedBuffer is a log sink that more than one goroutine may write to.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Section 2, criterion 4: the hub answers "is this person connected" only
// for the organization that asks.
func TestIsConnectedIsScopedToTheOrganization(t *testing.T) {
	hub := NewHub(nil, stubPresence{}, nil, zerolog.Nop())
	hub.Register(testConnection(hub, "conn-1", "user-1", "org-b"))

	method := reflect.ValueOf(hub).MethodByName("IsConnected")
	if method.Type().NumIn() != 2 {
		t.Fatalf("Hub.IsConnected takes %d arguments, want 2 (orgID, userID string): %s", method.Type().NumIn(), method.Type())
	}
	ask := func(org string) bool {
		return method.Call([]reflect.Value{reflect.ValueOf(org), reflect.ValueOf("user-1")})[0].Bool()
	}
	if ask("org-a") {
		t.Error("asked under org A, the hub said somebody connected under org B is connected")
	}
	if !ask("org-b") {
		t.Error("asked under their own org, the hub said they are not connected")
	}
}

// Section 7, criterion 3: a hundred clients that never answer the close
// handshake cannot hold the drain beyond the context it was given.
func TestCloseAllIsBoundedByItsContext(t *testing.T) {
	pool := newSockets(t)
	hub := NewHub(nil, stubPresence{}, nil, zerolog.Nop())
	for i := range 100 {
		// The client ends are never read from, so they never answer a close.
		conn, _ := pool.open(t, hub, fmt.Sprintf("conn-%d", i), fmt.Sprintf("user-%d", i%10), "org-1")
		hub.Register(conn)
	}

	method := reflect.ValueOf(hub).MethodByName("CloseAll")
	if !method.IsValid() {
		t.Fatal("Hub has no CloseAll(ctx, status, reason) method")
	}
	if method.Type().NumIn() != 3 {
		t.Fatalf("Hub.CloseAll takes %d arguments, want 3 (ctx, status, reason): %s", method.Type().NumIn(), method.Type())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	started := time.Now()
	method.Call([]reflect.Value{
		reflect.ValueOf(ctx),
		reflect.ValueOf(websocket.StatusGoingAway).Convert(method.Type().In(1)),
		reflect.ValueOf("server restarting"),
	})
	if took := time.Since(started); took > 2500*time.Millisecond {
		t.Errorf("CloseAll with a 2s context took %s, want at most 2.5s", took)
	}
}

// Section 7, criterion 1 at the hub's level: each client is told the server is
// going away (1001) rather than seeing the socket drop (1006).
func TestCloseAllSendsGoingAwayToEveryClient(t *testing.T) {
	pool := newSockets(t)
	hub := NewHub(nil, stubPresence{}, nil, zerolog.Nop())
	var clients []*websocket.Conn
	for i := range 3 {
		conn, client := pool.open(t, hub, fmt.Sprintf("conn-%d", i), fmt.Sprintf("user-%d", i), "org-1")
		hub.Register(conn)
		go conn.ReadLoop()
		clients = append(clients, client)
	}

	method := reflect.ValueOf(hub).MethodByName("CloseAll")
	if !method.IsValid() || method.Type().NumIn() != 3 {
		t.Fatal("Hub has no CloseAll(ctx, status, reason) method")
	}

	got := make(chan error, len(clients))
	for _, client := range clients {
		go func(client *websocket.Conn) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for {
				if _, _, err := client.Read(ctx); err != nil {
					got <- err
					return
				}
			}
		}(client)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	method.Call([]reflect.Value{
		reflect.ValueOf(ctx),
		reflect.ValueOf(websocket.StatusGoingAway).Convert(method.Type().In(1)),
		reflect.ValueOf("server restarting"),
	})

	for range clients {
		err := <-got
		if status := websocket.CloseStatus(err); status != websocket.StatusGoingAway {
			t.Errorf("a client saw %v (%v), want 1001 going away", status, err)
		}
	}
}

// failingPresence is a presence store that cannot be written to.
type failingPresence struct{ stubPresence }

var errPresenceDown = errors.New("presence store unreachable")

func (failingPresence) SetOnline(string, string) error  { return errPresenceDown }
func (failingPresence) SetOffline(string, string) error { return errPresenceDown }

// Section 12, criterion 4: a presence write that fails is logged at Warn with
// whose it was, not dropped.
func TestAPresenceFailureIsLoggedNotSwallowed(t *testing.T) {
	logs := &lockedBuffer{}
	hub := NewHub(nil, failingPresence{}, nil, zerolog.New(logs).Level(zerolog.DebugLevel))
	hub.SetOfflineGrace(0)
	conn := testConnection(hub, "conn-1", "user-presence-1", "org-1")
	conn.logger = zerolog.New(logs).Level(zerolog.DebugLevel)

	hub.Register(conn)
	hub.Unregister(conn)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if warnings := warnLinesNaming(logs.String(), "user-presence-1"); warnings >= 2 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("SetOnline and SetOffline both failed; want a Warn line naming the user for each, got:\n%s", logs.String())
}

func warnLinesNaming(logs, user string) int {
	n := 0
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, `"level":"warn"`) && strings.Contains(line, user) {
			n++
		}
	}
	return n
}

// Section 13, criterion 1: nothing handles call.signaling any more. A frame of
// that type is an unknown type like any other: logged at Debug, nothing sent,
// and the socket stays open.
func TestACallSignalingFrameIsAnUnknownType(t *testing.T) {
	logs := &lockedBuffer{}
	// No services at all: whatever still dispatches call.signaling to them
	// panics here, and the panic is reported as the failure.
	hub := NewHub(nil, stubPresence{}, nil, zerolog.Nop())
	conn := testConnection(hub, "conn-1", "user-1", "org-1")
	conn.logger = zerolog.New(logs).Level(zerolog.DebugLevel)

	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Errorf("a call.signaling frame was still dispatched to a handler: %v", p)
			}
		}()
		conn.handleMessage(protocol.NewMessage("call.signaling", map[string]any{"roomName": "call-x", "data": "{}"}))
	}()

	if conn.ctx.Err() != nil {
		t.Error("the connection was closed by a call.signaling frame")
	}
	select {
	case msg := <-conn.SendCh:
		t.Errorf("a call.signaling frame made the server send %q", msg.Type)
	default:
	}
	found := false
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, `"level":"debug"`) && strings.Contains(line, "call.signaling") &&
			strings.Contains(strings.ToLower(line), "unknown") {
			found = true
		}
	}
	if !found {
		t.Errorf("a call.signaling frame should be logged at Debug as an unknown type; logs:\n%s", logs.String())
	}
}
