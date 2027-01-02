package chat

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/pkg/protocol"
)

// "Pat replied in a thread" (the revamp's Activity board): a reply reaches
// whoever started the thread and whoever replied in it before, except the
// person replying, anybody who has since left the conversation or turned its
// notifications off, and anybody the reply mentions (who hears of it as a
// mention already).

type threadNote struct {
	user        uuid.UUID
	kind, title string
	body        string
	data        map[string]any
}

type threadNotifier struct {
	mu    sync.Mutex
	notes []threadNote
}

func (n *threadNotifier) Notify(_ context.Context, _ uuid.UUID, userID uuid.UUID, kind, title, body string, data map[string]any) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notes = append(n.notes, threadNote{userID, kind, title, body, data})
	return nil
}
func (n *threadNotifier) NotifyMany(context.Context, uuid.UUID, []uuid.UUID, string, string, string, map[string]any) error {
	return nil
}
func (n *threadNotifier) PushToUsers(context.Context, []uuid.UUID, protocol.Push) {}

func (n *threadNotifier) replies() map[uuid.UUID]threadNote {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := map[uuid.UUID]threadNote{}
	for _, x := range n.notes {
		if x.kind == KindThreadReply {
			if _, twice := out[x.user]; twice {
				out[uuid.Nil] = x
			}
			out[x.user] = x
		}
	}
	return out
}

func (n *threadNotifier) reset() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.notes = nil
}

func TestAReplyInAThreadReachesWhoeverStartedOrRepliedInIt(t *testing.T) {
	svc, pool := newService(t)
	svc.SetLogger(zerolog.Nop())
	n := &threadNotifier{}
	svc.SetNotifier(n)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	pat := testsupport.SeedUser(t, pool, org, "pat@example.com", "member")
	joe := testsupport.SeedUser(t, pool, org, "joe@example.com", "member")
	quiet := testsupport.SeedUser(t, pool, org, "quiet@example.com", "member")
	bystander := testsupport.SeedUser(t, pool, org, "bystander@example.com", "member")
	if _, err := pool.Exec(ctx, `UPDATE users SET name = 'Pat Lee' WHERE id = $1`, pat); err != nil {
		t.Fatal(err)
	}
	ch := testsupport.SeedChannel(t, pool, org, "platform", org.OwnerID, pat, joe, quiet, bystander)

	root, err := svc.SendMessage(ctx, org.ID, ch, org.OwnerID, "Who takes the certificates?", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	// Nobody is told about a thread's first message: it is not a reply.
	if got := n.replies(); len(got) != 0 {
		t.Fatalf("a message that is not a reply raised %+v", got)
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch, joe, "Not me, sorry", &root.ID, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SendMessage(ctx, org.ID, ch, quiet, "Nor me", &root.ID, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE channel_members SET notify_level = 'none' WHERE channel_id = $1 AND user_id = $2`, ch, quiet); err != nil {
		t.Fatal(err)
	}
	n.reset()

	reply, err := svc.SendMessage(ctx, org.ID, ch, pat, "I can take the certificates today.", &root.ID, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	got := n.replies()
	if _, twice := got[uuid.Nil]; twice {
		t.Fatalf("somebody was told twice: %+v", got)
	}
	if len(got) != 2 {
		t.Fatalf("told %+v, want the owner and Joe", got)
	}
	for _, who := range []uuid.UUID{org.OwnerID, joe} {
		x, ok := got[who]
		if !ok {
			t.Errorf("%v was not told", who)
			continue
		}
		if x.title != "Pat Lee replied in a thread" || x.body != "I can take the certificates today." ||
			x.data["channelId"] != ch.String() || x.data["messageId"] != reply.ID.String() ||
			x.data["threadId"] != root.ID.String() || x.data["channelName"] != "# platform" || x.data["actorName"] != "Pat Lee" {
			t.Errorf("told %+v", x)
		}
	}

	// Somebody the reply mentions hears of it as a mention, not twice.
	n.reset()
	if _, err := svc.SendMessage(ctx, org.ID, ch, pat, "@joe can you check?", &root.ID, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, told := n.replies()[joe]; told {
		t.Errorf("Joe, mentioned in the reply, was also told of it as a thread reply")
	}

	// Somebody who left the conversation hears nothing more of it.
	if _, err := pool.Exec(ctx, `DELETE FROM channel_members WHERE channel_id = $1 AND user_id = $2`, ch, joe); err != nil {
		t.Fatal(err)
	}
	n.reset()
	if _, err := svc.SendMessage(ctx, org.ID, ch, pat, "Done.", &root.ID, nil, false); err != nil {
		t.Fatal(err)
	}
	if _, told := n.replies()[joe]; told {
		t.Errorf("Joe, who left, was told of a reply")
	}
}
