package feeds

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/chat"
	"github.com/teamup/teamup/internal/testsupport"
)

// receive posts a fixture to a feed and returns its event's id.
func (w *world) receive(secrets Secrets, fixture string) uuid.UUID {
	w.t.Helper()
	h, body := loadFixture(w.t, fixture)
	r, err := w.svc.Receive(w.ctx, secrets.Token, Incoming{Header: h, Body: body})
	if err != nil {
		w.t.Fatalf("receive %s: %v", fixture, err)
	}
	return r.ID
}

func (w *world) deliver() {
	w.t.Helper()
	if err := w.svc.deliverDue(w.ctx); err != nil {
		w.t.Fatal(err)
	}
}

// inbox is a person's own conversation with a feed, or Nil.
func (w *world) inbox(feedID, userID uuid.UUID) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	err := w.pool.QueryRow(w.ctx, `SELECT channel_id FROM feed_inboxes WHERE feed_id = $1 AND user_id = $2`, feedID, userID).Scan(&id)
	if err != nil {
		return uuid.Nil
	}
	return id
}

func TestAChannelEventPostsOneBotMessageWithTheCard(t *testing.T) {
	w := newWorld(t)
	f, secrets := w.channelFeed(CreateInput{})
	id := w.receive(secrets, "tekton-pipelinerun-failed.json")
	w.deliver()

	if got := w.eventRow(id); got.state != StateDelivered || got.attempts != 1 || got.lastError != "" {
		t.Fatalf("event: %+v", got)
	}
	msgs, err := w.chat.GetMessages(w.ctx, w.channel, 50, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("messages: %d", len(msgs))
	}
	m := msgs[0]
	if m.ID != MessageID(id, w.channel) || m.Kind != chat.BotKind || m.Bot == nil || m.Bot.Name != "Tekton" ||
		m.Bot.FeedID == nil || *m.Bot.FeedID != f.ID {
		t.Errorf("message: %+v", m)
	}
	if m.Content != "billing-api: build-and-push failed\nTasks Completed: 2 (Failed: 1, Cancelled 0), Skipped: 2" {
		t.Errorf("content: %q", m.Content)
	}
	var card Card
	if err := json.Unmarshal(m.Card, &card); err != nil || card.Event != "build.failed" || card.Pipeline == nil ||
		card.Pipeline.Name != "build-and-push" {
		t.Errorf("card: %+v %v", card, err)
	}

	// A failure alerts the channel's members, titled with the channel.
	n := w.notifier.notices()
	if len(n) != 1 || n[0].kind != "feed.alert" || len(n[0].to) != 3 {
		t.Fatalf("alerts: %+v", n)
	}
	if want := "billing-api: build-and-push failed"; !hasSuffix(n[0].title, want) {
		t.Errorf("alert title: %q", n[0].title)
	}

	// Delivering again finds nothing to do.
	w.makeDue()
	w.deliver()
	if w.botMessages(w.channel) != 1 {
		t.Error("delivered once")
	}
}

func hasSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix
}

func TestOnlyFailuresAndRollbacksAlertAndATestEventNever(t *testing.T) {
	w := newWorld(t)
	f, secrets := w.channelFeed(CreateInput{})
	w.receive(secrets, "simple-deploy-done.json")
	w.deliver()
	if n := w.notifier.notices(); len(n) != 0 {
		t.Errorf("a deploy that went well notifies nobody: %+v", n)
	}
	w.receive(secrets, "simple-rollback-done.json")
	w.deliver()
	if n := w.notifier.notices(); len(n) != 1 || n[0].body != "Rolled back after a failed health check" {
		t.Errorf("a rollback alerts: %+v", n)
	}
	w.receive(secrets, "harbor-scan-completed.json")
	w.deliver()
	if n := w.notifier.notices(); len(n) != 1 {
		t.Errorf("a High scan result is a warning, not an alert: %+v", n)
	}

	// A test event of a failure's shape would never alert: test events don't.
	card := Card{Event: "deploy.failed"}
	Normalise(&card)
	if _, err := w.svc.Enqueue(w.ctx, f, card, "test:x", true); err != nil {
		t.Fatal(err)
	}
	w.deliver()
	if n := w.notifier.notices(); len(n) != 1 {
		t.Errorf("a test event never alerts: %+v", n)
	}
	if w.notifier.push != 0 {
		t.Errorf("nothing but alerts reaches phones, and alerts go through NotifyMany: %d", w.notifier.push)
	}
}

func TestAPersonsEventMakesTheirConversationOnceAndPostsThere(t *testing.T) {
	w := newWorld(t)
	f, secrets, err := w.svc.Create(w.ctx, w.admin, CreateInput{
		Name: "Deploys", Destination: DestinationInput{Type: DestinationPerson, ID: w.member.UserID.String()},
	})
	if err != nil {
		t.Fatal(err)
	}
	w.receive(secrets, "simple-deploy-done.json")
	w.receive(secrets, "simple-rollback-done.json")
	w.deliver()

	inbox := w.inbox(f.ID, w.member.UserID)
	if inbox == uuid.Nil {
		t.Fatal("no conversation was made")
	}
	var conversations int
	_ = w.pool.QueryRow(w.ctx, `SELECT count(*) FROM feed_inboxes WHERE feed_id = $1`, f.ID).Scan(&conversations)
	if conversations != 1 || w.botMessages(inbox) != 2 {
		t.Errorf("one conversation, two messages: %d %d", conversations, w.botMessages(inbox))
	}
	n := w.notifier.notices()
	if len(n) != 1 || len(n[0].to) != 1 || n[0].to[0] != w.member.UserID || n[0].title != "Deploys: billing-api: Rolled back to 1.4.1 in production" {
		t.Errorf("the rollback alerts the person, titled with the feed: %+v", n)
	}
}

func TestATeamsEventPostsToEachActiveMember(t *testing.T) {
	w := newWorld(t)
	gone := testsupport.SeedUser(t, w.pool, w.org, "gone-"+uuid.NewString()[:8]+"@example.test", "member")
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID, w.chanAdmin.UserID, gone)
	if _, err := w.pool.Exec(w.ctx, `UPDATE users SET is_active = false WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	f, secrets, err := w.svc.Create(w.ctx, w.admin, CreateInput{
		Name: "Harbor", Destination: DestinationInput{Type: DestinationTeam, ID: team.String()},
	})
	if err != nil {
		t.Fatal(err)
	}
	w.receive(secrets, "harbor-artifact-pushed.json")
	w.deliver()
	for _, u := range []uuid.UUID{w.member.UserID, w.chanAdmin.UserID} {
		if inbox := w.inbox(f.ID, u); inbox == uuid.Nil || w.botMessages(inbox) != 1 {
			t.Errorf("member %s: inbox %s", u, inbox)
		}
	}
	if w.inbox(f.ID, gone) != uuid.Nil {
		t.Error("a deactivated member gets nothing")
	}
}

func TestAPartlyDeliveredTeamEventPostsOnlyToTheRestOnRetry(t *testing.T) {
	w := newWorld(t)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID, w.chanAdmin.UserID)
	f, secrets, err := w.svc.Create(w.ctx, w.admin, CreateInput{
		Name: "Tekton", Destination: DestinationInput{Type: DestinationTeam, ID: team.String()},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Both conversations exist; posting into the second fails.
	first, _ := w.chat.OpenFeedInbox(w.ctx, w.org.ID, f.ID, w.member.UserID, f.Name)
	second, _ := w.chat.OpenFeedInbox(w.ctx, w.org.ID, f.ID, w.chanAdmin.UserID, f.Name)
	w.chat.failPosting(second)

	id := w.receive(secrets, "tekton-pipelinerun-successful.json")
	w.deliver()
	got := w.eventRow(id)
	if got.state != StatePending || got.attempts != 1 || got.lastError == "" {
		t.Fatalf("after half: %+v", got)
	}
	if w.botMessages(first) != 1 || w.botMessages(second) != 0 {
		t.Fatalf("half posted: %d %d", w.botMessages(first), w.botMessages(second))
	}

	w.chat.failPosting()
	w.makeDue()
	w.deliver()
	if got := w.eventRow(id); got.state != StateDelivered || got.attempts != 2 || got.lastError != "" {
		t.Fatalf("after the retry: %+v", got)
	}
	if w.botMessages(first) != 1 || w.botMessages(second) != 1 {
		t.Errorf("the other half only: %d %d", w.botMessages(first), w.botMessages(second))
	}
	if posts := w.chat.created(); len(posts) != 2 {
		t.Errorf("two messages made in all: %d", len(posts))
	}
}

func TestBackoffAndGivingUpAfterEightAttempts(t *testing.T) {
	w := newWorld(t)
	_, secrets := w.channelFeed(CreateInput{})
	w.chat.failPosting(w.channel)
	id := w.receive(secrets, "simple-deploy-done.json")

	waits := []time.Duration{10 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour}
	for attempt := 1; attempt <= 8; attempt++ {
		before := time.Now()
		w.deliver()
		got := w.eventRow(id)
		if got.attempts != attempt {
			t.Fatalf("attempt %d: attempts %d", attempt, got.attempts)
		}
		if attempt == 8 {
			if got.state != StateFailed || got.lastError == "" {
				t.Fatalf("gives up after 8: %+v", got)
			}
			break
		}
		if got.state != StatePending || got.lastError == "" {
			t.Fatalf("attempt %d: %+v", attempt, got)
		}
		wait := got.nextAttempt.Sub(before)
		if wait < waits[attempt-1]-5*time.Second || wait > waits[attempt-1]+5*time.Second {
			t.Errorf("attempt %d: next in %v, want %v", attempt, wait, waits[attempt-1])
		}
		// Not due yet: nothing happens.
		w.deliver()
		if w.eventRow(id).attempts != attempt {
			t.Fatalf("attempt %d was retried before it was due", attempt)
		}
		w.makeDue()
	}
}

func TestAnArchivedChannelFailsAtOnceWithItsReason(t *testing.T) {
	w := newWorld(t)
	_, secrets := w.channelFeed(CreateInput{})
	if _, err := w.pool.Exec(w.ctx, `UPDATE channels SET is_archived = true, deleted_at = NOW() WHERE id = $1`, w.channel); err != nil {
		t.Fatal(err)
	}
	id := w.receive(secrets, "simple-deploy-done.json")
	w.deliver()
	if got := w.eventRow(id); got.state != StateFailed || got.attempts != 1 || got.lastError != "the channel was archived" {
		t.Errorf("%+v", got)
	}
}

func TestAPersonWhoLeftAndADeletedTeamFailAtOnce(t *testing.T) {
	w := newWorld(t)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID)
	_, ps, _ := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "P", Destination: DestinationInput{Type: DestinationPerson, ID: w.member.UserID.String()}})
	_, ts, _ := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "T", Destination: DestinationInput{Type: DestinationTeam, ID: team.String()}})
	_, _ = w.pool.Exec(w.ctx, `UPDATE users SET is_active = false WHERE id = $1`, w.member.UserID)
	_, _ = w.pool.Exec(w.ctx, `UPDATE teams SET deleted_at = NOW() WHERE id = $1`, team)
	p := w.receive(ps, "simple-deploy-done.json")
	tm := w.receive(ts, "simple-deploy-done.json")
	w.deliver()
	if got := w.eventRow(p); got.state != StateFailed || got.lastError != "the person is no longer active" {
		t.Errorf("person: %+v", got)
	}
	if got := w.eventRow(tm); got.state != StateFailed || got.lastError != "the team was deleted" {
		t.Errorf("team: %+v", got)
	}
}

func TestATeamWithNoActiveMembersIsDeliveredWithNothingPosted(t *testing.T) {
	w := newWorld(t)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Empty", nil, nil)
	_, ts, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "T", Destination: DestinationInput{Type: DestinationTeam, ID: team.String()}})
	if err != nil {
		t.Fatal(err)
	}
	id := w.receive(ts, "simple-deploy-done.json")
	w.deliver()
	if got := w.eventRow(id); got.state != StateDelivered {
		t.Errorf("%+v", got)
	}
}

// countingChat counts the posts that made a message, over the real chat.
type countingChat struct {
	*chat.Service
	mu      sync.Mutex
	created map[uuid.UUID]int
}

func (c *countingChat) PostBotMessage(ctx context.Context, p chat.BotPost) (*chat.Message, bool, error) {
	m, created, err := c.Service.PostBotMessage(ctx, p)
	if created {
		c.mu.Lock()
		c.created[p.ID]++
		c.mu.Unlock()
	}
	return m, created, err
}

func (c *countingChat) PostBotMessageTx(ctx context.Context, tx pgx.Tx, p chat.BotPost) (*chat.Message, bool, func(), error) {
	m, created, announce, err := c.Service.PostBotMessageTx(ctx, tx, p)
	if err != nil || !created {
		return m, created, announce, err
	}
	return m, created, func() {
		c.mu.Lock()
		c.created[p.ID]++
		c.mu.Unlock()
		announce()
	}, nil
}

func TestTwoWorkersAtOnceNeverDeliverAnEventTwice(t *testing.T) {
	w := newWorld(t)
	_, secrets := w.channelFeed(CreateInput{Events: []string{EventAll}})
	const events = 45
	for i := 0; i < events; i++ {
		_, err := w.svc.Receive(w.ctx, secrets.Token, Incoming{
			Header: http.Header{"Idempotency-Key": {uuid.NewString()}}, Body: []byte(`{"event":"deploy.done"}`),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	shared := &countingChat{Service: w.chat.Service, created: map[uuid.UUID]int{}}
	workers := make([]*Service, 2)
	attempts := make([]int, 2)
	for i := range workers {
		s, err := NewService(w.pool, shared, Config{BaseURL: "https://teamup.example.com", Secret: testSecret})
		if err != nil {
			t.Fatal(err)
		}
		workers[i] = s
	}
	var wg sync.WaitGroup
	for i, s := range workers {
		wg.Add(1)
		go func(i int, s *Service) {
			defer wg.Done()
			for round := 0; round < 5; round++ {
				batch, err := s.claim(w.ctx)
				if err != nil {
					t.Error(err)
					return
				}
				attempts[i] += len(batch)
				for _, e := range batch {
					s.deliver(w.ctx, e)
				}
			}
		}(i, s)
	}
	wg.Wait()

	if attempts[0]+attempts[1] != events {
		t.Errorf("claimed %d + %d, want %d in all", attempts[0], attempts[1], events)
	}
	if w.botMessages(w.channel) != events {
		t.Errorf("messages: %d", w.botMessages(w.channel))
	}
	for id, n := range shared.created {
		if n != 1 {
			t.Errorf("%s made %d times", id, n)
		}
	}
	var undelivered int
	_ = w.pool.QueryRow(w.ctx, `SELECT count(*) FROM feed_events WHERE state <> 'delivered'`).Scan(&undelivered)
	if undelivered != 0 {
		t.Errorf("%d not delivered", undelivered)
	}
}

func TestTheSweepForgetsEventsAfterThirtyDays(t *testing.T) {
	w := newWorld(t)
	f, secrets := w.channelFeed(CreateInput{})
	old := w.receive(secrets, "simple-deploy-done.json")
	recent := w.receive(secrets, "simple-rollback-done.json")
	if _, err := w.pool.Exec(w.ctx, `UPDATE feed_events SET received_at = NOW() - interval '31 days' WHERE id = $1`, old); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.sweep(w.ctx); err != nil {
		t.Fatal(err)
	}
	var ids []uuid.UUID
	rows, _ := w.pool.Query(w.ctx, `SELECT id FROM feed_events WHERE feed_id = $1`, f.ID)
	for rows.Next() {
		var id uuid.UUID
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != 1 || ids[0] != recent {
		t.Errorf("left: %v", ids)
	}
	// The forgotten delivery id is new again.
	if again := w.receive(secrets, "simple-deploy-done.json"); again == old {
		t.Error("a forgotten delivery is queued again")
	}
}

func TestRunDeliversOnAKickAndStopsWithItsContext(t *testing.T) {
	w := newWorld(t)
	_, secrets := w.channelFeed(CreateInput{})
	ctx, cancel := context.WithCancel(w.ctx)
	done := make(chan struct{})
	go func() {
		w.svc.Run(ctx, time.Hour)
		close(done)
	}()
	w.receive(secrets, "simple-deploy-done.json") // Enqueue kicks
	deadline := time.Now().Add(10 * time.Second)
	for w.botMessages(w.channel) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("a kick did not wake the worker")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}
