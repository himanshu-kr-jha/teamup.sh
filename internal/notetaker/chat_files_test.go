package notetaker

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A picture or a file shared in the meeting's chat is in the minutes by name,
// so a message of only files is not an empty line.
func TestFilesSharedInTheChatAreNamedInTheTranscript(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	at := time.Now().Add(-time.Minute).UTC().Truncate(time.Microsecond)
	onlyFiles, withText := uuid.New(), uuid.New()
	for _, m := range []struct {
		id      uuid.UUID
		content string
		at      time.Time
	}{{onlyFiles, "", at}, {withText, "The plan", at.Add(time.Second)}} {
		if _, err := w.svc.db.Exec(ctx, `INSERT INTO call_messages (id, call_id, sender_user_id, sender_name, content, created_at) VALUES ($1, $2, $3, 'Ada Archer', $4, $5)`,
			m.id, w.callID, w.ada, m.content, m.at); err != nil {
			t.Fatal(err)
		}
	}
	for i, f := range []struct {
		msg  uuid.UUID
		name string
	}{{onlyFiles, "whiteboard.png"}, {onlyFiles, "notes.txt"}, {withText, "Plan.pdf"}} {
		if _, err := w.svc.db.Exec(ctx, `
			INSERT INTO call_message_files (org_id, call_id, message_id, uploaded_by_user, object_key, filename, content_type, size_bytes, position)
			VALUES ($1, $2, $3, $4, $5, $6, '', 10, $7)`,
			w.orgID, w.callID, f.msg, w.ada, "org-x/meetings/y/"+uuid.NewString(), f.name, i); err != nil {
			t.Fatal(err)
		}
	}

	lines, err := w.svc.chatLines(ctx, w.callID)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("two lines: %+v", lines)
	}
	if lines[0].Text != "Shared whiteboard.png, notes.txt" {
		t.Errorf("only files: %q", lines[0].Text)
	}
	if lines[1].Text != "The plan (shared Plan.pdf)" {
		t.Errorf("text and a file: %q", lines[1].Text)
	}
}
