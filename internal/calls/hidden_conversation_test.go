package calls

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// shownConversations is a chat that also brings a hidden conversation back.
type shownConversations struct {
	recordedEvents
	shown [][2]uuid.UUID
}

func (s *shownConversations) ShowDirectMessage(_ context.Context, _, userID, otherID uuid.UUID) error {
	s.shown = append(s.shown, [2]uuid.UUID{userID, otherID})
	return nil
}

// Somebody who hid their conversation with a person and then calls that
// person, from their profile or the people list, has it back (owner, 31 Dec
// 2026): the call is with somebody they are talking to again.
func TestCallingSomebodyBringsBackYourHiddenConversationWithThem(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	asha := testsupport.SeedUser(t, pool, org, "asha-call@example.test", "member")
	bram := testsupport.SeedUser(t, pool, org, "bram-call@example.test", "member")
	chat := &shownConversations{}
	svc.SetChatRecorder(chat)

	if _, err := svc.CreateCall(ctx, org.ID, org.OwnerID, nil, "video", nil, []string{asha.String()}); err != nil {
		t.Fatal(err)
	}
	if len(chat.shown) != 1 || chat.shown[0] != [2]uuid.UUID{org.OwnerID, asha} {
		t.Fatalf("the caller's conversation with asha is shown: %v", chat.shown)
	}

	// A group call is not a conversation with one person.
	if _, err := svc.CreateCall(ctx, org.ID, org.OwnerID, nil, "video", nil, []string{asha.String(), bram.String()}); err != nil {
		t.Fatal(err)
	}
	if len(chat.shown) != 1 {
		t.Errorf("a group call showed a conversation: %v", chat.shown)
	}
}
