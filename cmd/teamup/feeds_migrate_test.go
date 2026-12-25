package main

import (
	"context"
	"strings"
	"testing"
)

// Feeds go up beside existing conversations, and the database itself keeps
// to who may write a message with no author. Going back takes the feeds, their
// bot messages and the people's feed conversations, and keeps everything that
// somebody wrote.
func TestFeedsMigrationIsReversibleAndGuardsBotMessages(t *testing.T) {
	const version = 74
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(version - 1)
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		WITH o AS (INSERT INTO organizations (id, name, subdomain) VALUES ('00000000-0000-0000-0000-0000000000a1', 'Feeds', 'feeds') RETURNING id),
		u AS (INSERT INTO users (id, org_id, name, email, role, is_active)
		      SELECT '00000000-0000-0000-0000-0000000000b1', id, 'Bea', 'bea@feeds.test', 'member', true FROM o RETURNING id, org_id),
		c AS (INSERT INTO channels (id, org_id, name, type, created_by)
		      SELECT '00000000-0000-0000-0000-0000000000c1', org_id, 'devteam', 'group', id FROM u RETURNING id)
		INSERT INTO messages (org_id, channel_id, user_id, content)
		SELECT u.org_id, c.id, u.id, 'written before feeds' FROM u, c
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	f.mustRun("up")
	// Inserted as 0074 to 0077 shaped feeds; 0078 moved destinations out.
	f.downTo(77)
	var kind string
	var author *string
	if err := conn.QueryRow(ctx, `SELECT kind, user_id::text FROM messages`).Scan(&kind, &author); err != nil {
		t.Fatal(err)
	}
	if kind != "user" || author == nil {
		t.Fatalf("an existing message keeps its author: %q %v", kind, author)
	}

	if _, err := conn.Exec(ctx, `
		INSERT INTO feeds (id, org_id, name, destination_type, channel_id, token_hash)
		VALUES ('00000000-0000-0000-0000-0000000000f1', '00000000-0000-0000-0000-0000000000a1', 'Tekton', 'channel',
		        '00000000-0000-0000-0000-0000000000c1', '\x01');
		INSERT INTO feed_events (org_id, feed_id, delivery_id, event_name, card)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000f1', 'ce:x#1', 'build.done', '{}');
		INSERT INTO messages (org_id, channel_id, user_id, content, kind, feed_id, sender_name, card)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000c1', NULL,
		        'billing-api: Build passed', 'bot', '00000000-0000-0000-0000-0000000000f1', 'Tekton', '{"v":1}');
		INSERT INTO channels (id, org_id, name, type) VALUES ('00000000-0000-0000-0000-0000000000c2', '00000000-0000-0000-0000-0000000000a1', 'Tekton', 'feed');
		INSERT INTO feed_inboxes (feed_id, user_id, channel_id)
		VALUES ('00000000-0000-0000-0000-0000000000f1', '00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000c2');
	`); err != nil {
		t.Fatalf("a feed, its event, a bot message and a feed conversation: %v", err)
	}

	refused := func(what, sql string) {
		t.Helper()
		_, err := conn.Exec(ctx, sql)
		if err == nil || !strings.Contains(err.Error(), "check") {
			t.Errorf("%s: want a check constraint refusal, got %v", what, err)
		}
	}
	refused("a person's message with no author", `
		INSERT INTO messages (org_id, channel_id, user_id, content)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000c1', NULL, 'nobody')`)
	refused("a bot message with an author", `
		INSERT INTO messages (org_id, channel_id, user_id, content, kind, sender_name)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000c1',
		        '00000000-0000-0000-0000-0000000000b1', 'x', 'bot', 'Tekton')`)
	refused("a bot message with no sender", `
		INSERT INTO messages (org_id, channel_id, user_id, content, kind)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000c1', NULL, 'x', 'bot')`)
	refused("a feed with two destinations", `
		INSERT INTO feeds (org_id, name, destination_type, channel_id, user_id, token_hash)
		VALUES ('00000000-0000-0000-0000-0000000000a1', 'Two', 'channel', '00000000-0000-0000-0000-0000000000c1',
		        '00000000-0000-0000-0000-0000000000b1', '\x02')`)
	refused("a webhook feed with no token", `
		INSERT INTO feeds (org_id, name, destination_type, channel_id)
		VALUES ('00000000-0000-0000-0000-0000000000a1', 'No token', 'channel', '00000000-0000-0000-0000-0000000000c1')`)

	// Deleting a feed keeps what it posted.
	if _, err := conn.Exec(ctx, `
		INSERT INTO feeds (id, org_id, name, destination_type, channel_id, token_hash)
		VALUES ('00000000-0000-0000-0000-0000000000f2', '00000000-0000-0000-0000-0000000000a1', 'Harbor', 'channel',
		        '00000000-0000-0000-0000-0000000000c1', '\x03');
		INSERT INTO messages (org_id, channel_id, content, kind, feed_id, sender_name)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000c1',
		        'pushed', 'bot', '00000000-0000-0000-0000-0000000000f2', 'Harbor');
		DELETE FROM feeds WHERE id = '00000000-0000-0000-0000-0000000000f2';
	`); err != nil {
		t.Fatal(err)
	}
	var kept int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE sender_name = 'Harbor' AND feed_id IS NULL`).Scan(&kept); err != nil || kept != 1 {
		t.Errorf("a deleted feed's message stays, without its feed: %d %v", kept, err)
	}

	f.downTo(version - 1)
	var messages, feedChannels int
	var nullable string
	if err := conn.QueryRow(ctx, `
		SELECT (SELECT COUNT(*) FROM messages), (SELECT COUNT(*) FROM channels WHERE type = 'feed'),
		       (SELECT is_nullable FROM information_schema.columns WHERE table_name = 'messages' AND column_name = 'user_id')
	`).Scan(&messages, &feedChannels, &nullable); err != nil {
		t.Fatal(err)
	}
	if messages != 1 || feedChannels != 0 || nullable != "NO" {
		t.Errorf("down keeps the person's message only, no feed conversation, an author required: %d %d %s",
			messages, feedChannels, nullable)
	}
	f.mustRun("up")
}

// A change's thread is a root and its keys, each key in one thread of a
// conversation; going back forgets the threads and keeps every message.
func TestFeedThreadsMigrationIsReversibleAndKeepsAKeyInOneThread(t *testing.T) {
	const version = 77
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(versionBefore(t, version))
	f.mustRun("up")
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		INSERT INTO organizations (id, name, subdomain) VALUES ('00000000-0000-0000-0000-0000000000a1', 'Feeds', 'feeds');
		INSERT INTO channels (id, org_id, name, type) VALUES ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000a1', 'devteam', 'group');
		INSERT INTO messages (id, org_id, channel_id, content, kind, sender_name) VALUES
		    ('00000000-0000-0000-0000-0000000000d1', '00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000c1', 'opened', 'bot', 'GitHub'),
		    ('00000000-0000-0000-0000-0000000000d2', '00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000c1', 'built', 'bot', 'Tekton');
		INSERT INTO feed_threads (id, org_id, channel_id, root_message_id) VALUES
		    ('00000000-0000-0000-0000-0000000000e1', '00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000d1'),
		    ('00000000-0000-0000-0000-0000000000e2', '00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000d2');
		INSERT INTO feed_thread_keys (thread_id, channel_id, key)
		VALUES ('00000000-0000-0000-0000-0000000000e1', '00000000-0000-0000-0000-0000000000c1', 'commit:abc1234');
	`); err != nil {
		t.Fatalf("a thread and its key: %v", err)
	}
	if _, err := conn.Exec(ctx, `
		INSERT INTO feed_thread_keys (thread_id, channel_id, key)
		VALUES ('00000000-0000-0000-0000-0000000000e2', '00000000-0000-0000-0000-0000000000c1', 'commit:abc1234')
	`); err == nil || !strings.Contains(err.Error(), "unique") {
		t.Errorf("a key is in one thread of a conversation: %v", err)
	}
	if _, err := conn.Exec(ctx, `
		INSERT INTO feed_threads (org_id, channel_id, root_message_id)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000d1')
	`); err == nil || !strings.Contains(err.Error(), "unique") {
		t.Errorf("a message is the root of one thread: %v", err)
	}

	f.downTo(versionBefore(t, version))
	var messages int
	var threads *string
	if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM messages), to_regclass('feed_threads')::text`).
		Scan(&messages, &threads); err != nil {
		t.Fatal(err)
	}
	if messages != 2 || threads != nil {
		t.Errorf("down forgets the threads and keeps the messages: %d %v", messages, threads)
	}
	f.mustRun("up")
}

// Every feed's destination moves into feed_destinations, and the events it
// had queued or delivered into feed_deliveries, so it posts as it did; going
// back puts each feed's first destination back and keeps its waiting events.
func TestFeedDestinationsMigrationMovesEachFeedsDestinationAndGoesBack(t *testing.T) {
	const version = 78
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(versionBefore(t, version))
	before := f.schemaSnapshot()
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		INSERT INTO organizations (id, name, subdomain) VALUES ('00000000-0000-0000-0000-0000000000a1', 'Feeds', 'feeds');
		INSERT INTO users (id, org_id, name, email, role, is_active)
		VALUES ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000a1', 'Bea', 'bea@feeds.test', 'member', true);
		INSERT INTO channels (id, org_id, name, type) VALUES
		    ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000a1', 'devteam', 'group'),
		    ('00000000-0000-0000-0000-0000000000c2', '00000000-0000-0000-0000-0000000000a1', 'oncall', 'group');
		INSERT INTO feeds (id, org_id, name, destination_type, channel_id, token_hash, filters)
		VALUES ('00000000-0000-0000-0000-0000000000f1', '00000000-0000-0000-0000-0000000000a1', 'Tekton', 'channel',
		        '00000000-0000-0000-0000-0000000000c1', '\x01', '{"failuresOnly": true}');
		INSERT INTO feeds (id, org_id, name, destination_type, user_id, token_hash, personal)
		VALUES ('00000000-0000-0000-0000-0000000000f2', '00000000-0000-0000-0000-0000000000a1', 'Mine', 'person',
		        '00000000-0000-0000-0000-0000000000b1', '\x02', true);
		INSERT INTO feed_events (id, org_id, feed_id, delivery_id, event_name, card, state, attempts, last_error, next_attempt_at) VALUES
		    ('00000000-0000-0000-0000-0000000000e1', '00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000f1',
		     'a', 'build.done', '{}', 'delivered', 1, '', NOW()),
		    ('00000000-0000-0000-0000-0000000000e2', '00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000f1',
		     'b', 'build.failed', '{}', 'pending', 3, 'the database went away', NOW() + interval '5 minutes'),
		    ('00000000-0000-0000-0000-0000000000e3', '00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000f1',
		     'c', 'build.started', '{}', 'skipped', 0, '', NOW());
	`); err != nil {
		t.Fatalf("feeds as they were: %v", err)
	}

	f.mustRun("up")
	var dests, deliveries int
	var pendingAttempts int
	var pendingError string
	var columns int
	if err := conn.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM feed_destinations),
		       (SELECT count(*) FROM feed_deliveries),
		       (SELECT attempts FROM feed_deliveries WHERE event_id = '00000000-0000-0000-0000-0000000000e2'),
		       (SELECT last_error FROM feed_deliveries WHERE event_id = '00000000-0000-0000-0000-0000000000e2'),
		       (SELECT count(*) FROM information_schema.columns WHERE table_name = 'feeds'
		          AND column_name IN ('destination_type', 'channel_id', 'user_id', 'team_id'))
	`).Scan(&dests, &deliveries, &pendingAttempts, &pendingError, &columns); err != nil {
		t.Fatal(err)
	}
	if dests != 2 || deliveries != 2 || pendingAttempts != 3 || pendingError != "the database went away" || columns != 4 {
		t.Fatalf("up: %d destinations, %d deliveries, %d %q, %d old columns", dests, deliveries, pendingAttempts, pendingError, columns)
	}
	// The server before 0078 still runs while the next one starts: what it
	// reads and writes still works.
	var oldName string
	if err := conn.QueryRow(ctx, `
		SELECT c.name FROM feeds f LEFT JOIN channels c ON c.id = f.channel_id
		WHERE f.id = '00000000-0000-0000-0000-0000000000f1' AND f.destination_type = 'channel'
	`).Scan(&oldName); err != nil || oldName != "devteam" {
		t.Errorf("the old server reads a feed's destination: %q %v", oldName, err)
	}
	if _, err := conn.Exec(ctx, `
		INSERT INTO feeds (id, org_id, name, destination_type, channel_id, token_hash)
		VALUES ('00000000-0000-0000-0000-0000000000f3', '00000000-0000-0000-0000-0000000000a1', 'Old', 'channel',
		        '00000000-0000-0000-0000-0000000000c2', '\x03')
	`); err != nil {
		t.Errorf("the old server makes a feed: %v", err)
	}
	var destFilters string
	if err := conn.QueryRow(ctx, `
		SELECT d.filters::text FROM feed_destinations d
		WHERE d.feed_id = '00000000-0000-0000-0000-0000000000f1' AND d.type = 'channel' AND d.channel_id = '00000000-0000-0000-0000-0000000000c1'
	`).Scan(&destFilters); err != nil || destFilters != "{}" {
		t.Errorf("the channel destination, the feed's filters staying on the feed: %q %v", destFilters, err)
	}

	refused := func(what, sql, want string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %s, got %v", what, want, err)
		}
	}
	refused("a destination twice", `
		INSERT INTO feed_destinations (org_id, feed_id, type, channel_id)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000f1', 'channel', '00000000-0000-0000-0000-0000000000c1')`, "unique")
	refused("a destination of two kinds", `
		INSERT INTO feed_destinations (org_id, feed_id, type, channel_id, user_id)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000f1', 'channel',
		        '00000000-0000-0000-0000-0000000000c2', '00000000-0000-0000-0000-0000000000b1')`, "check")
	refused("a destination of the wrong kind", `
		INSERT INTO feed_destinations (org_id, feed_id, type, user_id)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000f1', 'channel', '00000000-0000-0000-0000-0000000000b1')`, "check")
	if _, err := conn.Exec(ctx, `
		INSERT INTO feed_destinations (org_id, feed_id, type, channel_id, created_at)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000f1', 'channel',
		        '00000000-0000-0000-0000-0000000000c2', NOW() + interval '1 hour')
	`); err != nil {
		t.Fatalf("a second destination: %v", err)
	}

	f.downTo(versionBefore(t, version))
	var typ, channel string
	var state string
	var due bool
	var personal bool
	if err := conn.QueryRow(ctx, `
		SELECT f.destination_type, f.channel_id::text,
		       (SELECT state FROM feed_events WHERE id = '00000000-0000-0000-0000-0000000000e2'),
		       (SELECT next_attempt_at > NOW() FROM feed_events WHERE id = '00000000-0000-0000-0000-0000000000e2'),
		       (SELECT personal FROM feeds WHERE id = '00000000-0000-0000-0000-0000000000f2')
		FROM feeds f WHERE f.id = '00000000-0000-0000-0000-0000000000f1'
	`).Scan(&typ, &channel, &state, &due, &personal); err != nil {
		t.Fatal(err)
	}
	if typ != "channel" || channel != "00000000-0000-0000-0000-0000000000c1" || state != "pending" || !due || !personal {
		t.Errorf("down: the first destination, the event still waiting: %s %s %s %v %v", typ, channel, state, due, personal)
	}
	if got := f.schemaSnapshot(); got != before {
		t.Errorf("down gives back 0077's schema exactly")
	}
	var tables *string
	if err := conn.QueryRow(ctx, `SELECT to_regclass('feed_destinations')::text`).Scan(&tables); err != nil || tables != nil {
		t.Errorf("down drops the tables: %v %v", tables, err)
	}
	refused("a feed with two destinations, after down", `
		INSERT INTO feeds (org_id, name, destination_type, channel_id, user_id, token_hash)
		VALUES ('00000000-0000-0000-0000-0000000000a1', 'Two', 'channel', '00000000-0000-0000-0000-0000000000c1',
		        '00000000-0000-0000-0000-0000000000b1', '\x09')`, "check")
	f.mustRun("up")
}
