package presence

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/teamup/teamup/internal/leave"
	"github.com/teamup/teamup/internal/tasks"
	"github.com/teamup/teamup/internal/testsupport"
)

// announcements records who the service said changed.
type announcements struct {
	mu   sync.Mutex
	said []string
}

func (a *announcements) AnnouncePresence(_, userID string) {
	a.mu.Lock()
	a.said = append(a.said, userID)
	a.mu.Unlock()
}

func (a *announcements) count(userID string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, id := range a.said {
		if id == userID {
			n++
		}
	}
	return n
}

// A second tab, or a reconnect while still shown as here, is not news; the
// first socket after being gone is.
func TestConnectSaysWhetherAnythingChanged(t *testing.T) {
	client := testRedis(t)
	svc := NewService(client)
	userID, orgID := person(t, client)

	if changed, err := svc.Connect(userID, orgID, true); err != nil || !changed {
		t.Fatalf("first socket: want changed, got %v %v", changed, err)
	}
	if changed, _ := svc.Connect(userID, orgID, false); changed {
		t.Error("a second socket was reported as a change")
	}
	if changed, _ := svc.Connect(userID, orgID, true); changed {
		t.Error("coming back while still shown online was reported as a change")
	}
	if err := svc.SetOffline(userID, orgID); err != nil {
		t.Fatal(err)
	}
	if changed, _ := svc.Connect(userID, orgID, false); !changed {
		t.Error("connecting after being offline was not reported as a change")
	}
}

// A second tab opening must not end a call for everybody watching; the only
// socket coming back does, since the call belonged to a socket that has gone.
func TestConnectKeepsACallForASecondTabOnly(t *testing.T) {
	client := testRedis(t)
	svc := NewService(client)
	userID, orgID := person(t, client)
	if err := svc.writeEntry(context.Background(), presenceKey(orgID, userID), map[string]interface{}{"status": "in_call"}); err != nil {
		t.Fatal(err)
	}

	if changed, _ := svc.Connect(userID, orgID, false); changed {
		t.Error("a second tab changed somebody in a call")
	}
	if p, _ := svc.GetPresence(userID, orgID); p == nil || p.Status != "in_call" {
		t.Fatalf("a second tab ended the call: %+v", p)
	}
	if changed, _ := svc.Connect(userID, orgID, true); !changed {
		t.Error("the only socket coming back did not clear a call that had gone with its socket")
	}
	if p, _ := svc.GetPresence(userID, orgID); p == nil || p.Status != "online" {
		t.Fatalf("want online, got %+v", p)
	}
}

// What is announced for somebody is what the list says for them.
func TestTheAnnouncementMatchesTheList(t *testing.T) {
	pool := testsupport.DB(t)
	client := testRedis(t)
	svc := NewService(client)
	svc.SetDB(pool)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ann := testsupport.SeedUser(t, pool, org, "announced@example.test", "member")
	t.Cleanup(func() { client.Del(context.Background(), presenceKey(org.ID.String(), ann.String())) })

	if err := svc.SetAvailability(ctx, ann, Availability{Status: "busy", Note: "heads down"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Connect(ann.String(), org.ID.String(), true); err != nil {
		t.Fatal(err)
	}
	got, err := svc.DescribePresence(ctx, org.ID.String(), ann.String())
	if err != nil || got == nil {
		t.Fatalf("describe: %v %v", got, err)
	}
	today := time.Now().UTC().Format("2006-01-02")
	if got.Status != "busy" || got.Note != "heads down" || got.Today != today {
		t.Errorf("want busy, heads down, judged on %s; got %+v", today, got)
	}

	if err := svc.SetOffline(ann.String(), org.ID.String()); err != nil {
		t.Fatal(err)
	}
	got, _ = svc.DescribePresence(ctx, org.ID.String(), ann.String())
	if got.Status != "away" {
		t.Errorf("gone reads as away, got %+v", got)
	}

	// Somebody of another organization is nobody here.
	other := testsupport.SeedOrg(t, pool)
	if got, _ := svc.DescribePresence(ctx, other.ID.String(), ann.String()); got != nil {
		t.Errorf("another organization was told about Ann: %+v", got)
	}
}

// Choosing a status, a call starting and leave changing are each announced,
// so nobody waits for a poll to see them.
func TestStatusChangesAreAnnounced(t *testing.T) {
	pool := testsupport.DB(t)
	client := testRedis(t)
	svc := NewService(client)
	svc.SetDB(pool)
	leaves := leave.NewService(pool, tasks.NewService(pool))
	svc.SetLeave(leaves)
	said := &announcements{}
	svc.SetAnnouncer(said)
	leaves.OnChange(func(_ context.Context, orgID, userID uuid.UUID) {
		said.AnnouncePresence(orgID.String(), userID.String())
	})
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	bo := testsupport.SeedUser(t, pool, org, "bo@example.test", "member")
	t.Cleanup(func() { client.Del(context.Background(), presenceKey(org.ID.String(), bo.String())) })
	today := time.Now().UTC().Format("2006-01-02")

	if err := svc.ChooseAvailability(ctx, org.ID, bo, Availability{Status: "busy"}, today); err != nil {
		t.Fatal(err)
	}
	if said.count(bo.String()) != 1 {
		t.Fatalf("choosing a status: want one announcement, got %v", said.said)
	}

	if err := svc.UpdateStatus(bo.String(), org.ID.String(), "in_call", "", ""); err != nil {
		t.Fatal(err)
	}
	if said.count(bo.String()) != 2 {
		t.Fatalf("a call starting: want an announcement, got %v", said.said)
	}

	l, err := leaves.Add(ctx, org.ID, leave.Actor{ID: org.OwnerID, Admin: true}, leave.Input{UserID: bo, StartsOn: today, EndsOn: &today})
	if err != nil {
		t.Fatal(err)
	}
	if said.count(bo.String()) != 3 {
		t.Fatalf("leave added by a manager: want an announcement, got %v", said.said)
	}
	if err := leaves.Remove(ctx, org.ID, leave.Actor{ID: org.OwnerID, Admin: true}, l.ID, today); err != nil {
		t.Fatal(err)
	}
	if said.count(bo.String()) != 4 {
		t.Fatalf("leave removed: want an announcement, got %v", said.said)
	}
}

// listReads counts the presence reads that building the list makes: one
// pipeline of HGETALLs per build.
type listReads struct{ roundTrips }

func (h *listReads) ProcessHook(next redis.ProcessHook) redis.ProcessHook { return next }

func (h *listReads) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		if len(cmds) > 0 && cmds[0].Name() == "hgetall" {
			h.record()
		}
		return next(ctx, cmds)
	}
}

// A storm of readers costs one build of the list, and a change is seen at once.
func TestTheListIsBuiltOnceForAStormAndDroppedOnAChange(t *testing.T) {
	pool := testsupport.DB(t)
	client := testRedis(t)
	builds := &listReads{}
	client.AddHook(builds)
	svc := NewService(client)
	svc.SetDB(pool)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	for i := 0; i < 5; i++ {
		testsupport.SeedUser(t, pool, org, fmt.Sprintf("storm%d@example.test", i), "member")
	}
	today := time.Now().UTC().Format("2006-01-02")

	before := builds.count()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if people, err := svc.CachedOrgAvailability(ctx, org.ID, today); err != nil || len(people) != 6 {
				t.Errorf("got %d people, %v", len(people), err)
			}
		}()
	}
	wg.Wait()
	if used := builds.count() - before; used != 1 {
		t.Errorf("50 readers at once built the list %d times over, want once", used)
	}

	// A change is not hidden behind the cache.
	first := testsupport.SeedUser(t, pool, org, "late@example.test", "member")
	t.Cleanup(func() { client.Del(context.Background(), presenceKey(org.ID.String(), first.String())) })
	if err := svc.SetOnline(first.String(), org.ID.String()); err != nil {
		t.Fatal(err)
	}
	svc.Forget(org.ID.String())
	people, _ := svc.CachedOrgAvailability(ctx, org.ID, today)
	found := false
	for _, p := range people {
		if p.UserID == first && p.Status == "available" {
			found = true
		}
	}
	if !found {
		t.Error("after a change the cached list still did not show it")
	}

	// And it ages out by itself.
	other := testsupport.SeedUser(t, pool, org, "later@example.test", "member")
	time.Sleep(rosterTTL + 100*time.Millisecond)
	people, _ = svc.CachedOrgAvailability(ctx, org.ID, today)
	found = false
	for _, p := range people {
		found = found || p.UserID == other
	}
	if !found {
		t.Error("the cached list outlived its time")
	}
}

// A lookup answers for the people asked for, only within the organization.
func TestALookupAnswersForThePeopleAskedFor(t *testing.T) {
	pool := testsupport.DB(t)
	svc := NewService(testRedis(t))
	svc.SetDB(pool)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	a := testsupport.SeedUser(t, pool, org, "look-a@example.test", "member")
	testsupport.SeedUser(t, pool, org, "look-b@example.test", "member")
	theirs := testsupport.SeedOrg(t, pool)
	today := time.Now().UTC().Format("2006-01-02")

	people, err := svc.LookupAvailability(ctx, org.ID, today, []uuid.UUID{a, theirs.OwnerID})
	if err != nil {
		t.Fatal(err)
	}
	if len(people) != 1 || people[0].UserID != a {
		t.Fatalf("want only A, got %+v", people)
	}
}
