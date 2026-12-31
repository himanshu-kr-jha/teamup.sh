package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/chat"
)

// Migration 0085 turns every channel name people chose into a slug, keeps the
// names unique in each organization, and leaves alone what is not named by
// people or not shown any more. A name that is a valid slug already keeps it,
// even when its channel is newer (c04); "the oldest keeps the plain slug"
// applies only among names that had to change. Going back gives the old names
// back.
func TestChannelSlugsMigrationConvertsNamesOnce(t *testing.T) {
	const version = 85
	f := newMigrateFixture(t)
	f.mustRun("up")
	f.downTo(version - 1)
	conn := f.conn()
	ctx := context.Background()

	long := strings.Repeat("Very Long Name ", 8) // 120 characters
	rows := []struct {
		id, org, name, kind string
		age                 int // days ago it was made
		deleted             bool
		want                string
	}{
		{"c01", "a1", "Team Design", "group", 30, false, "team-design"},
		{"c02", "a1", "team design", "public", 20, false, "team-design-3"},
		{"c03", "a1", "TEAM_DESIGN!", "group", 10, false, "team-design-4"},
		{"c04", "a1", "team-design-2", "group", 1, false, "team-design-2"}, // a slug already: kept, though newest,
		{"c05", "a1", "general", "public", 40, false, "general"},
		{"c06", "a1", "General", "announcement", 50, false, "general-2"},
		{"c07", "a1", "टीम", "group", 9, false, "channel"},
		{"c08", "a1", "🎉🎉", "group", 8, false, "channel-2"},
		{"c09", "a1", "Proj: Q4 Launch!", "group", 7, false, "proj-q4-launch"},
		{"c10", "a1", long, "group", 6, false, chat.ChannelNameSlug(long)},
		{"c11", "a1", long, "group", 5, false, strings.TrimRight(chat.ChannelNameSlug(long)[:78], "-") + "-2"},
		{"c12", "a1", "Old Stuff", "group", 60, true, "Old Stuff"},
		{"c13", "a1", "Team Design", "feed", 70, false, "Team Design"},
		{"c14", "a1", "Café Crew", "public", 4, false, "caf-crew"},
		{"c15", "a2", "Team Design", "group", 1, false, "team-design"},
	}
	var seed strings.Builder
	seed.WriteString(`
		INSERT INTO organizations (id, name, subdomain) VALUES
		  ('00000000-0000-0000-0000-0000000000a1', 'Slugs', 'slugs'),
		  ('00000000-0000-0000-0000-0000000000a2', 'Other', 'other');
		INSERT INTO users (id, org_id, name, email, role, is_active) VALUES
		  ('00000000-0000-0000-0000-0000000000b1', '00000000-0000-0000-0000-0000000000a1', 'Ann', 'ann@slugs.test', 'owner', true),
		  ('00000000-0000-0000-0000-0000000000b2', '00000000-0000-0000-0000-0000000000a2', 'Ola', 'ola@other.test', 'owner', true);
	`)
	for _, r := range rows {
		deleted := "NULL"
		if r.deleted {
			deleted = "NOW()"
		}
		user := "b1"
		if r.org == "a2" {
			user = "b2"
		}
		fmt.Fprintf(&seed, `INSERT INTO channels (id, org_id, name, type, created_by, created_at, deleted_at)
			VALUES ('00000000-0000-0000-0000-000000000%s', '00000000-0000-0000-0000-0000000000%s', '%s', '%s',
			        '00000000-0000-0000-0000-0000000000%s', NOW() - interval '%d days', %s);
		`, r.id, r.org, strings.ReplaceAll(r.name, "'", "''"), r.kind, user, r.age, deleted)
	}
	// A direct message and a person's own chat have no name of their own.
	seed.WriteString(`
		INSERT INTO channels (id, org_id, name, type, created_by) VALUES
		  ('00000000-0000-0000-0000-000000000d01', '00000000-0000-0000-0000-0000000000a1', NULL, 'dm', '00000000-0000-0000-0000-0000000000b1'),
		  ('00000000-0000-0000-0000-000000000d02', '00000000-0000-0000-0000-0000000000a1', NULL, 'self', '00000000-0000-0000-0000-0000000000b1');
	`)
	if _, err := conn.Exec(ctx, seed.String()); err != nil {
		t.Fatalf("seed: %v", err)
	}

	names := func() map[string]*string {
		t.Helper()
		got := map[string]*string{}
		res, err := conn.Query(ctx, `SELECT RIGHT(id::text, 3), name FROM channels`)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Close()
		for res.Next() {
			var id string
			var name *string
			if err := res.Scan(&id, &name); err != nil {
				t.Fatal(err)
			}
			got[id] = name
		}
		return got
	}

	f.mustRun("up")
	after := names()
	t.Log("before -> after")
	for _, r := range rows {
		got := after[r.id]
		if got == nil || *got != r.want {
			t.Errorf("%s %q (%s): want %q, got %v", r.id, r.name, r.kind, r.want, got)
			continue
		}
		t.Logf("%s %-12s %-30.30q -> %q", r.id, r.kind, r.name, *got)
		if !r.deleted && r.kind != "feed" && !chat.ValidChannelName(*got) {
			t.Errorf("%s: %q is not a valid channel name", r.id, *got)
		}
	}
	if after["d01"] != nil || after["d02"] != nil {
		t.Errorf("a direct message and a person's own chat keep no name: %v %v", after["d01"], after["d02"])
	}

	// Down gives every converted channel its old name back.
	f.downTo(version - 1)
	back := names()
	for _, r := range rows {
		if got := back[r.id]; got == nil || *got != r.name {
			t.Errorf("down gives back %s's name %q, got %v", r.id, r.name, got)
		}
	}
	f.mustRun("up")
	// A channel renamed after the migration keeps its new name on the way down.
	if _, err := conn.Exec(ctx, `UPDATE channels SET name = 'design-team' WHERE id = '00000000-0000-0000-0000-000000000c01'`); err != nil {
		t.Fatal(err)
	}
	f.downTo(version - 1)
	if got := names()["c01"]; got == nil || *got != "design-team" {
		t.Errorf("a channel renamed since keeps its name on the way down, got %v", got)
	}
}
