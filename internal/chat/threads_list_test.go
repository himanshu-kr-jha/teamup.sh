package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// ── The threads list ──────────────────────────────────────────────────────
//
// The Threads button in a conversation's header opens every thread in it, the
// one that moved last first, each with its root, how many replies, the last
// of them, who took part and how many of its replies the reader has not seen.

func TestThreadsListsAConversationsThreadsTheOneThatMovedLastFirst(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	mia := testsupport.SeedUser(t, pool, org, "mia-threads@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "platform", org.OwnerID, mia)

	older, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "release 2.14?", nil, nil, false)
	newer, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "who is on call?", nil, nil, false)
	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "no thread here", nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch, mia, "me", &newer.ID, nil, false); err != nil {
		t.Fatal(err)
	}
	// The older root moves last, so it comes first.
	if _, err := svc.SendMessage(ctx, org.ID, ch, mia, "on staging", &older.ID, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "checks pass", &older.ID, nil, false); err != nil {
		t.Fatal(err)
	}

	threads, err := svc.ListThreads(ctx, org.ID, ch, mia, nil, 20)
	if err != nil {
		t.Fatalf("list threads: %v", err)
	}
	if len(threads) != 2 {
		t.Fatalf("want the two messages with replies, got %d", len(threads))
	}
	first := threads[0]
	if first.Root.ID != older.ID || threads[1].Root.ID != newer.ID {
		t.Fatalf("want the thread that moved last first, got %v then %v", first.Root.Content, threads[1].Root.Content)
	}
	if first.ReplyCount != 2 {
		t.Errorf("reply count: want 2, got %d", first.ReplyCount)
	}
	if first.LastReply == nil || first.LastReply.Content != "checks pass" || first.LastReply.UserID != org.OwnerID {
		t.Errorf("last reply: want the owner's 'checks pass', got %+v", first.LastReply)
	}
	if len(first.Participants) != 2 {
		t.Errorf("participants: want the owner and Mia, got %+v", first.Participants)
	}
	// Mia wrote one of the replies and has read the thread no further, so the
	// owner's reply after hers is unread for her.
	if first.Unread != 1 {
		t.Errorf("unread for Mia: want 1 (the owner's reply after hers), got %d", first.Unread)
	}
	// Her own reply is the last in the other thread, so nothing in it is new to her.
	if threads[1].Unread != 0 {
		t.Errorf("unread for Mia in a thread she answered last: want 0, got %d", threads[1].Unread)
	}
}

func TestReadingAThreadClearsItsUnreadInTheList(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	mia := testsupport.SeedUser(t, pool, org, "mia-threadread@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "platform", org.OwnerID, mia)

	root, _ := svc.SendMessage(ctx, org.ID, ch, mia, "question", nil, nil, false)
	svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "one", &root.ID, nil, false)
	last, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "two", &root.ID, nil, false)

	threads, err := svc.ListThreads(ctx, org.ID, ch, mia, nil, 20)
	if err != nil || len(threads) != 1 {
		t.Fatalf("list threads: %v %d", err, len(threads))
	}
	if threads[0].Unread != 2 {
		t.Fatalf("want both replies unread before reading, got %d", threads[0].Unread)
	}
	if err := svc.MarkThreadRead(ctx, org.ID, mia, last.ID); err != nil {
		t.Fatal(err)
	}
	threads, _ = svc.ListThreads(ctx, org.ID, ch, mia, nil, 20)
	if threads[0].Unread != 0 {
		t.Errorf("want nothing unread once read, got %d", threads[0].Unread)
	}
}

func TestTheThreadsListPagesByItsLastReply(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "platform", org.OwnerID)

	for i := 0; i < 3; i++ {
		root, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "root", nil, nil, false)
		if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "reply", &root.ID, nil, false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	page, err := svc.ListThreads(ctx, org.ID, ch, org.OwnerID, nil, 2)
	if err != nil || len(page) != 2 {
		t.Fatalf("first page: %v %d", err, len(page))
	}
	cursor := ThreadsCursor{At: page[1].LastReplyAt, RootID: page[1].Root.ID}
	rest, err := svc.ListThreads(ctx, org.ID, ch, org.OwnerID, &cursor, 2)
	if err != nil || len(rest) != 1 {
		t.Fatalf("second page: %v %d", err, len(rest))
	}
	if rest[0].Root.ID == page[0].Root.ID || rest[0].Root.ID == page[1].Root.ID {
		t.Error("the second page repeated a thread from the first")
	}
}

func TestTheThreadsListIsNotReadableFromAnotherOrganization(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	mine := testsupport.SeedOrg(t, pool)
	theirs := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, theirs, "theirs", theirs.OwnerID)
	root, _ := svc.SendMessage(ctx, theirs.ID, ch, theirs.OwnerID, "our business", nil, nil, false)
	svc.SendMessage(ctx, theirs.ID, ch, theirs.OwnerID, "quite", &root.ID, nil, false)

	threads, err := svc.ListThreads(ctx, mine.ID, ch, mine.OwnerID, nil, 20)
	if err == nil && len(threads) > 0 {
		t.Error("another organization's threads must not be listed")
	}
}

func getThreads(r http.Handler, channelID uuid.UUID) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/channels/"+channelID.String()+"/threads", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// The list is the same access as the channel: a member reads it; somebody in
// the organization outside a private channel, and anybody in another
// organization, reads nothing of it.
func TestTheThreadsEndpointRequiresTheSameAccessAsTheChannel(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	mine := testsupport.SeedOrg(t, pool)
	theirs := testsupport.SeedOrg(t, pool)
	private := testsupport.SeedChannel(t, pool, mine, "private", mine.OwnerID)
	outsider := testsupport.SeedUser(t, pool, mine, "outsider-threads@example.test", "member")

	root, _ := svc.SendMessage(ctx, mine.ID, private, mine.OwnerID, "internal", nil, nil, false)
	if _, err := svc.SendMessage(ctx, mine.ID, private, mine.OwnerID, "quite", &root.ID, nil, false); err != nil {
		t.Fatal(err)
	}

	w := getThreads(asMember(t, svc, mine.ID.String(), mine.OwnerID.String()), private)
	if w.Code != http.StatusOK {
		t.Fatalf("a member should read the threads: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Threads []ThreadSummary `json:"threads"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Threads) != 1 || body.Threads[0].Root.ID != root.ID {
		t.Errorf("unexpected body: %s", w.Body.String())
	}

	for name, r := range map[string]http.Handler{
		"outside the channel":  asMember(t, svc, mine.ID.String(), outsider.String()),
		"another organization": asMember(t, svc, theirs.ID.String(), theirs.OwnerID.String()),
	} {
		w := getThreads(r, private)
		if w.Code == http.StatusOK {
			t.Errorf("%s: read the threads: %s", name, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "internal") || strings.Contains(w.Body.String(), "quite") {
			t.Errorf("%s: the refusal leaked the conversation: %s", name, w.Body.String())
		}
	}
}

// ── Reply avatars ─────────────────────────────────────────────────────────

// The thread link under a message shows up to three of the people who
// answered, the most recent first, each once.
func TestATimelineRootCarriesItsThreeMostRecentRepliers(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	a := testsupport.SeedUser(t, pool, org, "a-repliers@example.test", "member")
	b := testsupport.SeedUser(t, pool, org, "b-repliers@example.test", "member")
	c := testsupport.SeedUser(t, pool, org, "c-repliers@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "platform", org.OwnerID, a, b, c)

	root, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "release?", nil, nil, false)
	for _, who := range []uuid.UUID{org.OwnerID, a, b, a, c} {
		if _, err := svc.SendMessage(ctx, org.ID, ch, who, "reply", &root.ID, nil, false); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}

	page, err := svc.GetMessages(ctx, ch, 50, nil, nil)
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	var got *Message
	for i := range page {
		if page[i].ID == root.ID {
			got = &page[i]
		}
	}
	if got == nil {
		t.Fatal("root not in the timeline")
	}
	want := []uuid.UUID{c, a, b}
	if len(got.Repliers) != len(want) {
		t.Fatalf("want three repliers, got %+v", got.Repliers)
	}
	for i, id := range want {
		if got.Repliers[i].ID != id {
			t.Errorf("replier %d: want %v, got %v", i, id, got.Repliers[i].ID)
		}
		if got.Repliers[i].Name == "" {
			t.Errorf("replier %d has no name", i)
		}
	}
}

// Two threads whose last replies landed at the same instant are both listed
// across a page break: the page carries the last root's id as well as its
// time, so a tie is not skipped.
func TestTheThreadsListDoesNotSkipAThreadThatTiesAtAPageBreak(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "platform", org.OwnerID)

	for i := 0; i < 3; i++ {
		root, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "root", nil, nil, false)
		if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "reply", &root.ID, nil, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE messages SET created_at = '2026-12-13T10:00:00Z'
		WHERE channel_id = $1 AND reply_to IS NOT NULL`, ch); err != nil {
		t.Fatal(err)
	}

	seen := map[uuid.UUID]bool{}
	var cursor *ThreadsCursor
	for i := 0; i < 5; i++ {
		page, err := svc.ListThreads(ctx, org.ID, ch, org.OwnerID, cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, th := range page {
			if seen[th.Root.ID] {
				t.Fatalf("thread %v listed twice", th.Root.ID)
			}
			seen[th.Root.ID] = true
		}
		last := page[len(page)-1]
		cursor = &ThreadsCursor{At: last.LastReplyAt, RootID: last.Root.ID}
	}
	if len(seen) != 3 {
		t.Errorf("want all 3 tied threads across the pages, got %d", len(seen))
	}
}
