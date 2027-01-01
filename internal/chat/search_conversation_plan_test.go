package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/testsupport"
)

// Search used to be fast or slow by luck. Whether Postgres matched the word
// across the whole organization first, or the caller's conversations first,
// depended on the plan it had cached, and that flipped whenever it refreshed
// its statistics on messages. Under load the wrong one read 36,000 messages to
// keep 900 and took about 4 s a search.
//
// The two company shapes below each defeat one of the obvious plans, so a
// query is only fast for both if it reads the caller's matching messages and
// nothing else. Each is asked under both of Postgres's plan choices, the one
// worked out for these values and the cached generic one, because the defect
// was precisely that the answer depended on which was in use.

// Few conversations, a common word: the shape of the load test that found
// this. 4,000 people in 160 private conversations of 25 members each, the
// caller in 2 of them, and the word in every one of the company's 32,000
// messages. Matching across the organization first reads all 32,000.
func TestSearchOfACommonWordReadsOnlyTheCallersConversations(t *testing.T) {
	_, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	const conversations, perConversation, people, mine = 160, 200, 4000, 2
	ids := seedConversations(t, pool, org, conversations, "private")
	if _, err := pool.Exec(ctx, `
		WITH people AS (
		  SELECT gen_random_uuid() AS id, i FROM generate_series(1, $3) i
		), joined AS (
		  INSERT INTO users (id, org_id, name, email)
		  SELECT id, $1, 'person ' || i, 'person-' || i || '@' || $4 || '.test' FROM people
		)
		INSERT INTO channel_members (channel_id, user_id)
		SELECT ($2::uuid[])[1 + i % cardinality($2::uuid[])], id FROM people
	`, org.ID, ids, people, org.Subdomain); err != nil {
		t.Fatalf("seed people: %v", err)
	}
	for _, id := range ids[:mine] {
		if _, err := pool.Exec(ctx,
			`INSERT INTO channel_members (channel_id, user_id) VALUES ($1, $2)`, id, org.OwnerID); err != nil {
			t.Fatalf("join conversation: %v", err)
		}
	}
	seedMessages(t, pool, org, ids, perConversation, "status message %s about the deploy")

	for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
		read := messagesReadBySearch(t, pool, org, mode, "message")
		t.Logf("%s: looked at %d messages", mode, read)
		// Each of the caller's messages may be looked at twice: once in an
		// index, once in the table.
		if limit := 2 * mine * perConversation; read > limit {
			t.Errorf("%s: search looked at %d messages; the caller's conversations hold %d",
				mode, read, mine*perConversation)
		}
	}
}

// Many conversations, a rare word: 100 public conversations of 300 messages,
// all of them visible to the caller, and the word in 10 of the 30,000. Reading
// each conversation and testing the word on every message reads all 30,000.
func TestSearchOfARareWordReadsOnlyItsMatches(t *testing.T) {
	_, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)

	const conversations, perConversation = 100, 300
	ids := seedConversations(t, pool, org, conversations, "public")
	seedMessages(t, pool, org, ids, perConversation, "standup notes for the release train, item %s")
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (org_id, channel_id, user_id, content, created_at, kind)
		SELECT $1, ($2::uuid[])[1 + i % 10], $3, 'the vestibulum migration ran on shard ' || i,
		       NOW() - (i || ' seconds')::interval, 'user'
		FROM generate_series(1, 10) i
	`, org.ID, ids, org.OwnerID); err != nil {
		t.Fatalf("seed the rare word: %v", err)
	}

	for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
		// Generous: an index lookup may hand back a few candidates its recheck
		// then drops. What it must not do is look at the conversations' history.
		if read := messagesReadBySearch(t, pool, org, mode, "vestibulum"); read > 100 {
			t.Errorf("%s: search looked at %d messages to find 10", mode, read)
		}
	}
}

func seedConversations(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, n int, kind string) []uuid.UUID {
	t.Helper()
	ids := make([]uuid.UUID, n)
	for i := range ids {
		ids[i] = uuid.New()
	}
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO channels (id, org_id, name, type, created_by, created_at)
		SELECT id, $1, $3 || '-' || ord, $3, $4, NOW()
		FROM unnest($2::uuid[]) WITH ORDINALITY AS t(id, ord)
	`, org.ID, ids, kind, org.OwnerID); err != nil {
		t.Fatalf("seed conversations: %v", err)
	}
	return ids
}

func seedMessages(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, ids []uuid.UUID, each int, format string) {
	t.Helper()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		INSERT INTO messages (org_id, channel_id, user_id, content, created_at, kind)
		SELECT $1, ($2::uuid[])[1 + i % cardinality($2::uuid[])], $3,
		       format($5, i), NOW() - (i || ' seconds')::interval, 'user'
		FROM generate_series(1, $4) i
	`, org.ID, ids, org.OwnerID, len(ids)*each, format); err != nil {
		t.Fatalf("seed messages: %v", err)
	}
	// What autovacuum would do on its own once enough rows changed: this is
	// the moment the cached plan used to flip.
	if _, err := pool.Exec(ctx, `ANALYZE channels, channel_members, messages`); err != nil {
		t.Fatalf("analyze: %v", err)
	}
}

// messagesReadBySearch runs the exact-match search query as
// SearchMessagesPage does, under the given plan_cache_mode, and counts the messages Postgres
// looked at: index entries read, rows each table scan returned, and rows it
// read and dropped.
func messagesReadBySearch(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, mode, text string) int {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer tx.Rollback(ctx)
	for _, set := range []string{
		fmt.Sprintf("SET LOCAL pg_trgm.word_similarity_threshold = %v", searchTrigramThreshold),
		"SET LOCAL plan_cache_mode = " + mode,
	} {
		if _, err := tx.Exec(ctx, set); err != nil {
			t.Fatalf("%s: %v", set, err)
		}
	}

	var raw []byte
	if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+searchExactSQL,
		org.ID, text, org.OwnerID, nil, nil, 26, 0, containsPattern(text), nil, nil,
	).Scan(&raw); err != nil {
		t.Fatalf("explain search: %v", err)
	}
	var out []struct {
		Plan planNode `json:"Plan"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out) != 1 {
		t.Fatalf("read plan: %v\n%s", err, raw)
	}
	return out[0].Plan.messagesRead()
}

type planNode struct {
	Relation         string     `json:"Relation Name"`
	Index            string     `json:"Index Name"`
	Rows             float64    `json:"Actual Rows"`
	Loops            float64    `json:"Actual Loops"`
	RemovedByFilter  float64    `json:"Rows Removed by Filter"`
	RemovedByRecheck float64    `json:"Rows Removed by Index Recheck"`
	Plans            []planNode `json:"Plans"`
}

// messagesRead adds up every scan of messages and of its indexes in the plan. EXPLAIN gives rows
// as an average per loop, and a parallel scan counts each worker as a loop, so
// each is multiplied back by its loops.
func (n planNode) messagesRead() int {
	total := 0.0
	switch {
	case n.Relation == "messages":
		total += (n.Rows + n.RemovedByFilter + n.RemovedByRecheck) * n.Loops
	case n.Relation == "" && strings.HasPrefix(n.Index, "idx_messages_"):
		// A bitmap index scan, which has no relation of its own: the entries
		// it read are work done before the table is touched, and matching the
		// word across the whole organization shows up here first.
		total += n.Rows * n.Loops
	}
	for _, child := range n.Plans {
		total += float64(child.messagesRead())
	}
	return int(total + 0.5)
}

// rowsRead adds up every scan of the given tables in the plan, and the entries
// read by bitmap index scans (which name no table) on indexes with one of the
// given prefixes, each multiplied back by its loops.
func (n planNode) rowsRead(tables map[string]bool, indexPrefixes ...string) int {
	total := 0.0
	switch {
	case tables[n.Relation]:
		total += (n.Rows + n.RemovedByFilter + n.RemovedByRecheck) * n.Loops
	case n.Relation == "" && n.Index != "":
		for _, p := range indexPrefixes {
			if strings.HasPrefix(n.Index, p) {
				total += n.Rows * n.Loops
				break
			}
		}
	}
	for _, child := range n.Plans {
		total += float64(child.rowsRead(tables, indexPrefixes...))
	}
	return int(total + 0.5)
}
