package saved

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/pkg/protocol"
)

// failingOnce refuses the first Activity item it is asked for, as a database
// that blinked would, and takes the rest.
type failingOnce struct {
	fakeNotifier
	failed bool
}

func (f *failingOnce) Notify(ctx context.Context, orgID, userID uuid.UUID, kind, title, body string, data map[string]any) error {
	if !f.failed {
		f.failed = true
		return errors.New("notifications are down")
	}
	return f.fakeNotifier.Notify(ctx, orgID, userID, kind, title, body, data)
}

// A reminder that could not be raised is tried again on the next sweep, not
// lost; one that went off is no longer shown as coming, and the person's
// devices hear that their list changed.
func TestAReminderThatCouldNotBeRaisedIsTriedAgainAndAFiredOneIsNoLongerComing(t *testing.T) {
	r := newRig(t)
	flaky := &failingOnce{}
	r.svc.SetNotifier(flaky)
	org := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann-retry@example.test", "member")
	task := seedTask(t, r.pool, org, "Renew the certificates")
	e := r.as(org.ID, ann)
	id := decodeItem(t, send(t, e, http.MethodPost, "/api/saved", `{"kind":"task","itemId":"`+task.String()+`"}`)).ID.String()
	soon := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	send(t, e, http.MethodPatch, "/api/saved/"+id, `{"remindAt":"`+soon+`"}`)

	ctx := context.Background()
	if n, _ := r.svc.RemindDue(ctx, time.Now().Add(time.Hour)); n != 0 {
		t.Fatalf("a reminder that failed counted as sent: %d", n)
	}
	if n, err := r.svc.RemindDue(ctx, time.Now().Add(time.Hour)); err != nil || n != 1 {
		t.Fatalf("the failed reminder was not tried again: %d %v", n, err)
	}
	if got := flaky.all(); len(got) != 1 {
		t.Fatalf("reminders %+v, want exactly one", got)
	}

	got := listSaved(t, e)
	if len(got) != 1 || got[0].RemindAt != nil {
		t.Errorf("a reminder that went off is still shown as coming: %+v", got)
	}
	told := 0
	for _, typ := range r.hub.to(ann) {
		if typ == protocol.TypeSavedChanged {
			told++
		}
	}
	// Saved, reminder set, reminder gone off.
	if told < 3 {
		t.Errorf("Ann's devices heard of %d changes, want 3", told)
	}
}

// Sending the same pin twice in an order does not scramble it.
func TestReorderingWithAPinNamedTwiceKeepsTheFirstPlace(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann-dupe@example.test", "member")
	a := seedProject(t, r.pool, org, "Alpha", "ALP")
	b := seedProject(t, r.pool, org, "Beta", "BET")
	c := seedProject(t, r.pool, org, "Gamma", "GAM")
	e := r.as(org.ID, ann)
	pa, pb, pc := pin(t, e, "project", a), pin(t, e, "project", b), pin(t, e, "project", c)

	body := `{"ids":["` + pc.ID.String() + `","` + pa.ID.String() + `","` + pc.ID.String() + `","` + pb.ID.String() + `"]}`
	if w := send(t, e, http.MethodPut, "/api/pins/order", body); w.Code != http.StatusNoContent {
		t.Fatalf("reorder: %d %s", w.Code, w.Body.String())
	}
	got := listPins(t, e)
	if len(got) != 3 || got[0].ID != pc.ID || got[1].ID != pa.ID || got[2].ID != pb.ID {
		t.Errorf("order %+v, want Gamma, Alpha, Beta", got)
	}
}

// A channel is pinned as a channel and a direct message as a conversation,
// so the same place is never pinned twice under two names.
func TestAPlaceIsPinnedUnderItsOwnKindOnly(t *testing.T) {
	r := newRig(t)
	org := testsupport.SeedOrg(t, r.pool)
	ann := testsupport.SeedUser(t, r.pool, org, "ann-kind@example.test", "member")
	ch := testsupport.SeedChannel(t, r.pool, org, "platform", org.OwnerID, ann)
	dm := seedDM(t, r.pool, org, ann, org.OwnerID)
	e := r.as(org.ID, ann)

	pin(t, e, "channel", ch)
	pin(t, e, "conversation", dm)
	for _, wrong := range []struct {
		kind string
		id   uuid.UUID
	}{{"conversation", ch}, {"channel", dm}} {
		w := send(t, e, http.MethodPost, "/api/pins", `{"kind":"`+wrong.kind+`","itemId":"`+wrong.id.String()+`"}`)
		if w.Code != http.StatusNotFound {
			t.Errorf("pinning %s as a %s: %d %s, want 404", wrong.id, wrong.kind, w.Code, w.Body.String())
		}
	}
	if got := listPins(t, e); len(got) != 2 {
		t.Errorf("pins %+v, want the two", got)
	}
}
