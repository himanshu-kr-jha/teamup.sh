package files

// The sweep of objects no row holds (.scratch/mail/spec.md, section 11,
// "Files: what is recorded is a checked copy", "Found"): a chat or task
// upload that was never recorded, and an upload's staging key put again
// after its file was recorded, are under the upload prefixes with no row
// pointing at them, and nothing else ever removes them. Against the real
// MinIO; what is left is read from MinIO directly.

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"

	"github.com/teamup/teamup/internal/testsupport"
)

type sweepWorld struct {
	t    *testing.T
	svc  *Service
	core *minio.Core
	org  *testsupport.Org
}

func newSweepWorld(t *testing.T) *sweepWorld {
	t.Helper()
	svc, core := liveService(t)
	return &sweepWorld{t: t, svc: svc, core: core, org: testsupport.SeedOrg(t, svc.db)}
}

// put writes an object under the organization's category.
func (w *sweepWorld) put(category, name string) string {
	w.t.Helper()
	key := fmt.Sprintf("org-%s/%s/%s/%s", w.org.ID, category, uuid.NewString(), name)
	w.putKey(key)
	return key
}

func (w *sweepWorld) putKey(key string) {
	w.t.Helper()
	body := []byte("bytes of " + key)
	if _, err := w.core.PutObject(context.Background(), w.svc.bucketName, key, bytes.NewReader(body), int64(len(body)), "", "", minio.PutObjectOptions{}); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() {
		_ = w.core.RemoveObject(context.Background(), w.svc.bucketName, key, minio.RemoveObjectOptions{})
	})
}

func (w *sweepWorld) there(key string) bool {
	w.t.Helper()
	_, err := w.core.StatObject(context.Background(), w.svc.bucketName, key, minio.StatObjectOptions{})
	return err == nil
}

func (w *sweepWorld) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.svc.db.Exec(context.Background(), sql, args...); err != nil {
		w.t.Fatal(err)
	}
}

func TestSweepRemovesUnheldUploads(t *testing.T) {
	w := newSweepWorld(t)
	// Small batches, so the sweep goes through several.
	w.svc.sweepBatch = 2

	// Nobody's: a chat upload never recorded, a task's, a meeting file's and
	// a Drive upload's whose records are gone.
	orphans := []string{
		w.put("chat", "never-recorded.png"), w.put("chat", "closed-the-page.pdf"),
		w.put("tasks", "a-503-nobody-retried.txt"),
		w.put(MeetingFilesCategory, "never-sent.png"),
		w.put(DriveCategory, "abandoned.bin"),
	}
	// A staging key put again after its file was recorded: the row holds
	// the checked copy, not the key the browser was given.
	staging := w.put("chat", "20261231T101010Z-abcdef123456-report.pdf")
	copied := staging[:len(staging)-len("20261231T101010Z-abcdef123456-report.pdf")] + "q8w7e6r5t4y3u2i1o0pa-20261231T101010Z-abcdef123456-report.pdf"
	w.putKey(copied)
	w.exec(`INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes, scan)
		VALUES ($1, $2, 'chat', $3, $4, 'report.pdf', 'application/pdf', 10, 'clean')`, w.org.ID, w.org.OwnerID, uuid.NewString(), copied)
	orphans = append(orphans, staging)

	// Held: an attachment and its thumbnail, a Drive file, a Drive upload
	// waiting for its completion, a multipart upload's assembled object.
	held := []string{copied}
	att, thumb := w.put("tasks", "spec.pdf"), w.put("tasks", "spec-thumb.png")
	w.exec(`INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, thumbnail_key, filename, content_type, size_bytes)
		VALUES ($1, $2, 'tasks', $3, $4, $5, 'spec.pdf', 'application/pdf', 10)`, w.org.ID, w.org.OwnerID, uuid.NewString(), att, thumb)
	held = append(held, att, thumb)
	root := uuid.New()
	w.exec(`INSERT INTO drive_items (id, org_id, space_kind, space_user_id, kind, name, owner_id) VALUES ($1, $2, 'personal', $3, 'folder', 'My files', $3)`,
		root, w.org.ID, w.org.OwnerID)
	driveFile := w.put(DriveCategory, "plan.docx")
	w.exec(`INSERT INTO drive_items (org_id, space_kind, space_user_id, parent_id, kind, name, owner_id, object_key, size_bytes)
		VALUES ($1, 'personal', $2, $3, 'file', 'plan.docx', $2, $4, 10)`, w.org.ID, w.org.OwnerID, root, driveFile)
	pending := w.put(DriveCategory, "uploading.mov")
	w.exec(`INSERT INTO drive_uploads (id, org_id, created_by, parent_id, name, size_bytes, object_key) VALUES ($1, $2, $3, $4, 'uploading.mov', 10, $5)`,
		uuid.New(), w.org.ID, w.org.OwnerID, root, pending)
	assembled := w.put("chat", "assembled.zip")
	w.exec(`INSERT INTO multipart_uploads (org_id, created_by, category, ref_id, object_key, storage_upload_id, filename, content_type, total_bytes, part_size, part_count)
		VALUES ($1, $2, 'chat', $3, $4, 'upload-id', 'assembled.zip', 'application/zip', 10, 5242880, 1)`,
		w.org.ID, w.org.OwnerID, uuid.NewString(), assembled)
	held = append(held, driveFile, pending, assembled)

	// Never swept, held or not: recordings, avatars, mail imports, exports,
	// the engine's mail, and another organization's.
	untouched := []string{
		w.put("recordings", "call.mp4"), w.put("avatars", "me.png"), w.put(MailImportCategory, "takeout.zip"),
		w.put("exports", "mail.zip"),
	}
	mailBlob := "mail/" + uuid.NewString()
	w.putKey(mailBlob)
	untouched = append(untouched, mailBlob)
	otherKey := fmt.Sprintf("org-%s/chat/%s/someone-elses.png", uuid.New(), uuid.New())
	w.putKey(otherKey)
	untouched = append(untouched, otherKey)

	// Everything written so far counts as old enough.
	removed, err := w.svc.sweepUnheldIn(context.Background(), w.org.ID, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if removed != len(orphans) {
		t.Errorf("the sweep removes the %d objects nobody holds, reported %d", len(orphans), removed)
	}
	for _, k := range orphans {
		if w.there(k) {
			t.Errorf("an object nobody holds is removed: %s", k)
		}
	}
	for _, k := range held {
		if !w.there(k) {
			t.Errorf("an object a row holds is never removed: %s", k)
		}
	}
	for _, k := range untouched {
		if !w.there(k) {
			t.Errorf("an object outside the upload prefixes is never removed: %s", k)
		}
	}
}

func TestSweepKeepsYoungObjects(t *testing.T) {
	w := newSweepWorld(t)
	// An upload on its way: its bytes are in, its record a moment away.
	young := w.put("chat", "on-its-way.png")
	removed, err := w.svc.SweepUnheldObjects(context.Background(), UnheldKept)
	if err != nil {
		t.Fatal(err)
	}
	if !w.there(young) {
		t.Errorf("an object under %s old is kept, however unheld", UnheldKept)
	}
	if UnheldKept != 24*time.Hour {
		t.Errorf("unheld objects are kept 24 hours, as every upload sweep keeps them: %s", UnheldKept)
	}
	_ = removed
	// This organization's alone, so other tests' objects cannot change the count.
	mine, err := w.svc.sweepUnheldIn(context.Background(), w.org.ID, time.Now().Add(-UnheldKept))
	if err != nil {
		t.Fatal(err)
	}
	if mine != 0 || !w.there(young) {
		t.Errorf("nothing of this organization is old enough to remove: %d removed, still there %v", mine, w.there(young))
	}
}
