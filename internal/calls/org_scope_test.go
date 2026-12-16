package calls

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/testsupport"
)

// Backend hardening, section 2 (ticket 40): every lookup behind Ring takes the
// organization, not a bare user id.
//
// The org-scoped signatures do not exist yet, so these tests reach them by
// reflection. That keeps the package compiling today, and fails with a message
// that says which signature is missing rather than a build error that stops
// every other test in the package.

// idOf turns an id into whatever the parameter wants: a uuid.UUID or a string.
func idOf(t *testing.T, id uuid.UUID, want reflect.Type) reflect.Value {
	t.Helper()
	switch want {
	case reflect.TypeOf(uuid.UUID{}):
		return reflect.ValueOf(id)
	case reflect.TypeOf(""):
		return reflect.ValueOf(id.String())
	}
	t.Fatalf("an id parameter of type %s is neither a uuid.UUID nor a string", want)
	return reflect.Value{}
}

// orgReach is the reachability check as section 2 shapes it: asked with the
// organization as well as the person.
type orgReach struct {
	mu    sync.Mutex
	asked [][2]string // {orgID, userID}
}

func (r *orgReach) IsConnected(orgID, userID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, [2]string{orgID, userID})
	return true
}

func (r *orgReach) questions() [][2]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][2]string(nil), r.asked...)
}

// setOrgScopedReachability wires r through SetReachability, and reports
// whether the service accepted a reachability check that takes the org.
func setOrgScopedReachability(t *testing.T, svc *Service, r *orgReach) (ok bool) {
	t.Helper()
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("SetReachability does not accept an org-scoped check, IsConnected(orgID, userID string) bool: %v", p)
			ok = false
		}
	}()
	reflect.ValueOf(svc).MethodByName("SetReachability").Call([]reflect.Value{reflect.ValueOf(r)})
	return true
}

// Section 2, criterion 1 lives in TestRingSkipsSomebodyFromAnotherOrganization
// (ws_inbound_test.go), which now also watches the push and the reach check.

// Section 2, criterion 2.
func TestDisplayNameIsScopedToTheOrganization(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	orgA := testsupport.SeedOrg(t, pool)
	orgB := testsupport.SeedOrg(t, pool)
	stranger := testsupport.SeedUser(t, pool, orgB, "stranger@example.test", "member")

	var logs bytes.Buffer
	svc.SetLogger(zerolog.New(&logs).Level(zerolog.DebugLevel))

	method := reflect.ValueOf(svc).MethodByName("DisplayName")
	if method.Type().NumIn() != 3 {
		t.Fatalf("DisplayName takes %d arguments, want 3 (ctx, orgID, userID): %s", method.Type().NumIn(), method.Type())
	}
	ask := func(org uuid.UUID) string {
		out := method.Call([]reflect.Value{
			reflect.ValueOf(ctx),
			idOf(t, org, method.Type().In(1)),
			idOf(t, stranger, method.Type().In(2)),
		})
		return out[0].String()
	}

	if got := ask(orgA.ID); got != "" {
		t.Errorf("DisplayName in org A returned %q for somebody in org B; want \"\"", got)
	}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		if !strings.Contains(line, `"level":"debug"`) {
			t.Errorf("asking about somebody outside the org logged above Debug: %s", line)
		}
	}
	if got := ask(orgB.ID); got == "" {
		t.Errorf("DisplayName in the person's own org should name them")
	}
}

// waitForPushTo waits until rung has sent anything at all to want, so an
// assertion that somebody else got nothing is made after the ring went out.
func waitForPushTo(t *testing.T, rung *rungDevices, want uuid.UUID) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if pushedTo(rung, want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no push ever reached %s", want)
}

func pushedTo(rung *rungDevices, who uuid.UUID) bool {
	rung.mu.Lock()
	defer rung.mu.Unlock()
	for _, to := range rung.to {
		for _, id := range to {
			if id == who {
				return true
			}
		}
	}
	return false
}

// reachFramesNaming lists the call.reach frames the caller was sent about who.
func reachFramesNaming(b *recordingBroadcaster, callerID string, who uuid.UUID) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, msg := range b.toUser[callerID] {
		if msg.Type != "call.reach" {
			continue
		}
		raw := string(msg.Payload)
		if strings.Contains(raw, who.String()) {
			out = append(out, raw)
		}
	}
	return out
}
