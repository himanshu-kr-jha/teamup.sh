package chat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

// The conversation list read every conversation in the organization and then
// kept the caller's. Your own chat gives every person a conversation, so a
// 4,000-person organization had one per person on top of its groups and
// direct messages, and the list's cost grew with all of them: the load test of
// 28 Dec 2026 found it at 1 ms a call with 161 conversations and priced past
// PostgreSQL's JIT threshold at about 800. Listing must cost what the caller
// can see, not what the organization holds.
//
// The organization here has 1,000 conversations the caller is not in (direct
// messages between other people, and their own chats), and the caller sees 5:
// 3 they belong to, a public channel they belong to and a public one they
// have never joined. A public channel they left stays out. Another
// organization's open channels are no part of it either.
func TestListingConversationsReadsOnlyTheCallersOwn(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	const others = 2000
	// 500 other people, each with their own chat and a direct message with
	// the next person: 1,000 conversations the caller is not in.
	if _, err := pool.Exec(ctx, `
		WITH people AS (
		  SELECT gen_random_uuid() AS id, i FROM generate_series(1, $2) i
		), u AS (
		  INSERT INTO users (id, org_id, name, email)
		  SELECT id, $1, 'person ' || i, 'person-' || i || '@' || $3 || '.test' FROM people
		  RETURNING id
		), ranked AS (
		  SELECT id, row_number() OVER (ORDER BY id) AS n FROM u
		), self AS (
		  INSERT INTO channels (id, org_id, type, created_by, created_at)
		  SELECT gen_random_uuid(), $1, 'self', id, NOW() FROM ranked
		  RETURNING id, created_by
		), selfm AS (
		  INSERT INTO channel_members (channel_id, user_id) SELECT id, created_by FROM self
		), dm AS (
		  INSERT INTO channels (id, org_id, type, created_by, created_at)
		  SELECT gen_random_uuid(), $1, 'dm', a.id, NOW() - (a.n || ' minutes')::interval
		  FROM ranked a
		  RETURNING id, created_by
		)
		INSERT INTO channel_members (channel_id, user_id)
		SELECT dm.id, dm.created_by FROM dm
		UNION ALL
		SELECT dm.id, b.id FROM dm
		  JOIN ranked a ON a.id = dm.created_by
		  JOIN ranked b ON b.n = a.n % $2 + 1
	`, org.ID, others, org.Subdomain); err != nil {
		t.Fatalf("seed other people's conversations: %v", err)
	}

	// Another organization on the same server, with many open channels the
	// caller can never see.
	seedConversations(t, pool, testsupport.SeedOrg(t, pool), 1000, "public")

	mine := seedConversations(t, pool, org, 3, "private")
	open := seedConversations(t, pool, org, 3, "public")
	for _, id := range append(mine, open[0]) {
		if _, err := pool.Exec(ctx,
			`INSERT INTO channel_members (channel_id, user_id) VALUES ($1, $2)`, id, org.OwnerID); err != nil {
			t.Fatalf("join conversation: %v", err)
		}
	}
	// open[1] the caller has never joined, and sees; open[2] they left.
	if _, err := pool.Exec(ctx,
		`INSERT INTO channel_departures (channel_id, user_id) VALUES ($1, $2)`, open[2], org.OwnerID); err != nil {
		t.Fatalf("leave conversation: %v", err)
	}
	// The caller's own chat, made by listing once.
	listed, err := svc.ListChannels(ctx, org.ID, org.OwnerID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	want := map[uuid.UUID]bool{mine[0]: true, mine[1]: true, mine[2]: true, open[0]: true, open[1]: true}
	if len(listed) != len(want)+1 || listed[0].Type != SelfChannelType {
		t.Fatalf("listed %d conversations (first %q); want own chat first, then %d", len(listed), listed[0].Type, len(want))
	}
	for _, c := range listed[1:] {
		if !want[c.ID] {
			t.Errorf("listed a conversation the caller cannot see: %v (%s)", c.ID, c.Type)
		}
	}
	if _, err := pool.Exec(ctx, `ANALYZE channels, channel_members, channel_departures, messages`); err != nil {
		t.Fatalf("analyze: %v", err)
	}

	for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
		read := conversationsReadByListing(t, pool, org, mode)
		t.Logf("%s: read %d conversation and membership rows", mode, read)
		// 6 conversations, each with a membership lookup, a member count and a
		// counterpart lookup over its few members: well under 100. Reading the
		// organization reads its 1,000 others at least once.
		if read > 100 {
			t.Errorf("%s: listing read %d conversation and membership rows for a caller who sees 6", mode, read)
		}
	}
}

// conversationsReadByListing runs the conversation list under the given
// plan_cache_mode and adds up the rows PostgreSQL read from channels and
// channel_members, including those it read and dropped.
func conversationsReadByListing(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, mode string) int {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SET LOCAL plan_cache_mode = "+mode); err != nil {
		t.Fatalf("set plan_cache_mode: %v", err)
	}
	var raw []byte
	if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+listChannelsSQL, org.ID, org.OwnerID).Scan(&raw); err != nil {
		t.Fatalf("explain list: %v", err)
	}
	var out []struct {
		Plan planNode `json:"Plan"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out) != 1 {
		t.Fatalf("read plan: %v\n%s", err, raw)
	}
	return out[0].Plan.rowsRead(map[string]bool{"channels": true, "channel_members": true},
		"idx_channels", "idx_channel_members", "channels_", "channel_members_")
}
