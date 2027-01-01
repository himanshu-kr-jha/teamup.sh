package chat

// Hiding a conversation (owner, 31 Dec 2026): somebody can take a
// conversation with a person, or with a feed, out of their own list. Nothing
// is deleted and the other side notices nothing. It comes back by itself when
// anything new is said in it, and when they open that person again. Written
// before the build.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/testsupport"
	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// userFrames records what is sent to one person's own devices, beside what is
// sent to a conversation.
type userFrames struct {
	channelFrames
	mu    sync.Mutex
	users []userFrame
}

type userFrame struct {
	user string
	msg  *protocol.Message
}

func (u *userFrames) BroadcastToUser(userID string, msg *protocol.Message) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.users = append(u.users, userFrame{userID, msg})
}

func (u *userFrames) toUsers() []userFrame {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]userFrame(nil), u.users...)
}

func hiddenIn(t *testing.T, svc *Service, orgID, userID, channelID uuid.UUID) bool {
	t.Helper()
	list, err := svc.ListChannels(context.Background(), orgID, userID)
	if err != nil {
		t.Fatal(err)
	}
	return findChannel(t, list, channelID).Hidden
}

func TestHidingAConversationTakesItOutOfYourListUntilSomethingNewIsSaid(t *testing.T) {
	svc, pool := newService(t)
	svc.SetLogger(zerolog.Nop())
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	asha := testsupport.SeedUser(t, pool, org, "asha@example.test", "member")
	bram := testsupport.SeedUser(t, pool, org, "bram@example.test", "member")

	dm, err := svc.OpenDirectMessage(ctx, org.ID, asha, bram)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, dm.ID, bram, "lunch?", nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if hiddenIn(t, svc, org.ID, asha, dm.ID) {
		t.Fatal("a conversation starts out shown")
	}

	at, err := svc.HideConversation(ctx, org.ID, dm.ID, asha)
	if err != nil {
		t.Fatal(err)
	}
	if at.IsZero() {
		t.Error("hiding says when")
	}
	list, _ := svc.ListChannels(ctx, org.ID, asha)
	got := findChannel(t, list, dm.ID)
	if !got.Hidden || got.HiddenAt == nil {
		t.Fatalf("hidden for asha: hidden=%v at=%v", got.Hidden, got.HiddenAt)
	}
	// Hers alone: Bram notices nothing, and nothing was deleted.
	if hiddenIn(t, svc, org.ID, bram, dm.ID) {
		t.Error("hiding is per person, but bram's copy is hidden too")
	}
	if msgs, err := svc.GetMessages(ctx, dm.ID, 50, nil, nil); err != nil || len(msgs) != 1 {
		t.Errorf("the history stays: %d messages, %v", len(msgs), err)
	}

	// Anything new brings it back.
	if _, err := svc.SendMessage(ctx, org.ID, dm.ID, bram, "still on for lunch?", nil, nil, false); err != nil {
		t.Fatal(err)
	}
	if hiddenIn(t, svc, org.ID, asha, dm.ID) {
		t.Error("a new message did not bring the conversation back")
	}

	// So does opening that person again, as search and their profile do.
	if _, err := svc.HideConversation(ctx, org.ID, dm.ID, asha); err != nil {
		t.Fatal(err)
	}
	again, err := svc.OpenDirectMessage(ctx, org.ID, asha, bram)
	if err != nil || again.ID != dm.ID {
		t.Fatalf("the same conversation opens: %v %v", again, err)
	}
	if hiddenIn(t, svc, org.ID, asha, dm.ID) {
		t.Error("opening the person did not bring the conversation back")
	}

	// And putting it back by hand, as Undo does.
	if _, err := svc.HideConversation(ctx, org.ID, dm.ID, asha); err != nil {
		t.Fatal(err)
	}
	if err := svc.UnhideConversation(ctx, org.ID, dm.ID, asha); err != nil {
		t.Fatal(err)
	}
	if hiddenIn(t, svc, org.ID, asha, dm.ID) {
		t.Error("undo did not bring the conversation back")
	}
}

// A conversation is hidden as of its newest message, not as of the clock: a
// message written a moment before the hide, even one stamped a hair later than
// the hide by a clock that runs ahead, stays hidden with it.
func TestAConversationHiddenWithNothingNewInItStaysHidden(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	asha := testsupport.SeedUser(t, pool, org, "asha@example.test", "member")
	bram := testsupport.SeedUser(t, pool, org, "bram@example.test", "member")
	dm, err := svc.OpenDirectMessage(ctx, org.ID, asha, bram)
	if err != nil {
		t.Fatal(err)
	}
	m, err := svc.SendMessage(ctx, org.ID, dm.ID, bram, "hello", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE messages SET created_at = NOW() + interval '1 second' WHERE id = $1`, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HideConversation(ctx, org.ID, dm.ID, asha); err != nil {
		t.Fatal(err)
	}
	if !hiddenIn(t, svc, org.ID, asha, dm.ID) {
		t.Error("a message already there when it was hidden brought it back")
	}
	// A reply in a thread is not on the timeline and does not bring it back,
	// as it does not move the conversation up the list either.
	if _, err := svc.SendMessage(ctx, org.ID, dm.ID, bram, "in a thread", &m.ID, nil, false); err != nil {
		t.Fatal(err)
	}
	if !hiddenIn(t, svc, org.ID, asha, dm.ID) {
		t.Error("a thread reply brought it back")
	}
}

func TestOnlyConversationsWithAPersonOrAFeedCanBeHidden(t *testing.T) {
	w := newBotWorld(t)
	ctx := context.Background()
	other := testsupport.SeedOrg(t, w.pool)
	outsider := testsupport.SeedUser(t, w.pool, other, "out@example.test", "member")

	codeOf := func(err error) string {
		if err == nil {
			return ""
		}
		return apperrors.GetCode(err)
	}

	// A channel has leave and archive instead.
	if _, err := w.svc.HideConversation(ctx, w.org.ID, w.channel, w.member); codeOf(err) != apperrors.CodeBadRequest {
		t.Errorf("hiding a channel: %v", err)
	}
	// Your own chat is pinned.
	self, err := w.svc.OpenDirectMessage(ctx, w.org.ID, w.member, w.member)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.HideConversation(ctx, w.org.ID, self.ID, w.member); codeOf(err) != apperrors.CodeBadRequest {
		t.Errorf("hiding your own chat: %v", err)
	}
	// Somebody else's conversation, in this organization or from another one,
	// is not there to hide.
	dm, err := w.svc.OpenDirectMessage(ctx, w.org.ID, w.member, w.org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.HideConversation(ctx, w.org.ID, dm.ID, w.quiet); codeOf(err) != apperrors.CodeNotFound {
		t.Errorf("hiding somebody else's conversation: %v", err)
	}
	if _, err := w.svc.HideConversation(ctx, other.ID, dm.ID, outsider); codeOf(err) != apperrors.CodeNotFound {
		t.Errorf("hiding another organization's conversation: %v", err)
	}
	if err := w.svc.UnhideConversation(ctx, other.ID, dm.ID, outsider); codeOf(err) != apperrors.CodeNotFound {
		t.Errorf("unhiding another organization's conversation: %v", err)
	}

	// A feed's conversation can be hidden, and its next event brings it back.
	inbox, err := w.svc.OpenFeedInbox(ctx, w.org.ID, w.feed, w.member, "Deploys")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.HideConversation(ctx, w.org.ID, inbox, w.member); err != nil {
		t.Fatalf("hiding a feed conversation: %v", err)
	}
	if !hiddenIn(t, w.svc, w.org.ID, w.member, inbox) {
		t.Fatal("the feed conversation is not hidden")
	}
	if _, _, err := w.svc.PostBotMessage(ctx, BotPost{ID: uuid.New(), ChannelID: inbox, FeedID: w.feed,
		SenderName: "Deploys", Content: "deployed", Card: buildFailedCard}); err != nil {
		t.Fatal(err)
	}
	if hiddenIn(t, w.svc, w.org.ID, w.member, inbox) {
		t.Error("a feed's new event did not bring its conversation back")
	}
}

// Starting a call with somebody brings your conversation with them back, the
// way opening them does. A call is started from their profile or the people
// list without opening the conversation first.
func TestShowingTheConversationWithSomebodyBringsItBack(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	asha := testsupport.SeedUser(t, pool, org, "asha@example.test", "member")
	bram := testsupport.SeedUser(t, pool, org, "bram@example.test", "member")
	dm, err := svc.OpenDirectMessage(ctx, org.ID, asha, bram)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.HideConversation(ctx, org.ID, dm.ID, asha); err != nil {
		t.Fatal(err)
	}
	if err := svc.ShowDirectMessage(ctx, org.ID, asha, bram); err != nil {
		t.Fatal(err)
	}
	if hiddenIn(t, svc, org.ID, asha, dm.ID) {
		t.Error("the conversation is still hidden")
	}
	// Nobody to show: no conversation yet is nothing to do, not an error.
	carl := testsupport.SeedUser(t, pool, org, "carl@example.test", "member")
	if err := svc.ShowDirectMessage(ctx, org.ID, asha, carl); err != nil {
		t.Errorf("no conversation with carl yet: %v", err)
	}
}

// Hiding on one device takes the conversation away on the others: the
// person's own devices are told, and nobody else is.
func TestHidingIsToldToYourOtherDevicesOnly(t *testing.T) {
	svc, pool := newService(t)
	frames := &userFrames{}
	svc.SetBroadcaster(frames)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	asha := testsupport.SeedUser(t, pool, org, "asha@example.test", "member")
	bram := testsupport.SeedUser(t, pool, org, "bram@example.test", "member")
	dm, err := svc.OpenDirectMessage(ctx, org.ID, asha, bram)
	if err != nil {
		t.Fatal(err)
	}
	before := len(frames.frames())

	if _, err := svc.HideConversation(ctx, org.ID, dm.ID, asha); err != nil {
		t.Fatal(err)
	}
	if err := svc.UnhideConversation(ctx, org.ID, dm.ID, asha); err != nil {
		t.Fatal(err)
	}
	if got := len(frames.frames()); got != before {
		t.Errorf("the conversation itself was told: %d frames", got-before)
	}
	sent := frames.toUsers()
	if len(sent) != 2 {
		t.Fatalf("asha's devices are told twice, hidden then shown: %d", len(sent))
	}
	for i, action := range []string{"hidden", "shown"} {
		if sent[i].user != asha.String() || sent[i].msg.Type != protocol.TypeChatMembership {
			t.Errorf("frame %d: to %s, %s", i, sent[i].user, sent[i].msg.Type)
		}
		var p protocol.ChatMembershipChangedPayload
		if err := json.Unmarshal(sent[i].msg.Payload, &p); err != nil {
			t.Fatal(err)
		}
		if p.Action != action || p.ChannelID != dm.ID.String() {
			t.Errorf("frame %d: %+v", i, p)
		}
	}
}

func TestTheHideEndpoints(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	asha := testsupport.SeedUser(t, pool, org, "asha@example.test", "member")
	bram := testsupport.SeedUser(t, pool, org, "bram@example.test", "member")
	carl := testsupport.SeedUser(t, pool, org, "carl@example.test", "member")
	dm, err := svc.OpenDirectMessage(ctx, org.ID, asha, bram)
	if err != nil {
		t.Fatal(err)
	}
	group := testsupport.SeedChannel(t, pool, org, "general", asha, bram)

	as := func(user uuid.UUID, method, path string) *httptest.ResponseRecorder {
		r := asMember(t, svc, org.ID.String(), user.String())
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	hide := "/api/channels/" + dm.ID.String() + "/hide"

	w := as(asha, http.MethodPost, hide)
	if w.Code != http.StatusOK {
		t.Fatalf("hide: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		HiddenAt *time.Time `json:"hiddenAt"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.HiddenAt == nil {
		t.Errorf("hide answers when: %s", w.Body.String())
	}

	w = as(asha, http.MethodGet, "/api/channels")
	var list struct {
		Channels []struct {
			ID       uuid.UUID  `json:"id"`
			Hidden   bool       `json:"hidden"`
			HiddenAt *time.Time `json:"hiddenAt"`
		} `json:"channels"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range list.Channels {
		if c.ID == dm.ID {
			found = true
			if !c.Hidden || c.HiddenAt == nil {
				t.Errorf("the list says it is hidden: %+v", c)
			}
		}
	}
	if !found {
		t.Error("a hidden conversation is still listed, marked, so it can be opened from a link")
	}

	if w := as(asha, http.MethodDelete, hide); w.Code != http.StatusOK {
		t.Errorf("unhide: %d %s", w.Code, w.Body.String())
	}
	if hiddenIn(t, svc, org.ID, asha, dm.ID) {
		t.Error("still hidden after unhide")
	}
	if w := as(asha, http.MethodPost, "/api/channels/"+group.String()+"/hide"); w.Code != http.StatusBadRequest {
		t.Errorf("hiding a channel: %d %s", w.Code, w.Body.String())
	}
	if w := as(carl, http.MethodPost, hide); w.Code != http.StatusNotFound {
		t.Errorf("hiding somebody else's conversation: %d %s", w.Code, w.Body.String())
	}
	if w := as(asha, http.MethodPost, "/api/channels/not-an-id/hide"); w.Code != http.StatusBadRequest {
		t.Errorf("a bad id: %d", w.Code)
	}
}
