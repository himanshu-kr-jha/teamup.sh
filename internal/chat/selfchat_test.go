package chat

// Your own chat (owner, 27 Dec 2026): every person has a conversation with
// themselves, as WhatsApp's "Message yourself", shown as "<name> (You)" and
// pinned at the top of their conversations. Written before the build.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/pkg/protocol"
)

// everythingNotifier records every notification and push, whatever its kind.
type everythingNotifier struct {
	mu     sync.Mutex
	bell   []uuid.UUID
	pushed []uuid.UUID
}

func (n *everythingNotifier) Notify(_ context.Context, _ uuid.UUID, userID uuid.UUID, _, _, _ string, _ map[string]any) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.bell = append(n.bell, userID)
	return nil
}

func (n *everythingNotifier) NotifyMany(_ context.Context, _ uuid.UUID, userIDs []uuid.UUID, _, _, _ string, _ map[string]any) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.bell = append(n.bell, userIDs...)
	return nil
}

func (n *everythingNotifier) PushToUsers(_ context.Context, userIDs []uuid.UUID, _ protocol.Push) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.pushed = append(n.pushed, userIDs...)
}

func (n *everythingNotifier) counts() (int, int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.bell), len(n.pushed)
}

func TestYouCanOpenAChatWithYourselfAndItIsTheSameEveryTime(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	if _, err := pool.Exec(ctx, `UPDATE users SET name = 'Olivia Owner' WHERE id = $1`, org.OwnerID); err != nil {
		t.Fatal(err)
	}

	first, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, org.OwnerID)
	if err != nil {
		t.Fatalf("open your own chat: %v", err)
	}
	if first.Type != SelfChannelType {
		t.Errorf("type: got %q want %q", first.Type, SelfChannelType)
	}
	if first.Name == nil || *first.Name != "Olivia Owner (You)" {
		t.Errorf("name: got %v want Olivia Owner (You)", first.Name)
	}
	if first.MemberCount != 1 {
		t.Errorf("members: got %d want 1, only you", first.MemberCount)
	}
	again, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, org.OwnerID)
	if err != nil {
		t.Fatalf("open it again: %v", err)
	}
	if again.ID != first.ID {
		t.Errorf("a second chat with yourself was made: %s then %s", first.ID, again.ID)
	}

	// Opened at once from two places, it is still one chat.
	other := testsupport.SeedUser(t, pool, org, "racer@example.com", "member")
	var wg sync.WaitGroup
	ids := make([]uuid.UUID, 8)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c, err := svc.OpenDirectMessage(ctx, org.ID, other, other)
			if err != nil {
				t.Errorf("open at once: %v", err)
				return
			}
			ids[i] = c.ID
		}(i)
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] {
			t.Fatalf("opened at once, two chats with yourself were made: %v", ids)
		}
	}
}

func TestYourOwnChatIsListedFirstWithoutOpeningIt(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	if _, err := pool.Exec(ctx, `UPDATE users SET name = 'Olivia Owner' WHERE id = $1`, org.OwnerID); err != nil {
		t.Fatal(err)
	}
	alice := testsupport.SeedUser(t, pool, org, "alice@example.com", "member")
	room := testsupport.SeedChannel(t, pool, org, "busy-room", org.OwnerID, alice)
	if _, err := svc.SendMessage(ctx, org.ID, room, alice, "the newest message anywhere", nil, nil, false); err != nil {
		t.Fatal(err)
	}

	list, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 2 {
		t.Fatalf("want your own chat and the room, got %d", len(list))
	}
	mine := list[0]
	if mine.Type != SelfChannelType || mine.Name == nil || *mine.Name != "Olivia Owner (You)" {
		t.Fatalf("your own chat first, named for you: got %s %v", mine.Type, mine.Name)
	}
	if mine.CounterpartID == nil || *mine.CounterpartID != org.OwnerID {
		t.Errorf("its picture is yours: counterpart %v", mine.CounterpartID)
	}
	selfChats := 0
	for _, c := range list {
		if c.Type == SelfChannelType {
			selfChats++
		}
	}
	if selfChats != 1 {
		t.Errorf("one chat with yourself, got %d", selfChats)
	}

	// Alice sees her own, not Olivia's.
	theirs, err := svc.ListChannels(ctx, org.ID, alice)
	if err != nil {
		t.Fatal(err)
	}
	if theirs[0].Type != SelfChannelType || theirs[0].ID == mine.ID {
		t.Errorf("Alice's list starts with her own chat, not Olivia's")
	}

	// Listing again makes nothing new.
	again, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if again[0].ID != mine.ID || len(again) != len(list) {
		t.Errorf("listing again changed the list")
	}
}

func TestNobodyIsToldAboutWhatYouWriteToYourself(t *testing.T) {
	svc, pool := newService(t)
	svc.SetLogger(zerolog.Nop())
	n := &everythingNotifier{}
	svc.SetNotifier(n)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	if _, err := pool.Exec(ctx, `UPDATE users SET name = 'Olivia Owner' WHERE id = $1`, org.OwnerID); err != nil {
		t.Fatal(err)
	}
	mine, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, mine.ID, org.OwnerID, "remember the milk @OliviaOwner", nil, nil, false); err != nil {
		t.Fatalf("send to yourself: %v", err)
	}
	time.Sleep(300 * time.Millisecond) // pushes go out off the request
	if bell, pushed := n.counts(); bell != 0 || pushed != 0 {
		t.Errorf("a note to yourself told somebody: %d in the bell, %d pushed", bell, pushed)
	}
	list, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if list[0].UnreadCount != 0 {
		t.Errorf("what you wrote yourself is not unread: %d", list[0].UnreadCount)
	}
}

func TestYourOwnChatTakesNobodyElse(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice@example.com", "member")
	mine, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, org.ID, mine.ID, alice, "member"); err == nil {
		t.Error("somebody else was added to your own chat")
	}
	if err := svc.AuthorizePost(ctx, org.ID, mine.ID, alice, true); err == nil {
		t.Error("somebody else, an administrator even, may post in your own chat")
	}
	if svc.IsChannelAdmin(ctx, mine.ID, org.OwnerID) {
		t.Error("your own chat has no settings to administer")
	}
}

func TestANoteToYourselfCanBeDeletedLaterButNotRewritten(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	mine, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := svc.SendMessage(ctx, org.ID, mine.ID, org.OwnerID, "an old note", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE messages SET created_at = NOW() - interval '1 day' WHERE id = $1`, msg.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.EditMessage(ctx, msg.ID, org.OwnerID, "rewritten"); err == nil {
		t.Error("a day-old note was rewritten; editing keeps its three minutes everywhere")
	}
	if err := svc.DeleteMessage(ctx, msg.ID, org.OwnerID); err != nil {
		t.Errorf("a note to yourself is yours to delete whenever: %v", err)
	}
}

// A reply in a thread of your own chat follows the same rule as the chat
// itself: nobody else reads it, so it is yours to delete whenever, and
// rewriting keeps its three minutes. Through the routes the web app calls.
func TestAReplyToYourselfFollowsTheRuleOfYourOwnChat(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	mine, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	root, err := svc.SendMessage(ctx, org.ID, mine.ID, org.OwnerID, "a list", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := svc.SendMessage(ctx, org.ID, mine.ID, org.OwnerID, "an item on it", &root.ID, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE messages SET created_at = NOW() - interval '1 day' WHERE id = ANY($1)`,
		[]uuid.UUID{root.ID, reply.ID}); err != nil {
		t.Fatal(err)
	}
	r := asMember(t, svc, org.ID.String(), org.OwnerID.String())
	do := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/messages/"+reply.ID.String(), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	if w := do(http.MethodPatch, `{"content":"rewritten"}`); w.Code != http.StatusForbidden {
		t.Errorf("a day-old reply was rewritten: %d %s", w.Code, w.Body.String())
	}
	if w := do(http.MethodDelete, ""); w.Code != http.StatusOK && w.Code != http.StatusNoContent {
		t.Errorf("a day-old reply to yourself is yours to delete whenever: %d %s", w.Code, w.Body.String())
	}
}
