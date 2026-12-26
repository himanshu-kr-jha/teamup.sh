package feeds

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// threadMessage is a bot message of a conversation as threads see it.
type threadMessage struct {
	id      uuid.UUID
	replyTo *uuid.UUID
	sender  string
	event   string
	change  *Change
	content string
}

// threadMessages are a conversation's bot messages, oldest first.
func (w *world) threadMessages(channel uuid.UUID) []threadMessage {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx, `
		SELECT id, reply_to, sender_name, card, content FROM messages
		WHERE channel_id = $1 AND kind = 'bot' AND deleted_at IS NULL
		ORDER BY created_at, id`, channel)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []threadMessage
	for rows.Next() {
		var m threadMessage
		var raw []byte
		if err := rows.Scan(&m.id, &m.replyTo, &m.sender, &raw, &m.content); err != nil {
			w.t.Fatal(err)
		}
		var c Card
		if err := json.Unmarshal(raw, &c); err != nil {
			w.t.Fatal(err)
		}
		m.event, m.change = c.Event, c.Change
		out = append(out, m)
	}
	return out
}

// roots are a conversation's top-level bot messages.
func roots(msgs []threadMessage) []threadMessage {
	var out []threadMessage
	for _, m := range msgs {
		if m.replyTo == nil {
			out = append(out, m)
		}
	}
	return out
}

// repliesTo are the messages of root's thread.
func repliesTo(msgs []threadMessage, root uuid.UUID) []threadMessage {
	var out []threadMessage
	for _, m := range msgs {
		if m.replyTo != nil && *m.replyTo == root {
			out = append(out, m)
		}
	}
	return out
}

// webhookFeed is a webhook feed of a name into a channel, taking every event.
func (w *world) webhookFeed(name string, channel uuid.UUID) *Feed {
	w.t.Helper()
	f, _ := w.channelFeed(CreateInput{Name: name, Events: []string{EventAll},
		Destination: DestinationInput{Type: DestinationChannel, ID: channel.String()}})
	return f
}

// send queues a card for a feed and delivers everything due.
func (w *world) send(f *Feed, c Card) uuid.UUID {
	w.t.Helper()
	id := w.queue(f, c)
	w.deliver()
	return id
}

func (w *world) queue(f *Feed, c Card) uuid.UUID {
	w.t.Helper()
	if c.OccurredAt.IsZero() {
		c.OccurredAt = time.Now()
	}
	Normalise(&c)
	r, err := w.svc.Enqueue(w.ctx, f, c, "test:"+uuid.NewString(), false)
	if err != nil {
		w.t.Fatal(err)
	}
	return r.ID
}

// badge is the stage on a conversation's only root, or "" when it has none.
func (w *world) badge(channel uuid.UUID) string {
	w.t.Helper()
	rs := roots(w.threadMessages(channel))
	if len(rs) != 1 {
		w.t.Fatalf("roots: want 1, got %d", len(rs))
	}
	if rs[0].change == nil {
		return ""
	}
	return rs[0].change.Stage + "/" + rs[0].change.Status
}

var pr12 = func() *Code { return &Code{Provider: "gitlab", Repository: "acme/billing-api", Number: 12} }

func TestAChangesEventsAreOneThreadWhoseBadgeFollowsTheChange(t *testing.T) {
	w := newWorld(t)
	gitlab := w.webhookFeed("GitLab", w.channel)
	tekton := w.webhookFeed("Tekton", w.channel)
	harbor := w.webhookFeed("Harbor", w.channel)
	deploys := w.webhookFeed("Deploys", w.channel)

	w.send(gitlab, Card{Event: "pull.opened", Title: "!12 Faster invoices", Project: "billing-api", Commit: headSHA, Code: pr12()})
	if got := w.badge(w.channel); got != "" {
		t.Fatalf("a root alone keeps its own badge: %q", got)
	}

	ci := &Pipeline{Name: "GitLab CI"}
	steps := []struct {
		feed  *Feed
		card  Card
		badge string
	}{
		{gitlab, Card{Event: "build.started", Commit: headSHA, Pipeline: ci, Code: pr12()}, "pending/pending"},
		{gitlab, Card{Event: "build.done", Commit: headSHA, Pipeline: ci, Code: pr12()}, "built/success"},
		{gitlab, Card{Event: "pull.approved", Commit: headSHA, Code: pr12()}, "built/success"},
		{gitlab, Card{Event: "pull.merged", Commit: mergeSHA, Code: &Code{Provider: "gitlab", Repository: "acme/billing-api",
			Number: 12, MergeCommit: mergeSHA}}, "merged/success"},
		// Tekton builds the merge commit: no pull request in sight, its commit joins it.
		{tekton, Card{Event: "build.failed", Project: "billing-api", Commit: mergeSHA,
			Pipeline: &Pipeline{Name: "build-and-push"}}, "failed/failure"},
		{tekton, Card{Event: "build.done", Project: "billing-api", Commit: mergeSHA, Version: "1.4.2",
			Pipeline: &Pipeline{Name: "build-and-push"}}, "built/success"},
		// The image of that version, and its scan.
		{harbor, Card{Event: "image.pushed", Project: "billing-api", Version: "1.4.2",
			Image: &Image{Repository: "acme/billing-api", Tag: "1.4.2"}}, "built/success"},
		{harbor, Card{Event: "scan.done", Status: "warning", Project: "billing-api", Version: "1.4.2",
			Image: &Image{Repository: "acme/billing-api", Tag: "1.4.2"}}, "scanned/warning"},
		// The deploy of that version, and its rollback.
		{deploys, Card{Event: "deploy.done", Project: "billing-api", Version: "v1.4.2", Previous: "1.4.1",
			Environment: "production"}, "deployed/success"},
		{deploys, Card{Event: "rollback.done", Project: "billing-api", Version: "1.4.1", Previous: "1.4.2",
			Environment: "production"}, "rolled_back/success"},
	}
	for i, s := range steps {
		w.send(s.feed, s.card)
		if got := w.badge(w.channel); got != s.badge {
			t.Fatalf("after %d, %s: badge %q, want %q", i, s.card.Event, got, s.badge)
		}
	}

	msgs := w.threadMessages(w.channel)
	rs := roots(msgs)
	replies := repliesTo(msgs, rs[0].id)
	if len(rs) != 1 || len(replies) != len(steps) || len(msgs) != len(steps)+1 {
		t.Fatalf("one thread: roots %d, replies %d, messages %d", len(rs), len(replies), len(msgs))
	}
	root := rs[0]
	if root.event != "pull.opened" || root.sender != "GitLab" || root.content != "billing-api: !12 Faster invoices" {
		t.Errorf("the root is the first event, and keeps its words: %+v", root)
	}
	if root.change.Event != "rollback.done" || root.change.Title != "Rolled back to 1.4.1 in production" {
		t.Errorf("the badge names what decided it: %+v", root.change)
	}
	if replies[4].sender != "Tekton" || replies[6].sender != "Harbor" || replies[8].sender != "Deploys" {
		t.Errorf("every feed into the channel shares its threads: %+v", replies)
	}

	// The failed build and the rollback alerted from inside the thread, with
	// a link that opens it there.
	n := w.notifier.notices()
	if len(n) != 2 {
		t.Fatalf("alerts: %+v", n)
	}
	for i, reply := range []threadMessage{replies[4], replies[9]} {
		if n[i].data["threadId"] != root.id.String() ||
			n[i].data["url"] != "/chat/"+w.channel.String()+"?message="+reply.id.String() {
			t.Errorf("alert %d: %v", i, n[i].data)
		}
	}
	if !strings.HasSuffix(n[0].title, "billing-api: build-and-push failed") {
		t.Errorf("alert title: %q", n[0].title)
	}
}

func TestEventsWithNothingInCommonAreThreadsOfTheirOwn(t *testing.T) {
	w := newWorld(t)
	f := w.webhookFeed("Deploys", w.channel)
	w.send(f, Card{Event: "deploy.done", Project: "billing-api", Version: "1.4.2"})
	w.send(f, Card{Event: "deploy.done", Project: "billing-api", Version: "1.4.3"})
	w.send(f, Card{Event: "deploy.done", Project: "payments", Version: "1.4.2"})
	w.send(f, Card{Event: "build.done"})
	w.send(f, Card{Event: "build.done"})
	if msgs := w.threadMessages(w.channel); len(roots(msgs)) != 5 {
		t.Errorf("five roots: %+v", msgs)
	}
	// The test button's events never thread.
	test := Card{Event: EventTest, Commit: headSHA}
	Normalise(&test)
	for range 2 {
		if _, err := w.svc.Enqueue(w.ctx, f, test, "test:"+uuid.NewString(), true); err != nil {
			t.Fatal(err)
		}
	}
	w.deliver()
	if msgs := w.threadMessages(w.channel); len(roots(msgs)) != 7 {
		t.Errorf("seven roots: %d", len(roots(msgs)))
	}
}

func TestAShortCommitJoinsTheFullOne(t *testing.T) {
	w := newWorld(t)
	tekton := w.webhookFeed("Tekton", w.channel)
	harbor := w.webhookFeed("Harbor", w.channel)
	w.send(tekton, Card{Event: "build.done", Project: "billing-api", Commit: headSHA})
	w.send(harbor, Card{Event: "image.pushed", Project: "billing-api", Version: headSHA[:7],
		Image: &Image{Repository: "acme/billing-api", Tag: headSHA[:7]}})
	// And the other way: a deploy script that knows only the short one, first.
	w.send(tekton, Card{Event: "deploy.started", Project: "payments", Commit: mergeSHA[:8]})
	w.send(tekton, Card{Event: "build.done", Project: "payments", Commit: mergeSHA})
	msgs := w.threadMessages(w.channel)
	rs := roots(msgs)
	if len(rs) != 2 || len(repliesTo(msgs, rs[0].id)) != 1 || len(repliesTo(msgs, rs[1].id)) != 1 {
		t.Errorf("two threads of two: %+v", msgs)
	}
}

func TestEachConversationHasItsOwnThread(t *testing.T) {
	w := newWorld(t)
	other := testsupport.SeedChannel(t, w.pool, w.org, "ops-"+uuid.NewString()[:6], w.org.OwnerID)
	team := testsupport.SeedTeam(t, w.pool, w.org, "Platform", nil, nil, w.member.UserID, w.chanAdmin.UserID)
	here := w.webhookFeed("Tekton", w.channel)
	there := w.webhookFeed("Tekton", other)
	people, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Builds", Events: []string{EventAll},
		Destination: DestinationInput{Type: DestinationTeam, ID: team.String()}})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []*Feed{here, there, people} {
		w.send(f, Card{Event: "build.started", Commit: headSHA})
		w.send(f, Card{Event: "build.done", Commit: headSHA})
	}
	conversations := []uuid.UUID{w.channel, other, w.inbox(people.ID, w.member.UserID), w.inbox(people.ID, w.chanAdmin.UserID)}
	for _, c := range conversations {
		msgs := w.threadMessages(c)
		rs := roots(msgs)
		if len(rs) != 1 || len(repliesTo(msgs, rs[0].id)) != 1 || w.badge(c) != "built/success" {
			t.Errorf("conversation %s: %+v", c, msgs)
		}
	}
}

func TestAChangeStaysOpenFourteenDaysAfterItsLastEvent(t *testing.T) {
	w := newWorld(t)
	f := w.webhookFeed("Deploys", w.channel)
	deploy := func(event string) {
		w.send(f, Card{Event: event, Project: "billing-api", Version: "1.4.2", Environment: "production"})
	}
	age := func(days int) {
		if _, err := w.pool.Exec(w.ctx, `UPDATE feed_threads SET last_event_at = NOW() - make_interval(days => $2)
			WHERE channel_id = $1`, w.channel, days); err != nil {
			t.Fatal(err)
		}
	}
	deploy("deploy.booked")
	age(13)
	deploy("deploy.started") // 13 days on: still the same change, and the 14 days start again
	age(13)
	deploy("deploy.done")
	if rs := roots(w.threadMessages(w.channel)); len(rs) != 1 {
		t.Fatalf("one thread: %d", len(rs))
	}
	age(15)
	deploy("deploy.failed")
	msgs := w.threadMessages(w.channel)
	rs := roots(msgs)
	if len(rs) != 2 || rs[1].event != "deploy.failed" || len(repliesTo(msgs, rs[0].id)) != 2 {
		t.Errorf("15 days on, a new thread: %+v", msgs)
	}

	// The hourly sweep forgets threads as old as the events it forgets.
	if _, err := w.pool.Exec(w.ctx, `UPDATE feed_threads SET last_event_at = NOW() - interval '31 days'
		WHERE root_message_id = $1`, rs[0].id); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.sweep(w.ctx); err != nil {
		t.Fatal(err)
	}
	var threads int
	_ = w.pool.QueryRow(w.ctx, `SELECT count(*) FROM feed_threads WHERE channel_id = $1`, w.channel).Scan(&threads)
	if threads != 1 {
		t.Errorf("threads after the sweep: %d", threads)
	}
}

func TestDeletingTheRootStartsANewThread(t *testing.T) {
	w := newWorld(t)
	f := w.webhookFeed("Tekton", w.channel)
	w.send(f, Card{Event: "build.started", Commit: headSHA})
	w.send(f, Card{Event: "build.failed", Commit: headSHA})
	first := roots(w.threadMessages(w.channel))[0]
	if err := w.chat.DeleteMessageAs(w.ctx, first.id, w.admin.UserID, true); err != nil {
		t.Fatal(err)
	}
	w.send(f, Card{Event: "build.started", Commit: headSHA})
	w.send(f, Card{Event: "build.done", Commit: headSHA})

	msgs := w.threadMessages(w.channel)
	rs := roots(msgs)
	if len(rs) != 1 || rs[0].id == first.id || rs[0].event != "build.started" {
		t.Fatalf("a new root: %+v", msgs)
	}
	if got := repliesTo(msgs, rs[0].id); len(got) != 1 || got[0].event != "build.done" {
		t.Errorf("the next event joins the new thread: %+v", got)
	}
	if got := repliesTo(msgs, first.id); len(got) != 1 {
		t.Errorf("the old reply stays under the old root: %+v", got)
	}
	if w.badge(w.channel) != "built/success" {
		t.Errorf("badge: %q", w.badge(w.channel))
	}
}

func TestAReplyWhoseBadgeCouldNotMoveIsRetriedWhole(t *testing.T) {
	w := newWorld(t)
	f := w.webhookFeed("Tekton", w.channel)
	w.send(f, Card{Event: "build.started", Commit: headSHA})

	w.chat.mu.Lock()
	w.chat.failCards = true
	w.chat.mu.Unlock()
	id := w.send(f, Card{Event: "build.done", Commit: headSHA})
	if got := w.eventRow(id); got.state != StatePending || got.lastError == "" {
		t.Fatalf("the event is retried: %+v", got)
	}
	if len(w.threadMessages(w.channel)) != 1 {
		t.Fatal("the reply is posted with the badge it moves, or not at all")
	}

	w.chat.mu.Lock()
	w.chat.failCards = false
	w.chat.mu.Unlock()
	w.makeDue()
	w.deliver()
	if got := w.eventRow(id); got.state != StateDelivered {
		t.Fatalf("delivered on the retry: %+v", got)
	}
	msgs := w.threadMessages(w.channel)
	if len(msgs) != 2 || len(repliesTo(msgs, msgs[0].id)) != 1 || w.badge(w.channel) != "built/success" {
		t.Errorf("one reply, and the badge moved: %+v", msgs)
	}
	var keys int
	_ = w.pool.QueryRow(w.ctx, `SELECT count(*) FROM feed_thread_keys WHERE channel_id = $1`, w.channel).Scan(&keys)
	if keys != 1 {
		t.Errorf("keys: %d", keys)
	}
}

func TestARootThatFailedToPostLeavesTheChangeToTheNextEvent(t *testing.T) {
	w := newWorld(t)
	f := w.webhookFeed("Tekton", w.channel)
	w.chat.failPosting(w.channel)
	first := w.send(f, Card{Event: "build.started", Commit: headSHA})
	w.chat.failPosting()
	w.send(f, Card{Event: "build.done", Commit: headSHA, OccurredAt: time.Now().Add(time.Minute)})
	w.makeDue()
	w.deliver()
	if got := w.eventRow(first); got.state != StateDelivered {
		t.Fatalf("the first event, retried: %+v", got)
	}
	msgs := w.threadMessages(w.channel)
	rs := roots(msgs)
	if len(rs) != 1 || rs[0].event != "build.done" || len(repliesTo(msgs, rs[0].id)) != 1 {
		t.Fatalf("one thread, rooted at the event that got there first: %+v", msgs)
	}
	// It happened first, so it does not move the badge back.
	if w.badge(w.channel) != "built/success" {
		t.Errorf("badge: %q", w.badge(w.channel))
	}
}

// Two events of one change at once must not make two roots: twenty of them,
// delivered by four workers together, make one thread.
func TestEventsOfOneChangeDeliveredAtOnceMakeOneThread(t *testing.T) {
	w := newWorld(t)
	tekton := w.webhookFeed("Tekton", w.channel)
	harbor := w.webhookFeed("Harbor", w.channel)
	start := time.Now()
	for i := range 20 {
		f, c := tekton, Card{Event: "build.started", Commit: headSHA, Pipeline: &Pipeline{Name: "p" + string(rune('a'+i))}}
		if i%2 == 1 {
			f, c = harbor, Card{Event: "image.pushed", Project: "billing-api", Version: headSHA[:9],
				Image: &Image{Repository: "acme/billing-api", Tag: headSHA[:9]}}
		}
		c.OccurredAt = start.Add(time.Duration(i) * time.Second)
		w.queue(f, c)
	}
	claimed, err := w.svc.claim(w.ctx)
	if err != nil || len(claimed) != 20 {
		t.Fatalf("claimed %d: %v", len(claimed), err)
	}
	var wg sync.WaitGroup
	for worker := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := worker; i < len(claimed); i += 4 {
				w.svc.deliver(w.ctx, claimed[i])
			}
		}()
	}
	wg.Wait()

	msgs := w.threadMessages(w.channel)
	rs := roots(msgs)
	if len(msgs) != 20 || len(rs) != 1 || len(repliesTo(msgs, rs[0].id)) != 19 {
		t.Fatalf("messages %d, roots %d", len(msgs), len(rs))
	}
	var threads, delivered int
	_ = w.pool.QueryRow(w.ctx, `SELECT count(*) FROM feed_threads WHERE channel_id = $1`, w.channel).Scan(&threads)
	_ = w.pool.QueryRow(w.ctx, `SELECT count(*) FROM feed_events WHERE state = 'delivered' AND feed_id = ANY($1)`,
		[]uuid.UUID{tekton.ID, harbor.ID}).Scan(&delivered)
	if threads != 1 || delivered != 20 {
		t.Errorf("threads %d, delivered %d", threads, delivered)
	}
	// Whatever order they were placed in, the badge is the latest event's.
	if got := w.badge(w.channel); got != "built/success" {
		t.Errorf("badge: %q", got)
	}
}

// failThreadsIn makes recording a new thread of the conversation fail, as a
// database that went away between posting the root and recording its thread
// would; the returned func lets it work again.
func (w *world) failThreadsIn(channel uuid.UUID) func() {
	w.t.Helper()
	name := "test_fail_threads_" + strings.ReplaceAll(channel.String(), "-", "")
	if _, err := w.pool.Exec(w.ctx, `
		CREATE FUNCTION `+name+`() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.channel_id = '`+channel.String()+`' THEN RAISE EXCEPTION 'the database went away'; END IF;
			RETURN NEW;
		END $$;
		CREATE TRIGGER `+name+` BEFORE INSERT ON feed_threads FOR EACH ROW EXECUTE FUNCTION `+name+`();
	`); err != nil {
		w.t.Fatal(err)
	}
	stop := func() {
		_, _ = w.pool.Exec(w.ctx, `DROP TRIGGER IF EXISTS `+name+` ON feed_threads; DROP FUNCTION IF EXISTS `+name+`();`)
	}
	w.t.Cleanup(stop)
	return stop
}

// A root that was posted but whose thread could not be recorded would leave
// the change's next event to start a second thread. The root is posted with
// its thread or not at all.
func TestARootWhoseThreadCouldNotBeRecordedIsNotPosted(t *testing.T) {
	w := newWorld(t)
	f := w.webhookFeed("Tekton", w.channel)
	works := w.failThreadsIn(w.channel)
	first := w.send(f, Card{Event: "build.started", Commit: headSHA})
	if got := w.eventRow(first); got.state != StatePending || got.lastError == "" {
		t.Fatalf("the event is retried: %+v", got)
	}
	if msgs := w.threadMessages(w.channel); len(msgs) != 0 {
		t.Fatalf("nothing is posted without its thread: %+v", msgs)
	}

	works()
	w.send(f, Card{Event: "build.done", Commit: headSHA, OccurredAt: time.Now().Add(time.Minute)})
	w.makeDue()
	w.deliver()
	if got := w.eventRow(first); got.state != StateDelivered {
		t.Fatalf("the first event, retried: %+v", got)
	}
	msgs := w.threadMessages(w.channel)
	if rs := roots(msgs); len(msgs) != 2 || len(rs) != 1 || len(repliesTo(msgs, rs[0].id)) != 1 {
		t.Fatalf("one change, one thread: %+v", msgs)
	}
}
