package calls

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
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

// conversation is a channel of the given type with exactly these members, as
// the chat makes one.
func (e *lkEnv) conversation(t *testing.T, kind string, members ...uuid.UUID) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := uuid.New()
	var name any = "room-" + id.String()[:8]
	if kind == "dm" {
		name = nil
	}
	if _, err := e.pool.Exec(ctx, `
		INSERT INTO channels (id, org_id, name, type, created_by, is_private) VALUES ($1, $2, $3, $4, $5, $6)`,
		id, e.org.ID, name, kind, members[0], kind != "public"); err != nil {
		t.Fatal(err)
	}
	for _, u := range members {
		if _, err := e.pool.Exec(ctx,
			`INSERT INTO channel_members (channel_id, user_id, role) VALUES ($1, $2, 'member')`, id, u); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

// A conversation with nobody else in it who could answer is the same as your
// own chat: a call there could only ever hold the caller. That is a private
// channel of one, an open channel nobody else has joined, and a direct message
// or channel whose other people have all been deactivated.
func TestACallWhereNobodyElseCouldAnswerIsRefused(t *testing.T) {
	e := newLK(t)
	olivia := e.person(t, "Olivia Owner", "member")
	gone := e.person(t, "Gone Gus", "member")
	r := e.as(t, olivia, "member")

	conversations := map[string]uuid.UUID{
		"a private channel with only them":           e.conversation(t, "private", olivia),
		"an open channel nobody else joined":         e.conversation(t, "public", olivia),
		"a direct message with somebody who left":    e.conversation(t, "dm", olivia, gone),
		"a channel whose only other person has left": e.conversation(t, "private", olivia, gone),
	}
	e.deactivate(t, gone)

	for name, id := range conversations {
		t.Run(name, func(t *testing.T) {
			w := doJSON(t, r, http.MethodPost, "/api/calls", `{"channelId":"`+id.String()+`","callType":"audio"}`)
			wantCode(t, w, http.StatusBadRequest)
			if !strings.Contains(w.Body.String(), errNobodyInConversation) {
				t.Errorf("the refusal does not say why: %s", w.Body.String())
			}
		})
	}

	e.svc.Close()
	if n := e.callsMadeBy(t, olivia); n != 0 {
		t.Errorf("%d calls were made anyway", n)
	}
	if n := e.invitedFrames(gone); n != 0 {
		t.Errorf("somebody deactivated was rung %d times", n)
	}
}

// A direct call has to name somebody who can answer it: nobody at all, or only
// people who are not (or no longer) in the organization, would leave the caller
// alone in it.
func TestADirectCallWithNobodyToRingIsRefused(t *testing.T) {
	e := newLK(t)
	olivia := e.person(t, "Olivia Owner", "member")
	gone := e.person(t, "Gone Gus", "member")
	e.deactivate(t, gone)
	elsewhere := testsupport.SeedOrg(t, e.pool)
	r := e.as(t, olivia, "member")

	for name, tc := range map[string]struct{ body, says string }{
		"naming nobody":                      {`{"callType":"audio","invitees":[]}`, errChooseSomebody},
		"with no invitees at all":            {`{"callType":"video"}`, errChooseSomebody},
		"naming only somebody who has left":  {`{"callType":"audio","invitees":["` + gone.String() + `"]}`, errNobodyYouChose},
		"naming only somebody elsewhere":     {`{"callType":"audio","invitees":["` + elsewhere.OwnerID.String() + `"]}`, errNobodyYouChose},
		"naming only somebody who never was": {`{"callType":"audio","invitees":["` + uuid.NewString() + `"]}`, errNobodyYouChose},
		"naming themselves and somebody who has left": {
			`{"callType":"audio","invitees":["` + olivia.String() + `","` + gone.String() + `"]}`, errNobodyYouChose},
	} {
		t.Run(name, func(t *testing.T) {
			w := doJSON(t, r, http.MethodPost, "/api/calls", tc.body)
			wantCode(t, w, http.StatusBadRequest)
			if !strings.Contains(w.Body.String(), tc.says) {
				t.Errorf("want %q, got %s", tc.says, w.Body.String())
			}
		})
	}

	e.svc.Close()
	if n := e.callsMadeBy(t, olivia); n != 0 {
		t.Errorf("%d calls were made anyway", n)
	}
}

// Somebody who has left is not rung, and not listed as asked, when the call
// also reaches somebody who can answer: in a direct call or in a channel.
func TestSomebodyWhoHasLeftIsNotRungAlongsideOthers(t *testing.T) {
	e := newLK(t)
	olivia := e.person(t, "Olivia Owner", "member")
	bob := e.person(t, "Bob Builder", "member")
	gone := e.person(t, "Gone Gus", "member")
	channel := e.conversation(t, "private", olivia, bob, gone)
	e.deactivate(t, gone)
	r := e.as(t, olivia, "member")

	for name, body := range map[string]string{
		"direct":  `{"callType":"audio","invitees":["` + bob.String() + `","` + gone.String() + `"]}`,
		"channel": `{"callType":"audio","channelId":"` + channel.String() + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			w := doJSON(t, r, http.MethodPost, "/api/calls", body)
			wantCode(t, w, http.StatusCreated)
			var made struct {
				ID         uuid.UUID `json:"id"`
				NotInvited int       `json:"notInvited"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &made); err != nil {
				t.Fatal(err)
			}
			if made.NotInvited != 0 {
				t.Errorf("somebody who has left counts as not invited: %d", made.NotInvited)
			}
			var asked bool
			if err := e.pool.QueryRow(context.Background(),
				`SELECT EXISTS (SELECT 1 FROM call_participants WHERE call_id = $1 AND user_id = $2)`, made.ID, gone).Scan(&asked); err != nil {
				t.Fatal(err)
			}
			if asked {
				t.Error("somebody who has left is listed as asked")
			}
		})
	}

	e.svc.Close()
	if n := e.invitedFrames(gone); n != 0 {
		t.Errorf("somebody who has left was rung %d times", n)
	}
	if n := e.invitedFrames(bob); n != 2 {
		t.Errorf("Bob was rung %d times, want 2", n)
	}
}
