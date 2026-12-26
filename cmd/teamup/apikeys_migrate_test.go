package main

import (
	"context"
	"strings"
	"testing"
)

// API keys go up beside existing task history, which keeps its rows with no
// key; the database keeps one live name per person and only ever a hash. Going
// back forgets the keys and the marks they left, and keeps the history itself.
func TestAPIKeysMigrationIsReversibleAndKeepsHistory(t *testing.T) {
	const version = 79
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(versionBefore(t, version))
	conn := f.conn()
	ctx := context.Background()
	if _, err := conn.Exec(ctx, `
		INSERT INTO organizations (id, name, subdomain) VALUES ('00000000-0000-0000-0000-0000000000a1', 'Keys', 'keys');
		INSERT INTO users (id, org_id, name, email, role, is_active)
		VALUES ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000a1', 'Bea', 'bea@keys.test', 'member', true);
		INSERT INTO tasks (id, org_id, reporter_id, title, status, priority, task_type)
		VALUES ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000b1', 'Fix sign-in', 'todo', 'medium', 'task');
		INSERT INTO task_activities (task_id, user_id, field, new_value)
		VALUES ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000b1', 'created', 'Fix sign-in');
		INSERT INTO task_comments (task_id, user_id, content)
		VALUES ('00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000b1', 'written before keys');
	`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	f.mustRun("up")

	var unmarked int
	if err := conn.QueryRow(ctx, `
		SELECT (SELECT COUNT(*) FROM task_activities WHERE api_key_id IS NULL AND api_key_name IS NULL)
		     + (SELECT COUNT(*) FROM task_comments WHERE api_key_id IS NULL AND api_key_name IS NULL)`).Scan(&unmarked); err != nil {
		t.Fatal(err)
	}
	if unmarked != 2 {
		t.Errorf("history from before keys is nobody's key: %d rows", unmarked)
	}

	insert := `INSERT INTO api_keys (org_id, user_id, name, scope, token_hash, hint)
		VALUES ('00000000-0000-0000-0000-0000000000a1', '00000000-0000-0000-0000-0000000000b1', $1, $2, $3, 'abcd')`
	hash := func(b byte) []byte { return []byte(strings.Repeat(string(rune('a'+b)), 32)) }
	if _, err := conn.Exec(ctx, insert, "Laptop", "write", hash(0)); err != nil {
		t.Fatalf("a key: %v", err)
	}
	// Names are kept apart by the service, which knows which keys still work.
	if _, err := conn.Exec(ctx, insert, "laptop", "read", hash(1)); err != nil {
		t.Errorf("the table leaves names to the service: %v", err)
	}
	if _, err := conn.Exec(ctx, insert, "Other", "admin", hash(2)); err == nil {
		t.Error("a key is read or write and nothing else")
	}
	if _, err := conn.Exec(ctx, insert, "Short", "read", []byte("not a hash")); err == nil {
		t.Error("only a SHA-256 is kept")
	}
	if _, err := conn.Exec(ctx, `UPDATE api_keys SET revoked_at = NOW() WHERE name = 'Laptop'`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, insert, "Laptop", "read", hash(3)); err != nil {
		t.Errorf("a revoked key's name can be used again: %v", err)
	}
	if _, err := conn.Exec(ctx, `
		UPDATE task_activities SET api_key_id = (SELECT id FROM api_keys WHERE name = 'Laptop' AND revoked_at IS NULL), api_key_name = 'Laptop'`); err != nil {
		t.Fatal(err)
	}
	f.downTo(versionBefore(t, version))
	var activities, comments int
	var keys *string
	if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM task_activities), (SELECT COUNT(*) FROM task_comments), to_regclass('api_keys')::text`).
		Scan(&activities, &comments, &keys); err != nil {
		t.Fatal(err)
	}
	if activities != 1 || comments != 1 || keys != nil {
		t.Errorf("down forgets the keys and keeps the history: %d %d %v", activities, comments, keys)
	}
	f.mustRun("up")
}
