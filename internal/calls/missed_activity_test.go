package calls

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/pkg/protocol"
)

// A missed call is an Activity item for each person a call rang who never
// came (the revamp's Activity board, Side5Inbox): "Missed call from Mia",
// with the call's name and where it was.

type activityNote struct {
	user        uuid.UUID
	kind, title string
	body        string
	data        map[string]any
}

type activityRecorder struct {
	mu    sync.Mutex
	notes []activityNote
}

func (a *activityRecorder) PushToUsers(context.Context, []uuid.UUID, protocol.Push)    {}
func (a *activityRecorder) DeliverToUsers(context.Context, []uuid.UUID, protocol.Push) {}
func (a *activityRecorder) Notify(_ context.Context, _, userID uuid.UUID, kind, title, body string, data map[string]any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.notes = append(a.notes, activityNote{userID, kind, title, body, data})
	return nil
}

func (a *activityRecorder) missed() []activityNote {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []activityNote
	for _, n := range a.notes {
		if n.kind == KindMissedCall {
			out = append(out, n)
		}
	}
	return out
}

func TestEveryoneACallRangWhoNeverCameGetsOneMissedCall(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	if _, err := pool.Exec(ctx, `UPDATE users SET name = 'Mia Wong' WHERE id = $1`, org.OwnerID); err != nil {
		t.Fatal(err)
	}
	pat := testsupport.SeedUser(t, pool, org, "pat-missed@example.test", "member")
	joe := testsupport.SeedUser(t, pool, org, "joe-missed@example.test", "member")
	came := testsupport.SeedUser(t, pool, org, "came-missed@example.test", "member")
	rec := &activityRecorder{}
	svc.SetNotifier(rec)
	svc.SetChatRecorder(&recordedEvents{})

	title := "Release 2.14 check"
	call, err := svc.CreateCall(ctx, org.ID, org.OwnerID, &title, "video", nil,
		[]string{pat.String(), joe.String(), came.String()})
	if err != nil {
		t.Fatalf("create call: %v", err)
	}
	if err := markConnected(ctx, pool, call.ID, came); err != nil {
		t.Fatal(err)
	}

	svc.NoteIfMissed(ctx, call.ID, "no_answer")
	// The call ending a second way (the room closing) tells nobody twice.
	svc.NoteIfMissed(ctx, call.ID, "no_answer")

	got := rec.missed()
	if len(got) != 2 {
		t.Fatalf("missed calls %+v, want one each for Pat and Joe", got)
	}
	seen := map[uuid.UUID]bool{}
	for _, n := range got {
		seen[n.user] = true
		if n.title != "Missed call from Mia Wong" || n.body != title ||
			n.data["callId"] != call.ID.String() || n.data["callerId"] != org.OwnerID.String() || n.data["callerName"] != "Mia Wong" {
			t.Errorf("missed call %+v", n)
		}
	}
	if !seen[pat] || !seen[joe] || seen[came] || seen[org.OwnerID] {
		t.Errorf("told %v", seen)
	}
}

func TestADeclinedPrivateCallIsNotAMissedOne(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	pat := testsupport.SeedUser(t, pool, org, "pat-declined@example.test", "member")
	rec := &activityRecorder{}
	svc.SetNotifier(rec)
	svc.SetChatRecorder(&recordedEvents{})

	call, err := svc.CreateCall(ctx, org.ID, org.OwnerID, nil, "audio", nil, []string{pat.String()})
	if err != nil {
		t.Fatal(err)
	}
	svc.NoteIfMissed(ctx, call.ID, "declined")
	if got := rec.missed(); len(got) != 0 {
		t.Errorf("turning a call down raised %+v", got)
	}
}

func TestAMeetingNobodyCameToRaisesNoMissedCalls(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	pat := testsupport.SeedUser(t, pool, org, "pat-meeting@example.test", "member")
	rec := &activityRecorder{}
	svc.SetNotifier(rec)

	call, err := svc.CreateCall(ctx, org.ID, org.OwnerID, nil, "video", nil, []string{pat.String()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE calls SET scheduled_start = NOW() - interval '1 hour', scheduled_end = NOW() WHERE id = $1`, call.ID); err != nil {
		t.Fatal(err)
	}
	svc.NoteIfMissed(ctx, call.ID, "no_answer")
	if got := rec.missed(); len(got) != 0 {
		t.Errorf("a scheduled meeting nobody came to raised %+v", got)
	}

	// Somebody rung into it from inside still missed that ring.
	if _, err := pool.Exec(ctx, `UPDATE call_participants SET rung_at = NOW(), rung_by = $2 WHERE call_id = $1 AND user_id = $3`,
		call.ID, org.OwnerID, pat); err != nil {
		t.Fatal(err)
	}
	svc.NoteIfMissed(ctx, call.ID, "no_answer")
	if got := rec.missed(); len(got) != 1 || got[0].user != pat {
		t.Errorf("a ring into a meeting nobody answered: %+v", got)
	}
}

// In a call to several people, the one who turned it down knows they did and
// is not told they missed it when the call later ends unanswered by the rest.
func TestWhoeverDeclinedAGroupCallIsNotToldTheyMissedIt(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	pat := testsupport.SeedUser(t, pool, org, "pat-grpdecl@example.test", "member")
	joe := testsupport.SeedUser(t, pool, org, "joe-grpdecl@example.test", "member")
	rec := &activityRecorder{}
	svc.SetNotifier(rec)
	svc.SetChatRecorder(&recordedEvents{})

	call, err := svc.CreateCall(ctx, org.ID, org.OwnerID, nil, "video", nil, []string{pat.String(), joe.String()})
	if err != nil {
		t.Fatal(err)
	}
	model, err := svc.GetCall(ctx, org.ID, call.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.TurnedDown(ctx, org.ID, model, pat, "declined"); err != nil {
		t.Fatal(err)
	}
	svc.NoteIfMissed(ctx, call.ID, "no_answer")

	got := rec.missed()
	if len(got) != 1 || got[0].user != joe {
		t.Errorf("missed calls %+v, want only Joe's", got)
	}
}
