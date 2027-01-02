package chat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/pkg/protocol"
)

// ── Red mention counts ────────────────────────────────────────────────────
//
// The conversation list shows, beside a conversation, how many unread
// messages name you: red, where the plain count says only that something is
// new. Reading the conversation clears it, as it clears the plain count.

func mentionCountOf(t *testing.T, svc *Service, orgID, userID, channelID uuid.UUID) int {
	t.Helper()
	list, err := svc.ListChannels(context.Background(), orgID, userID)
	if err != nil {
		t.Fatalf("list channels: %v", err)
	}
	for _, c := range list {
		if c.ID == channelID {
			return c.MentionCount
		}
	}
	t.Fatalf("channel %v not listed", channelID)
	return 0
}

func TestAnUnreadMentionCountsForThePersonNamed(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice-mc@example.test", "member")
	bob := testsupport.SeedUser(t, pool, org, "bob-mc@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "release", org.OwnerID, alice, bob)

	svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "@alice-mc can you check?", nil, nil, false)
	last, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "and again @Alice-MC, please", nil, nil, false)
	svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "nothing for anybody", nil, nil, false)

	if got := mentionCountOf(t, svc, org.ID, alice, ch); got != 2 {
		t.Errorf("Alice: want 2 unread mentions, got %d", got)
	}
	if got := mentionCountOf(t, svc, org.ID, bob, ch); got != 0 {
		t.Errorf("Bob was not named: want 0, got %d", got)
	}
	// The sender is never counted as mentioning themselves.
	svc.SendMessage(ctx, org.ID, ch, alice, "I am @alice-mc", nil, nil, false)
	if got := mentionCountOf(t, svc, org.ID, alice, ch); got != 2 {
		t.Errorf("Alice naming herself: want still 2, got %d", got)
	}

	if err := svc.MarkRead(ctx, ch, alice, last.ID); err != nil {
		t.Fatal(err)
	}
	if got := mentionCountOf(t, svc, org.ID, alice, ch); got != 0 {
		t.Errorf("after reading: want 0, got %d", got)
	}
}

func TestADeletedMentionNoLongerCounts(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice-mcdel@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "release", org.OwnerID, alice)

	msg, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "@alice-mcdel look", nil, nil, false)
	if got := mentionCountOf(t, svc, org.ID, alice, ch); got != 1 {
		t.Fatalf("want 1 before the delete, got %d", got)
	}
	if err := svc.DeleteMessage(ctx, msg.ID, org.OwnerID); err != nil {
		t.Fatal(err)
	}
	if got := mentionCountOf(t, svc, org.ID, alice, ch); got != 0 {
		t.Errorf("want 0 once the message is deleted, got %d", got)
	}
}

// An edit that names somebody new counts for them, and one that takes a name
// out stops counting for them.
func TestAnEditChangesWhoAMessageMentions(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice-mcedit@example.test", "member")
	bob := testsupport.SeedUser(t, pool, org, "bob-mcedit@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "release", org.OwnerID, alice, bob)

	msg, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "@alice-mcedit look", nil, nil, false)
	if err := svc.EditMessage(ctx, msg.ID, org.OwnerID, "@bob-mcedit look"); err != nil {
		t.Fatal(err)
	}
	if got := mentionCountOf(t, svc, org.ID, alice, ch); got != 0 {
		t.Errorf("Alice no longer named: want 0, got %d", got)
	}
	if got := mentionCountOf(t, svc, org.ID, bob, ch); got != 1 {
		t.Errorf("Bob named by the edit: want 1, got %d", got)
	}
}

// A mention in a thread reply counts until the thread is read; reading the
// channel timeline alone does not clear it, because the reply is not on it.
func TestAMentionInAThreadCountsUntilTheThreadIsRead(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice-mcthread@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "release", org.OwnerID, alice)

	root, _ := svc.SendMessage(ctx, org.ID, ch, alice, "question", nil, nil, false)
	reply, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "@alice-mcthread answer", &root.ID, nil, false)
	if got := mentionCountOf(t, svc, org.ID, alice, ch); got != 1 {
		t.Fatalf("want the thread mention counted, got %d", got)
	}
	if err := svc.MarkThreadRead(ctx, org.ID, alice, reply.ID); err != nil {
		t.Fatal(err)
	}
	if got := mentionCountOf(t, svc, org.ID, alice, ch); got != 0 {
		t.Errorf("after reading the thread: want 0, got %d", got)
	}
}

// The live frame for a new message says who it names, so each of their
// conversation lists can move its red count without asking the server.
func TestTheLiveMessageSaysWhoItMentions(t *testing.T) {
	pool := testsupport.DB(t)
	rec := &channelFrames{}
	svc := NewService(pool, nil)
	svc.SetBroadcaster(rec)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice-mclive@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "release", org.OwnerID, alice)

	if _, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "@alice-mclive hi", nil, nil, false); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, f := range rec.frames() {
		if f.msg.Type != protocol.TypeChatMessage {
			continue
		}
		var p protocol.ChatMessagePayload
		if err := json.Unmarshal(f.msg.Payload, &p); err != nil {
			t.Fatal(err)
		}
		found = true
		if len(p.Message.Mentions) != 1 || p.Message.Mentions[0] != alice.String() {
			t.Errorf("want the frame to name Alice, got %v", p.Message.Mentions)
		}
	}
	if !found {
		t.Fatal("no chat.message frame was broadcast")
	}
}

// The list says how much of the red count is in threads, so a client that
// clears the conversation's count on reading its timeline can keep what is
// still waiting in a thread rather than drop it until the next read.
func TestTheListSaysHowManyMentionsAreInThreads(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice-mcsplit@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "release", org.OwnerID, alice)

	root, _ := svc.SendMessage(ctx, org.ID, ch, alice, "question", nil, nil, false)
	svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "@alice-mcsplit answer", &root.ID, nil, false)
	last, _ := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "@alice-mcsplit and here", nil, nil, false)

	channelOf := func() Channel {
		list, err := svc.ListChannels(ctx, org.ID, alice)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range list {
			if c.ID == ch {
				return c
			}
		}
		t.Fatal("not listed")
		return Channel{}
	}
	if c := channelOf(); c.MentionCount != 2 || c.ThreadMentionCount != 1 {
		t.Fatalf("want 2 mentions, 1 in a thread; got %d, %d", c.MentionCount, c.ThreadMentionCount)
	}
	if err := svc.MarkRead(ctx, ch, alice, last.ID); err != nil {
		t.Fatal(err)
	}
	if c := channelOf(); c.MentionCount != 1 || c.ThreadMentionCount != 1 {
		t.Errorf("after reading the timeline: want 1 left, in the thread; got %d, %d", c.MentionCount, c.ThreadMentionCount)
	}
}

// An edit's live frame says who the message names now, so a list that
// counted it can correct its red count without waiting for the next read.
func TestTheLiveEditSaysWhoItMentionsNow(t *testing.T) {
	pool := testsupport.DB(t)
	rec := &channelFrames{}
	svc := NewService(pool, nil)
	svc.SetBroadcaster(rec)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice-mcedit@example.test", "member")
	bob := testsupport.SeedUser(t, pool, org, "bob-mcedit@example.test", "member")
	ch := testsupport.SeedChannel(t, pool, org, "release", org.OwnerID, alice, bob)

	msg, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "@alice-mcedit hi", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.EditMessage(ctx, msg.ID, org.OwnerID, "@bob-mcedit hi"); err != nil {
		t.Fatal(err)
	}
	var edit *protocol.MessageData
	for _, f := range rec.frames() {
		if f.msg.Type != protocol.TypeChatMessage {
			continue
		}
		var p protocol.ChatMessagePayload
		if err := json.Unmarshal(f.msg.Payload, &p); err != nil {
			t.Fatal(err)
		}
		if p.Message.EditedAt != nil {
			m := p.Message
			edit = &m
		}
	}
	if edit == nil {
		t.Fatal("no edit frame was broadcast")
	}
	if len(edit.Mentions) != 1 || edit.Mentions[0] != bob.String() {
		t.Errorf("want the edit frame to name Bob alone, got %v", edit.Mentions)
	}
}
