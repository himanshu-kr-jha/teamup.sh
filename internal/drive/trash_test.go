package drive

// Drive stage 2: the trash, restoring, deleting forever and the 30-day sweep.
// Written before the build, from .scratch/drive/spec.md section 2 "Trash" and
// criteria MF-17 to MF-22; the names the spec does not fix are in
// .scratch/drive/stage-2-test-contract.md.

import (
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// aFolderOfThree is a folder "Projects" in Ann's root with three files.
func (w *world) aFolderOfThree() (root uuid.UUID, folder itemJSON, files []itemJSON) {
	w.t.Helper()
	root = w.root(w.ann)
	folder = w.mkdir(w.ann, root, "Projects")
	for _, name := range []string{"one.txt", "two.txt", "three.txt"} {
		files = append(files, w.upload(w.ann, folder.ID, name, bytesOf(10)))
	}
	return root, folder, files
}

// MF-17: trashing a folder with three files hides all four; the trash shows
// the folder once.
func TestMF17TrashingAFolderHidesItAndWhatIsInItAndListsItOnce(t *testing.T) {
	w := newWorld(t)
	root, folder, files := w.aFolderOfThree()
	before := w.used(w.ann)

	rec := w.trash(w.ann, folder.ID)
	expectCode(t, rec, http.StatusOK, "trash the folder")

	if containsItem(w.list(w.ann, root).Items, folder.ID) {
		t.Error("MF-17: the folder is gone from My files")
	}
	for _, f := range files {
		if rec := w.do(w.ann, http.MethodGet, "/api/drive/items/"+f.ID.String()+"/link", nil); rec.Code != http.StatusNotFound {
			t.Errorf("MF-17: a link to a file inside a trashed folder: want 404, got %d", rec.Code)
		}
	}
	// Every one of the four carries the folder as its trash root.
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE trash_root_id = $1 AND trashed_at IS NOT NULL`, folder.ID); n != 4 {
		t.Errorf("MF-17: the folder and its three files are trashed together, %d are", n)
	}

	trash := w.trashList(w.ann)
	if len(trash) != 1 || trash[0].ID != folder.ID || trash[0].Name != "Projects" || trash[0].Kind != "folder" {
		t.Fatalf("MF-17: the trash shows the folder once: %+v", trash)
	}
	got := trash[0]
	if got.TrashedAt == nil || time.Since(*got.TrashedAt) > time.Minute {
		t.Errorf("trashedAt is now: %+v", got.TrashedAt)
	}
	if got.TrashedByName != "Ann Archer" {
		t.Errorf("trashedByName: %q", got.TrashedByName)
	}
	if got.DeletesOn == nil || got.DeletesOn.Sub(*got.TrashedAt) != 30*24*time.Hour {
		t.Errorf("deletesOn is 30 days after trashedAt: %v and %v", got.DeletesOn, got.TrashedAt)
	}
	if after := w.used(w.ann); after != before {
		t.Errorf("MF-17: usage unchanged: %d -> %d", before, after)
	}
	// The name is free again in My files.
	w.mkdir(w.ann, root, "Projects")
}

// Trashing is all or nothing, and the toast's Undo is a restore.
func TestTrashingSeveralIsAllOrNothing(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	mine := w.upload(w.ann, root, "mine.txt", bytesOf(3))
	theirs := w.upload(w.bob, w.root(w.bob), "theirs.txt", bytesOf(3))
	if rec := w.trash(w.ann, mine.ID, theirs.ID); rec.Code != http.StatusNotFound {
		t.Errorf("trashing something unseen with something of your own: want 404, got %d", rec.Code)
	}
	if !containsItem(w.list(w.ann, root).Items, mine.ID) {
		t.Error("nothing was trashed")
	}
	expectCode(t, w.trash(w.ann, mine.ID), http.StatusOK, "trash")
	expectCode(t, w.restore(w.ann, mine.ID), http.StatusOK, "undo")
	if !containsItem(w.list(w.ann, root).Items, mine.ID) {
		t.Error("undo puts it back")
	}
}

// MF-18: restoring the folder brings all four back where they were.
func TestMF18RestoringAFolderBringsEverythingBack(t *testing.T) {
	w := newWorld(t)
	root, folder, files := w.aFolderOfThree()
	expectCode(t, w.trash(w.ann, folder.ID), http.StatusOK, "trash")

	rec := w.restore(w.ann, folder.ID)
	expectCode(t, rec, http.StatusOK, "restore")
	restored := decode[struct {
		Items []itemJSON `json:"items"`
	}](t, rec).Items
	if len(restored) != 1 || restored[0].ID != folder.ID || restored[0].ParentID == nil || *restored[0].ParentID != root || restored[0].Name != "Projects" {
		t.Errorf("the answer is the restored folder where it now is: %+v", restored)
	}
	if !containsItem(w.list(w.ann, root).Items, folder.ID) {
		t.Error("MF-18: the folder is back in My files")
	}
	got := w.names(w.ann, folder.ID)
	sort.Strings(got)
	if strings.Join(got, "|") != "one.txt|three.txt|two.txt" {
		t.Errorf("MF-18: its three files are back in it: %v", got)
	}
	for _, f := range files {
		expectCode(t, w.do(w.ann, http.MethodGet, "/api/drive/items/"+f.ID.String()+"/link", nil), http.StatusOK, "link after restore")
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE (trashed_at IS NOT NULL OR trash_root_id IS NOT NULL OR trashed_by IS NOT NULL) AND space_user_id = $1`, w.ann); n != 0 {
		t.Errorf("nothing is left marked as trashed: %d", n)
	}
	if len(w.trashList(w.ann)) != 0 {
		t.Error("the trash is empty again")
	}
}

// MF-18: a file whose folder was deleted forever goes back to the owner's My
// files root.
func TestMF18AFileWhoseFolderWasDeletedForeverGoesToTheRoot(t *testing.T) {
	w := newWorld(t)
	root, folder, files := w.aFolderOfThree()
	lonely := files[0]
	expectCode(t, w.trash(w.ann, lonely.ID), http.StatusOK, "trash one file on its own")
	expectCode(t, w.trash(w.ann, folder.ID), http.StatusOK, "then trash its folder")
	if n := len(w.trashList(w.ann)); n != 2 {
		t.Fatalf("two things in the trash: the file and the folder, got %d", n)
	}
	expectCode(t, w.deleteForever(w.ann, folder.ID), http.StatusOK, "delete the folder forever")
	if !w.exists(lonely.ID) {
		t.Fatal("deleting the folder forever does not take the file trashed on its own with it")
	}
	expectCode(t, w.restore(w.ann, lonely.ID), http.StatusOK, "restore the file")
	view := w.list(w.ann, root)
	if !containsItem(view.Items, lonely.ID) {
		t.Errorf("MF-18: the file is in My files' root: %+v", view.Items)
	}
}

// MF-18: a file whose folder is itself in the trash goes back to the root too.
func TestMF18AFileWhoseFolderIsInTheTrashGoesToTheRoot(t *testing.T) {
	w := newWorld(t)
	root, folder, files := w.aFolderOfThree()
	expectCode(t, w.trash(w.ann, files[1].ID), http.StatusOK, "trash a file")
	expectCode(t, w.trash(w.ann, folder.ID), http.StatusOK, "then its folder")
	expectCode(t, w.restore(w.ann, files[1].ID), http.StatusOK, "restore the file")
	if !containsItem(w.list(w.ann, root).Items, files[1].ID) {
		t.Error("MF-18: the file is in My files' root")
	}
}

// MF-18: restoring into a folder that now has the same name gives "name (2)".
func TestMF18RestoringIntoATakenNameIsNumbered(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	old := w.upload(w.ann, root, "notes.txt", bytesOf(5))
	expectCode(t, w.trash(w.ann, old.ID), http.StatusOK, "trash")
	w.upload(w.ann, root, "notes.txt", bytesOf(6))
	rec := w.restore(w.ann, old.ID)
	expectCode(t, rec, http.StatusOK, "restore")
	restored := decode[struct {
		Items []itemJSON `json:"items"`
	}](t, rec).Items
	if len(restored) != 1 || restored[0].Name != "notes (2).txt" {
		t.Errorf("MF-18: the restored file is renamed: %+v", restored)
	}
	got := w.names(w.ann, root)
	if !contains(got, "notes.txt") || !contains(got, "notes (2).txt") {
		t.Errorf("both are kept: %v", got)
	}
}

// MF-19, MF-20, MF-21 share a set-up: a file Bob owns inside Ann's My files
// (what stage 4 makes when Bob, given editor on a folder of Ann's, uploads
// into it), trashed by Ann, and a file of Ann's own, trashed by Ann.
type mixedTrash struct {
	root, bobsFile, annsFile uuid.UUID
	bobsKey, annsKey         string
}

func (w *world) mixedTrash() mixedTrash {
	w.t.Helper()
	root := w.root(w.ann)
	w.root(w.bob)
	bobs := w.foreignFile(root, w.bob, "bobs-draft.txt", 70)
	anns := w.upload(w.ann, root, "anns-draft.txt", bytesOf(30))
	expectCode(w.t, w.trash(w.ann, bobs, anns.ID), http.StatusOK, "Ann trashes both")
	return mixedTrash{root: root, bobsFile: bobs, annsFile: anns.ID, bobsKey: w.keyOf(bobs), annsKey: w.keyOf(anns.ID)}
}

// MF-19: only the owner or the person who trashed an item may restore it.
func TestMF19OnlyTheOwnerOrWhoTrashedItRestores(t *testing.T) {
	w := newWorld(t)
	m := w.mixedTrash()
	// Both see it in their trash: Ann trashed it, Bob owns it.
	if !containsItem(w.trashList(w.ann), m.bobsFile) || !containsItem(w.trashList(w.bob), m.bobsFile) {
		t.Error("the trash lists what you trashed and what you own")
	}
	if containsItem(w.trashList(w.cy), m.bobsFile) {
		t.Error("Cy's trash does not")
	}
	expectCode(t, w.restore(w.cy, m.bobsFile), http.StatusNotFound, "MF-19: Cy restores")
	expectCode(t, w.restore(w.hal, m.bobsFile), http.StatusNotFound, "MF-19: an administrator restores")
	expectCode(t, w.restore(w.bob, m.bobsFile), http.StatusOK, "MF-19: the owner restores")
	expectCode(t, w.trash(w.ann, m.bobsFile), http.StatusOK, "trashed again")
	expectCode(t, w.restore(w.ann, m.bobsFile), http.StatusOK, "MF-19: who trashed it restores")
	if !containsItem(w.list(w.ann, m.root).Items, m.bobsFile) {
		t.Error("it is back in Ann's My files")
	}
}

// MF-20: delete forever by the owner removes the rows and the bytes and lowers
// usage at once; by anybody else nothing is removed.
func TestMF20DeleteForeverIsTheOwnersAndRemovesTheBytes(t *testing.T) {
	w := newWorld(t)
	m := w.mixedTrash()
	bobBefore, annBefore := w.used(w.bob), w.used(w.ann)

	for _, who := range []uuid.UUID{w.ann, w.cy, w.hal} {
		rec := w.deleteForever(who, m.bobsFile)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusForbidden {
			t.Errorf("MF-20: delete forever of Bob's file by somebody else: want 404 or 403, got %d", rec.Code)
		}
	}
	if !w.exists(m.bobsFile) || !w.stored(m.bobsKey) || w.used(w.bob) != bobBefore {
		t.Fatal("MF-20: nothing was removed")
	}

	expectCode(t, w.deleteForever(w.bob, m.bobsFile), http.StatusOK, "the owner deletes forever")
	if w.exists(m.bobsFile) {
		t.Error("MF-20: the row is gone")
	}
	if w.stored(m.bobsKey) {
		t.Error("MF-20: the bytes are gone from the bucket")
	}
	if got := w.used(w.bob); got != bobBefore-70 {
		t.Errorf("MF-20: Bob's usage drops by 70 at once: %d -> %d", bobBefore, got)
	}
	if w.used(w.ann) != annBefore {
		t.Error("Ann's usage is untouched")
	}
	if containsItem(w.trashList(w.ann), m.bobsFile) {
		t.Error("it is gone from the trash")
	}

	// Only things in the trash can be deleted forever.
	live := w.upload(w.ann, m.root, "live.txt", bytesOf(4))
	rec := w.deleteForever(w.ann, live.ID)
	expectCode(t, rec, http.StatusBadRequest, "delete forever something not in the trash")
	if !w.exists(live.ID) || !w.stored(w.keyOf(live.ID)) {
		t.Error("a file not in the trash is kept")
	}
}

// Deleting a folder forever removes every file's bytes inside it.
func TestDeletingAFolderForeverRemovesAllItsBytes(t *testing.T) {
	w := newWorld(t)
	_, folder, files := w.aFolderOfThree()
	sub := w.mkdir(w.ann, folder.ID, "Sub")
	deep := w.upload(w.ann, sub.ID, "deep.txt", bytesOf(10))
	files = append(files, deep)
	var keys []string
	for _, f := range files {
		keys = append(keys, w.keyOf(f.ID))
	}
	expectCode(t, w.trash(w.ann, folder.ID), http.StatusOK, "trash")
	expectCode(t, w.deleteForever(w.ann, folder.ID), http.StatusOK, "delete forever")
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE space_user_id = $1 AND parent_id IS NOT NULL`, w.ann); n != 0 {
		t.Errorf("every row under the folder is gone, %d left", n)
	}
	for _, k := range keys {
		if w.stored(k) {
			t.Errorf("bytes left in the bucket: %s", k)
		}
	}
	if w.used(w.ann) != 0 {
		t.Errorf("usage is 0, got %d", w.used(w.ann))
	}
}

// MF-21: empty trash deletes forever only what the caller owns.
func TestMF21EmptyTrashDeletesOnlyWhatYouOwn(t *testing.T) {
	w := newWorld(t)
	m := w.mixedTrash()
	rec := w.do(w.ann, http.MethodPost, "/api/drive/trash/empty", nil)
	expectCode(t, rec, http.StatusOK, "empty trash")
	if got := decode[struct {
		Deleted int `json:"deleted"`
	}](t, rec).Deleted; got != 1 {
		t.Errorf("one thing deleted forever, got %d", got)
	}
	if w.exists(m.annsFile) || w.stored(m.annsKey) {
		t.Error("MF-21: Ann's own file is deleted forever, row and bytes")
	}
	if !w.exists(m.bobsFile) || !w.stored(m.bobsKey) {
		t.Error("MF-21: Bob's file, trashed by Ann, stays")
	}
	trash := w.trashList(w.ann)
	if len(trash) != 1 || trash[0].ID != m.bobsFile {
		t.Errorf("Ann's trash still shows Bob's file: %+v", trash)
	}
}

// MF-22: the sweep deletes forever what was trashed 30 days and 1 minute ago,
// rows and bytes, and leaves what was trashed 29 days and 23 hours ago.
func TestMF22TheSweepDeletesForeverAfterThirtyDays(t *testing.T) {
	w := newWorld(t)
	root, folder, files := w.aFolderOfThree()
	young := w.upload(w.ann, root, "young.txt", bytesOf(8))
	bobs := w.upload(w.bob, w.root(w.bob), "bobs-old.txt", bytesOf(9))
	expectCode(t, w.trash(w.ann, folder.ID), http.StatusOK, "trash the folder")
	expectCode(t, w.trash(w.ann, young.ID), http.StatusOK, "trash young")
	expectCode(t, w.trash(w.bob, bobs.ID), http.StatusOK, "Bob trashes his")
	var oldKeys []string
	for _, f := range files {
		oldKeys = append(oldKeys, w.keyOf(f.ID))
	}
	bobsKey, youngKey := w.keyOf(bobs.ID), w.keyOf(young.ID)

	now := time.Now()
	old := now.Add(-(30*24*time.Hour + time.Minute))
	recent := now.Add(-(29*24*time.Hour + 23*time.Hour))
	w.exec(`UPDATE drive_items SET trashed_at = $1 WHERE trash_root_id = $2`, old, folder.ID)
	w.exec(`UPDATE drive_items SET trashed_at = $1 WHERE trash_root_id = $2`, old, bobs.ID)
	w.exec(`UPDATE drive_items SET trashed_at = $1 WHERE trash_root_id = $2`, recent, young.ID)

	n, err := w.svc.SweepTrash(w.ctx(), now)
	if err != nil {
		t.Fatalf("SweepTrash: %v", err)
	}
	if n != 2 {
		t.Errorf("MF-22: two trash roots swept (Ann's folder and Bob's file), got %d", n)
	}
	if w.exists(folder.ID) || w.exists(bobs.ID) {
		t.Error("MF-22: the old rows are gone")
	}
	for _, f := range files {
		if w.exists(f.ID) {
			t.Errorf("MF-22: a file inside the old folder is gone too: %s", f.Name)
		}
	}
	for _, k := range append(oldKeys, bobsKey) {
		if w.stored(k) {
			t.Errorf("MF-22: old bytes are gone from the bucket: %s", k)
		}
	}
	if !w.exists(young.ID) || !w.stored(youngKey) {
		t.Error("MF-22: what was trashed 29 days and 23 hours ago stays")
	}
	if len(w.trashList(w.ann)) != 1 {
		t.Error("Ann's trash keeps the young file")
	}
	if got := w.used(w.ann); got != 8 {
		t.Errorf("usage is what is left: %d", got)
	}
	// A second sweep finds nothing more.
	if n, err := w.svc.SweepTrash(w.ctx(), now); err != nil || n != 0 {
		t.Errorf("a second sweep: %d, %v", n, err)
	}
}
