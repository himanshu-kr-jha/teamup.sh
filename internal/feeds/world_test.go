package feeds

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/chat"
	"github.com/teamup/teamup/internal/ratelimit"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/pkg/protocol"
)

const testSecret = "a-test-auth-secret-of-at-least-32-characters"

// recordingNotifier records what chat notifies.
type recordingNotifier struct {
	mu    sync.Mutex
	many  []notice
	push  int
	other int
}

type notice struct {
	kind, title, body string
	to                []uuid.UUID
	data              map[string]any
}

func (r *recordingNotifier) Notify(context.Context, uuid.UUID, uuid.UUID, string, string, string, map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.other++
	return nil
}

func (r *recordingNotifier) NotifyMany(_ context.Context, _ uuid.UUID, to []uuid.UUID, kind, title, body string, data map[string]any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.many = append(r.many, notice{kind, title, body, append([]uuid.UUID(nil), to...), data})
	return nil
}

func (r *recordingNotifier) PushToUsers(context.Context, []uuid.UUID, protocol.Push) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.push++
}

func (r *recordingNotifier) notices() []notice {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]notice(nil), r.many...)
}

// flakyChat is the real chat with failures to order: posting into the
// channels in failOn fails, as a database that went away mid-delivery would.
type flakyChat struct {
	*chat.Service
	mu     sync.Mutex
	failOn map[uuid.UUID]bool
	posts  []chat.BotPost
	// failCards makes moving a thread's badge fail, after its reply is posted.
	failCards bool
}

func (f *flakyChat) UpdateBotCardTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, card json.RawMessage) (bool, func(), error) {
	f.mu.Lock()
	fail := f.failCards
	f.mu.Unlock()
	if fail {
		return false, nil, errors.New("the database went away")
	}
	return f.Service.UpdateBotCardTx(ctx, tx, id, card)
}

func (f *flakyChat) PostBotMessage(ctx context.Context, p chat.BotPost) (*chat.Message, bool, error) {
	if f.failing(p.ChannelID) {
		return nil, false, errors.New("the database went away")
	}
	m, created, err := f.Service.PostBotMessage(ctx, p)
	if err == nil && created {
		f.record(p)
	}
	return m, created, err
}

func (f *flakyChat) PostBotMessageTx(ctx context.Context, tx pgx.Tx, p chat.BotPost) (*chat.Message, bool, func(), error) {
	if f.failing(p.ChannelID) {
		return nil, false, nil, errors.New("the database went away")
	}
	m, created, announce, err := f.Service.PostBotMessageTx(ctx, tx, p)
	if err != nil || !created {
		return m, created, announce, err
	}
	// Posted once it is committed, which announce is called after.
	return m, created, func() { f.record(p); announce() }, nil
}

func (f *flakyChat) failing(channel uuid.UUID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.failOn[channel]
}

func (f *flakyChat) record(p chat.BotPost) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = append(f.posts, p)
}

func (f *flakyChat) failPosting(channels ...uuid.UUID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failOn = map[uuid.UUID]bool{}
	for _, c := range channels {
		f.failOn[c] = true
	}
}

func (f *flakyChat) created() []chat.BotPost {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]chat.BotPost(nil), f.posts...)
}

// world is an organization with an owner (an organization admin), a
// channel's admin, a plain member of that channel, and the feeds service
// over the real chat.
type world struct {
	t         *testing.T
	ctx       context.Context
	pool      *pgxpool.Pool
	org       *testsupport.Org
	admin     Actor
	chanAdmin Actor
	member    Actor
	channel   uuid.UUID
	chat      *flakyChat
	notifier  *recordingNotifier
	svc       *Service
}

func newWorld(t *testing.T) *world {
	t.Helper()
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	chanAdmin := testsupport.SeedUser(t, pool, org, "lead-"+uuid.NewString()[:8]+"@example.test", "member")
	member := testsupport.SeedUser(t, pool, org, "asha-"+uuid.NewString()[:8]+"@example.test", "member")
	channel := testsupport.SeedChannel(t, pool, org, "deploys-"+uuid.NewString()[:6], org.OwnerID, chanAdmin, member)
	if _, err := pool.Exec(context.Background(), `
		UPDATE channel_members SET role = 'admin' WHERE channel_id = $1 AND user_id = $2`, channel, chanAdmin); err != nil {
		t.Fatal(err)
	}

	chatSvc := chat.NewService(pool, nil)
	chatSvc.SetLogger(zerolog.Nop())
	n := &recordingNotifier{}
	chatSvc.SetNotifier(n)
	fc := &flakyChat{Service: chatSvc}
	svc, err := NewService(pool, fc, Config{BaseURL: "https://teamup.example.com/", Secret: testSecret})
	if err != nil {
		t.Fatal(err)
	}
	return &world{
		t: t, ctx: context.Background(), pool: pool, org: org,
		admin:     Actor{OrgID: org.ID, UserID: org.OwnerID, OrgAdmin: true},
		chanAdmin: Actor{OrgID: org.ID, UserID: chanAdmin},
		member:    Actor{OrgID: org.ID, UserID: member},
		channel:   channel, chat: fc, notifier: n, svc: svc,
	}
}

// channelFeed makes a feed into the world's channel.
func (w *world) channelFeed(in CreateInput) (*Feed, Secrets) {
	w.t.Helper()
	if in.Name == "" {
		in.Name = "Tekton"
	}
	if in.Destination.Type == "" {
		in.Destination = DestinationInput{Type: DestinationChannel, ID: w.channel.String()}
	}
	f, secrets, err := w.svc.Create(w.ctx, w.admin, in)
	if err != nil {
		w.t.Fatalf("create feed: %v", err)
	}
	return f, secrets
}

// limiter is a ratelimit.Limiter counting in this process.
func limiter() *ratelimit.Limiter { return ratelimit.New(nil, zerolog.Nop()) }

// eventRow is a stored event, read straight from the table.
type eventRow struct {
	state, lastError string
	attempts         int
	nextAttempt      time.Time
}

func (w *world) eventRow(id uuid.UUID) eventRow {
	w.t.Helper()
	var r eventRow
	if err := w.pool.QueryRow(w.ctx, `
		SELECT state, last_error, attempts, next_attempt_at FROM feed_events WHERE id = $1
	`, id).Scan(&r.state, &r.lastError, &r.attempts, &r.nextAttempt); err != nil {
		w.t.Fatalf("event %s: %v", id, err)
	}
	return r
}

// makeDue moves every pending event's next attempt into the past.
func (w *world) makeDue() {
	w.t.Helper()
	if _, err := w.pool.Exec(w.ctx, `UPDATE feed_events SET next_attempt_at = NOW() - interval '1 second' WHERE state = 'pending'`); err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.pool.Exec(w.ctx, `UPDATE feed_deliveries SET next_attempt_at = NOW() - interval '1 second' WHERE state = 'pending'`); err != nil {
		w.t.Fatal(err)
	}
}

// botMessages are the bot messages in a channel.
func (w *world) botMessages(channel uuid.UUID) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.ctx, `SELECT count(*) FROM messages WHERE channel_id = $1 AND kind = 'bot'`, channel).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}
