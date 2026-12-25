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
