package drive

// Drive stage 6: Save to Drive, a copy of a conversation's file made in the
// bucket and owned by whoever saves it.
// Written before the build, from .scratch/drive/spec.md section 6, criteria
// SC-5 to SC-7; the names the spec does not fix are in
// .scratch/drive/stage-6-test-contract.md.

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// SC-5: saving a chat file into My files makes a new Drive item owned by the
// saver with its own key, the same bytes, and adds its size to the saver's
// usage; the chat file is unchanged.
func TestSC5SavingAChatFileMakesTheSaversOwnCopy(t *testing.T) {
	w := newConvWorld(t)
	ch := w.channel("design", w.ann, w.bob)
	f := w.sendChatFile(w.ann, ch, "logo.png", 1500)
	bobRoot := w.root(w.bob)
	plans := w.mkdir(w.bob, bobRoot, "Plans")
	annBefore, bobBefore := w.used(w.ann), w.used(w.bob)

	// Bob, who was sent it, saves it into his folder Plans.
	rec := w.save(w.bob, "chat", f.id, plans.ID)
	expectCode(t, rec, http.StatusCreated, "POST /drive/save")
	item := decode[itemJSON](t, rec)
	if item.Kind != "file" || item.Name != "logo.png" || item.SizeBytes != 1500 || item.ContentType != "image/png" {
		t.Errorf("SC-5: the saved item: %+v", item)
	}
	if item.ParentID == nil || *item.ParentID != plans.ID {
		t.Errorf("SC-5: it is in Plans: %v", item.ParentID)
	}
	if item.OwnerName != "Bob Baker" || item.Role != "owner" {
		t.Errorf("SC-5: Bob owns it: owner %q, role %q", item.OwnerName, item.Role)
	}
	var owner, createdBy uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `SELECT owner_id, created_by FROM drive_items WHERE id = $1`, item.ID).Scan(&owner, &createdBy); err != nil {
		t.Fatalf("SC-5: the item is a row: %v", err)
	}
	if owner != w.bob || createdBy != w.bob {
		t.Errorf("SC-5: owner_id and created_by are Bob: %s, %s", owner, createdBy)
	}

	// Its own key under Drive, with the same bytes.
	key := w.keyOf(item.ID)
	if prefix := fmt.Sprintf("org-%s/drive/%s/", w.org.ID, item.ID); !strings.HasPrefix(key, prefix) {
		t.Errorf("SC-5: the copy's key %q starts %q", key, prefix)
	}
	if key == f.key {
		t.Errorf("SC-5: the copy has a key of its own")
	}
	if got := w.downloadItem(w.bob, item.ID); !bytes.Equal(got, f.body) {
		t.Errorf("SC-5: the copy holds the same bytes: %d bytes", len(got))
	}
	if got := w.names(w.bob, plans.ID); strings.Join(got, "|") != "logo.png" {
		t.Errorf("SC-5: Plans lists it: %v", got)
	}

	// It counts against Bob, and Ann's usage is as it was.
	if got := w.used(w.bob); got != bobBefore+1500 {
		t.Errorf("SC-5: Bob's usage rises by 1,500: %d -> %d", bobBefore, got)
	}
	if got := w.me(w.bob).Breakdown.MyFiles; got != 1500 {
		t.Errorf("SC-5: it counts under My files: %d", got)
	}
	if got := w.used(w.ann); got != annBefore {
		t.Errorf("SC-5: Ann's usage is unchanged: %d -> %d", annBefore, got)
	}

	// The chat file is exactly as it was.
	var key2 string
	var by uuid.UUID
	var removed, deleted bool
	if err := w.pool.QueryRow(w.ctx(), `SELECT object_key, uploaded_by, removed_at IS NOT NULL, deleted_at IS NOT NULL FROM attachments WHERE id = $1`, f.id).
		Scan(&key2, &by, &removed, &deleted); err != nil {
		t.Fatal(err)
	}
	if key2 != f.key || by != w.ann || removed || deleted {
		t.Errorf("SC-5: the chat file is unchanged: key %q, by %s, removed %v, deleted %v", key2, by, removed, deleted)
	}
	if code, body := w.downloadAsMember(w.bob, f.key, "logo.png"); code != http.StatusOK || !bytes.Equal(body, f.body) {
		t.Errorf("SC-5: the chat file still opens in the channel: %d", code)
	}

	// Saving it again into the same folder keeps both.
	again := w.save(w.bob, "chat", f.id, plans.ID)
	expectCode(t, again, http.StatusCreated, "save again")
	if got := decode[itemJSON](t, again).Name; got != "logo (2).png" {
		t.Errorf("SC-5: a second save is %q, want logo (2).png", got)
	}

	// The sender may save her own file too; that copy is hers and counts again.
	annRoot := w.root(w.ann)
	mine := w.save(w.ann, "chat", f.id, annRoot)
	expectCode(t, mine, http.StatusCreated, "Ann saves her own file")
	if got := w.used(w.ann); got != annBefore+1500 {
		t.Errorf("SC-5: Ann's copy counts against her as well: %d", got)
	}

	// A task comment's file is saved the same way, by anybody who can open the task.
	task := w.task("Choose a logo", w.ann)
	tf := w.sendTaskFile(w.ann, task, "options.pdf", 400)
	cyRoot := w.root(w.cy)
	recT := w.save(w.cy, "tasks", tf.id, cyRoot)
	expectCode(t, recT, http.StatusCreated, "Cy saves a task file")
	saved := decode[itemJSON](t, recT)
	if saved.Name != "options.pdf" || saved.SizeBytes != 400 {
		t.Errorf("SC-5: the task file's copy: %+v", saved)
	}
	if got := w.downloadItem(w.cy, saved.ID); !bytes.Equal(got, tf.body) {
		t.Errorf("SC-5: the task file's copy holds its bytes")
	}
	if got := w.used(w.cy); got != 400 {
		t.Errorf("SC-5: Cy's copy counts against Cy: %d", got)
	}
}

// SC-6: saving a file from a channel the caller is not in answers 404;
// saving into a folder where the caller is a viewer answers 403.
func TestSC6SavingNeedsTheFileAndAnEditableFolder(t *testing.T) {
	w := newConvWorld(t)
	private := w.channel("leadership", w.ann, w.bob)
	f := w.sendChatFile(w.ann, private, "budget.pdf", 800)
	cyRoot := w.root(w.cy)
	bobRoot := w.root(w.bob)

	// Cy is not in the channel: the file does not exist for him.
	rec := w.save(w.cy, "chat", f.id, cyRoot)
	expectCode(t, rec, http.StatusNotFound, "Cy saving a file from a channel he is not in")
	if strings.Contains(rec.Body.String(), "budget") {
		t.Errorf("SC-6: the refusal does not name the file: %s", rec.Body.String())
	}
	// A file that is nothing, and a real id under the wrong kind, are the same.
	expectCode(t, w.save(w.cy, "chat", uuid.New(), cyRoot), http.StatusNotFound, "saving nothing")
	expectCode(t, w.save(w.bob, "meetings", f.id, bobRoot), http.StatusNotFound, "a chat file under kind meetings")
	expectCode(t, w.save(w.bob, "drive", f.id, bobRoot), http.StatusBadRequest, "an unknown kind")

	// Bob may open the file, but Ann's folder is shared with him as a viewer.
	a := w.annsShare()
	w.share(w.ann, a.shared, "none", toUser(w.bob, "viewer"))
	rec = w.save(w.bob, "chat", f.id, a.shared)
	expectCode(t, rec, http.StatusForbidden, "saving into a folder Bob only views")
	// A folder he cannot see at all is 404.
	expectCode(t, w.save(w.bob, "chat", f.id, a.kept), http.StatusNotFound, "saving into a folder Bob cannot see")
	// A file is not a folder to save into: 404, as uploading into one is.
	expectCode(t, w.save(w.ann, "chat", f.id, a.plan.ID), http.StatusNotFound, "saving into a file")

	if n := w.driveFilesOf(w.bob) + w.driveFilesOf(w.cy); n != 0 {
		t.Errorf("SC-6: nothing was saved: %d", n)
	}
	if got := w.used(w.bob) + w.used(w.cy); got != 0 {
		t.Errorf("SC-6: nobody's usage changed: %d", got)
	}

	// Once Bob is an editor there, the same save works, and the copy is Bob's.
	w.share(w.ann, a.shared, "none", toUser(w.bob, "editor"))
	rec = w.save(w.bob, "chat", f.id, a.shared)
	expectCode(t, rec, http.StatusCreated, "saving into a folder Bob edits")
	item := decode[itemJSON](t, rec)
	if got := w.used(w.bob); got != 800 {
		t.Errorf("SC-6: a copy in Ann's folder counts against Bob, who saved it: %d", got)
	}
	var owner uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `SELECT owner_id FROM drive_items WHERE id = $1`, item.ID).Scan(&owner); err != nil || owner != w.bob {
		t.Errorf("SC-6: Bob owns the copy: %s %v", owner, err)
	}

	// Without a session there is no saving.
	noSession := send(t, router(w.files, w.svc, nil), http.MethodPost, "/api/drive/save", map[string]any{
		"source": map[string]any{"kind": "chat", "id": f.id}, "parentId": bobRoot,
	})
	expectCode(t, noSession, http.StatusUnauthorized, "POST /drive/save without a session")
}

// SC-7: saving when the file does not fit answers 413 and copies nothing.
func TestSC7SavingWhatDoesNotFitIsRefusedAndCopiesNothing(t *testing.T) {
	w := newConvWorld(t)
	ch := w.channel("video", w.ann, w.bob)
	f := w.sendChatFile(w.ann, ch, "demo.mp4", 1200)
	root := w.root(w.bob)
	w.upload(w.bob, root, "mine.txt", bytesOf(300))
	w.setQuota(w.bob, 1499) // 300 used: 1,199 left, one byte short
	prefix := fmt.Sprintf("org-%s/drive/", w.org.ID)
	objectsBefore := len(w.objectsUnder(prefix))

	rec := w.save(w.bob, "chat", f.id, root)
	b := refusalOf(t, rec.Code, rec.Body.Bytes())
	if b.UsedBytes != 300 || b.QuotaBytes == nil || *b.QuotaBytes != 1499 || b.Scope != "person" {
		t.Errorf("SC-7: the refusal's numbers: %+v", b)
	}
	want := "demo.mp4 is " + humanOf(1200) + ", and you have " + humanOf(1199) + " of your " + humanOf(1499) + " left." + moreSpace
	if b.Error != want {
		t.Errorf("SC-7: the words:\n got %q\nwant %q", b.Error, want)
	}
	if n := w.driveFilesOf(w.bob); n != 1 {
		t.Errorf("SC-7: no item was made: Bob has %d files", n)
	}
	if got := len(w.objectsUnder(prefix)); got != objectsBefore {
		t.Errorf("SC-7: nothing was copied into the bucket: %d objects -> %d", objectsBefore, got)
	}
	if got := w.used(w.bob); got != 300 {
		t.Errorf("SC-7: Bob's usage is unchanged: %d", got)
	}

	// With one more byte of room it fits exactly, and Bob is then full.
	w.setQuota(w.bob, 1500)
	expectCode(t, w.save(w.bob, "chat", f.id, root), http.StatusCreated, "a save that fits exactly")
	if m := w.me(w.bob); m.UsedBytes != 1500 || m.State != "full" {
		t.Errorf("SC-7: Bob is at 1,500 of 1,500, full: %+v", m)
	}
}
