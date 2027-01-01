package files

// Drive stage 1: a sender removes a file they sent, at any time, and the space
// it took is freed (owner decision, 17 December 2026). Written before the
// build, from .scratch/drive/spec.md "Removing a file you sent" and Q-34 to
// Q-44; names the spec does not fix are in
// .scratch/drive/stage-1-test-contract.md.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"

	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
)

// sentFile is a file somebody sent with a chat message or a task comment.
type sentFile struct {
	id, parent uuid.UUID // the attachment and its message or comment
	key, name  string
	size       int64
}

// sendChatFile is who sending a chat file of size bytes, ago before now.
func (w *quotaWorld) sendChatFile(who, channel uuid.UUID, name string, size int64, ago time.Duration) sentFile {
	w.t.Helper()
	f := sentFile{parent: uuid.New(), name: name, size: size}
	at := time.Now().Add(-ago)
	w.exec(`INSERT INTO messages (id, org_id, channel_id, user_id, content, created_at) VALUES ($1, $2, $3, $4, 'the file', $5)`,
		f.parent, w.org.ID, channel, who, at)
	f.key = fmt.Sprintf("org-%s/chat/%s/20261201T000000Z-%s-%s", w.org.ID, channel, uuid.NewString()[:8], name)
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes, message_id, created_at)
		VALUES ($1, $2, 'chat', $3, $4, $5, 'application/pdf', $6, $7, $8) RETURNING id
	`, w.org.ID, who, channel.String(), f.key, name, size, f.parent, at).Scan(&f.id); err != nil {
		w.t.Fatalf("seed sent file: %v", err)
	}
	w.land(f.key, size)
	return f
}

// sendTaskFile is who posting a comment with a file on the world's task.
func (w *quotaWorld) sendTaskFile(who uuid.UUID, name string, size int64) sentFile {
	w.t.Helper()
	f := sentFile{parent: uuid.New(), name: name, size: size}
	w.exec(`INSERT INTO task_comments (id, task_id, user_id, content, created_at) VALUES ($1, $2, $3, 'attached', NOW())`, f.parent, w.task, who)
	f.key = fmt.Sprintf("org-%s/tasks/%s/20261201T000000Z-%s-%s", w.org.ID, w.task, uuid.NewString()[:8], name)
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes, comment_id)
		VALUES ($1, $2, 'tasks', $3, $4, $5, 'application/pdf', $6, $7) RETURNING id
	`, w.org.ID, who, w.task.String(), f.key, name, size, f.parent).Scan(&f.id); err != nil {
		w.t.Fatalf("seed task file: %v", err)
	}
	w.land(f.key, size)
	return f
}

func (w *quotaWorld) remove(who uuid.UUID, role string, id string, perms ...string) int {
	w.t.Helper()
	return send(w.t, w.as(who, role, perms...), http.MethodPost, "/api/files/"+id+"/remove", nil).Code
}

func (w *quotaWorld) stillStored(key string) bool {
	w.fake.mu.Lock()
	defer w.fake.mu.Unlock()
	_, ok := w.fake.objects[key]
	return ok
}

type removalState struct {
	removedAt, bytesDeletedAt *time.Time
	removedBy                 *uuid.UUID
}

func (w *quotaWorld) state(id uuid.UUID) removalState {
	w.t.Helper()
	var s removalState
	if err := w.pool.QueryRow(w.ctx(), `SELECT removed_at, removed_by, bytes_deleted_at FROM attachments WHERE id = $1`, id).
		Scan(&s.removedAt, &s.removedBy, &s.bytesDeletedAt); err != nil {
		w.t.Fatalf("read removal state: %v", err)
	}
	return s
}

// downloadLink asks for a link to key as who, and returns the status and body.
func (w *quotaWorld) downloadLink(who uuid.UUID, key, name string) (int, string) {
	w.t.Helper()
	q := url.Values{"objectKey": {key}, "filename": {name}}
	rec := send(w.t, w.as(who, "member"), http.MethodGet, "/api/files/download-url?"+q.Encode(), nil)
	return rec.Code, rec.Body.String()
}

// listed is the attachments listing of a parent, as raw JSON objects.
func (w *quotaWorld) listed(who uuid.UUID, category, ref string) []map[string]any {
	w.t.Helper()
	rec := send(w.t, w.as(who, "member"), http.MethodGet, "/api/files?category="+category+"&refId="+ref, nil)
	expectCode(w.t, rec, http.StatusOK)
	var body struct {
		Attachments []map[string]any `json:"attachments"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		w.t.Fatalf("decode listing: %v", err)
	}
	return body.Attachments
}

// listener records what it is told about removals.
type listener struct {
	mu   sync.Mutex
	told []RemovedFile
}

func (l *listener) SentFileRemoved(_ context.Context, f RemovedFile) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.told = append(l.told, f)
}

func (l *listener) heard() []RemovedFile {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]RemovedFile(nil), l.told...)
}

// ── Q-34 ──────────────────────────────────────────────────────────────────

func TestQ34ASenderRemovesAChatFileSentTwoDaysAgo(t *testing.T) {
	w := newQuotaWorld(t)
	heard := &listener{}
	w.svc.AddRemovalListener(heard)
	f := w.sendChatFile(w.ann, w.channel, "report.pdf", 4000, 48*time.Hour)
	w.uses(w.ann, 100)
	if got := w.used(w.ann); got != 4100 {
		t.Fatalf("before: %d", got)
	}

	// Long past the 3-minute window for deleting the message.
	if code := w.remove(w.ann, "member", f.id.String()); code != http.StatusOK {
		t.Fatalf("Q-34: the sender removes it at any time: %d", code)
	}
	if got := w.used(w.ann); got != 100 {
		t.Errorf("Q-34: usage drops by its size at once: %d", got)
	}
	if w.stillStored(f.key) {
		t.Errorf("Q-34: the object is gone from the bucket")
	}
	s := w.state(f.id)
	if s.removedAt == nil || s.removedBy == nil || *s.removedBy != w.ann || s.bytesDeletedAt == nil {
		t.Errorf("Q-34: removed_at, removed_by and bytes_deleted_at are set: %+v", s)
	}
	// The message is untouched.
	var deleted *time.Time
	var content string
	if err := w.pool.QueryRow(w.ctx(), `SELECT content, deleted_at FROM messages WHERE id = $1`, f.parent).Scan(&content, &deleted); err != nil || deleted != nil || content != "the file" {
		t.Errorf("Q-42: the message stays as it was: %q %v %v", content, deleted, err)
	}
	// Whoever shows the conversation is told, once, after the commit.
	got := heard.heard()
	if len(got) != 1 || got[0].ID != f.id || got[0].OrgID != w.org.ID || got[0].Category != "chat" || got[0].RefID != w.channel.String() ||
		got[0].MessageID == nil || *got[0].MessageID != f.parent || got[0].CommentID != nil || got[0].RemovedBy != w.ann {
		t.Errorf("Q-45: the listeners are told what was removed: %+v", got)
	}
}

// ── Q-35 ──────────────────────────────────────────────────────────────────

func TestQ35AfterwardsNobodyGetsALinkAndListingsHideIt(t *testing.T) {
	w := newQuotaWorld(t)
	f := w.sendChatFile(w.ann, w.channel, "report.pdf", 4000, time.Hour)
	other := w.sendChatFile(w.bob, w.channel, "kept.pdf", 10, time.Hour)
	if code, _ := w.downloadLink(w.bob, f.key, f.name); code != http.StatusOK {
		t.Fatalf("before: Bob opens it: %d", code)
	}
	if code := w.remove(w.ann, "member", f.id.String()); code != http.StatusOK {
		t.Fatalf("remove: %d", code)
	}

	for _, who := range []uuid.UUID{w.bob, w.ann} {
		code, body := w.downloadLink(who, f.key, f.name)
		if code != http.StatusNotFound || !strings.Contains(body, "File removed by the sender") {
			t.Errorf("Q-35: a link is refused with 404 File removed by the sender: %d %s", code, body)
		}
	}
	if _, err := w.svc.GenerateDownloadURL(w.ctx(), w.org.ID.String(), w.bob.String(), f.key, f.name, true); !errors.Is(err, ErrFileRemoved) {
		t.Errorf("Q-35: the service says ErrFileRemoved: %v", err)
	}
	if code, _ := w.downloadLink(w.bob, other.key, other.name); code != http.StatusOK {
		t.Errorf("Q-42: the other file still opens: %d", code)
	}

	var found map[string]any
	for _, a := range w.listed(w.bob, "chat", w.channel.String()) {
		if a["id"] == f.id.String() {
			found = a
		}
	}
	if found == nil {
		t.Fatalf("Q-35: the removed file is still listed, as removed")
	}
	if found["removed"] != true {
		t.Errorf("Q-35: removed: true: %v", found)
	}
	for _, key := range []string{"filename", "sizeBytes", "objectKey", "contentType"} {
		if _, ok := found[key]; ok {
			t.Errorf("Q-35: a removed file has no %s: %v", key, found)
		}
	}
}

// ── Q-36: against a real object store ────────────────────────────────────

func TestLiveQ36ALinkFetchedBeforeTheRemovalStopsWorking(t *testing.T) {
	svc, core := liveService(t)
	ctx := context.Background()
	pool := svc.db
	svc.SetQuota(quota.NewService(pool))
	org := testsupport.SeedOrg(t, pool)
	ann := testsupport.SeedUser(t, pool, org, "ann-"+uuid.NewString()[:6]+"@example.test", "member")
	bob := testsupport.SeedUser(t, pool, org, "bob-"+uuid.NewString()[:6]+"@example.test", "member")
	channel := testsupport.SeedChannel(t, pool, org, "general", ann, bob)

	up, err := svc.GenerateUploadURL(ctx, UploadRequest{
		OrgID: org.ID.String(), UserID: ann.String(), Category: "chat", RefID: channel.String(),
		Filename: "report.pdf", ContentType: "application/pdf", Size: 2048,
	})
	if err != nil {
		t.Fatalf("presign: %v", err)
	}
	t.Cleanup(func() { _ = core.RemoveObject(ctx, svc.bucketName, up.ObjectKey, minio.RemoveObjectOptions{}) })
	if code, body := putPart(t, up.UploadURL, testsupport.MakeGenuine("report.pdf", bytes.Repeat([]byte("r"), 2048))); code != http.StatusOK {
		t.Fatalf("PUT: %d %s", code, body)
	}
	att, err := svc.RecordAttachment(ctx, AttachmentRecord{
		OrgID: org.ID, UploadedBy: ann, Category: "chat", RefID: channel.String(),
		ObjectKey: up.ObjectKey, Filename: "report.pdf", ContentType: "application/pdf", SizeBytes: 2048,
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	msg := uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO messages (id, org_id, channel_id, user_id, content) VALUES ($1, $2, $3, $4, 'the report')`, msg, org.ID, channel, ann); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE attachments SET message_id = $1 WHERE id = $2`, msg, att.ID); err != nil {
		t.Fatal(err)
	}

	link, err := svc.GenerateDownloadURL(ctx, org.ID.String(), bob.String(), att.ObjectKey, "report.pdf", false)
	if err != nil {
		t.Fatalf("Bob's link: %v", err)
	}
	if code := getStatus(t, link); code != http.StatusOK {
		t.Fatalf("Q-36: before, Bob's link works: %d", code)
	}
	if err := svc.RemoveSentFile(ctx, org.ID, ann, att.ID); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if code := getStatus(t, link); code != http.StatusNotFound {
		t.Errorf("Q-36: the link Bob fetched before answers 404 from storage after: %d", code)
	}
	if _, err := core.StatObject(ctx, svc.bucketName, att.ObjectKey, minio.StatObjectOptions{}); err == nil {
		t.Errorf("Q-34: the object is gone from the bucket")
	}
}

func getStatus(t *testing.T, rawurl string) int {
	t.Helper()
	resp, err := http.Get(rawurl)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// ── Q-37 ──────────────────────────────────────────────────────────────────

func TestQ37WhenStorageRefusesTheDeleteTheSweepFinishesIt(t *testing.T) {
	w := newQuotaWorld(t)
	f := w.sendChatFile(w.ann, w.channel, "report.pdf", 4000, time.Hour)
	w.fake.mu.Lock()
	w.fake.failRemove = true
	w.fake.mu.Unlock()

	if code := w.remove(w.ann, "member", f.id.String()); code != http.StatusOK {
		t.Fatalf("Q-37: the removal still succeeds: %d", code)
	}
	if got := w.used(w.ann); got != 0 {
		t.Errorf("Q-37: usage still drops: %d", got)
	}
	if !w.stillStored(f.key) {
		t.Errorf("Q-37: storage refused, so the object (and Bob's old link) is still there")
	}
	if s := w.state(f.id); s.removedAt == nil || s.bytesDeletedAt != nil {
		t.Errorf("Q-37: removed, bytes not yet deleted: %+v", s)
	}
	// Still no new link for anybody.
	if code, _ := w.downloadLink(w.bob, f.key, f.name); code != http.StatusNotFound {
		t.Errorf("Q-35/Q-37: no new link: %d", code)
	}

	// The next sweep tries again; while storage still refuses, nothing is marked.
	if _, err := w.svc.SweepAbandonedUploads(w.ctx(), time.Hour); err != nil {
		t.Logf("a sweep that could not delete may say so: %v", err)
	}
	if s := w.state(f.id); s.bytesDeletedAt != nil {
		t.Errorf("Q-37: not marked while storage refuses: %+v", s)
	}

	w.fake.mu.Lock()
	w.fake.failRemove = false
	w.fake.mu.Unlock()
	if _, err := w.svc.SweepAbandonedUploads(w.ctx(), time.Hour); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if w.stillStored(f.key) {
		t.Errorf("Q-37: the next sweep deletes the object, after which the link fails")
	}
	if s := w.state(f.id); s.bytesDeletedAt == nil {
		t.Errorf("Q-37: and sets bytes_deleted_at: %+v", s)
	}
	// The row stays, so the message can still say what was there.
	if n := w.count(`SELECT COUNT(*) FROM attachments WHERE id = $1`, f.id); n != 1 {
		t.Errorf("the removed row is kept: %d", n)
	}
	// A sweep after that does not try again.
	w.fake.mu.Lock()
	before := len(w.fake.removed)
	w.fake.mu.Unlock()
	if _, err := w.svc.SweepAbandonedUploads(w.ctx(), time.Hour); err != nil {
		t.Fatal(err)
	}
	w.fake.mu.Lock()
	after := len(w.fake.removed)
	w.fake.mu.Unlock()
	if after != before {
		t.Errorf("Q-37: a removal already finished is not retried: %d -> %d", before, after)
	}
}

// ── Q-38: the same on a task comment ─────────────────────────────────────

func TestQ38ASenderRemovesATaskCommentFile(t *testing.T) {
	w := newQuotaWorld(t)
	heard := &listener{}
	w.svc.AddRemovalListener(heard)
	f := w.sendTaskFile(w.ann, "estimate.pdf", 3000)
	if got := w.used(w.ann); got != 3000 {
		t.Fatalf("before: %d", got)
	}
	if code := w.remove(w.ann, "member", f.id.String()); code != http.StatusOK {
		t.Fatalf("Q-38: remove a task comment file: %d", code)
	}
	if got := w.used(w.ann); got != 0 {
		t.Errorf("Q-38: usage drops: %d", got)
	}
	if w.stillStored(f.key) {
		t.Errorf("Q-38: the object is gone")
	}
	code, body := w.downloadLink(w.bob, f.key, f.name)
	if code != http.StatusNotFound || !strings.Contains(body, "File removed by the sender") {
		t.Errorf("Q-38: Bob gets 404: %d %s", code, body)
	}
	var found map[string]any
	for _, a := range w.listed(w.bob, "tasks", w.task.String()) {
		if a["id"] == f.id.String() {
			found = a
		}
	}
	if found == nil || found["removed"] != true || found["filename"] != nil {
		t.Errorf("Q-38: listed as {id, removed: true}: %v", found)
	}
	got := heard.heard()
	if len(got) != 1 || got[0].Category != "tasks" || got[0].RefID != w.task.String() || got[0].CommentID == nil || *got[0].CommentID != f.parent || got[0].MessageID != nil {
		t.Errorf("Q-46: the listeners are told about the comment: %+v", got)
	}
}

// ── Q-39 ──────────────────────────────────────────────────────────────────

func TestQ39NobodyButTheSenderRemovesAFileNotEvenTheOwner(t *testing.T) {
	w := newQuotaWorld(t)
	heard := &listener{}
	w.svc.AddRemovalListener(heard)
	chatFile := w.sendChatFile(w.ann, w.channel, "report.pdf", 4000, time.Hour)
	taskFile := w.sendTaskFile(w.ann, "estimate.pdf", 3000)
	admin := testsupport.SeedUser(t, w.pool, w.org, "hal-"+uuid.NewString()[:6]+"@example.test", "admin")

	for _, f := range []sentFile{chatFile, taskFile} {
		for name, code := range map[string]int{
			"Bob, a member of the channel":          w.remove(w.bob, "member", f.id.String()),
			"the owner, who holds everything":       w.remove(w.org.OwnerID, "owner", f.id.String()),
			"an administrator with every right":     w.remove(admin, "admin", f.id.String(), "*"),
			"channels, tasks, meetings and storage": w.remove(w.bob, "member", f.id.String(), "channels.all", "tasks.all", "meetings.all", "storage.manage"),
		} {
			if code != http.StatusNotFound {
				t.Errorf("Q-39: %s asking to remove %s gets 404, got %d", name, f.name, code)
			}
		}
		if s := w.state(f.id); s.removedAt != nil {
			t.Errorf("Q-39: nothing changed for %s: %+v", f.name, s)
		}
		if !w.stillStored(f.key) {
			t.Errorf("Q-39: %s is still stored", f.name)
		}
	}
	if got := w.used(w.ann); got != 7000 {
		t.Errorf("Q-39: Ann's usage is unchanged: %d", got)
	}
	if len(heard.heard()) != 0 {
		t.Errorf("Q-39: nobody is told of a removal that did not happen: %+v", heard.heard())
	}

	// Another organization's sender cannot reach it either.
	other := testsupport.SeedOrg(t, w.pool)
	if code := send(t, signedIn(w.svc, other.ID, other.OwnerID, "owner"), http.MethodPost, "/api/files/"+chatFile.id.String()+"/remove", nil).Code; code != http.StatusNotFound {
		t.Errorf("Q-39: another organization gets 404: %d", code)
	}
}

// ── Q-41 ──────────────────────────────────────────────────────────────────

func TestQ41AForwardedCopyIsNotTouchedByTheOriginalsRemoval(t *testing.T) {
	w := newQuotaWorld(t)
	elsewhere := testsupport.SeedChannel(t, w.pool, w.org, "elsewhere", w.bob, w.org.OwnerID)
	orig := w.sendChatFile(w.ann, w.channel, "plan.pdf", 4000, time.Hour)
	// Bob forwarded it: a copy of his own, under the other conversation's key.
	copied := w.sendChatFile(w.bob, elsewhere, "plan.pdf", 4000, 30*time.Minute)
	if got := w.used(w.bob); got != 4000 {
		t.Fatalf("Q-41: the copy counts against Bob: %d", got)
	}

	if code := w.remove(w.ann, "member", orig.id.String()); code != http.StatusOK {
		t.Fatalf("remove: %d", code)
	}
	if s := w.state(copied.id); s.removedAt != nil {
		t.Errorf("Q-41: the copy is not removed: %+v", s)
	}
	if !w.stillStored(copied.key) {
		t.Errorf("Q-41: the copy's object stays")
	}
	for _, who := range []uuid.UUID{w.bob, w.org.OwnerID} {
		if code, body := w.downloadLink(who, copied.key, copied.name); code != http.StatusOK {
			t.Errorf("Q-41: the copy still opens for the people in its conversation: %d %s", code, body)
		}
	}
	if got := w.used(w.bob); got != 4000 {
		t.Errorf("Q-41: and still counts against Bob: %d", got)
	}
	// Bob can remove his own copy.
	if code := w.remove(w.bob, "member", copied.id.String()); code != http.StatusOK {
		t.Errorf("Q-41: the forwarder removes their copy themselves: %d", code)
	}
}

// ── Q-43 ──────────────────────────────────────────────────────────────────

func TestQ43RemovingTwiceOrAFileNotYetSentIs404(t *testing.T) {
	w := newQuotaWorld(t)
	f := w.sendChatFile(w.ann, w.channel, "report.pdf", 4000, time.Hour)
	if code := w.remove(w.ann, "member", f.id.String()); code != http.StatusOK {
		t.Fatalf("first removal: %d", code)
	}
	if code := w.remove(w.ann, "member", f.id.String()); code != http.StatusNotFound {
		t.Errorf("Q-43: removing an already removed file is 404: %d", code)
	}

	// Staged and not sent: thrown away with the discard route, not removed.
	staged := w.uses(w.ann, 10)
	w.exec(`UPDATE attachments SET message_id = NULL WHERE id = $1`, staged)
	if code := w.remove(w.ann, "member", staged.String()); code != http.StatusNotFound {
		t.Errorf("Q-43: a file not yet sent is 404: %d", code)
	}
	var removedAt *time.Time
	if err := w.pool.QueryRow(w.ctx(), `SELECT removed_at FROM attachments WHERE id = $1`, staged).Scan(&removedAt); err != nil || removedAt != nil {
		t.Errorf("Q-43: the unsent file is untouched: %v %v", removedAt, err)
	}
	if code := send(t, w.as(w.ann, "member"), http.MethodDelete, "/api/files/"+staged.String(), nil).Code; code != http.StatusOK {
		t.Errorf("Q-43: it is still discarded the old way: %d", code)
	}

	if code := w.remove(w.ann, "member", uuid.NewString()); code != http.StatusNotFound {
		t.Errorf("a file that never existed is 404: %d", code)
	}
	if code := w.remove(w.ann, "member", "not-an-id"); code != http.StatusBadRequest && code != http.StatusNotFound {
		t.Errorf("a malformed id: %d", code)
	}
}

// ── Q-44 ──────────────────────────────────────────────────────────────────

func TestQ44AFullPersonRemovesFilesAndCanUploadAgain(t *testing.T) {
	w := newQuotaWorld(t)
	w.setQuota(w.ann, 1000)
	big := w.sendChatFile(w.ann, w.channel, "big.pdf", 600, 72*time.Hour)
	w.sendTaskFile(w.ann, "small.pdf", 400)
	refusalOf(t, w.askURL(w.ann, "chat", w.channel.String(), "next.pdf", 500))

	if code := w.remove(w.ann, "member", big.id.String()); code != http.StatusOK {
		t.Fatalf("remove: %d", code)
	}
	me, err := w.quota.Me(w.ctx(), w.org.ID, w.ann)
	if err != nil {
		t.Fatal(err)
	}
	if me.UsedBytes != 400 || me.State != quota.OK {
		t.Errorf("Q-44: below the quota again: %+v", me)
	}
	expectCode(t, w.askURL(w.ann, "chat", w.channel.String(), "next.pdf", 500), http.StatusOK)
}
