package tasks

// Drive stage 1 on task comments: a full person still comments, and a file its
// sender removed reads as removed while the comment stays. Written before the
// build, from .scratch/drive/spec.md section 1 and Q-3, Q-10, Q-38, Q-42, Q-46;
// names the spec does not fix are in .scratch/drive/stage-1-test-contract.md.

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/pkg/protocol"
)

// stageTaskFile is a file uploaded for a task's comment and not yet posted.
func stageTaskFile(t *testing.T, pool *pgxpool.Pool, org *testsupport.Org, task, who uuid.UUID, name string, size int64) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	key := fmt.Sprintf("org-%s/tasks/%s/20261201T000000Z-%s-%s", org.ID, task, uuid.NewString()[:8], name)
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes)
		VALUES ($1, $2, 'tasks', $3, $4, $5, 'application/pdf', $6) RETURNING id
	`, org.ID, who, task.String(), key, name, size).Scan(&id); err != nil {
		t.Fatalf("stage task file: %v", err)
	}
	return id
}

// Q-10: a person who is full still posts a comment with no files.
func TestQ10AFullPersonStillCommentsWithoutFiles(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice-"+uuid.NewString()[:6]+"@example.test", "member")
	task := createTask(t, svc, org, "Roof survey")
	stageTaskFile(t, pool, org, task.ID, alice, "old.pdf", 5000)
	q := quota.NewService(pool)
	zero := int64(0)
	if err := q.SetPersonQuota(ctx, org.ID, org.OwnerID, alice, quota.ModeCustom, &zero); err != nil {
		t.Fatal(err)
	}
	if me, _ := q.Me(ctx, org.ID, alice); me == nil || me.State != quota.Full {
		t.Fatalf("Alice is full: %+v", me)
	}
	if _, err := svc.AddComment(ctx, org.ID, task.ID, alice, "words only", nil); err != nil {
		t.Errorf("Q-10: a comment with no files is never refused: %v", err)
	}
}

// Q-3: a task file stops counting when its task is deleted, through the real delete.
func TestQ3DeletingATaskStopsItsFilesCounting(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	task := createTask(t, svc, org, "To delete")
	file := stageTaskFile(t, pool, org, task.ID, org.OwnerID, "spec.pdf", 700)
	if _, err := svc.AddComment(ctx, org.ID, task.ID, org.OwnerID, "spec", []uuid.UUID{file}); err != nil {
		t.Fatal(err)
	}
	q := quota.NewService(pool)
	if n, _ := q.Used(ctx, org.ID, org.OwnerID); n != 700 {
		t.Fatalf("Q-3: the comment's file counts: %d", n)
	}
	if err := svc.DeleteTask(ctx, org.ID, task.ID, org.OwnerID, true); err != nil {
		t.Fatal(err)
	}
	if n, _ := q.Used(ctx, org.ID, org.OwnerID); n != 0 {
		t.Errorf("Q-3: deleting the task stops it counting: %d", n)
	}
}

// Q-38, Q-42: the comment stays, its other files stay, and the removed one is
// {id, removed: true}.
func TestQ42ACommentKeepsEverythingButTheRemovedFile(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	task := createTask(t, svc, org, "Site visit")
	gone := stageTaskFile(t, pool, org, task.ID, org.OwnerID, "estimate.pdf", 3000)
	kept := stageTaskFile(t, pool, org, task.ID, org.OwnerID, "photo.pdf", 10)
	comment, err := svc.AddComment(ctx, org.ID, task.ID, org.OwnerID, "the estimate and a photo", []uuid.UUID{gone, kept})
	if err != nil {
		t.Fatal(err)
	}
	only := stageTaskFile(t, pool, org, task.ID, org.OwnerID, "only.pdf", 10)
	lone, err := svc.AddComment(ctx, org.ID, task.ID, org.OwnerID, "", []uuid.UUID{only})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE attachments SET removed_at = NOW(), removed_by = $2 WHERE id = ANY($1)`, []uuid.UUID{gone, only}, org.OwnerID); err != nil {
		t.Fatal(err)
	}

	comments, err := svc.ListComments(ctx, org.ID, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var got, gotLone *TaskComment
	for i := range comments {
		switch comments[i].ID {
		case comment.ID:
			got = &comments[i]
		case lone.ID:
			gotLone = &comments[i]
		}
	}
	if got == nil || got.Content != "the estimate and a photo" {
		t.Fatalf("Q-42: the comment and its words stay: %+v", got)
	}
	if len(got.Attachments) != 2 {
		t.Fatalf("Q-42: both files keep their places: %+v", got.Attachments)
	}
	var removed, other Attachment
	for _, a := range got.Attachments {
		if a.ID == gone {
			removed = a
		} else {
			other = a
		}
	}
	if !removed.Removed || removed.Filename != "" || removed.ObjectKey != "" || removed.SizeBytes != 0 || removed.ContentType != "" {
		t.Errorf("Q-38: the removed file is {id, removed: true}: %+v", removed)
	}
	if other.ID != kept || other.Removed || other.Filename != "photo.pdf" || other.ObjectKey == "" {
		t.Errorf("Q-42: the other file is unchanged: %+v", other)
	}
	raw, _ := json.Marshal(removed)
	var asJSON map[string]any
	_ = json.Unmarshal(raw, &asJSON)
	for _, key := range []string{"filename", "sizeBytes", "objectKey", "contentType"} {
		if _, ok := asJSON[key]; ok {
			t.Errorf("Q-38: a removed file carries no %s: %s", key, raw)
		}
	}
	if asJSON["removed"] != true {
		t.Errorf("Q-38: removed: true: %s", raw)
	}
	if gotLone == nil || len(gotLone.Attachments) != 1 || !gotLone.Attachments[0].Removed {
		t.Errorf("Q-42: a comment that carried only the removed file stays: %+v", gotLone)
	}
}

// ── Q-46, the server half: open task pages are told ───────────────────────

type userFrames struct {
	mu   sync.Mutex
	sent map[string][]*protocol.Message
}

func (u *userFrames) BroadcastToUser(userID string, msg *protocol.Message) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.sent == nil {
		u.sent = map[string][]*protocol.Message{}
	}
	u.sent[userID] = append(u.sent[userID], msg)
}

func (u *userFrames) to(id uuid.UUID) []*protocol.Message {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]*protocol.Message(nil), u.sent[id.String()]...)
}

func TestQ46ARemovedCommentFileTellsEverybodyOnTheTask(t *testing.T) {
	svc, pool := newService(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	alice := testsupport.SeedUser(t, pool, org, "alice-"+uuid.NewString()[:6]+"@example.test", "member")
	task := createTask(t, svc, org, "Site visit")
	file := stageTaskFile(t, pool, org, task.ID, alice, "estimate.pdf", 3000)
	comment, err := svc.AddComment(ctx, org.ID, task.ID, alice, "estimate", []uuid.UUID{file})
	if err != nil {
		t.Fatal(err)
	}
	frames := &userFrames{}
	svc.SetBroadcaster(frames)

	var listener files.RemovalListener = svc
	listener.SentFileRemoved(ctx, files.RemovedFile{
		ID: file, OrgID: org.ID, Category: "tasks", RefID: task.ID.String(), CommentID: &comment.ID, RemovedBy: alice,
	})

	for name, who := range map[string]uuid.UUID{"the reporter": org.OwnerID, "the remover, in their other tabs": alice} {
		got := frames.to(who)
		if len(got) != 1 || got[0].Type != "task.comment" {
			t.Errorf("Q-46: %s is told: %+v", name, got)
			continue
		}
		var payload map[string]any
		_ = json.Unmarshal(got[0].Payload, &payload)
		if payload["taskId"] != task.ID.String() || payload["commentId"] != comment.ID.String() {
			t.Errorf("Q-46: which task and comment: %v", payload)
		}
	}

	// A chat file's removal is not the task's business.
	listener.SentFileRemoved(ctx, files.RemovedFile{ID: uuid.New(), OrgID: org.ID, Category: "chat", RefID: uuid.NewString(), RemovedBy: alice})
	if n := len(frames.to(org.OwnerID)); n != 1 {
		t.Errorf("Q-46: other categories are ignored: %d", n)
	}
}
