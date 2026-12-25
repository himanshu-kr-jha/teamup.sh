package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// botNotifier records every way chat can reach somebody.
type botNotifier struct {
	mu      sync.Mutex
	one     []string // kinds of Notify
	many    []botNotice
	pushes  int
	pushedT []uuid.UUID
}

type botNotice struct {
	kind, title, body string
	recipients        []uuid.UUID
	data              map[string]any
}

func (b *botNotifier) Notify(_ context.Context, _, _ uuid.UUID, kind, _, _ string, _ map[string]any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.one = append(b.one, kind)
	return nil
}

func (b *botNotifier) NotifyMany(_ context.Context, _ uuid.UUID, ids []uuid.UUID, kind, title, body string, data map[string]any) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.many = append(b.many, botNotice{kind, title, body, append([]uuid.UUID(nil), ids...), data})
	return nil
}

func (b *botNotifier) PushToUsers(_ context.Context, ids []uuid.UUID, _ protocol.Push) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pushes++
	b.pushedT = append(b.pushedT, ids...)
}

func (b *botNotifier) snapshot() ([]string, []botNotice, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.one...), append([]botNotice(nil), b.many...), b.pushes
}

// botWorld is an organization with a channel, the feed that posts into it,
// and a chat service whose broadcasts and notifications are recorded.
type botWorld struct {
	svc      *Service
	pool     *pgxpool.Pool
	org      *testsupport.Org
	member   uuid.UUID
	quiet    uuid.UUID
	channel  uuid.UUID
	feed     uuid.UUID
	frames   *channelFrames
	notifier *botNotifier
}

func newBotWorld(t *testing.T) *botWorld {
	t.Helper()
	svc, pool := newService(t)
	svc.SetLogger(zerolog.Nop())
	w := &botWorld{svc: svc, pool: pool, frames: &channelFrames{}, notifier: &botNotifier{}}
	svc.SetBroadcaster(w.frames)
	svc.SetNotifier(w.notifier)
	w.org = testsupport.SeedOrg(t, pool)
	w.member = testsupport.SeedUser(t, pool, w.org, "asha@example.test", "member")
	w.quiet = testsupport.SeedUser(t, pool, w.org, "quiet@example.test", "member")
	w.channel = testsupport.SeedChannel(t, pool, w.org, "devteam", w.org.OwnerID, w.member, w.quiet)
	if _, err := pool.Exec(context.Background(),
		`UPDATE channel_members SET notify_level = 'none' WHERE channel_id = $1 AND user_id = $2`, w.channel, w.quiet); err != nil {
		t.Fatal(err)
	}
	w.feed = seedFeed(t, pool, w.org, w.channel, "Tekton")
	return w
}

// seedFeed writes a feed row the way internal/feeds would, so bot messages
// and feed conversations have a feed to name.
func seedFeed(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, channelID uuid.UUID, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(), `
		WITH f AS (INSERT INTO feeds (org_id, name, destination_type, channel_id, token_hash)
		           VALUES ($1, $2, 'channel', $3, $4) RETURNING id, org_id)
		INSERT INTO feed_destinations (org_id, feed_id, type, channel_id) SELECT org_id, id, 'channel', $3 FROM f
		RETURNING feed_id
	`, org.ID, name, channelID, []byte(uuid.NewString())).Scan(&id); err != nil {
		t.Fatalf("seed feed: %v", err)
	}
	return id
}

var buildFailedCard = json.RawMessage(`{"v":1,"kind":"build","source":"tekton","event":"build.failed","status":"failure","alert":true,"title":"build-and-push failed"}`)

func (w *botWorld) post(t *testing.T, p BotPost) (*Message, bool) {
	t.Helper()
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	if p.ChannelID == uuid.Nil {
		p.ChannelID = w.channel
	}
	if p.FeedID == uuid.Nil {
		p.FeedID = w.feed
	}
	if p.SenderName == "" {
		p.SenderName = "Tekton"
	}
	if p.Content == "" {
		p.Content = "billing-api: build-and-push failed"
	}
	if p.Card == nil {
		p.Card = buildFailedCard
	}
	msg, created, err := w.svc.PostBotMessage(context.Background(), p)
	if err != nil {
		t.Fatalf("post bot message: %v", err)
	}
	return msg, created
}

func TestABotMessageIsStoredWithNoAuthorItsSenderAndItsCard(t *testing.T) {
	w := newBotWorld(t)
	msg, created := w.post(t, BotPost{})
	if !created {
		t.Fatal("a new id is a new message")
	}
	if msg.UserID != uuid.Nil || msg.UserName != "Tekton" || msg.Kind != "bot" {
		t.Errorf("returned: user %v name %q kind %q", msg.UserID, msg.UserName, msg.Kind)
	}
	if msg.Bot == nil || msg.Bot.Name != "Tekton" || msg.Bot.FeedID == nil || *msg.Bot.FeedID != w.feed {
		t.Errorf("returned bot sender: %+v", msg.Bot)
	}

	var author *uuid.UUID
	var kind, sender string
	var feed uuid.UUID
	var card []byte
	if err := w.pool.QueryRow(context.Background(),
		`SELECT user_id, kind, sender_name, feed_id, card FROM messages WHERE id = $1`, msg.ID).
		Scan(&author, &kind, &sender, &feed, &card); err != nil {
		t.Fatal(err)
	}
	if author != nil || kind != "bot" || sender != "Tekton" || feed != w.feed {
		t.Errorf("stored: author %v kind %q sender %q feed %v", author, kind, sender, feed)
	}
	var stored, want map[string]any
	_ = json.Unmarshal(card, &stored)
	_ = json.Unmarshal(buildFailedCard, &want)
	if stored["title"] != want["title"] || stored["status"] != "failure" {
		t.Errorf("stored card: %s", card)
	}
}

func TestPostingTheSameBotMessageTwiceWritesAndBroadcastsOnce(t *testing.T) {
	w := newBotWorld(t)
	id := uuid.New()
	alert := &BotAlert{Title: "build-and-push failed", Body: "step build failed"}
	if _, created := w.post(t, BotPost{ID: id, Alert: alert}); !created {
		t.Fatal("first post: want created")
	}
	again, created := w.post(t, BotPost{ID: id, Alert: alert})
	if created {
		t.Fatal("second post with the same id: want not created")
	}
	if again == nil || again.ID != id || again.Kind != "bot" {
		t.Errorf("a repeat reports the message already there: %+v", again)
	}
	var n int
	if err := w.pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM messages WHERE id = $1`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows: %d %v", n, err)
	}
	frames := w.frames.frames()
	if len(frames) != 1 {
		t.Fatalf("broadcasts: want 1, got %d", len(frames))
	}
	if frames[0].channel != w.channel.String() || frames[0].exclude != "" || frames[0].msg.Type != protocol.TypeChatMessage {
		t.Errorf("broadcast: %+v", frames[0])
	}
	var payload protocol.ChatMessagePayload
	if err := json.Unmarshal(frames[0].msg.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	m := payload.Message
	if m.Kind != "bot" || m.UserID != uuid.Nil.String() || m.UserName != "Tekton" ||
		m.Bot == nil || m.Bot.Name != "Tekton" || m.Bot.FeedID == nil || *m.Bot.FeedID != w.feed.String() || len(m.Card) == 0 {
		t.Errorf("the live frame renders as a reload does: %+v", m)
	}
	_, many, _ := w.notifier.snapshot()
	if len(many) != 1 {
		t.Errorf("alerts: want 1, got %d", len(many))
	}
}

func TestAnAlertNotifiesTheChannelExceptWhoTurnedItOff(t *testing.T) {
	w := newBotWorld(t)
	msg, _ := w.post(t, BotPost{Alert: &BotAlert{Title: "billing-api: build-and-push failed", Body: "step build failed"}})
	one, many, pushes := w.notifier.snapshot()
	if len(one) != 0 || pushes != 0 {
		t.Errorf("only the alert: notify %v, pushes %d", one, pushes)
	}
	if len(many) != 1 {
		t.Fatalf("alerts: %d", len(many))
	}
	got := many[0]
	if got.kind != "feed.alert" || got.title != "#devteam: billing-api: build-and-push failed" || got.body != "step build failed" {
		t.Errorf("alert: %+v", got)
	}
	want := map[uuid.UUID]bool{w.org.OwnerID: true, w.member: true}
	if len(got.recipients) != 2 || !want[got.recipients[0]] || !want[got.recipients[1]] {
		t.Errorf("recipients: %v, want the owner and the member, not the one who turned it off", got.recipients)
	}
	if got.data["kind"] != "feed.alert" || got.data["channelId"] != w.channel.String() ||
		got.data["messageId"] != msg.ID.String() || got.data["url"] != "/chat/"+w.channel.String() {
		t.Errorf("data: %v", got.data)
	}
}

func TestABotMessageWithoutAnAlertNotifiesAndPushesNothing(t *testing.T) {
	w := newBotWorld(t)
	w.post(t, BotPost{Content: "billing-api: Build passed"})
	time.Sleep(50 * time.Millisecond) // anything sent off the request path would have gone by now
	one, many, pushes := w.notifier.snapshot()
	if len(one)+len(many)+pushes != 0 {
		t.Errorf("notify %v, many %v, pushes %d", one, many, pushes)
	}
}

func TestMentionsInABotMessageAndAnAnnouncementChannelNotifyNobody(t *testing.T) {
	w := newBotWorld(t)
	name := "news"
	ann, err := w.svc.CreateChannel(context.Background(), w.org.ID, w.org.OwnerID, &name, "announcement", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.post(t, BotPost{Content: "deployed by @asha, cc @owner"})
	w.post(t, BotPost{ChannelID: ann.ID, Content: "@asha a feed in an announcement channel"})
	time.Sleep(50 * time.Millisecond)
	one, many, pushes := w.notifier.snapshot()
	if len(one)+len(many)+pushes != 0 {
		t.Errorf("notify %v, many %v, pushes %d", one, many, pushes)
	}
}

func TestBotMessagesReadBackEverywhereWithTheirSenderAndCard(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()
	msg, _ := w.post(t, BotPost{Content: "billing-api: build-and-push failed\nTasks Completed: 3"})
	reply, err := w.svc.SendMessage(ctx, w.org.ID, w.channel, w.member, "looking at it", &msg.ID, nil, false)
	if err != nil {
		t.Fatalf("a person replies in the thread of a bot message: %v", err)
	}
	if err := w.svc.AddReaction(ctx, msg.ID, w.member, "👀"); err != nil {
		t.Fatalf("a reaction on a bot message: %v", err)
	}

	check := func(where string, got Message) {
		t.Helper()
		if got.ID != msg.ID {
			t.Errorf("%s: not the bot message: %v", where, got.ID)
			return
		}
		if got.Kind != "bot" || got.UserID != uuid.Nil || got.UserName != "Tekton" ||
			got.Bot == nil || got.Bot.Name != "Tekton" || got.Bot.FeedID == nil || *got.Bot.FeedID != w.feed ||
			len(got.Card) == 0 {
			t.Errorf("%s: %+v", where, got)
		}
		var card map[string]any
		if err := json.Unmarshal(got.Card, &card); err != nil || card["event"] != "build.failed" {
			t.Errorf("%s: card %s", where, got.Card)
		}
	}

	page, err := w.svc.GetMessages(ctx, w.channel, 50, nil, nil)
	if err != nil || len(page) != 1 {
		t.Fatalf("timeline: %v %v", page, err)
	}
	check("timeline", page[0])
	if page[0].ReplyCount != 1 || len(page[0].Reactions["👀"]) != 1 {
		t.Errorf("thread and reactions on a bot message: %d %v", page[0].ReplyCount, page[0].Reactions)
	}

	thread, err := w.svc.GetThread(ctx, w.org.ID, reply.ID)
	if err != nil {
		t.Fatal(err)
	}
	check("thread", thread.Root)
	if len(thread.Replies) != 1 || thread.Replies[0].UserID != w.member {
		t.Errorf("thread replies: %+v", thread.Replies)
	}

	day, _, err := w.svc.GetMessagesForDay(ctx, w.channel, nil, nil, time.UTC)
	if err != nil || len(day) != 1 {
		t.Fatalf("day: %v %v", day, err)
	}
	check("history day", day[0])
	around, err := w.svc.GetMessagesAround(ctx, w.channel, msg.ID, time.UTC)
	if err != nil || len(around.Messages) != 1 {
		t.Fatalf("around: %v %v", around, err)
	}
	check("history around", around.Messages[0])
	after, err := w.svc.GetMessagesAfter(ctx, w.channel, msg.CreatedAt.Add(-time.Hour), uuid.Nil, time.UTC)
	if err != nil || len(after.Messages) != 1 {
		t.Fatalf("after: %v %v", after, err)
	}
	check("history after", after.Messages[0])

	results, err := w.svc.SearchMessages(ctx, w.org.ID, w.member, SearchQuery{Text: "build-and-push"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ID != msg.ID || results[0].UserID != uuid.Nil || results[0].UserName != "Tekton" {
		t.Errorf("search: %+v", results)
	}
}

func TestBotMessagesCountAsUnreadAndAsRead(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()
	msg, _ := w.post(t, BotPost{})

	channels, err := w.svc.ListChannels(ctx, w.org.ID, w.member)
	if err != nil {
		t.Fatal(err)
	}
	unread := -1
	for _, c := range channels {
		if c.ID == w.channel {
			unread = c.UnreadCount
		}
	}
	if unread != 1 {
		t.Errorf("a bot message is unread: %d", unread)
	}

	if err := w.svc.MarkRead(ctx, w.channel, w.member, msg.ID); err != nil {
		t.Fatal(err)
	}
	page, err := w.svc.GetMessages(ctx, w.channel, 50, nil, nil)
	if err != nil || len(page) != 1 {
		t.Fatal(err)
	}
	if page[0].ReadCount != 1 {
		t.Errorf("read count of a bot message read by one: %d", page[0].ReadCount)
	}
	readers, err := w.svc.ReadBy(ctx, w.org.ID, msg.ID)
	if err != nil || len(readers) != 1 || readers[0].UserID != w.member {
		t.Errorf("who has read a bot message: %v %v", readers, err)
	}

	// A bot reply in a thread counts its readers as a person's reply does.
	root, err := w.svc.SendMessage(ctx, w.org.ID, w.channel, w.member, "release thread", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	botReply, _ := w.post(t, BotPost{ReplyTo: &root.ID})
	if err := w.svc.MarkThreadRead(ctx, w.org.ID, w.member, botReply.ID); err != nil {
		t.Fatal(err)
	}
	thread, err := w.svc.GetThread(ctx, w.org.ID, root.ID)
	if err != nil || len(thread.Replies) != 1 {
		t.Fatalf("thread: %v %v", thread, err)
	}
	if thread.Replies[0].ReadCount != 1 {
		t.Errorf("read count of a bot reply read by one: %d", thread.Replies[0].ReadCount)
	}
}

func TestABotMessageCannotBeEditedAndChannelAdminsMayDeleteItAnyTime(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()
	msg, _ := w.post(t, BotPost{})
	if _, err := w.pool.Exec(ctx, `UPDATE messages SET created_at = NOW() - interval '1 hour' WHERE id = $1`, msg.ID); err != nil {
		t.Fatal(err)
	}

	for _, who := range []uuid.UUID{w.org.OwnerID, w.member} {
		err := w.svc.EditMessage(ctx, msg.ID, who, "changed")
		if apperrors.HTTPStatus(err) != http.StatusForbidden || apperrors.GetMessage(err) != "a feed's message cannot be edited" {
			t.Errorf("edit by %v: %v", who, err)
		}
	}

	if err := w.svc.DeleteMessage(ctx, msg.ID, w.member); apperrors.HTTPStatus(err) != http.StatusForbidden {
		t.Errorf("a plain member may not delete it: %v", err)
	}
	// The seeded channel's creator is not stored as its owner; make them one.
	if _, err := w.pool.Exec(ctx,
		`UPDATE channel_members SET role = 'admin' WHERE channel_id = $1 AND user_id = $2`, w.channel, w.org.OwnerID); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.DeleteMessage(ctx, msg.ID, w.org.OwnerID); err != nil {
		t.Fatalf("a channel admin deletes a bot message an hour later: %v", err)
	}

	// An organization admin who is not in the channel may too.
	other, _ := w.post(t, BotPost{})
	outsider := testsupport.SeedUser(t, w.pool, w.org, "admin2@example.test", "admin")
	if err := w.svc.DeleteMessageAs(ctx, other.ID, outsider, false); apperrors.HTTPStatus(err) != http.StatusForbidden {
		t.Errorf("not an admin of anything: %v", err)
	}
	if err := w.svc.DeleteMessageAs(ctx, other.ID, outsider, true); err != nil {
		t.Errorf("an organization admin deletes a bot message: %v", err)
	}

	// People's own messages keep their window.
	mine, err := w.svc.SendMessage(ctx, w.org.ID, w.channel, w.member, "mine", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(ctx, `UPDATE messages SET created_at = NOW() - interval '1 hour' WHERE id = $1`, mine.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.DeleteMessageAs(ctx, mine.ID, w.org.OwnerID, true); !errors.Is(err, ErrPastDeleteWindow) {
		t.Errorf("a person's message after three minutes: %v", err)
	}
}

// An organization admin's power over a feed's messages ends at their own
// organization: another organization's bot message is not found, and stays.
func TestAnOrganizationAdminCannotDeleteAnotherOrganizationsBotMessage(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()
	msg, _ := w.post(t, BotPost{})
	elsewhere := testsupport.SeedOrg(t, w.pool)

	err := w.svc.DeleteMessageAs(ctx, msg.ID, elsewhere.OwnerID, true)
	if !errors.Is(err, apperrors.ErrNotFound) {
		t.Errorf("another organization's admin: want not found, got %v", err)
	}
	var deleted bool
	if err := w.pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM messages WHERE id = $1`, msg.ID).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if deleted {
		t.Error("another organization's admin deleted the bot message")
	}
}

func TestForwardingABotMessageSendsItsSummaryAsAnOrdinaryMessage(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()
	msg, _ := w.post(t, BotPost{Content: "billing-api: Deployed 1.4.2"})
	other := testsupport.SeedChannel(t, w.pool, w.org, "general", w.member)
	sent, err := w.svc.ForwardMessage(ctx, w.org.ID, msg.ID, w.member, []uuid.UUID{other}, false)
	if err != nil || len(sent) != 1 {
		t.Fatalf("forward: %v %v", sent, err)
	}
	got := sent[0]
	if defaultKind(got.Kind) != "user" || got.UserID != w.member || got.Content != "billing-api: Deployed 1.4.2" || !got.Forwarded || len(got.Card) != 0 || got.Bot != nil {
		t.Errorf("forwarded: %+v", got)
	}
}

func TestAFeedConversationIsOnePersonsAndOnlyShowsTheFeed(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()

	// Two deliveries at once make one conversation.
	var wg sync.WaitGroup
	ids := make([]uuid.UUID, 2)
	errs := make([]error, 2)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ids[i], errs[i] = w.svc.OpenFeedInbox(ctx, w.org.ID, w.feed, w.member, "Deploys")
		}(i)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || ids[0] != ids[1] || ids[0] == uuid.Nil {
		t.Fatalf("open twice at once: %v %v %v", ids, errs[0], errs[1])
	}
	inbox := ids[0]
	var kind, name, role string
	var members int
	if err := w.pool.QueryRow(ctx, `
		SELECT c.type, c.name, (SELECT COUNT(*) FROM channel_members WHERE channel_id = c.id),
		       (SELECT role FROM channel_members WHERE channel_id = c.id AND user_id = $2)
		FROM channels c WHERE c.id = $1
	`, inbox, w.member).Scan(&kind, &name, &members, &role); err != nil {
		t.Fatal(err)
	}
	if kind != "feed" || name != "Deploys" || members != 1 || role != "member" {
		t.Errorf("feed conversation: %s %q %d members, role %s", kind, name, members, role)
	}
	again, err := w.svc.OpenFeedInbox(ctx, w.org.ID, w.feed, w.member, "Deploys")
	if err != nil || again != inbox {
		t.Errorf("opened again later: %v %v", again, err)
	}

	err = func() error {
		_, err := w.svc.SendMessage(ctx, w.org.ID, inbox, w.member, "hello?", nil, nil, false)
		return err
	}()
	if apperrors.HTTPStatus(err) != http.StatusForbidden || apperrors.GetMessage(err) != "this conversation only shows a feed's events" {
		t.Errorf("posting into a feed conversation: %v", err)
	}
	if err := w.svc.AuthorizePost(ctx, w.org.ID, inbox, w.member, true); apperrors.HTTPStatus(err) != http.StatusForbidden {
		t.Errorf("not even an organization admin posts there: %v", err)
	}
	if err := w.svc.AddMember(ctx, w.org.ID, inbox, w.quiet, "member"); apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("adding somebody to a feed conversation: %v", err)
	}
	if err := w.svc.RemoveMember(ctx, w.org.ID, inbox, w.member); apperrors.HTTPStatus(err) != http.StatusBadRequest ||
		apperrors.GetMessage(err) != "this conversation follows its feed; mute it instead" {
		t.Errorf("leaving a feed conversation: %v", err)
	}

	// Its name never blocks a channel of the same name.
	deploys := "deploys"
	if _, err := w.svc.CreateChannel(ctx, w.org.ID, w.org.OwnerID, &deploys, "group", nil, nil); err != nil {
		t.Errorf("a #deploys channel beside a person's Deploys conversation: %v", err)
	}

	// The feed posts there; renaming the feed follows; deleting it archives.
	if _, created := w.post(t, BotPost{ChannelID: inbox, SenderName: "Deploys"}); !created {
		t.Fatal("post into the feed conversation")
	}
	if err := w.svc.RenameFeedInboxes(ctx, w.feed, "Releases"); err != nil {
		t.Fatal(err)
	}
	if err := w.pool.QueryRow(ctx, `SELECT name FROM channels WHERE id = $1`, inbox).Scan(&name); err != nil || name != "Releases" {
		t.Errorf("renamed: %q %v", name, err)
	}
	if err := w.svc.ArchiveFeedInboxes(ctx, w.feed); err != nil {
		t.Fatal(err)
	}
	channels, err := w.svc.ListChannels(ctx, w.org.ID, w.member)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range channels {
		if c.ID == inbox {
			t.Error("an archived feed conversation leaves the sidebar")
		}
	}
	results, err := w.svc.SearchMessages(ctx, w.org.ID, w.member, SearchQuery{Text: "build-and-push"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range results {
		found = found || r.ChannelID == inbox
	}
	if !found {
		t.Error("an archived feed conversation stays readable in search")
	}
}

// Removing a person or a team from a feed archives the conversations of the
// people it no longer reaches, and only theirs.
func TestArchivingSomeOfAFeedsConversations(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()
	asha, err := w.svc.OpenFeedInbox(ctx, w.org.ID, w.feed, w.member, "Deploys")
	if err != nil {
		t.Fatal(err)
	}
	quiet, err := w.svc.OpenFeedInbox(ctx, w.org.ID, w.feed, w.quiet, "Deploys")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.svc.ArchiveFeedInboxesOf(ctx, w.feed, []uuid.UUID{w.quiet}); err != nil {
		t.Fatal(err)
	}
	var ashaArchived, quietArchived bool
	if err := w.pool.QueryRow(ctx, `SELECT (SELECT is_archived FROM channels WHERE id = $1), (SELECT is_archived FROM channels WHERE id = $2)`,
		asha, quiet).Scan(&ashaArchived, &quietArchived); err != nil {
		t.Fatal(err)
	}
	if ashaArchived || !quietArchived {
		t.Errorf("archived: asha %v, quiet %v", ashaArchived, quietArchived)
	}
	if err := w.svc.ArchiveFeedInboxesOf(ctx, w.feed, nil); err != nil {
		t.Errorf("nobody: %v", err)
	}
	// Reached again, it opens again.
	again, err := w.svc.OpenFeedInbox(ctx, w.org.ID, w.feed, w.quiet, "Deploys")
	if err != nil || again != quiet {
		t.Fatalf("reopened: %s %v", again, err)
	}
	if err := w.pool.QueryRow(ctx, `SELECT is_archived FROM channels WHERE id = $1`, quiet).Scan(&quietArchived); err != nil || quietArchived {
		t.Errorf("open again: %v %v", quietArchived, err)
	}
}

func TestAFeedAlertInAPersonsConversationIsTitledWithTheFeed(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()
	inbox, err := w.svc.OpenFeedInbox(ctx, w.org.ID, w.feed, w.member, "Deploys")
	if err != nil {
		t.Fatal(err)
	}
	w.post(t, BotPost{ChannelID: inbox, SenderName: "Deploys", Alert: &BotAlert{Title: "teamup: Deploy failed", Body: "not healthy"}})
	_, many, _ := w.notifier.snapshot()
	if len(many) != 1 || many[0].title != "Deploys: teamup: Deploy failed" || len(many[0].recipients) != 1 || many[0].recipients[0] != w.member {
		t.Errorf("alert in a feed conversation: %+v", many)
	}
}

func TestABotMessageIntoAChannelThatIsGoneIsNotFound(t *testing.T) {
	w := newBotWorld(t)
	if err := w.svc.ArchiveChannel(context.Background(), w.org.ID, w.channel); err != nil {
		t.Fatal(err)
	}
	_, _, err := w.svc.PostBotMessage(context.Background(), BotPost{
		ID: uuid.New(), ChannelID: w.channel, FeedID: w.feed, SenderName: "Tekton", Content: "x", Card: buildFailedCard,
	})
	if apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("want not found, got %v", err)
	}
}

func TestUpdateBotCardChangesTheCardAndShowsItLive(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()
	root, _ := w.post(t, BotPost{})
	before := len(w.frames.frames())

	moved := json.RawMessage(`{"v":1,"kind":"build","event":"build.failed","status":"failure","title":"build-and-push failed","change":{"stage":"deployed","status":"success"}}`)
	changed, err := w.svc.UpdateBotCard(ctx, root.ID, moved)
	if err != nil || !changed {
		t.Fatalf("update: %v %v", changed, err)
	}
	var stored []byte
	var content string
	var edited *time.Time
	if err := w.pool.QueryRow(ctx, `SELECT card, content, edited_at FROM messages WHERE id = $1`, root.ID).
		Scan(&stored, &content, &edited); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(stored, &got); err != nil || got["change"] == nil {
		t.Fatalf("stored card: %s %v", stored, err)
	}
	if content != "billing-api: build-and-push failed" || edited != nil {
		t.Errorf("the text stays, and a badge moving is not an edit: %q %v", content, edited)
	}

	frames := w.frames.frames()[before:]
	if len(frames) != 1 || frames[0].msg.Type != protocol.TypeChatCard || frames[0].channel != w.channel.String() ||
		frames[0].exclude != "" {
		t.Fatalf("broadcast: %+v", frames)
	}
	var payload protocol.ChatCardPayload
	if err := json.Unmarshal(frames[0].msg.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.MessageID != root.ID.String() || payload.ChannelID != w.channel.String() {
		t.Errorf("payload: %+v", payload)
	}
	var live map[string]any
	if err := json.Unmarshal(payload.Card, &live); err != nil || live["change"] == nil {
		t.Errorf("the frame carries the new card: %s %v", payload.Card, err)
	}

	// Reading it back gives the new card.
	msgs, err := w.svc.GetMessages(ctx, w.channel, 10, nil, nil)
	if err != nil || len(msgs) != 1 || !jsonHas(msgs[0].Card, "change") {
		t.Errorf("read back: %v %+v", err, msgs)
	}

	// The same card again changes nothing and tells nobody.
	if changed, err := w.svc.UpdateBotCard(ctx, root.ID, moved); err != nil || changed {
		t.Errorf("the same card again: %v %v", changed, err)
	}
	if len(w.frames.frames()) != before+1 {
		t.Error("an update that changes nothing is not broadcast")
	}
}

func jsonHas(raw json.RawMessage, key string) bool {
	var m map[string]any
	return json.Unmarshal(raw, &m) == nil && m[key] != nil
}

func TestUpdateBotCardLeavesPeoplesAndDeletedMessagesAlone(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()
	said, err := w.svc.SendMessage(ctx, w.org.ID, w.channel, w.member, "hello", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	card := json.RawMessage(`{"v":1}`)
	if changed, err := w.svc.UpdateBotCard(ctx, said.ID, card); err != nil || changed {
		t.Errorf("a person's message: %v %v", changed, err)
	}
	gone, _ := w.post(t, BotPost{})
	if err := w.svc.DeleteMessageAs(ctx, gone.ID, w.org.OwnerID, true); err != nil {
		t.Fatal(err)
	}
	before := len(w.frames.frames())
	if changed, err := w.svc.UpdateBotCard(ctx, gone.ID, card); err != nil || changed {
		t.Errorf("a deleted message: %v %v", changed, err)
	}
	if changed, err := w.svc.UpdateBotCard(ctx, uuid.New(), card); err != nil || changed {
		t.Errorf("no message: %v %v", changed, err)
	}
	if len(w.frames.frames()) != before {
		t.Error("nothing is broadcast")
	}
}

func TestAnAlertInAThreadLinksToItsReply(t *testing.T) {
	w := newBotWorld(t)
	root, _ := w.post(t, BotPost{Card: json.RawMessage(`{"v":1}`)})
	reply, _ := w.post(t, BotPost{ReplyTo: &root.ID, Alert: &BotAlert{Title: "Deploy failed", Body: "health check"}})
	_, many, _ := w.notifier.snapshot()
	if len(many) != 1 {
		t.Fatalf("a reply that is an alert notifies: %d", len(many))
	}
	data := many[0].data
	if data["threadId"] != root.ID.String() || data["messageId"] != reply.ID.String() ||
		data["url"] != "/chat/"+w.channel.String()+"?message="+reply.ID.String() {
		t.Errorf("data: %v", data)
	}
}
