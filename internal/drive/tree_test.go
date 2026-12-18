package drive

// Drive stage 3, folders in: POST /drive/folders/tree makes a dropped or
// chosen folder's whole tree in one transaction, before its files go up.
// Written before the build, from .scratch/drive/spec.md section 3 ("Folder
// upload") and criteria FS-3 to FS-5; the names the spec does not fix are in
// .scratch/drive/stage-3-test-contract.md.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/quota"
)

type treeJSON struct {
	Folders map[string]uuid.UUID `json:"folders"`
}

func (w *world) treeRec(who, parent uuid.UUID, folders []string, fileCount int, totalBytes int64) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.do(who, http.MethodPost, "/api/drive/folders/tree", map[string]any{
		"parentId": parent, "folders": folders, "fileCount": fileCount, "totalBytes": totalBytes,
	})
}

func (w *world) tree(who, parent uuid.UUID, folders []string, fileCount int, totalBytes int64) map[string]uuid.UUID {
	w.t.Helper()
	rec := w.treeRec(who, parent, folders, fileCount, totalBytes)
	expectCode(w.t, rec, http.StatusCreated, "POST /drive/folders/tree")
	return decode[treeJSON](w.t, rec).Folders
}

// folderCount is how many folders, trashed or not, a person's My files holds
// besides its root.
func (w *world) folderCount(who uuid.UUID) int {
	w.t.Helper()
	return w.count(`SELECT COUNT(*) FROM drive_items WHERE space_user_id = $1 AND kind = 'folder' AND parent_id IS NOT NULL`, who)
}

// parentAndName reads a folder's row.
func (w *world) parentAndName(id uuid.UUID) (uuid.UUID, string) {
	w.t.Helper()
	var parent uuid.UUID
	var name string
	if err := w.pool.QueryRow(w.ctx(), `SELECT parent_id, name FROM drive_items WHERE id = $1 AND kind = 'folder'`, id).Scan(&parent, &name); err != nil {
		w.t.Fatalf("folder %s: %v", id, err)
	}
	return parent, name
}

// chain is a path of n folders, "L1/L2/.../Ln", and every path above it.
func chain(n int) []string {
	var out []string
	var segs []string
	for i := 1; i <= n; i++ {
		segs = append(segs, fmt.Sprintf("L%d", i))
		out = append(out, strings.Join(segs, "/"))
	}
	return out
}

// FS-3: "Photos", "Photos/2024" and "Photos/2024/May" make three nested
// folders and answer their ids; with "Photos" taken the top becomes
// "Photos (2)", and the folders under it are new.
func TestFS3ATreeMakesNestedFoldersAndNumbersATakenTop(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	paths := []string{"Photos", "Photos/2024", "Photos/2024/May"}

	got := w.tree(w.ann, root, paths, 3, 300)
	if len(got) != 3 {
		t.Fatalf("FS-3: one id per path: %v", got)
	}
	parent, name := w.parentAndName(got["Photos"])
	if parent != root || name != "Photos" {
		t.Errorf("FS-3: Photos sits in My files: parent %s, name %q", parent, name)
	}
	parent, name = w.parentAndName(got["Photos/2024"])
	if parent != got["Photos"] || name != "2024" {
		t.Errorf("FS-3: 2024 sits in Photos: parent %s, name %q", parent, name)
	}
	parent, name = w.parentAndName(got["Photos/2024/May"])
	if parent != got["Photos/2024"] || name != "May" {
		t.Errorf("FS-3: May sits in 2024: parent %s, name %q", parent, name)
	}
	// They list like any folder, owned by the person who uploaded them.
	view := w.list(w.ann, got["Photos/2024/May"])
	if len(view.Path) != 4 || view.Path[1].Name != "Photos" || view.Path[3].Name != "May" || view.Role != "owner" {
		t.Errorf("FS-3: May lists under its path: %+v, role %s", view.Path, view.Role)
	}
	// A file goes into a made folder the usual way.
	w.upload(w.ann, got["Photos/2024/May"], "beach.png", bytesOf(100))

	// Again, with Photos taken: the top is numbered, and everything under it is new.
	again := w.tree(w.ann, root, paths, 3, 300)
	if len(again) != 3 {
		t.Fatalf("FS-3: one id per path again: %v", again)
	}
	_, name = w.parentAndName(again["Photos"])
	if name != "Photos (2)" {
		t.Errorf("FS-3: the taken top becomes Photos (2), got %q", name)
	}
	for _, p := range paths {
		if again[p] == got[p] {
			t.Errorf("FS-3: %s is a new folder, not the old one", p)
		}
	}
	parent, name = w.parentAndName(again["Photos/2024"])
	if parent != again["Photos"] || name != "2024" {
		t.Errorf("FS-3: the new 2024 sits in Photos (2), keeping its name: parent %s, name %q", parent, name)
	}
	if names := w.names(w.ann, again["Photos/2024/May"]); len(names) != 0 {
		t.Errorf("FS-3: the new May is empty: %v", names)
	}
	if got := w.names(w.ann, root); strings.Join(got, "|") != "Photos|Photos (2)" {
		t.Errorf("FS-3: My files holds both: %v", got)
	}
	// Numbering ignores case, as names do.
	third := w.tree(w.ann, root, []string{"PHOTOS"}, 0, 0)
	if _, name := w.parentAndName(third["PHOTOS"]); name != "PHOTOS (3)" {
		t.Errorf("FS-3: PHOTOS clashes with Photos and Photos (2): got %q", name)
	}
}

// A path's folders above it are made too, even when not listed; two tops
// dropped at once are each numbered on their own.
func TestATreeMakesTheFoldersAboveAPathAndSeveralTops(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	w.mkdir(w.ann, root, "B")
	got := w.tree(w.ann, root, []string{"A/x/y", "B/z"}, 2, 20)
	for _, p := range []string{"A", "A/x", "A/x/y", "B", "B/z"} {
		if got[p] == uuid.Nil {
			t.Errorf("the answer names %s: %v", p, got)
		}
	}
	if _, name := w.parentAndName(got["A"]); name != "A" {
		t.Errorf("A is free and keeps its name: %q", name)
	}
	if _, name := w.parentAndName(got["B"]); name != "B (2)" {
		t.Errorf("B is taken and becomes B (2): %q", name)
	}
	if parent, _ := w.parentAndName(got["A/x/y"]); parent != got["A/x"] {
		t.Errorf("y sits in x")
	}
}

// FS-4: a tree of 1,001 folders, or one 21 deep, is refused, and no folder is
// made; exactly 1,000 folders, and exactly 20 deep, are allowed.
func TestFS4TooManyFoldersOrTooDeepIsRefusedAndMakesNothing(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	if MaxTreeFolders != 1000 || MaxTreeFiles != 5000 {
		t.Errorf("the spec's limits: MaxTreeFolders = %d, MaxTreeFiles = %d", MaxTreeFolders, MaxTreeFiles)
	}

	// 1,001 folders: "Big" and "Big/1" to "Big/1000".
	big := []string{"Big"}
	for i := 1; i <= 1000; i++ {
		big = append(big, fmt.Sprintf("Big/%d", i))
	}
	rec := w.treeRec(w.ann, root, big, 0, 0)
	expectCode(t, rec, http.StatusBadRequest, "FS-4: 1,001 folders")
	if got := errorOf(t, rec); got != "A folder upload can have at most 1,000 folders." {
		t.Errorf("FS-4: the words for too many folders: %q", got)
	}
	if n := w.folderCount(w.ann); n != 0 {
		t.Fatalf("FS-4: no folder made, found %d", n)
	}
	// Folders the paths imply count too: 1,000 listed paths under one unlisted top are 1,001.
	rec = w.treeRec(w.ann, root, big[1:], 0, 0)
	expectCode(t, rec, http.StatusBadRequest, "FS-4: 1,000 paths plus the top they imply")
	if n := w.folderCount(w.ann); n != 0 {
		t.Fatalf("FS-4: no folder made, found %d", n)
	}

	// 21 deep below My files' root.
	rec = w.treeRec(w.ann, root, chain(21), 1, 10)
	expectCode(t, rec, http.StatusBadRequest, "FS-4: 21 deep")
	if got := errorOf(t, rec); got != "Folders can be at most 20 deep." {
		t.Errorf("FS-4: the words for too deep: %q", got)
	}
	if n := w.folderCount(w.ann); n != 0 {
		t.Fatalf("FS-4: no folder made, found %d", n)
	}

	// Depth counts from the space's root, not from where the tree lands.
	five := w.tree(w.ann, root, chain(5), 0, 0)
	rec = w.treeRec(w.ann, five["L1/L2/L3/L4/L5"], chain(16), 0, 0)
	expectCode(t, rec, http.StatusBadRequest, "FS-4: 16 more below level 5")
	if n := w.folderCount(w.ann); n != 5 {
		t.Fatalf("FS-4: only the five folders made before, found %d", n)
	}
	w.tree(w.ann, five["L1/L2/L3/L4/L5"], chain(15), 0, 0)

	// Exactly at the limits is allowed.
	other := w.mkdir(w.ann, root, "Elsewhere")
	w.tree(w.ann, other.ID, chain(19), 0, 0) // Elsewhere is level 1, so its deepest is level 20
	w.tree(w.ann, root, big[:1000], 0, 0)    // "Big" and "Big/1" to "Big/999"
}

// FS-4: more than 5,000 files is refused before anything is made.
func TestFS4TooManyFilesIsRefusedAndMakesNothing(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	rec := w.treeRec(w.ann, root, []string{"Scans"}, 5001, 5001)
	expectCode(t, rec, http.StatusBadRequest, "5,001 files")
	if got := errorOf(t, rec); got != "A folder upload can have at most 5,000 files." {
		t.Errorf("the words for too many files: %q", got)
	}
	if n := w.folderCount(w.ann); n != 0 {
		t.Errorf("no folder made, found %d", n)
	}
	w.tree(w.ann, root, []string{"Scans"}, 5000, 5000)
}

// A tree with one bad name anywhere is refused whole: all or nothing.
func TestATreeWithABadNameMakesNothing(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	for _, bad := range [][]string{
		{"Good", "Good/fine", "Good/.."},
		{"Good", "Good//empty"},
		{"/Good"},
		{"Good", "Good/" + strings.Repeat("x", 256)},
		{"Good", "Good/bad\x01name"},
	} {
		rec := w.treeRec(w.ann, root, bad, 1, 1)
		expectCode(t, rec, http.StatusBadRequest, fmt.Sprintf("the tree %q", bad))
	}
	expectCode(t, w.treeRec(w.ann, root, []string{}, 0, 0), http.StatusBadRequest, "an empty tree")
	if n := w.folderCount(w.ann); n != 0 {
		t.Errorf("no folder made, found %d", n)
	}
}

// Only an editor of the parent may make a tree in it: anybody else, or a
// parent in the trash, is 404 and nothing is made.
func TestATreeNeedsEditorOnTheParent(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	expectCode(t, w.treeRec(w.bob, root, []string{"Sneaky"}, 0, 0), http.StatusNotFound, "Bob into Ann's My files")
	expectCode(t, w.treeRec(w.hal, root, []string{"Sneaky"}, 0, 0), http.StatusNotFound, "an administrator into Ann's My files")
	binned := w.mkdir(w.ann, root, "Binned")
	expectCode(t, w.trash(w.ann, binned.ID), http.StatusOK, "trash")
	expectCode(t, w.treeRec(w.ann, binned.ID, []string{"Late"}, 0, 0), http.StatusNotFound, "into a trashed folder")
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE name IN ('Sneaky', 'Late')`); n != 0 {
		t.Errorf("nothing made, found %d", n)
	}
	r := router(w.files, w.svc, nil)
	if rec := send(t, r, http.MethodPost, "/api/drive/folders/tree", map[string]any{"parentId": root, "folders": []string{"X"}}); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: want 401, got %d", rec.Code)
	}
}

// FS-5: a folder upload whose total size is over the person's room is refused
// with the quota's 413 before any folder is made.
func TestFS5AFolderOverTheRoomIsRefusedBeforeAnyFolderIsMade(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	w.setQuota(w.ann, 1000)
	w.upload(w.ann, root, "already.bin", bytesOf(400))

	rec := w.treeRec(w.ann, root, []string{"Photos", "Photos/2024"}, 3, 601)
	b := refusalOf(t, rec.Code, rec.Body.Bytes())
	if b.UsedBytes != 400 || b.QuotaBytes == nil || *b.QuotaBytes != 1000 || b.Scope != "person" {
		t.Errorf("FS-5: the refusal's numbers: %+v", b)
	}
	want := "Photos is " + files.HumanBytes(601) + ", and you have " + files.HumanBytes(600) + " of your " + files.HumanBytes(1000) + " left." + moreSpace
	if b.Error != want {
		t.Errorf("FS-5: the words:\n got %q\nwant %q", b.Error, want)
	}
	if n := w.folderCount(w.ann); n != 0 {
		t.Errorf("FS-5: no folder made, found %d", n)
	}

	// Exactly the room left fits.
	w.tree(w.ann, root, []string{"Photos", "Photos/2024"}, 3, 600)

	// A person already full is told so.
	w.setQuota(w.ann, 400)
	rec = w.treeRec(w.ann, root, []string{"More"}, 1, 1)
	b = refusalOf(t, rec.Code, rec.Body.Bytes())
	if b.Error != "You have used all "+files.HumanBytes(400)+" of your storage, so new files cannot be uploaded."+moreSpace {
		t.Errorf("FS-5: the words when full: %q", b.Error)
	}
	// A tree of empty folders needs no room.
	w.tree(w.ann, root, []string{"Empty"}, 0, 0)
}

// The organization's total refuses a folder upload too.
func TestFS5TheOrganizationsTotalRefusesAFolderUpload(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	orgUsed, err := w.quota.OrgUsed(w.ctx(), w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	total := orgUsed + 500
	if err := w.quota.SetSettings(w.ctx(), w.org.ID, w.org.OwnerID, quota.DefaultQuotaBytes, &total); err != nil {
		t.Fatal(err)
	}
	rec := w.treeRec(w.ann, root, []string{"Photos"}, 2, 501)
	b := refusalOf(t, rec.Code, rec.Body.Bytes())
	if b.Scope != "organization" {
		t.Errorf("the organization's limit refuses it: %+v", b)
	}
	if n := w.folderCount(w.ann); n != 0 {
		t.Errorf("no folder made, found %d", n)
	}
}
