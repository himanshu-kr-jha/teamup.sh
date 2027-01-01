package chat

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// The conversation list says where a call would reach nobody but the person
// looking, so the web app offers no call there: the server refuses one anyway
// (internal/calls, errNobodyInConversation).
func TestTheConversationListSaysWhereNobodyElseCouldBeCalled(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	bob := testsupport.SeedUser(t, pool, org, "bob@example.test", "member")
	gone := testsupport.SeedUser(t, pool, org, "gone@example.test", "member")

	alone := "alone"
	one, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &alone, "group", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	together := "together"
	two, err := svc.CreateChannel(ctx, org.ID, org.OwnerID, &together, "group", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.AddMember(ctx, org.ID, two.ID, bob, "member"); err != nil {
		t.Fatal(err)
	}
	withBob, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, bob)
	if err != nil {
		t.Fatal(err)
	}
	withGone, err := svc.OpenDirectMessage(ctx, org.ID, org.OwnerID, gone)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET is_active = false, deleted_at = NOW() WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}

	list, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[uuid.UUID]bool{}
	own := uuid.Nil
	for _, c := range list {
		got[c.ID] = c.NobodyToCall
		if c.Type == SelfChannelType {
			own = c.ID
		}
	}
	for name, tc := range map[string]struct {
		id   uuid.UUID
		want bool
	}{
		"a channel of one":                        {one.ID, true},
		"a channel with somebody else":            {two.ID, false},
		"a direct message":                        {withBob.ID, false},
		"a direct message with somebody who left": {withGone.ID, true},
		"your own chat":                           {own, true},
	} {
		if v, ok := got[tc.id]; !ok || v != tc.want {
			t.Errorf("%s: nobody to call = %v (listed %v), want %v", name, v, ok, tc.want)
		}
	}
}
