package calls

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/pkg/protocol"
)

// ownChat is somebody's chat with themselves, as the chat makes one.
func (e *lkEnv) ownChat(t *testing.T, who uuid.UUID) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	if _, err := e.pool.Exec(ctx, `
		INSERT INTO channels (id, org_id, name, type, created_by, is_private) VALUES ($1, $2, NULL, 'self', $3, true)`,
		id, e.org.ID, who); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx,
		`INSERT INTO channel_members (channel_id, user_id, role) VALUES ($1, $2, 'owner')`, id, who); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *lkEnv) callsMadeBy(t *testing.T, who uuid.UUID) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT COUNT(*) FROM calls WHERE created_by = $1`, who).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// invitedFrames counts the incoming-call frames sent to one person.
func (e *lkEnv) invitedFrames(who uuid.UUID) int {
	e.frames.mu.Lock()
	defer e.frames.mu.Unlock()
	n := 0
	for _, f := range e.frames.frames {
		if f.To == who.String() && f.Type == protocol.TypeCallInvited {
			n++
		}
	}
	return n
}

// The web app shows no call buttons in your own chat and never offers you
// yourself to call, but the server is what decides: a request that asks
// anyway is told why, no call is made and nobody is rung.
func TestNobodyCanCallThemselves(t *testing.T) {
	e := newLK(t)
	olivia := e.person(t, "Olivia Owner", "member")
	r := e.as(t, olivia, "member")

	for name, body := range map[string]string{
		"from their own chat":        `{"channelId":"` + e.ownChat(t, olivia).String() + `","callType":"video"}`,
		"by naming only themselves":  `{"callType":"audio","invitees":["` + olivia.String() + `"]}`,
		"by naming themselves twice": `{"callType":"audio","invitees":["` + olivia.String() + `","` + olivia.String() + `"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			w := doJSON(t, r, http.MethodPost, "/api/calls", body)
			wantCode(t, w, http.StatusBadRequest)
			if !strings.Contains(w.Body.String(), "You cannot call yourself") {
				t.Errorf("the refusal does not say why: %s", w.Body.String())
			}
		})
	}

	e.svc.Close() // waits for any ring still going out
	if n := e.callsMadeBy(t, olivia); n != 0 {
		t.Errorf("%d calls were made anyway", n)
	}
	if n := e.invitedFrames(olivia); n != 0 {
		t.Errorf("the caller was rung %d times", n)
	}
}

// Naming yourself among others is not refused: the others are rung, and the
// caller is not rung into their own call.
func TestCallingOthersAndYourselfRingsOnlyTheOthers(t *testing.T) {
	e := newLK(t)
	olivia := e.person(t, "Olivia Owner", "member")
	bob := e.person(t, "Bob Builder", "member")

	w := doJSON(t, e.as(t, olivia, "member"), http.MethodPost, "/api/calls",
		`{"callType":"audio","invitees":["`+olivia.String()+`","`+bob.String()+`"]}`)
	wantCode(t, w, http.StatusCreated)
	e.svc.Close()
	if n := e.invitedFrames(olivia); n != 0 {
		t.Errorf("the caller was rung into their own call %d times", n)
	}
	if n := e.invitedFrames(bob); n != 1 {
		t.Errorf("the other person was rung %d times, want 1", n)
	}
}
