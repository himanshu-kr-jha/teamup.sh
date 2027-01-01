package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	"context"
	"github.com/teamup/teamup/pkg/protocol"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

func newService(t *testing.T) (*Service, *pgxpool.Pool) {
	t.Helper()
	pool := testsupport.DB(t)
	return NewService(pool, nil), pool
}

// ── Channels (ticket 05) ──────────────────────────────────────────────────

func TestCreateChannelMakesTheCreatorAnOwner(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "general"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "group", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if ch.ID == uuid.Nil {
		t.Fatal("channel was not persisted")
	}

	// A channel nobody can administer would be unusable.
	if !svc.isMember(ctx, ch.ID, org.OwnerID) {
		t.Error("the creator should be a member of their own channel")
	}
	var role string
	if err := pool.QueryRow(ctx,
		`SELECT role FROM channel_members WHERE channel_id = $1 AND user_id = $2`,
		ch.ID, org.OwnerID).Scan(&role); err != nil {
		t.Fatalf("load membership: %v", err)
	}
	if role != "owner" {
		t.Errorf("creator role: got %q want owner", role)
	}
}

func TestListChannelsShowsOnlyWhatTheUserCanSee(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "outsider@example.test", "member")

	private := "private"
	if _, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &private, "group", nil, nil); err != nil {
		t.Fatalf("create private: %v", err)
	}
	public := "announcements"
	if _, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &public, "public", nil, nil); err != nil {
		t.Fatalf("create public: %v", err)
	}

	owner, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatalf("list for owner: %v", err)
	}
	owner = othersThanSelf(owner)
	if len(owner) != 2 {
		t.Errorf("owner should see both channels, got %d", len(owner))
	}

	seen, err := svc.ListChannels(ctx, org.ID, outsider)
	if err != nil {
		t.Fatalf("list for outsider: %v", err)
	}
	seen = othersThanSelf(seen)
	if len(seen) != 1 || seen[0].Type != "public" {
		t.Errorf("a non-member should see only the public channel, got %+v", seen)
	}
}

// othersThanSelf is a list of conversations without the caller's own chat,
// which everybody has (selfchat_test.go).
func othersThanSelf(list []Channel) []Channel {
	out := []Channel{}
	for _, c := range list {
		if c.Type != SelfChannelType {
			out = append(out, c)
		}
	}
	return out
}

func TestListChannelsIsOnlyYourOwnChatForAFreshOrganization(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)

	channels, err := svc.ListChannels(context.Background(), org.ID, org.OwnerID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(channels) != 1 || channels[0].Type != SelfChannelType {
		t.Errorf("a new organization should have only your own chat, got %+v", channels)
	}
}

// Sharing into TeamUp from another app offers the conversations in use first,
// which needs to know when each last had a message.
func TestListChannelsSaysWhenEachLastHadAMessage(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	quiet, busy := "quiet", "busy"
	if _, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &quiet, "group", nil, nil); err != nil {
		t.Fatalf("create: %v", err)
	}
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &busy, "group", nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	before := time.Now().Add(-time.Minute)
	if _, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "hello", nil, nil, false); err != nil {
		t.Fatalf("send: %v", err)
	}

	channels, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, c := range channels {
		switch *c.Name {
		case quiet:
			if c.LastMessageAt != nil {
				t.Errorf("a conversation with no messages has a last message at %v", c.LastMessageAt)
			}
		case busy:
			if c.LastMessageAt == nil || c.LastMessageAt.Before(before) {
				t.Errorf("last message at %v, want just now", c.LastMessageAt)
			}
		}
	}
}

// The conversation list has the latest message on top, and a reply in a
// thread does not count: the order follows the timeline, as unread does.
func TestListChannelsPutsTheLatestMessageFirst(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	older := testsupport.SeedChannel(t, pool, org, "older", org.OwnerID)
	newer := testsupport.SeedChannel(t, pool, org, "newer", org.OwnerID)
	root, err := svc.SendMessage(ctx, org.ID, older, org.OwnerID, "agenda", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, newer, org.OwnerID, "hello", nil, nil, false); err != nil {
		t.Fatal(err)
	}
	order := func() []uuid.UUID {
		t.Helper()
		list, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
		if err != nil {
			t.Fatal(err)
		}
		ids := []uuid.UUID{}
		for _, c := range list {
			if c.ID == older || c.ID == newer {
				ids = append(ids, c.ID)
			}
		}
		return ids
	}
	if got := order(); len(got) != 2 || got[0] != newer {
		t.Fatalf("the one written in last is first: %v", got)
	}

	// A reply in a thread in the older one: it stays where it is.
	if _, err := svc.SendMessage(ctx, org.ID, older, org.OwnerID, "a reply", &root.ID, nil, false); err != nil {
		t.Fatal(err)
	}
	if got := order(); got[0] != newer {
		t.Errorf("a thread reply does not move it up: %v", got)
	}

	// A new message in its timeline: now it is first.
	if _, err := svc.SendMessage(ctx, org.ID, older, org.OwnerID, "back again", nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if got := order(); got[0] != older {
		t.Errorf("written in again, it goes to the top: %v", got)
	}
}

func TestGetChannelDoesNotCrossOrganizations(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	mine := testsupport.SeedOrg(t, pool)
	theirs := testsupport.SeedOrg(t, pool)

	ch := testsupport.SeedChannel(t, pool, theirs, "theirs", theirs.OwnerID)
	if _, err := svc.GetChannel(ctx, mine.ID, ch); err == nil {
		t.Fatal("a channel from another organization must not be readable")
	}
	if _, err := svc.GetChannel(ctx, mine.ID, uuid.New()); err == nil {
		t.Fatal("an unknown channel must report not-found")
	}
}

func TestAddMemberIsIdempotentAndScoped(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedOrg(t, pool)
	mate := testsupport.SeedUser(t, pool, org, "mate@example.test", "member")

	name := "general"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "group", nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	for i := 0; i < 2; i++ {
		if err := svc.AddMember(ctx, org.ID, ch.ID, mate, "member"); err != nil {
			t.Fatalf("add member (pass %d): %v", i, err)
		}
	}
	loaded, _ := svc.GetChannel(ctx, org.ID, ch.ID)
	if loaded.MemberCount != 2 {
		t.Errorf("adding twice must not duplicate membership, got %d members", loaded.MemberCount)
	}

	if err := svc.AddMember(ctx, org.ID, ch.ID, other.OwnerID, "member"); err == nil {
		t.Error("a user from another organization must not join")
	}

	// The newly added member now sees the channel.
	channels, _ := svc.ListChannels(ctx, org.ID, mate)
	channels = othersThanSelf(channels)
	if len(channels) != 1 {
		t.Errorf("added member should see the channel, got %d", len(channels))
	}
}

// ── Messages (ticket 06) ──────────────────────────────────────────────────

func TestMessageSurvivesAndLoadsAsHistory(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	// The regression: the WebSocket path broadcast but stored nothing, so a
	// message existed only for clients already watching.
	sent, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "hello world", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}

	history, err := svc.GetMessages(ctx, ch, 50, nil, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("message did not persist, history has %d entries", len(history))
	}
	if history[0].ID != sent.ID || history[0].Content != "hello world" {
		t.Errorf("wrong message came back: %+v", history[0])
	}
	if history[0].UserName == "" {
		t.Error("history should carry the author's name for rendering")
	}
}

func TestSendMessageRefusesNonMembers(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "outsider2@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "private", org.OwnerID)

	if _, err := svc.SendMessage(ctx, org.ID, ch, outsider, "let me in", nil, nil, false); err == nil {
		t.Fatal("a non-member must not be able to post")
	}
}

func TestHistoryIsOldestFirstAndPagesBackwards(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	for _, body := range []string{"first", "second", "third"} {
		if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, body, nil, nil, false); err != nil {
			t.Fatalf("send %s: %v", body, err)
		}
		time.Sleep(2 * time.Millisecond) // distinct created_at ordering
	}

	page, err := svc.GetMessages(ctx, ch, 2, nil, nil)
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if len(page) != 2 {
		t.Fatalf("limit ignored, got %d", len(page))
	}
	// Newest two, rendered oldest-first.
	if page[0].Content != "second" || page[1].Content != "third" {
		t.Errorf("unexpected page order: %q, %q", page[0].Content, page[1].Content)
	}

	older, err := svc.GetMessages(ctx, ch, 10, &page[0].CreatedAt, nil)
	if err != nil {
		t.Fatalf("older page: %v", err)
	}
	if len(older) != 1 || older[0].Content != "first" {
		t.Errorf("paging backwards failed: %+v", older)
	}
}

func TestEditMessageIsLimitedToItsAuthor(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	mate := testsupport.SeedUser(t, pool, org, "mate2@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID, mate)

	msg, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "original", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}

	if err := svc.EditMessage(ctx, msg.ID, mate, "hijacked"); err == nil {
		t.Error("another member must not edit someone else's message")
	}
	if err := svc.EditMessage(ctx, msg.ID, org.OwnerID, "corrected"); err != nil {
		t.Fatalf("author edit: %v", err)
	}

	history, _ := svc.GetMessages(ctx, ch, 10, nil, nil)
	if history[0].Content != "corrected" {
		t.Errorf("edit not persisted: %q", history[0].Content)
	}
	if history[0].EditedAt == nil {
		t.Error("an edited message should be marked as edited")
	}
}

// Three minutes after sending, a message is what it is: nobody can edit or
// delete it any more, its author or a channel's administrator.
func TestAMessageCanBeChangedOnlyForThreeMinutes(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	mate := testsupport.SeedUser(t, pool, org, "mate3@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID, mate)
	// The owner made the channel, so is its administrator.
	if _, err := pool.Exec(ctx, `UPDATE channel_members SET role = 'admin' WHERE channel_id = $1 AND user_id = $2`, ch, org.OwnerID); err != nil {
		t.Fatal(err)
	}

	sent := func(ago time.Duration) uuid.UUID {
		t.Helper()
		msg, err := svc.SendMessage(ctx, org.ID, ch, mate, "said", nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE messages SET created_at = NOW() - $2::interval WHERE id = $1`, msg.ID, fmt.Sprintf("%d seconds", int(ago.Seconds()))); err != nil {
			t.Fatal(err)
		}
		return msg.ID
	}

	fresh := sent(2 * time.Minute)
	if err := svc.EditMessage(ctx, fresh, mate, "said better"); err != nil {
		t.Errorf("within three minutes the author edits: %v", err)
	}
	if err := svc.DeleteMessage(ctx, fresh, mate); err != nil {
		t.Errorf("within three minutes the author deletes: %v", err)
	}

	old := sent(4 * time.Minute)
	if err := svc.EditMessage(ctx, old, mate, "rewritten"); !errors.Is(err, ErrPastEditWindow) {
		t.Errorf("too late to edit: %v", err)
	}
	if err := svc.DeleteMessage(ctx, old, mate); !errors.Is(err, ErrPastDeleteWindow) {
		t.Errorf("too late for the author to delete: %v", err)
	}
	if err := svc.DeleteMessage(ctx, old, org.OwnerID); !errors.Is(err, ErrPastDeleteWindow) {
		t.Errorf("too late for the channel's administrator too: %v", err)
	}
	history, _ := svc.GetMessages(ctx, ch, 10, nil, nil)
	for _, m := range history {
		if m.ID == old && (m.Content != "said" || m.DeletedAt != nil || m.EditedAt != nil) {
			t.Errorf("the old message is as it was: %+v", m)
		}
	}
}

// A deleted message keeps its place and loses its contents. It used to vanish
// outright, which left a silent hole where it had been — and a reply pointing
// at nothing.
func TestDeleteMessageTakesItsContentsButNotItsPlace(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	msg, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "oops", nil, nil, false)
	if err := svc.DeleteMessage(ctx, msg.ID, org.OwnerID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	history, _ := svc.GetMessages(ctx, ch, 10, nil, nil)
	if len(history) != 1 {
		t.Fatalf("the message should keep its place: %+v", history)
	}
	if history[0].DeletedAt == nil {
		t.Error("it should be marked deleted")
	}
	if history[0].Content != "" {
		t.Errorf("its contents should be gone, got %q", history[0].Content)
	}
}

// A channel owner moderates; an ordinary member does not.
func TestChannelOwnerCanDeleteAnotherMembersMessage(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	mate := testsupport.SeedUser(t, pool, org, "mate3@example.test", "member")

	name := "general"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "group", nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.AddMember(ctx, org.ID, ch.ID, mate, "member"); err != nil {
		t.Fatalf("add member: %v", err)
	}

	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, mate, "spam", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := svc.DeleteMessage(ctx, msg.ID, org.OwnerID); err != nil {
		t.Fatalf("owner moderation: %v", err)
	}
}

func TestUnreadCountReflectsReadState(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	reader := testsupport.SeedUser(t, pool, org, "reader@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID, reader)

	var last uuid.UUID
	for _, body := range []string{"one", "two"} {
		m, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, body, nil, nil, false)
		if err != nil {
			t.Fatalf("send: %v", err)
		}
		last = m.ID
		time.Sleep(2 * time.Millisecond)
	}

	channels, _ := svc.ListChannels(ctx, org.ID, reader)
	channels = othersThanSelf(channels)
	if len(channels) != 1 || channels[0].UnreadCount != 2 {
		t.Fatalf("expected 2 unread, got %+v", channels)
	}

	if err := svc.MarkRead(ctx, ch, reader, last); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	channels, _ = svc.ListChannels(ctx, org.ID, reader)
	channels = othersThanSelf(channels)
	if channels[0].UnreadCount != 0 {
		t.Errorf("unread should clear after reading, got %d", channels[0].UnreadCount)
	}

	// The author's own messages never count as unread for them.
	authorView, _ := svc.ListChannels(ctx, org.ID, org.OwnerID)
	authorView = othersThanSelf(authorView)
	if authorView[0].UnreadCount != 0 {
		t.Errorf("your own messages should not be unread, got %d", authorView[0].UnreadCount)
	}
}

// Read state must never go backwards, or a late acknowledgement resurrects
// already-read messages.
func TestMarkReadNeverMovesBackwards(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	reader := testsupport.SeedUser(t, pool, org, "reader2@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID, reader)

	first, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "one", nil, nil, false)
	time.Sleep(2 * time.Millisecond)
	second, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "two", nil, nil, false)

	if err := svc.MarkRead(ctx, ch, reader, second.ID); err != nil {
		t.Fatalf("mark read newest: %v", err)
	}
	if err := svc.MarkRead(ctx, ch, reader, first.ID); err != nil {
		t.Fatalf("mark read older: %v", err)
	}

	channels, _ := svc.ListChannels(ctx, org.ID, reader)
	channels = othersThanSelf(channels)
	if channels[0].UnreadCount != 0 {
		t.Errorf("an older acknowledgement must not resurrect unread, got %d", channels[0].UnreadCount)
	}
}

func TestReactionsRoundTrip(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	msg, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "ship it", nil, nil, false)
	if err := svc.AddReaction(ctx, msg.ID, org.OwnerID, "🚀"); err != nil {
		t.Fatalf("add reaction: %v", err)
	}
	// Reacting twice with the same emoji is a no-op rather than an error.
	if err := svc.AddReaction(ctx, msg.ID, org.OwnerID, "🚀"); err != nil {
		t.Fatalf("duplicate reaction: %v", err)
	}

	history, _ := svc.GetMessages(ctx, ch, 10, nil, nil)
	if got := len(history[0].Reactions["🚀"]); got != 1 {
		t.Errorf("expected one reactor, got %d", got)
	}

	if err := svc.RemoveReaction(ctx, msg.ID, org.OwnerID, "🚀"); err != nil {
		t.Fatalf("remove reaction: %v", err)
	}
	history, _ = svc.GetMessages(ctx, ch, 10, nil, nil)
	if len(history[0].Reactions) != 0 {
		t.Errorf("reaction not removed: %+v", history[0].Reactions)
	}
}

// The reply link survives storage — which is all this could check when a reply
// was rendered inline like any other message.
//
// Issue 28 moved where a reply is read from rather than whether it is kept: it
// is now in its thread instead of in the middle of the channel. So the
// original assertion is unchanged and now made against the thread, and the
// timeline is checked for the reply's absence, which is the new half of the
// same fact.
func TestReplyToIsPersisted(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	parent, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "question", nil, nil, false)
	time.Sleep(2 * time.Millisecond)
	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "answer", &parent.ID, nil, false); err != nil {
		t.Fatalf("reply: %v", err)
	}

	thread, err := svc.GetThread(ctx, org.ID, parent.ID)
	if err != nil {
		t.Fatalf("thread: %v", err)
	}
	if len(thread.Replies) != 1 {
		t.Fatalf("expected 1 reply, got %d", len(thread.Replies))
	}
	if thread.Replies[0].ReplyTo == nil || *thread.Replies[0].ReplyTo != parent.ID {
		t.Errorf("reply link lost: %+v", thread.Replies[0].ReplyTo)
	}
	if thread.Replies[0].Content != "answer" {
		t.Errorf("wrong reply came back: %q", thread.Replies[0].Content)
	}

	history, _ := svc.GetMessages(ctx, ch, 10, nil, nil)
	if len(history) != 1 || history[0].ID != parent.ID {
		t.Fatalf("the timeline should hold the parent alone, got %d: %+v", len(history), history)
	}
	if history[0].ReplyCount != 1 {
		t.Errorf("the parent should offer the way into its thread, got %d replies", history[0].ReplyCount)
	}
}

// ── Org-wide channels ─────────────────────────────────────────────────────

// The reported bug: a public channel was listed to everybody but only ever had
// its creator as a member, so anybody else was refused on every write.
func TestAnyoneInTheOrgCanPostInAPublicChannel(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "other@example.test", "member")

	name := "public-talk"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, other, "hello", nil, nil, false)
	if err != nil {
		t.Fatalf("a member of the organization could not post: %v", err)
	}
	if msg.UserID != other {
		t.Errorf("wrong author: %v", msg.UserID)
	}

	// And the membership row now exists, which is what attachment access,
	// unread markers and the member list all key off.
	if !svc.isMember(ctx, ch.ID, other) {
		t.Error("posting in a public channel should have joined it")
	}
}

func TestJoiningAPublicChannelIsIdempotent(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "public-twice"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	// Seeded after the channel existed, so they were never enrolled — the case
	// EnsureMember is the safety net for.
	other := testsupport.SeedUser(t, pool, org, "twice@example.test", "member")

	joined, err := svc.EnsureMember(ctx, org.ID, ch.ID, other)
	if err != nil {
		t.Fatalf("first join: %v", err)
	}
	if !joined {
		t.Error("the first join should have created a row")
	}
	again, err := svc.EnsureMember(ctx, org.ID, ch.ID, other)
	if err != nil {
		t.Fatalf("second join: %v", err)
	}
	if again {
		t.Error("joining twice should not create a second row")
	}

	var count int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM channel_members WHERE channel_id = $1 AND user_id = $2`,
		ch.ID, other).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 1 {
		t.Errorf("membership rows: got %d want 1", count)
	}
}

func TestAPrivateChannelStillRefusesOutsiders(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "outsider2@example.test", "member")

	name := "private-talk"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "group", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	if _, err := svc.SendMessage(ctx, org.ID, ch.ID, outsider, "let me in", nil, nil, false); err == nil {
		t.Fatal("an outsider posted in a private channel")
	}
	if svc.isMember(ctx, ch.ID, outsider) {
		t.Error("a refused write must not have joined them")
	}
}

func TestEveryoneReadsAnAnnouncementChannelButOnlyAdminsPost(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	member := testsupport.SeedUser(t, pool, org, "listener@example.test", "member")

	name := "company-news"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "announcement", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	// Everybody sees it without being added.
	channels, err := svc.ListChannels(ctx, org.ID, member)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var found bool
	for _, c := range channels {
		if c.ID == ch.ID {
			found = true
		}
	}
	if !found {
		t.Error("an announcement channel should be visible to the whole organization")
	}

	// But it is a broadcast, not a conversation.
	if _, err := svc.SendMessage(ctx, org.ID, ch.ID, member, "can I talk here", nil, nil, false); err == nil {
		t.Error("a plain member posted in an announcement channel")
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "we have news", nil, nil, false); err != nil {
		t.Errorf("the channel owner could not post an announcement: %v", err)
	}
	// An organization admin who is not a channel admin may also post.
	if _, err := svc.SendMessage(ctx, org.ID, ch.ID, member, "official", nil, nil, true); err != nil {
		t.Errorf("an organization admin could not post an announcement: %v", err)
	}
}

func TestListMembersNamesEveryoneInTheChannel(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "listed@example.test", "member")

	name := "with-members"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "group", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if err := svc.AddMember(ctx, org.ID, ch.ID, other, "member"); err != nil {
		t.Fatalf("add member: %v", err)
	}

	members, err := svc.ListMembers(ctx, org.ID, ch.ID)
	if err != nil {
		t.Fatalf("list members: %v", err)
	}
	if len(members) != 2 {
		t.Fatalf("members: got %d want 2", len(members))
	}
	// The settings panel shows people, so it needs names rather than ids.
	if members[0].Role != "owner" {
		t.Errorf("owner should sort first, got %q", members[0].Role)
	}
	for _, m := range members {
		if m.Name == "" || m.Email == "" {
			t.Errorf("member has no name or email: %+v", m)
		}
	}
}

func TestListMembersIsScopedToTheOrganization(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	stranger := testsupport.SeedOrg(t, pool)

	name := "ours"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "group", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	members, err := svc.ListMembers(ctx, stranger.ID, ch.ID)
	if err != nil {
		t.Fatalf("list members: %v", err)
	}
	if len(members) != 0 {
		t.Errorf("another organization read our channel roster: %d rows", len(members))
	}
}

// A freshly sent message came back with no author, so the sender's own bubble
// rendered unattributed until the page refetched.
func TestASentMessageKnowsItsAuthor(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "attributed"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "hello", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if msg.UserName == "" {
		t.Error("the message came back with no author name")
	}
}

// An announcement has to reach somebody who has never opened the channel,
// which means membership cannot wait until their first visit.
func TestAnOrgWideChannelEnrolsEverybodyWhenItIsCreated(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	quiet := testsupport.SeedUser(t, pool, org, "quiet@example.test", "member")

	name := "all-hands"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "announcement", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	if !svc.isMember(ctx, ch.ID, quiet) {
		t.Error("somebody who never opened the channel is not in it")
	}
	if ch.MemberCount != 2 {
		t.Errorf("member count: got %d want 2", ch.MemberCount)
	}
}

func TestAPrivateChannelDoesNotEnrolTheOrganization(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "notinvited@example.test", "member")

	name := "just-us"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "group", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if svc.isMember(ctx, ch.ID, outsider) {
		t.Error("a private channel enrolled the whole organization")
	}
	if ch.MemberCount != 1 {
		t.Errorf("member count: got %d want 1", ch.MemberCount)
	}
}

func TestJoiningTheOrgLaterStillPutsYouInItsOpenChannels(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	open := "news"
	announcement, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &open, "announcement", nil, nil)
	if err != nil {
		t.Fatalf("create announcement: %v", err)
	}
	shut := "private"
	private, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &shut, "group", nil, nil)
	if err != nil {
		t.Fatalf("create private: %v", err)
	}

	// Somebody added to the organization after the channels already existed.
	latecomer := testsupport.SeedUser(t, pool, org, "latecomer@example.test", "member")
	if err := svc.EnrolInOpenChannels(ctx, org.ID, latecomer); err != nil {
		t.Fatalf("enrol: %v", err)
	}

	if !svc.isMember(ctx, announcement.ID, latecomer) {
		t.Error("a new member was left out of the announcement channel")
	}
	if svc.isMember(ctx, private.ID, latecomer) {
		t.Error("a new member was put into a private channel")
	}
}

// ── Attachments travel with the message ───────────────────────────────────

// seedUpload files an upload against a channel the way the upload endpoint
// does, leaving it unclaimed by any message.
func seedUpload(t *testing.T, pool *pgxpool.Pool, orgID, channelID, uploader uuid.UUID, filename string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO attachments (id, org_id, uploaded_by, category, ref_id, object_key,
		                         filename, content_type, size_bytes, created_at)
		VALUES (gen_random_uuid(), $1, $2, 'chat', $3, $4, $5, 'text/plain', 12, NOW())
		RETURNING id
	`, orgID, uploader, channelID.String(), "key/"+uuid.New().String(), filename).Scan(&id); err != nil {
		t.Fatalf("seed upload: %v", err)
	}
	return id
}

func TestAMessageCarriesTheFilesSentWithIt(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "with-files"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	upload := seedUpload(t, pool, org.ID, ch.ID, org.OwnerID, "notes.txt")

	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "here you go", nil,
		[]uuid.UUID{upload}, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if len(msg.Attachments) != 1 || msg.Attachments[0].Filename != "notes.txt" {
		t.Fatalf("the file did not travel with the message: %+v", msg.Attachments)
	}

	// And it is still there when the conversation is reloaded.
	history, err := svc.GetMessages(ctx, ch.ID, 50, nil, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("history: got %d messages", len(history))
	}
	if len(history[0].Attachments) != 1 {
		t.Errorf("history lost the attachment: %+v", history[0].Attachments)
	}
}

func TestAFileCanBeSentOnItsOwn(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "file-only"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	upload := seedUpload(t, pool, org.ID, ch.ID, org.OwnerID, "solo.txt")

	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "", nil, []uuid.UUID{upload}, false)
	if err != nil {
		t.Fatalf("a file on its own should be a message: %v", err)
	}
	if len(msg.Attachments) != 1 {
		t.Errorf("attachments: %+v", msg.Attachments)
	}
}

func TestAnEmptyMessageWithNoFileIsRefused(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "empty"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "   ", nil, nil, false); err == nil {
		t.Error("an empty message with no attachment was accepted")
	}
}

func TestAMessageCannotClaimSomebodyElsesUpload(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "uploader@example.test", "member")

	name := "not-yours"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	theirs := seedUpload(t, pool, org.ID, ch.ID, other, "private.txt")

	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "mine now", nil,
		[]uuid.UUID{theirs}, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if len(msg.Attachments) != 0 {
		t.Errorf("a message claimed somebody else's upload: %+v", msg.Attachments)
	}
}

func TestAMessageCannotClaimAnUploadFromAnotherChannel(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	here := "here"
	mine, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &here, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	there := "there"
	elsewhere, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &there, "public", nil, nil)
	if err != nil {
		t.Fatalf("create other channel: %v", err)
	}
	upload := seedUpload(t, pool, org.ID, elsewhere.ID, org.OwnerID, "elsewhere.txt")

	msg, err := svc.SendMessage(ctx, org.ID, mine.ID, org.OwnerID, "look", nil,
		[]uuid.UUID{upload}, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if len(msg.Attachments) != 0 {
		t.Errorf("a message pulled in a file from another channel: %+v", msg.Attachments)
	}
}

// ── Direct messages ───────────────────────────────────────────────────────

func TestOpeningAConversationTwiceReturnsTheSameOne(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "dm-other@example.test", "member")

	first, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, other)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	again, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, other)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if first.ID != again.ID {
		t.Error("opening a chat twice started a second conversation")
	}
	// And from the other side too.
	theirSide, err := svc.OpenDirectMessage(ctx, org.ID, other, org.OwnerID)
	if err != nil {
		t.Fatalf("their side: %v", err)
	}
	if theirSide.ID != first.ID {
		t.Error("each side got a different conversation")
	}
}

func TestBothPeopleCanTalkInADirectMessage(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "dm-talk@example.test", "member")

	dm, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, other)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, dm.ID, org.OwnerID, "hello", nil, nil, false); err != nil {
		t.Fatalf("owner send: %v", err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, dm.ID, other, "hi back", nil, nil, false); err != nil {
		t.Fatalf("other send: %v", err)
	}

	history, err := svc.GetMessages(ctx, dm.ID, 50, nil, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 2 {
		t.Errorf("messages: got %d want 2", len(history))
	}
}

func TestNobodyElseCanReadADirectMessage(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "dm-private@example.test", "member")
	nosy := testsupport.SeedUser(t, pool, org, "dm-nosy@example.test", "member")

	dm, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, other)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	if _, err := svc.SendMessage(ctx, org.ID, dm.ID, nosy, "butting in", nil, nil, false); err == nil {
		t.Error("a third party posted in somebody else's conversation")
	}
	channels, err := svc.ListChannels(ctx, org.ID, nosy)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, c := range channels {
		if c.ID == dm.ID {
			t.Error("a third party can see somebody else's conversation")
		}
	}
}

func TestADirectMessageIsNamedAfterTheOtherPerson(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "dm-named@example.test", "member")

	dm, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, other)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	// Each side sees the person they are talking to, not their own name.
	mine, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatalf("list mine: %v", err)
	}
	theirs, err := svc.ListChannels(ctx, org.ID, other)
	if err != nil {
		t.Fatalf("list theirs: %v", err)
	}
	nameIn := func(list []Channel) string {
		for _, c := range list {
			if c.ID == dm.ID && c.Name != nil {
				return *c.Name
			}
		}
		return ""
	}
	if nameIn(mine) == "" || nameIn(theirs) == "" {
		t.Fatalf("a direct message showed no name: mine=%q theirs=%q", nameIn(mine), nameIn(theirs))
	}
	if nameIn(mine) == nameIn(theirs) {
		t.Errorf("both sides saw the same name %q", nameIn(mine))
	}
}

// A conversation with yourself was refused; since 27 Dec 2026 it is your own
// chat (selfchat_test.go), and never a direct message.
func TestAConversationWithYourselfIsYourOwnChatNotADirectMessage(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	c, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, org.OwnerID)
	if err != nil {
		t.Fatalf("open your own chat: %v", err)
	}
	if c.Type == "dm" {
		t.Error("a conversation with yourself was made a direct message")
	}
}

func TestYouCannotStartAConversationAcrossOrganizations(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	theirs := testsupport.SeedOrg(t, pool)

	if _, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, theirs.OwnerID); err == nil {
		t.Error("opened a conversation with another tenant's user")
	}
}

// Both sides of a direct message are its owners, so either could have added a
// third person — which breaks the pair and makes the next "new chat" between
// them start a second conversation.
func TestADirectMessageCannotBeTurnedIntoAGroup(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "dm-pair@example.test", "member")
	third := testsupport.SeedUser(t, pool, org, "dm-third@example.test", "member")

	dm, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, other)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	if err := svc.AddMember(ctx, org.ID, dm.ID, third, "member"); err == nil {
		t.Fatal("a third person was added to a direct message")
	}

	// And the pair still resolves to the same conversation.
	again, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, other)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if again.ID != dm.ID {
		t.Error("the conversation was split in two")
	}
}

// Leaving a public channel used to be undone the moment you looked at it
// again, because opening an org-wide channel joins you to it.
func TestLeavingAPublicChannelSticks(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	member := testsupport.SeedUser(t, pool, org, "leaver@example.test", "member")

	name := "leavable"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !svc.isMember(ctx, ch.ID, member) {
		t.Fatal("they should start in an org-wide channel")
	}

	if err := svc.RemoveMember(ctx, org.ID, ch.ID, member); err != nil {
		t.Fatalf("leave: %v", err)
	}

	// The automatic join must respect the decision.
	joined, err := svc.EnsureMember(ctx, org.ID, ch.ID, member)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if joined || svc.isMember(ctx, ch.ID, member) {
		t.Error("touching the channel put them straight back in")
	}

	// And it is gone from their sidebar.
	channels, err := svc.ListChannels(ctx, org.ID, member)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, c := range channels {
		if c.ID == ch.ID {
			t.Error("a channel they left is still listed")
		}
	}
}

func TestAChannelYouLeftCanBeFoundAndRejoined(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	member := testsupport.SeedUser(t, pool, org, "rejoiner@example.test", "member")

	name := "rejoinable"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.RemoveMember(ctx, org.ID, ch.ID, member); err != nil {
		t.Fatalf("leave: %v", err)
	}

	browsable, err := svc.BrowsableChannels(ctx, org.ID, member)
	if err != nil {
		t.Fatalf("browse: %v", err)
	}
	var found bool
	for _, c := range browsable {
		if c.ID == ch.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("a channel they left cannot be found again")
	}

	if err := svc.RejoinChannel(ctx, org.ID, ch.ID, member); err != nil {
		t.Fatalf("rejoin: %v", err)
	}
	if !svc.isMember(ctx, ch.ID, member) {
		t.Error("rejoining did not put them back")
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch.ID, member, "back", nil, nil, false); err != nil {
		t.Errorf("they cannot post after rejoining: %v", err)
	}
}

// Somebody still in a channel has no business seeing it in the browse list.
func TestBrowseOnlyOffersChannelsYouAreNotIn(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "already-in"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	private := "not-yours"
	priv, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &private, "group", nil, nil)
	if err != nil {
		t.Fatalf("create private: %v", err)
	}
	outsider := testsupport.SeedUser(t, pool, org, "browser@example.test", "member")

	browsable, err := svc.BrowsableChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatalf("browse: %v", err)
	}
	for _, c := range browsable {
		if c.ID == ch.ID {
			t.Error("a channel they are already in was offered")
		}
	}

	// A private channel is never browsable, whoever asks.
	theirs, err := svc.BrowsableChannels(ctx, org.ID, outsider)
	if err != nil {
		t.Fatalf("browse outsider: %v", err)
	}
	for _, c := range theirs {
		if c.ID == priv.ID {
			t.Error("a private channel was offered for browsing")
		}
	}
}

// ── Unread counts ─────────────────────────────────────────────────────────

func unreadFor(t *testing.T, svc *Service, orgID, userID, channelID uuid.UUID) int {
	t.Helper()
	channels, err := svc.ListChannels(context.Background(), orgID, userID)
	if err != nil {
		t.Fatalf("list channels: %v", err)
	}
	for _, c := range channels {
		if c.ID == channelID {
			return c.UnreadCount
		}
	}
	t.Fatalf("channel %s not listed for %s", channelID, userID)
	return 0
}

// Nothing in the app ever marked a channel read, so last_read_at stayed null
// and every message ever sent counted as unread for ever.
func TestReadingAChannelClearsItsUnreadCount(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	reader := testsupport.SeedUser(t, pool, org, "reader@example.test", "member")

	name := "unread"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	first, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "one", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "two", nil, nil, false); err != nil {
		t.Fatalf("send: %v", err)
	}

	if got := unreadFor(t, svc, org.ID, reader, ch.ID); got != 2 {
		t.Errorf("unread before reading: got %d want 2", got)
	}

	// Reading up to the first message clears only that one.
	if err := svc.MarkRead(ctx, ch.ID, reader, first.ID); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if got := unreadFor(t, svc, org.ID, reader, ch.ID); got != 1 {
		t.Errorf("unread after reading the first: got %d want 1", got)
	}

	latest, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "three", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := svc.MarkRead(ctx, ch.ID, reader, latest.ID); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if got := unreadFor(t, svc, org.ID, reader, ch.ID); got != 0 {
		t.Errorf("unread after reading everything: got %d want 0", got)
	}
}

// Your own messages are not news to you.
func TestYourOwnMessagesAreNeverUnread(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "self"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "talking to myself", nil, nil, false); err != nil {
		t.Fatalf("send: %v", err)
	}

	if got := unreadFor(t, svc, org.ID, org.OwnerID, ch.ID); got != 0 {
		t.Errorf("own message counted as unread: got %d", got)
	}
}

// A read marker must not be advanced by a message from somewhere else.
func TestAReadMarkerIsPerChannel(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	reader := testsupport.SeedUser(t, pool, org, "per-channel@example.test", "member")

	here := "here"
	mine, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &here, "public", nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	there := "there"
	other, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &there, "public", nil, nil)
	if err != nil {
		t.Fatalf("create other: %v", err)
	}

	if _, err := svc.SendMessage(ctx, org.ID, mine.ID, org.OwnerID, "unread here", nil, nil, false); err != nil {
		t.Fatalf("send: %v", err)
	}
	elsewhere, err := svc.SendMessage(ctx, org.ID, other.ID, org.OwnerID, "read there", nil, nil, false)
	if err != nil {
		t.Fatalf("send elsewhere: %v", err)
	}

	// Reading the other channel must leave this one untouched.
	if err := svc.MarkRead(ctx, mine.ID, reader, elsewhere.ID); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if got := unreadFor(t, svc, org.ID, reader, mine.ID); got != 1 {
		t.Errorf("a message from another channel cleared this one: got %d want 1", got)
	}
}

// ── Read receipts, editing and deleting ───────────────────────────────────

// The counts on a page are worked out from each member's read marker, once
// per page rather than once per message per member, and have to come out the
// same: everybody who has read as far as a message, never its author.
func TestReadCountsFollowEachMembersMarker(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ahead := testsupport.SeedUser(t, pool, org, "ahead@example.test", "member")
	behind := testsupport.SeedUser(t, pool, org, "behind@example.test", "member")
	testsupport.SeedUser(t, pool, org, "never@example.test", "member")

	name := "markers"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	send := func(from uuid.UUID, text string) *Message {
		t.Helper()
		m, err := svc.SendMessage(ctx, org.ID, ch.ID, from, text, nil, nil, false)
		if err != nil {
			t.Fatalf("send: %v", err)
		}
		return m
	}
	first := send(org.OwnerID, "first")
	second := send(org.OwnerID, "second")
	third := send(ahead, "third, from somebody else")

	if err := svc.MarkRead(ctx, ch.ID, behind, first.ID); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if err := svc.MarkRead(ctx, ch.ID, ahead, third.ID); err != nil {
		t.Fatalf("mark read: %v", err)
	}

	history, err := svc.GetMessages(ctx, ch.ID, 50, nil, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	got := map[uuid.UUID]int{}
	for _, m := range history {
		got[m.ID] = m.ReadCount
	}
	// The owner wrote the first two, so they never count there: the first is
	// read by both readers, the second only by the one who read ahead.
	if got[first.ID] != 2 || got[second.ID] != 1 {
		t.Errorf("read by %d and %d, want 2 and 1", got[first.ID], got[second.ID])
	}
	// Every count, the third's included, agrees with the list of who read it.
	for _, id := range []uuid.UUID{first.ID, second.ID, third.ID} {
		r, err := svc.ReadBy(ctx, org.ID, id)
		if err != nil {
			t.Fatalf("read by: %v", err)
		}
		if len(r) != got[id] {
			t.Errorf("message %s: count %d disagrees with the %d people listed as having read it", id, got[id], len(r))
		}
	}
}

func TestAMessageSaysHowManyPeopleHaveReadIt(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	reader := testsupport.SeedUser(t, pool, org, "receipt-reader@example.test", "member")

	name := "receipts"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "did you see this", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}

	history, err := svc.GetMessages(ctx, ch.ID, 50, nil, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if history[0].ReadCount != 0 {
		t.Errorf("nobody has read it yet, got %d", history[0].ReadCount)
	}

	if err := svc.MarkRead(ctx, ch.ID, reader, msg.ID); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	history, err = svc.GetMessages(ctx, ch.ID, 50, nil, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if history[0].ReadCount != 1 {
		t.Errorf("read count: got %d want 1", history[0].ReadCount)
	}

	who, err := svc.ReadBy(ctx, org.ID, msg.ID)
	if err != nil {
		t.Fatalf("read by: %v", err)
	}
	if len(who) != 1 || who[0].UserID != reader {
		t.Fatalf("wrong readers: %+v", who)
	}
	if who[0].Name == "" {
		t.Error("a reader should be named")
	}
}

// You have obviously read your own message; counting yourself would make every
// message look read the moment it was sent.
func TestTheAuthorIsNotCountedAsHavingReadTheirOwnMessage(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "self-read"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "hello", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := svc.MarkRead(ctx, ch.ID, org.OwnerID, msg.ID); err != nil {
		t.Fatalf("mark read: %v", err)
	}

	who, err := svc.ReadBy(ctx, org.ID, msg.ID)
	if err != nil {
		t.Fatalf("read by: %v", err)
	}
	if len(who) != 0 {
		t.Errorf("the author was counted: %+v", who)
	}
}

func TestADeletedMessageKeepsItsPlaceWithoutItsContents(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "deletions"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "something regrettable", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := svc.DeleteMessage(ctx, msg.ID, org.OwnerID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	history, err := svc.GetMessages(ctx, ch.ID, 50, nil, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("a deleted message should keep its place, got %d messages", len(history))
	}
	if history[0].DeletedAt == nil {
		t.Error("it should be marked as deleted")
	}
	if history[0].Content != "" {
		t.Errorf("the contents should be gone, got %q", history[0].Content)
	}
}

func TestAMessageCanBeEditedForAWhileAndThenNot(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "edits"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "teh typo", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}

	if err := svc.EditMessage(ctx, msg.ID, org.OwnerID, "the typo"); err != nil {
		t.Fatalf("edit straight away: %v", err)
	}
	history, err := svc.GetMessages(ctx, ch.ID, 50, nil, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if history[0].Content != "the typo" {
		t.Errorf("the edit did not take: %q", history[0].Content)
	}
	if history[0].EditedAt == nil {
		t.Error("an edited message should say so")
	}

	// Once the window has passed, the conversation stops changing underneath
	// the people who have already read it.
	if _, err := pool.Exec(ctx,
		`UPDATE messages SET created_at = NOW() - INTERVAL '10 minutes' WHERE id = $1`, msg.ID); err != nil {
		t.Fatalf("age the message: %v", err)
	}
	if err := svc.EditMessage(ctx, msg.ID, org.OwnerID, "too late"); err == nil {
		t.Error("an old message was edited")
	}
}

func TestADeletedMessageCannotBeEdited(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "edit-deleted"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	msg, err := svc.SendMessage(ctx, org.ID, ch.ID, org.OwnerID, "gone", nil, nil, false)
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if err := svc.DeleteMessage(ctx, msg.ID, org.OwnerID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := svc.EditMessage(ctx, msg.ID, org.OwnerID, "back again"); err == nil {
		t.Error("a deleted message was edited back into existence")
	}
}

// The conversation list shows the other person's availability, which needs
// their id and not only their name.
func TestADirectMessageCarriesTheOtherPersonsId(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "counterpart@example.test", "member")

	dm, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, other)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	mine, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var found *Channel
	for i := range mine {
		if mine[i].ID == dm.ID {
			found = &mine[i]
		}
	}
	if found == nil {
		t.Fatal("the conversation is missing")
	}
	if found.CounterpartID == nil || *found.CounterpartID != other {
		t.Errorf("wrong counterpart: %+v", found.CounterpartID)
	}

	// And from their side it is the other way round.
	theirs, err := svc.ListChannels(ctx, org.ID, other)
	if err != nil {
		t.Fatalf("list theirs: %v", err)
	}
	for _, c := range theirs {
		if c.ID == dm.ID {
			if c.CounterpartID == nil || *c.CounterpartID != org.OwnerID {
				t.Errorf("their side points at the wrong person: %+v", c.CounterpartID)
			}
		}
	}
}

// A channel is a room, not a person, so it has no counterpart.
func TestAChannelHasNoCounterpart(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	name := "roomy"
	ch, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &name, "public", nil, nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	channels, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, c := range channels {
		if c.ID == ch.ID && c.CounterpartID != nil {
			t.Errorf("a channel should have no counterpart, got %v", c.CounterpartID)
		}
	}
}

// A missed call has to land somewhere the person will actually look, and the
// conversation with whoever called is that place — even if they have never
// spoken before.
func TestAMissedCallIsWrittenIntoTheConversationAsAnEvent(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "was-away@example.test", "member")

	written, err := svc.RecordCallEvent(ctx, org.ID, org.OwnerID, other, "Missed call")
	if err != nil {
		t.Fatalf("record: %v", err)
	}

	dm, err := svc.OpenDirectMessage(ctx, org.ID, other, org.OwnerID)
	if err != nil {
		t.Fatalf("open the conversation: %v", err)
	}
	// The conversation it names is the one whoever called will be taken to, so
	// it has to be the same one either of them would open by hand.
	if written != dm.ID {
		t.Errorf("the note went to %v but their conversation is %v", written, dm.ID)
	}
	history, err := svc.GetMessages(ctx, dm.ID, 10, nil, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("the missed call should be in the conversation, got %d messages", len(history))
	}
	if history[0].Content != "Missed call" {
		t.Errorf("unexpected note: %q", history[0].Content)
	}
	// Marked as something that happened, not something the caller said —
	// otherwise it reads as a message from them and invites a reply.
	if history[0].Kind != "event" {
		t.Errorf("a missed call is an event, got kind %q", history[0].Kind)
	}
	if history[0].UserID != org.OwnerID {
		t.Errorf("the note should name who called, got %v", history[0].UserID)
	}
}

// Everything written before events existed, and everything anybody types, is
// an ordinary message. Nothing should come back with an empty kind.
func TestAnOrdinaryMessageIsNotAnEvent(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID)

	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "hello", nil, nil, false); err != nil {
		t.Fatalf("send: %v", err)
	}
	history, err := svc.GetMessages(ctx, ch, 10, nil, nil)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if history[0].Kind != "user" {
		t.Errorf("something somebody typed is a message, got kind %q", history[0].Kind)
	}
}

// pushedTo records who a message would have reached on their devices.
//
// Notifying happens off the request path, so a test has to wait for it rather
// than read it the instant SendMessage returns.
type pushedTo struct {
	mu         sync.Mutex
	recipients []uuid.UUID
	payloads   []protocol.Push
	arrived    chan struct{}
}

func newPushedTo() *pushedTo {
	return &pushedTo{arrived: make(chan struct{}, 8)}
}

// wait blocks until another push has been made, and fails rather than hanging.
func (p *pushedTo) wait(t *testing.T) protocol.Push {
	t.Helper()
	select {
	case <-p.arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was notified about the message")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.payloads[len(p.payloads)-1]
}

func (p *pushedTo) seen() ([]uuid.UUID, []protocol.Push) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]uuid.UUID(nil), p.recipients...), append([]protocol.Push(nil), p.payloads...)
}

func (p *pushedTo) Notify(context.Context, uuid.UUID, uuid.UUID, string, string, string, map[string]any) error {
	return nil
}
func (p *pushedTo) NotifyMany(context.Context, uuid.UUID, []uuid.UUID, string, string, string, map[string]any) error {
	return nil
}
func (p *pushedTo) PushToUsers(_ context.Context, userIDs []uuid.UUID, payload protocol.Push) {
	p.mu.Lock()
	p.recipients = append(p.recipients, userIDs...)
	p.payloads = append(p.payloads, payload)
	p.mu.Unlock()
	select {
	case p.arrived <- struct{}{}:
	default:
	}
}

// A message that only arrives if you happen to be looking is not a message, so
// everybody else in the conversation is reached on their devices.
func TestAMessageReachesEverybodyElseInTheChannel(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "gets-told@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID, other)

	pushes := newPushedTo()
	svc.SetNotifier(pushes)

	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "the build is broken", nil, nil, false); err != nil {
		t.Fatalf("send: %v", err)
	}
	got := pushes.wait(t)

	recipients, _ := pushes.seen()
	if len(recipients) != 1 || recipients[0] != other {
		t.Fatalf("only the other member should be told, got %v", recipients)
	}
	// The sender is looking at what they just wrote.
	for _, r := range recipients {
		if r == org.OwnerID {
			t.Error("nobody should be notified about their own message")
		}
	}
	if got.Title != "#general" {
		t.Errorf("a channel message should name the channel, got %q", got.Title)
	}
	if !strings.Contains(got.Body, "the build is broken") {
		t.Errorf("the message should be quoted, got %q", got.Body)
	}
	// One notification per conversation, replaced as it goes on.
	if got.Tag != "chat-"+ch.String() {
		t.Errorf("unexpected tag %q", got.Tag)
	}
	if got.Data["url"] != "/chat/"+ch.String() {
		t.Errorf("tapping it should open the conversation, got %v", got.Data["url"])
	}
}

// In a direct message the person is the conversation, so naming the channel
// would say "#" and nothing else.
func TestADirectMessageIsAnnouncedByWhoSentIt(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "dm-push@example.test", "member")

	pushes := newPushedTo()
	svc.SetNotifier(pushes)

	dm, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, other)
	if err != nil {
		t.Fatalf("open dm: %v", err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, dm.ID, org.OwnerID, "are you around?", nil, nil, false); err != nil {
		t.Fatalf("send: %v", err)
	}
	got := pushes.wait(t)
	if strings.HasPrefix(got.Title, "#") {
		t.Errorf("a direct message is from a person, not a channel: %q", got.Title)
	}
	if got.Body != "are you around?" {
		t.Errorf("it should not repeat the name in the body, got %q", got.Body)
	}
}

// A wall of text does not belong on a lock screen, and a file on its own still
// has to say something.
func TestWhatADeviceIsShownIsShortAndNeverEmpty(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "brevity@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "general", org.OwnerID, other)

	pushes := newPushedTo()
	svc.SetNotifier(pushes)

	long := strings.Repeat("a very long thought ", 60)
	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, long, nil, nil, false); err != nil {
		t.Fatalf("send: %v", err)
	}
	summary := pushes.wait(t).Body
	if len([]rune(summary)) >= len([]rune(long)) {
		t.Errorf("a wall of text should be cut down, got %d characters", len([]rune(summary)))
	}
	// Saying it was cut, rather than stopping mid-word as though that was all.
	if !strings.HasSuffix(summary, "…") {
		t.Errorf("a shortened message should show that it was: %q", summary)
	}

	// A file on its own is a message, and an empty notification says nothing.
	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "", nil,
		[]uuid.UUID{seedUpload(t, pool, org.ID, ch, org.OwnerID, "notes.txt")}, false); err != nil {
		t.Fatalf("send a file: %v", err)
	}
	last := pushes.wait(t).Body
	if !strings.Contains(last, "Sent a file") {
		t.Errorf("a message that is only a file should say so, got %q", last)
	}
}

// ── Product gaps, December: channel names (section 2) ─────────────────────

// asRoles is asMember with the caller's roles chosen, for the announcement
// channel, which needs somebody who administers channels.
func asRoles(t *testing.T, svc *Service, orgID, userID uuid.UUID, roles ...string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", orgID.String())
		c.Set("user_id", userID.String())
		c.Set("user_roles", roles)
		c.Next()
	})
	RegisterRoutes(api, svc)
	return r
}

type fieldAnswer struct {
	Code   int
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields"`
	ID     uuid.UUID         `json:"id"`
	Body   string
}

func sendJSON(t *testing.T, r *gin.Engine, method, path, body string) fieldAnswer {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var out fieldAnswer
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	out.Code = w.Code
	out.Body = w.Body.String()
	return out
}

func createNamed(t *testing.T, r *gin.Engine, kind, name string) fieldAnswer {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"type": kind, "name": name})
	return sendJSON(t, r, http.MethodPost, "/api/channels", string(raw))
}

// Section 2, criterion 3.
func TestAChannelNameIsUniqueInItsOrganization(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedOrg(t, pool)
	member := testsupport.SeedUser(t, pool, org, "uniq-"+uuid.NewString()[:8]+"@example.test", "member")
	owner := asMember(t, svc, org.ID.String(), org.OwnerID.String())
	anybody := asMember(t, svc, org.ID.String(), member.String())

	if got := createNamed(t, owner, "group", "design"); got.Code != http.StatusCreated {
		t.Fatalf("the first design: got %d %s", got.Code, got.Body)
	}
	for _, name := range []string{"design", " design "} {
		got := createNamed(t, anybody, "group", name)
		if got.Code != http.StatusConflict {
			t.Errorf("creating %q: want 409, got %d %s", name, got.Code, got.Body)
		}
		if !strings.Contains(strings.ToLower(got.Fields["name"]), "already") {
			t.Errorf("creating %q: fields.name should say the name is taken, got %q", name, got.Fields["name"])
		}
	}
	// A public channel shares the same names.
	if got := createNamed(t, anybody, "public", "design"); got.Code != http.StatusConflict {
		t.Errorf("a public channel called design: want 409, got %d %s", got.Code, got.Body)
	}

	// Renaming another channel onto the name is refused the same way.
	mine := createNamed(t, anybody, "group", "marketing")
	if mine.Code != http.StatusCreated {
		t.Fatalf("create marketing: %d %s", mine.Code, mine.Body)
	}
	got := sendJSON(t, anybody, http.MethodPatch, "/api/channels/"+mine.ID.String(), `{"name":"design"}`)
	if got.Code != http.StatusConflict || got.Fields["name"] == "" {
		t.Errorf("renaming onto design: want 409 with fields.name, got %d %s", got.Code, got.Body)
	}
	// Sending a channel its own name is not a clash with itself.
	if got := sendJSON(t, anybody, http.MethodPatch, "/api/channels/"+mine.ID.String(), `{"name":"marketing"}`); got.Code != http.StatusOK {
		t.Errorf("renaming marketing to marketing: want 200, got %d %s", got.Code, got.Body)
	}

	// Another organization has its own names.
	if got := createNamed(t, asMember(t, svc, other.ID.String(), other.OwnerID.String()), "group", "design"); got.Code != http.StatusCreated {
		t.Errorf("design in another organization: want 201, got %d %s", got.Code, got.Body)
	}
}

// Section 2, criterion 4.
func TestATakenPrivateNameSaysOnlyThatItIsTaken(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	outsider := testsupport.SeedUser(t, pool, org, "outside-payroll-"+uuid.NewString()[:8]+"@example.test", "member")

	payroll := "payroll"
	if _, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &payroll, "group", nil, nil); err != nil {
		t.Fatalf("create payroll: %v", err)
	}
	var ownerName string
	if err := pool.QueryRow(ctx, `SELECT name FROM users WHERE id = $1`, org.OwnerID).Scan(&ownerName); err != nil {
		t.Fatalf("owner name: %v", err)
	}

	got := createNamed(t, asMember(t, svc, org.ID.String(), outsider.String()), "group", "payroll")
	if got.Code != http.StatusConflict {
		t.Fatalf("want 409, got %d %s", got.Code, got.Body)
	}
	if got.Fields["name"] == "" {
		t.Errorf("fields.name should say the name is taken: %s", got.Body)
	}
	lower := strings.ToLower(got.Body)
	for _, leak := range []string{"private", "group", "member", strings.ToLower(ownerName)} {
		if leak != "" && strings.Contains(lower, leak) {
			t.Errorf("the refusal says %q: %s", leak, got.Body)
		}
	}
}

// Section 2, criterion 5.
func TestAChannelNeedsANameOfAtMost80Characters(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "dm-80-"+uuid.NewString()[:8]+"@example.test", "member")
	r := asRoles(t, svc, org.ID, org.OwnerID, "owner")

	for _, kind := range []string{"group", "public", "announcement"} {
		for _, tc := range []struct{ what, body string }{
			{"no name", `{"type":"` + kind + `"}`},
			{"an empty name", `{"type":"` + kind + `","name":""}`},
			{"only spaces", `{"type":"` + kind + `","name":"    "}`},
			{"81 characters", `{"type":"` + kind + `","name":"` + strings.Repeat("n", 81) + `"}`},
		} {
			got := sendJSON(t, r, http.MethodPost, "/api/channels", tc.body)
			if got.Code != http.StatusBadRequest {
				t.Errorf("%s with %s: want 400, got %d %s", kind, tc.what, got.Code, got.Body)
			}
			if got.Fields["name"] == "" {
				t.Errorf("%s with %s: fields.name should say what is wrong, got %s", kind, tc.what, got.Body)
			}
		}
		exact := kind[:1] + strings.Repeat("x", 79)
		if got := createNamed(t, r, kind, exact); got.Code != http.StatusCreated {
			t.Errorf("%s with exactly 80 characters: want 201, got %d %s", kind, got.Code, got.Body)
		}
	}
	// "At most 80 characters." is the sentence the client shows too.
	got := createNamed(t, r, "group", strings.Repeat("y", 81))
	if got.Fields["name"] != "At most 80 characters." {
		t.Errorf("81 characters: want %q, got %q", "At most 80 characters.", got.Fields["name"])
	}

	// A direct message still needs no name.
	if got := sendJSON(t, r, http.MethodPost, "/api/channels/direct", `{"userId":"`+other.String()+`"}`); got.Code != http.StatusOK && got.Code != http.StatusCreated {
		t.Errorf("a direct message: want 200 or 201, got %d %s", got.Code, got.Body)
	}
}

// Section 2, criterion 6.
func TestTwoPeopleCreatingTheSameNameAtOnceGetOneChannel(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	second := testsupport.SeedUser(t, pool, org, "race-"+uuid.NewString()[:8]+"@example.test", "member")
	routers := []*gin.Engine{
		asMember(t, svc, org.ID.String(), org.OwnerID.String()),
		asMember(t, svc, org.ID.String(), second.String()),
	}

	for round := 0; round < 5; round++ {
		name := fmt.Sprintf("launch-%d", round)
		codes := make([]int, len(routers))
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i, r := range routers {
			wg.Add(1)
			go func(i int, r *gin.Engine) {
				defer wg.Done()
				<-start
				codes[i] = createNamed(t, r, "group", name).Code
			}(i, r)
		}
		close(start)
		wg.Wait()

		created, conflicted := 0, 0
		for _, c := range codes {
			switch c {
			case http.StatusCreated:
				created++
			case http.StatusConflict:
				conflicted++
			}
		}
		if created != 1 || conflicted != 1 {
			t.Errorf("%s: want one 201 and one 409, got %v", name, codes)
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM channels WHERE org_id = $1 AND lower(name) = $2`, org.ID, name).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		if n != 1 {
			t.Errorf("%s: want exactly one channel, got %d", name, n)
		}
	}
}

// Channels that already share a name, or have one from before the slug rule,
// are left alone: resending a channel's own name (with spaces around it) is
// not a rename, so it is not refused.
func TestResendingAChannelsOwnNameIsNotARename(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	first, second := "design", "other"
	if _, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &first, "group", nil, nil); err != nil {
		t.Fatalf("create a: %v", err)
	}
	b, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &second, "group", nil, nil)
	if err != nil {
		t.Fatalf("create b: %v", err)
	}
	// Old data: b now shares a's name.
	if _, err := pool.Exec(ctx, `UPDATE channels SET name = 'design' WHERE id = $1`, b.ID); err != nil {
		t.Fatalf("seed duplicate: %v", err)
	}

	same := "  design "
	desc := "about design"
	if _, err := svc.UpdateChannel(ctx, org.ID, b.ID, &same, &desc, nil); err != nil {
		t.Fatalf("resending its own name should pass: %v", err)
	}
	// An old name that is not a slug may be sent back too.
	if _, err := pool.Exec(ctx, `UPDATE channels SET name = 'Old Design' WHERE id = $1`, b.ID); err != nil {
		t.Fatalf("seed an old name: %v", err)
	}
	old := "Old Design"
	if _, err := svc.UpdateChannel(ctx, org.ID, b.ID, &old, &desc, nil); err != nil {
		t.Fatalf("resending its own old name should pass: %v", err)
	}
	// A real rename onto another channel's name is still refused.
	other := "design"
	third := "third"
	c, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &third, "group", nil, nil)
	if err != nil {
		t.Fatalf("create c: %v", err)
	}
	if _, err := svc.UpdateChannel(ctx, org.ID, c.ID, &other, nil, nil); err == nil {
		t.Error("renaming onto a taken name should be refused")
	}
}

// A channel's name is a slug like team-design. The server refuses anything
// else, on create and on rename, and converts nothing: the browser does that
// as the name is typed.
func TestAChannelNameMustBeASlug(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	r := asRoles(t, svc, org.ID, org.OwnerID, "owner")

	for _, name := range []string{"Team Design", "team design", "Team-design", "team_design", "team--design", "-team", "team-", "café", "#general", "टीम"} {
		got := createNamed(t, r, "group", name)
		if got.Code != http.StatusBadRequest || got.Fields["name"] != ChannelNameFormatMessage {
			t.Errorf("creating %q: want 400 with %q, got %d %s", name, ChannelNameFormatMessage, got.Code, got.Body)
		}
	}
	if ChannelNameFormatMessage != "Use lowercase letters, numbers and hyphens, like team-design." {
		t.Errorf("the browser shows the same words: %q", ChannelNameFormatMessage)
	}
	for _, name := range []string{"team-design", "proj-q4-launch", "help-it", "2026"} {
		if got := createNamed(t, r, "public", name); got.Code != http.StatusCreated {
			t.Errorf("creating %q: want 201, got %d %s", name, got.Code, got.Body)
		}
	}

	mine := createNamed(t, r, "group", "launch")
	if mine.Code != http.StatusCreated {
		t.Fatalf("create launch: %d %s", mine.Code, mine.Body)
	}
	got := sendJSON(t, r, http.MethodPatch, "/api/channels/"+mine.ID.String(), `{"name":"Big Launch"}`)
	if got.Code != http.StatusBadRequest || got.Fields["name"] != ChannelNameFormatMessage {
		t.Errorf("renaming to Big Launch: want 400 with the format message, got %d %s", got.Code, got.Body)
	}
	got = sendJSON(t, r, http.MethodPatch, "/api/channels/"+mine.ID.String(), `{"name":"big-launch"}`)
	if got.Code != http.StatusOK {
		t.Errorf("renaming to big-launch: want 200, got %d %s", got.Code, got.Body)
	}
	var name string
	if err := pool.QueryRow(context.Background(), `SELECT name FROM channels WHERE id = $1`, mine.ID).Scan(&name); err != nil || name != "big-launch" {
		t.Errorf("the new name is kept as sent: %q %v", name, err)
	}
}

// Only channels people name can be renamed. A direct message and a person's
// own chat are shown with a person's name, and a feed conversation with the
// feed's, so a PATCH that names one is refused; the other settings a PATCH
// carries still work on a direct message and a feed conversation.
func TestOnlyANamedChannelCanBeRenamed(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	other := testsupport.SeedUser(t, pool, org, "rename-dm-"+uuid.NewString()[:8]+"@example.test", "member")
	r := asRoles(t, svc, org.ID, org.OwnerID, "owner")

	dm := sendJSON(t, r, http.MethodPost, "/api/channels/direct", `{"userId":"`+other.String()+`"}`)
	if dm.Code != http.StatusOK && dm.Code != http.StatusCreated {
		t.Fatalf("open a direct message: %d %s", dm.Code, dm.Body)
	}
	feed, self := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO channels (id, org_id, name, type, created_by, is_private) VALUES
		  ($1, $3, 'Tekton', 'feed', $4, true), ($2, $3, NULL, 'self', $4, true)
	`, feed, self, org.ID, org.OwnerID); err != nil {
		t.Fatalf("seed a feed conversation and a self chat: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO channel_members (channel_id, user_id, role) VALUES ($1, $3, 'member'), ($2, $3, 'owner')
	`, feed, self, org.OwnerID); err != nil {
		t.Fatalf("seed their members: %v", err)
	}

	for _, tc := range []struct {
		kind string
		id   uuid.UUID
	}{{"dm", dm.ID}, {"feed", feed}, {"self", self}} {
		got := sendJSON(t, r, http.MethodPatch, "/api/channels/"+tc.id.String(), `{"name":"renamed"}`)
		if got.Code != http.StatusBadRequest {
			t.Errorf("renaming a %s: want 400, got %d %s", tc.kind, got.Code, got.Body)
		}
		if tc.kind != "self" && got.Fields["name"] != ConversationNameMessage {
			t.Errorf("renaming a %s: fields.name should be %q, got %s", tc.kind, ConversationNameMessage, got.Body)
		}
		var name *string
		if err := pool.QueryRow(ctx, `SELECT name FROM channels WHERE id = $1`, tc.id).Scan(&name); err != nil {
			t.Fatal(err)
		}
		if name != nil && *name == "renamed" {
			t.Errorf("a %s was renamed", tc.kind)
		}
	}

	// Its other settings still change.
	for _, tc := range []struct {
		kind string
		id   uuid.UUID
	}{{"dm", dm.ID}, {"feed", feed}} {
		got := sendJSON(t, r, http.MethodPatch, "/api/channels/"+tc.id.String(), `{"description":"kept"}`)
		if got.Code != http.StatusOK {
			t.Errorf("describing a %s: want 200, got %d %s", tc.kind, got.Code, got.Body)
		}
	}
}
