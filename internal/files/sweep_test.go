package files

// The sweep of objects no row holds (.scratch/mail/spec.md, section 11,
// "Files: what is recorded is a checked copy", "Found"): a chat or task
// upload that was never recorded, and an upload's staging key put again
// after its file was recorded, are under the upload prefixes with no row
// pointing at them, and nothing else ever removes them. It names them
// (TEAMUP_SWEEP_UNHELD=log) or moves them to trash/ (move), never deletes
// them at once, and moves nothing past its cap or when it cannot read the
// holders. Against the real MinIO; what is left is read from MinIO directly.

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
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
		for _, k := range []string{key, TrashPrefix + key} {
			_ = w.core.RemoveObject(context.Background(), w.svc.bucketName, k, minio.RemoveObjectOptions{})
		}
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

// sweep runs the sweep over the world's organization, everything written in
// the last hour counting as old enough.
func (w *sweepWorld) sweep(ctx context.Context) (SweepReport, error) {
	return w.svc.sweepUnheld(ctx, []uuid.UUID{w.org.ID}, time.Now().Add(time.Hour), time.Now().Add(-TrashKept))
}

type sweepCase struct {
	orphans, held, untouched []string
}

// seed puts objects nobody holds, objects every kind of holder holds under
// the swept prefixes, and objects outside them.
func (w *sweepWorld) seed() sweepCase {
	w.t.Helper()
	var c sweepCase
	// Nobody's: a chat upload never recorded, a task's, a meeting file's and
	// a Drive upload's whose records are gone.
	c.orphans = []string{
		w.put("chat", "never-recorded.png"), w.put("chat", "closed-the-page.pdf"),
		w.put("tasks", "a-503-nobody-retried.txt"),
		w.put(MeetingFilesCategory, "never-sent.png"),
		w.put(DriveCategory, "abandoned.bin"),
	}
	// A staging key put again after its file was recorded: the row holds
	// the checked copy, not the key the browser was given.
	name := "20261231T101010Z-abcdef123456-report.pdf"
	staging := w.put("chat", name)
	copied := strings.TrimSuffix(staging, name) + "q8w7e6r5t4y3u2i1o0pa-" + name
	w.putKey(copied)
	w.exec(`INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes, scan)
		VALUES ($1, $2, 'chat', $3, $4, 'report.pdf', 'application/pdf', 10, 'clean')`, w.org.ID, w.org.OwnerID, uuid.NewString(), copied)
	c.orphans = append(c.orphans, staging)

	// Held, each by a holder of its own, all under swept prefixes.
	c.held = []string{copied}
	att, thumb := w.put("tasks", "spec.pdf"), w.put("tasks", "spec-thumb.png")
	w.exec(`INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, thumbnail_key, filename, content_type, size_bytes)
		VALUES ($1, $2, 'tasks', $3, $4, $5, 'spec.pdf', 'application/pdf', 10)`, w.org.ID, w.org.OwnerID, uuid.NewString(), att, thumb)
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
	call := uuid.New()
	w.exec(`INSERT INTO calls (id, org_id, room_name, created_by) VALUES ($1, $2, $3, $4)`, call, w.org.ID, "room-"+call.String(), w.org.OwnerID)
	meetingFile := w.put(MeetingFilesCategory, "slides.pdf")
	w.exec(`INSERT INTO call_message_files (org_id, call_id, uploaded_by_user, object_key, filename, size_bytes) VALUES ($1, $2, $3, $4, 'slides.pdf', 10)`,
		w.org.ID, call, w.org.OwnerID, meetingFile)
	recording := w.put(MeetingFilesCategory, "a-recording-filed-here.mp4")
	w.exec(`INSERT INTO call_recordings (org_id, call_id, object_key) VALUES ($1, $2, $3)`, w.org.ID, call, recording)
	box := uuid.New()
	w.exec(`INSERT INTO mailboxes (id, org_id, kind, name) VALUES ($1, $2, 'shared', 'Sales')`, box, w.org.ID)
	imported := w.put("chat", "an-import-filed-here.mbox")
	w.exec(`INSERT INTO mail_imports (org_id, mailbox_id, source, upload_key) VALUES ($1, $2, 'file', $3)`, w.org.ID, box, imported)
	exported := w.put(DriveCategory, "an-export-filed-here.zip")
	w.exec(`INSERT INTO mail_exports (org_id, requested_by, kind, mailbox_ids, object_key) VALUES ($1, $2, 'own', ARRAY[$3::uuid], $4)`,
		w.org.ID, w.org.OwnerID, box, exported)
	c.held = append(c.held, att, thumb, driveFile, pending, assembled, meetingFile, recording, imported, exported)

	// Never swept, held or not: recordings, avatars, mail imports, exports,
	// the engine's mail, and another organization's.
	c.untouched = []string{
		w.put("recordings", "call.mp4"), w.put("avatars", "me.png"), w.put(MailImportCategory, "takeout.zip"),
		w.put("exports", "mail.zip"),
	}
	mailBlob := "mail/" + uuid.NewString()
	w.putKey(mailBlob)
	otherKey := fmt.Sprintf("org-%s/chat/%s/someone-elses.png", uuid.New(), uuid.New())
	w.putKey(otherKey)
	c.untouched = append(c.untouched, mailBlob, otherKey)
	return c
}

func TestSweepMovesUnheldUploadsToTrash(t *testing.T) {
	w := newSweepWorld(t)
	w.svc.SetUnheldSweep(SweepUnheldMove)
	// Small batches, so it goes through several; no share cap, since this
	// organization is mostly orphans.
	w.svc.sweepBatch, w.svc.sweepShare = 2, 1
	c := w.seed()

	rep, err := w.sweep(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Moved != len(c.orphans) || rep.Unheld != len(c.orphans) || rep.Stopped {
		t.Errorf("the sweep moves the %d objects nobody holds: %+v", len(c.orphans), rep)
	}
	for _, k := range c.orphans {
		if w.there(k) || !w.there(TrashPrefix+k) {
			t.Errorf("an object nobody holds is moved to trash/: %s (left %v, in trash %v)", k, w.there(k), w.there(TrashPrefix+k))
		}
	}
	for _, k := range c.held {
		if !w.there(k) || w.there(TrashPrefix+k) {
			t.Errorf("an object a row holds is never touched: %s", k)
		}
	}
	for _, k := range c.untouched {
		if !w.there(k) {
			t.Errorf("an object outside the upload prefixes is never touched: %s", k)
		}
	}
	// Nothing hands a moved object out: trash/ is no organization's key.
	if _, err := w.svc.GenerateDownloadURL(context.Background(), w.org.ID.String(), w.org.OwnerID.String(), TrashPrefix+c.orphans[0], "x.png", false); err == nil {
		t.Errorf("a key under trash/ is never downloadable")
	}

	// Moved 30 days ago, it is deleted; moved today, it stays.
	trashed := TrashPrefix + c.orphans[0]
	if n, err := w.svc.purgeTrash(context.Background(), time.Now().Add(-TrashKept)); err != nil || !w.there(trashed) {
		t.Errorf("an object moved today stays in trash/: %d %v", n, err)
	}
	if _, err := w.svc.purgeTrash(context.Background(), time.Now().Add(time.Hour)); err != nil || w.there(trashed) {
		t.Errorf("an object 30 days in trash/ is deleted: %v, still there %v", err, w.there(trashed))
	}
}

func TestSweepLogsByDefault(t *testing.T) {
	w := newSweepWorld(t)
	c := w.seed()
	rep, err := w.sweep(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Unheld != len(c.orphans) || rep.Moved != 0 {
		t.Errorf("by default the sweep names the %d objects nobody holds and moves none: %+v", len(c.orphans), rep)
	}
	for _, k := range append(c.orphans, c.held...) {
		if !w.there(k) || w.there(TrashPrefix+k) {
			t.Errorf("by default nothing is moved: %s", k)
		}
	}
	w.svc.SetUnheldSweep(SweepUnheldOff)
	if rep, err := w.svc.SweepUnheldObjects(context.Background(), UnheldKept); err != nil || rep.Listed != 0 {
		t.Errorf("switched off, the sweep lists nothing: %+v %v", rep, err)
	}
}

func TestSweepStopsPastItsCap(t *testing.T) {
	w := newSweepWorld(t)
	w.svc.SetUnheldSweep(SweepUnheldMove)
	c := w.seed()
	// More objects to move than the most one run may.
	w.svc.sweepMax, w.svc.sweepShare = len(c.orphans)-1, 1
	rep, err := w.sweep(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Stopped || rep.Moved != 0 {
		t.Errorf("past the most it may move, the run moves nothing: %+v", rep)
	}
	// More than the share of what it listed (a restored copy of the database).
	w.svc.sweepMax, w.svc.sweepShare = 0, 0
	rep, err = w.sweep(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Stopped || rep.Moved != 0 || float64(rep.Unheld) <= UnheldMoveShare*float64(rep.Listed) {
		t.Errorf("past %v of what it listed, the run moves nothing: %+v", UnheldMoveShare, rep)
	}
	for _, k := range c.orphans {
		if !w.there(k) {
			t.Errorf("a stopped run leaves everything where it is: %s", k)
		}
	}
}

func TestSweepMovesNothingWhenHoldersCannotBeRead(t *testing.T) {
	w := newSweepWorld(t)
	w.svc.SetUnheldSweep(SweepUnheldMove)
	w.svc.sweepShare = 1
	c := w.seed()
	// A holder table locked by somebody else: the holder query waits, and the
	// run ends without an answer.
	tx, err := w.svc.db.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(context.Background(), `LOCK TABLE call_recordings IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if rep, err := w.sweep(ctx); err == nil || rep.Moved != 0 {
		t.Errorf("a holder query that does not answer fails the run and moves nothing: %+v %v", rep, err)
	}
	_ = tx.Rollback(context.Background())
	// A cancelled run moves nothing either.
	done, stop := context.WithCancel(context.Background())
	stop()
	if rep, err := w.sweep(done); err == nil || rep.Moved != 0 {
		t.Errorf("a cancelled run moves nothing: %+v %v", rep, err)
	}
	for _, k := range c.orphans {
		if !w.there(k) || w.there(TrashPrefix+k) {
			t.Errorf("nothing moved: %s", k)
		}
	}
}

func TestSweepKeepsYoungObjects(t *testing.T) {
	w := newSweepWorld(t)
	w.svc.SetUnheldSweep(SweepUnheldMove)
	w.svc.sweepShare = 1
	// An upload on its way: its bytes are in, its record a moment away.
	young := w.put("chat", "on-its-way.png")
	rep, err := w.svc.sweepUnheld(context.Background(), []uuid.UUID{w.org.ID}, time.Now().Add(-UnheldKept), time.Now().Add(-TrashKept))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Unheld != 0 || !w.there(young) {
		t.Errorf("an object under %s old is kept, however unheld: %+v", UnheldKept, rep)
	}
	if UnheldKept != 24*time.Hour {
		t.Errorf("unheld objects are kept 24 hours, as every upload sweep keeps them: %s", UnheldKept)
	}
}

// Every text column named like an object key is a holder of the sweep, or
// is named here as not an object's key: a new table holding object keys
// cannot be forgotten by the sweep, which would move its files.
func TestEveryObjectKeyColumnHoldsItsObjects(t *testing.T) {
	pool := testsupport.DB(t)
	notObjects := map[string]string{
		"call_events.dedupe_key":    "a webhook event's id, against repeats",
		"code_connections.hook_key": "a webhook's secret path",
		"tasks.task_key":            "a task's short name, such as TEA-12",
		"task_key_aliases.task_key": "a task's old short name",
	}
	rows, err := pool.Query(context.Background(), `
		SELECT table_name || '.' || column_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND data_type IN ('text', 'character varying')
		  AND (column_name LIKE '%object\_key%' ESCAPE '\' OR column_name LIKE '%\_key' ESCAPE '\' OR column_name = 'upload_key')
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var holders []string
	for _, h := range UnheldHolders {
		holders = append(holders, h.Table+"."+h.Column)
	}
	seen := 0
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			t.Fatal(err)
		}
		seen++
		if _, ok := notObjects[col]; ok {
			continue
		}
		if !slices.Contains(holders, col) {
			t.Errorf("%s looks like it holds object keys, but the sweep's holders do not name it: add it to UnheldHolders, or to this test's list of columns that hold no object's key", col)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, h := range holders {
		if !strings.Contains(unheldQuery, strings.Replace(h, ".", " WHERE ", 1)+" = k") {
			t.Errorf("the holder query names %s", h)
		}
	}
	if seen < len(holders) {
		t.Errorf("the schema has at least the %d holders' columns, found %d", len(holders), seen)
	}
}
