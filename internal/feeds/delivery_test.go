package feeds

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// Delivering one event to each of a feed's destinations on its own
// (.scratch/feeds/design-destinations.md, section 4).

// deliveries are an event's deliveries as "name=state", in the feed's order.
func (w *world) deliveries(a Actor, f *Feed, event uuid.UUID) map[uuid.UUID]DeliveryRecord {
	w.t.Helper()
	events, err := w.svc.Events(w.ctx, a, f.ID, 200)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, e := range events {
		if e.ID == event {
			out := map[uuid.UUID]DeliveryRecord{}
			for _, d := range e.Deliveries {
				out[d.DestinationID] = d
			}
			return out
		}
	}
	w.t.Fatalf("event %s not listed", event)
	return nil
}

// threeWay is a feed into the world's channel, #oncall with failures only,
// and a team of the member and the channel's admin.
func (w *world) threeWay() (f *Feed, secrets Secrets, oncall, team uuid.UUID) {
	w.t.Helper()
	oncall = testsupport.SeedChannel(w.t, w.pool, w.org, "oncall-"+uuid.NewString()[:6], w.org.OwnerID)
	team = testsupport.SeedTeam(w.t, w.pool, w.org, "Platform", nil, nil, w.member.UserID, w.chanAdmin.UserID)
	failures := Filters{FailuresOnly: true}
	in := []DestinationInput{channelDest(w.channel), channelDest(oncall), teamDest(team)}
	in[1].Filters = &failures
	f, secrets, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Deploys", Events: []string{EventAll}, Destinations: in})
	if err != nil {
		w.t.Fatal(err)
	}
	return f, secrets, oncall, team
}

func TestOneEventIsDeliveredToEachDestinationOnce(t *testing.T) {
	w := newWorld(t)
	f, secrets, oncall, _ := w.threeWay()
	done := w.receive(secrets, "simple-deploy-done.json")
	failed := w.receive(secrets, "simple-rollback-done.json")
	w.deliver()

	member, lead := w.inbox(f.ID, w.member.UserID), w.inbox(f.ID, w.chanAdmin.UserID)
	if w.botMessages(w.channel) != 2 || w.botMessages(oncall) != 1 || w.botMessages(member) != 2 || w.botMessages(lead) != 2 {
		t.Fatalf("messages: channel %d, oncall %d, member %d, lead %d",
			w.botMessages(w.channel), w.botMessages(oncall), w.botMessages(member), w.botMessages(lead))
	}
	if got := w.eventRow(done); got.state != StateDelivered || got.lastError != "" {
		t.Errorf("an event left out by one destination's filters is delivered: %+v", got)
	}
	d := w.deliveries(w.admin, f, done)
	if d[f.Destinations[0].ID].State != StateDelivered || d[f.Destinations[1].ID].State != StateSkipped ||
		d[f.Destinations[2].ID].State != StateDelivered {
		t.Errorf("per destination: %+v", d)
	}
	if !strings.Contains(d[f.Destinations[1].ID].LastError, "filters") || d[f.Destinations[1].ID].Name == "" {
		t.Errorf("why it was left out, and where: %+v", d[f.Destinations[1].ID])
	}
	if got := w.eventRow(failed); got.state != StateDelivered {
		t.Errorf("the rollback: %+v", got)
	}

	// The rollback alerted each conversation it reached: the channel, #oncall
	// and the two members' own.
	if n := w.notifier.notices(); len(n) != 4 {
		t.Errorf("alerts: %d %+v", len(n), n)
	}

	// Nothing more to do.
	w.makeDue()
	w.deliver()
	if w.botMessages(w.channel) != 2 || w.botMessages(oncall) != 1 {
		t.Error("each delivered once")
	}
}

func TestAnEventEveryDestinationLeavesOutIsSkipped(t *testing.T) {
	w := newWorld(t)
	failures := Filters{FailuresOnly: true}
	in := channelDest(w.channel)
	in.Filters = &failures
	f, secrets, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Deploys", Destinations: []DestinationInput{in}})
	if err != nil {
		t.Fatal(err)
	}
	h, body := loadFixture(t, "simple-deploy-done.json")
	r, err := w.svc.Receive(w.ctx, secrets.Token, Incoming{Header: h, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	if r.State != StateSkipped {
		t.Errorf("the hook says skipped: %+v", r)
	}
	w.deliver()
	if w.botMessages(w.channel) != 0 || w.eventRow(r.ID).state != StateSkipped {
		t.Error("nothing posted")
	}
	// A test event passes every filter.
	if _, err := w.svc.SendTest(w.ctx, w.admin, f.ID); err != nil {
		t.Fatal(err)
	}
	w.deliver()
	if w.botMessages(w.channel) != 1 {
		t.Error("the test event is posted")
	}
}

func TestAFailingDestinationRetriesAndGivesUpAloneWhileTheOthersAreDelivered(t *testing.T) {
	w := newWorld(t)
	f, secrets, oncall, _ := w.threeWay()
	w.chat.failPosting(w.channel)
	id := w.receive(secrets, "simple-rollback-done.json")
	w.deliver()
	if w.botMessages(oncall) != 1 || w.botMessages(w.inbox(f.ID, w.member.UserID)) != 1 {
		t.Fatal("the others are posted at once")
	}
	got := w.eventRow(id)
	if got.state != StatePending || got.attempts != 1 || !strings.Contains(got.lastError, "#") {
		t.Fatalf("waiting for the channel, named: %+v", got)
	}
	// A later event is not held back by the earlier one.
	later := w.receive(secrets, "simple-deploy-done.json")
	w.deliver()
	if d := w.deliveries(w.admin, f, later); d[f.Destinations[2].ID].State != StateDelivered {
		t.Errorf("the later event reaches the team: %+v", d)
	}
	for attempt := 2; attempt <= maxAttempts; attempt++ {
		w.makeDue()
		w.deliver()
	}
	d := w.deliveries(w.admin, f, id)
	if d[f.Destinations[0].ID].State != StateFailed || d[f.Destinations[0].ID].Attempts != maxAttempts ||
		d[f.Destinations[1].ID].State != StateDelivered || d[f.Destinations[1].ID].Attempts != 1 ||
		d[f.Destinations[2].ID].State != StateDelivered {
		t.Errorf("gave up on the channel alone: %+v", d)
	}
	if got := w.eventRow(id); got.state != StateFailed || got.attempts != maxAttempts {
		t.Errorf("the event: %+v", got)
	}
	if w.botMessages(oncall) != 1 {
		t.Error("the others were never posted twice")
	}
}

func TestAGoneDestinationFailsAloneWithItsReason(t *testing.T) {
	w := newWorld(t)
	f, secrets, oncall, team := w.threeWay()
	if _, err := w.pool.Exec(w.ctx, `UPDATE channels SET is_archived = true WHERE id = $1`, oncall); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(w.ctx, `UPDATE teams SET deleted_at = NOW() WHERE id = $1`, team); err != nil {
		t.Fatal(err)
	}
	got, err := w.svc.Get(w.ctx, w.admin, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Destinations[0].Gone != "" || got.Destinations[1].Gone != "the channel was archived" || got.Destinations[2].Gone != "the team was deleted" {
		t.Errorf("gone: %+v", got.Destinations)
	}
	id := w.receive(secrets, "simple-rollback-done.json")
	w.deliver()
	if w.botMessages(w.channel) != 1 {
		t.Fatal("the channel still gets it")
	}
	d := w.deliveries(w.admin, f, id)
	if d[f.Destinations[1].ID].State != StateFailed || d[f.Destinations[1].ID].Attempts != 1 ||
		d[f.Destinations[1].ID].LastError != "the channel was archived" || d[f.Destinations[2].ID].LastError != "the team was deleted" {
		t.Errorf("each gone destination fails at once: %+v", d)
	}
	e := w.eventRow(id)
	if e.state != StateFailed || !strings.Contains(e.lastError, "the channel was archived") || !strings.Contains(e.lastError, "the team was deleted") {
		t.Errorf("the event names what failed: %+v", e)
	}

	// Restored, it posts again.
	if _, err := w.pool.Exec(w.ctx, `UPDATE channels SET is_archived = false WHERE id = $1`, oncall); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.Receive(w.ctx, secrets.Token, Incoming{Body: []byte(
		`{"event":"deploy.failed","project":"billing-api","deliveryId":"after-restore"}`)}); err != nil {
		t.Fatal(err)
	}
	w.deliver()
	if w.botMessages(oncall) != 1 {
		t.Error("an unarchived channel gets events again")
	}
}

func TestEachDestinationHasItsOwnThreadPerChange(t *testing.T) {
	w := newWorld(t)
	f, _, oncall, _ := w.threeWay()
	w.send(f, Card{Event: "build.failed", Commit: headSHA})
	w.send(f, Card{Event: "build.done", Commit: headSHA})
	w.send(f, Card{Event: "deploy.failed", Commit: headSHA, Environment: "production"})
	for _, c := range []uuid.UUID{w.channel, w.inbox(f.ID, w.member.UserID), w.inbox(f.ID, w.chanAdmin.UserID)} {
		msgs := w.threadMessages(c)
		if rs := roots(msgs); len(rs) != 1 || len(repliesTo(msgs, rs[0].id)) != 2 {
			t.Errorf("conversation %s: %+v", c, msgs)
		}
	}
	// #oncall takes only failures: its two make one thread.
	msgs := w.threadMessages(oncall)
	if rs := roots(msgs); len(rs) != 1 || len(repliesTo(msgs, rs[0].id)) != 1 {
		t.Errorf("#oncall: %+v", msgs)
	}
}

func TestRemovingADestinationAnEventWaitsForSettlesIt(t *testing.T) {
	w := newWorld(t)
	f, secrets, _, _ := w.threeWay()
	w.chat.failPosting(w.channel)
	id := w.receive(secrets, "simple-deploy-done.json")
	w.deliver()
	if w.eventRow(id).state != StatePending {
		t.Fatal("waiting for the channel")
	}
	if err := w.svc.RemoveDestination(w.ctx, w.admin, f.ID, f.Destinations[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := w.eventRow(id); got.state != StateDelivered || got.lastError != "" {
		t.Errorf("delivered everywhere it still goes: %+v", got)
	}
}

func TestThePersonalCodeFeedAccessCheckIsPerPersonDestination(t *testing.T) {
	w := newWorld(t)
	_, repos := w.connect("github", "active", "acme/private-api")
	repo := repos["acme/private-api"]
	if _, err := w.pool.Exec(w.ctx, `UPDATE code_repositories SET private = true WHERE id = $1`, repo); err != nil {
		t.Fatal(err)
	}
	f, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "API", Source: SourceGitHub, RepositoryID: repo.String(),
		Events:       []string{EventAll},
		Destinations: []DestinationInput{channelDest(w.channel), personDest(w.member.UserID), personDest(w.admin.UserID)}})
	if err != nil {
		t.Fatal(err)
	}
	if !f.NoAccess || f.Destinations[0].NoAccess || !f.Destinations[1].NoAccess || f.Destinations[2].NoAccess {
		t.Fatalf("only the member has lost sight of it: %+v", f.Destinations)
	}
	id := w.queue(f, Card{Event: "push.done", Commit: headSHA})
	w.deliver()
	d := w.deliveries(w.admin, f, id)
	if d[f.Destinations[0].ID].State != StateDelivered || d[f.Destinations[1].ID].State != StateSkipped ||
		d[f.Destinations[1].ID].LastError != errNoAccess || d[f.Destinations[2].ID].State != StateDelivered {
		t.Errorf("per person: %+v", d)
	}
	if w.inbox(f.ID, w.member.UserID) != uuid.Nil {
		t.Error("nothing was opened for the member")
	}
	if w.eventRow(id).state != StateDelivered {
		t.Error("delivered where it may go")
	}

	w.grantProject(repo, w.member.UserID)
	got, err := w.svc.Get(w.ctx, w.admin, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.NoAccess || got.Destinations[1].NoAccess {
		t.Errorf("access back: %+v", got.Destinations)
	}
}

func TestAPersonReachedTwiceGetsOneMessageAndOneAlert(t *testing.T) {
	w := newWorld(t)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID, w.chanAdmin.UserID)
	f, secrets, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Deploys",
		Destinations: []DestinationInput{personDest(w.member.UserID), teamDest(team)}})
	if err != nil {
		t.Fatal(err)
	}
	id := w.receive(secrets, "simple-rollback-done.json")
	w.deliver()
	if n := w.botMessages(w.inbox(f.ID, w.member.UserID)); n != 1 {
		t.Errorf("one message: %d", n)
	}
	alerts := map[uuid.UUID]int{}
	for _, n := range w.notifier.notices() {
		for _, u := range n.to {
			alerts[u]++
		}
	}
	if alerts[w.member.UserID] != 1 || alerts[w.chanAdmin.UserID] != 1 {
		t.Errorf("one alert each: %+v", alerts)
	}
	if d := w.deliveries(w.admin, f, id); len(d) != 2 || d[f.Destinations[0].ID].State != StateDelivered || d[f.Destinations[1].ID].State != StateDelivered {
		t.Errorf("both destinations delivered: %+v", d)
	}
}
