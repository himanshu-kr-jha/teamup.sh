package drive

// Drive stage 2, My files: spaces, folders, uploads, names, moves.
// Written before the build, from .scratch/drive/spec.md section 2, criteria
// MF-1 to MF-10 and MF-24; the names the spec does not fix are in
// .scratch/drive/stage-2-test-contract.md.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// MF-1: GET /spaces makes a new member's My files root and returns it; asking
// again returns the same one.
func TestMF1SpacesMakesMyFilesOnceAndReturnsTheSameRoot(t *testing.T) {
	w := newWorld(t)
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE space_user_id = $1`, w.ann); n != 0 {
		t.Fatalf("a new member has no Drive rows yet, found %d", n)
	}
	first := w.root(w.ann)
	second := w.root(w.ann)
	if first == uuid.Nil || first != second {
		t.Fatalf("MF-1: the same root twice, got %s and %s", first, second)
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE space_kind = 'personal' AND space_user_id = $1 AND parent_id IS NULL`, w.ann); n != 1 {
		t.Errorf("MF-1: exactly one My files root, found %d", n)
	}
	var kind, ownerOK string
	if err := w.pool.QueryRow(w.ctx(), `SELECT kind, (owner_id = $2)::text FROM drive_items WHERE id = $1`, first, w.ann).Scan(&kind, &ownerOK); err != nil {
		t.Fatal(err)
	}
	if kind != "folder" || ownerOK != "true" {
		t.Errorf("the root is a folder owned by its person: kind %s, owned %s", kind, ownerOK)
	}
	if w.root(w.bob) == first {
		t.Error("each person has their own My files")
	}

	// The root lists as My files, empty, with its person as its editor.
	view := w.list(w.ann, first)
	if view.Folder.ID != first || view.Folder.Kind != "folder" {
		t.Errorf("the listing is of the root: %+v", view.Folder)
	}
	if len(view.Path) != 1 || view.Path[0].ID != first || view.Path[0].Name != "My files" {
		t.Errorf("the root's path is just My files: %+v", view.Path)
	}
	if view.Role != "owner" {
		t.Errorf("Ann's role on her own My files: %q, want owner", view.Role)
	}
	if len(view.Items) != 0 {
		t.Errorf("a new My files is empty: %+v", view.Items)
	}
}

// Two first visits at once still make one root (the unique index holds).
func TestMF1TwoFirstVisitsAtOnceMakeOneRoot(t *testing.T) {
	w := newWorld(t)
	ids := make(chan uuid.UUID, 4)
	for i := 0; i < 4; i++ {
		go func() {
			s := w.as(w.ann)
			rec := send(t, router(w.files, w.svc, &s), http.MethodGet, "/api/drive/spaces", nil)
			var got spacesJSON
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
				ids <- uuid.Nil
				return
			}
			ids <- got.MyFiles
		}()
	}
	var got []uuid.UUID
	for i := 0; i < 4; i++ {
		got = append(got, <-ids)
	}
	for _, id := range got {
		if id == uuid.Nil || id != got[0] {
			t.Fatalf("MF-1: four first visits at once each answer the one root: %v", got)
		}
	}
}

// MF-2: a folder "Plans" in My files with a 1,000-byte file in it; the folder
// lists the file with its stored size, and usage rises by 1,000.
func TestMF2AFolderWithAFileInItAndUsageRises(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	before := w.used(w.ann)

	plans := w.mkdir(w.ann, root, "Plans")
	if plans.Kind != "folder" || plans.Name != "Plans" || plans.ParentID == nil || *plans.ParentID != root {
		t.Fatalf("the new folder: %+v", plans)
	}
	if plans.SizeBytes != 0 || plans.Role != "owner" || plans.OwnerName != "Ann Archer" {
		t.Errorf("a folder owns no bytes and is Ann's: %+v", plans)
	}

	file := w.upload(w.ann, plans.ID, "budget.pdf", bytesOf(1000))
	if file.Kind != "file" || file.Name != "budget.pdf" || file.SizeBytes != 1000 || file.ContentType != "application/pdf" {
		t.Errorf("the recorded file: %+v", file)
	}

	view := w.list(w.ann, plans.ID)
	if len(view.Items) != 1 {
		t.Fatalf("MF-2: Plans lists one file, got %+v", view.Items)
	}
	got := view.Items[0]
	if got.ID != file.ID || got.SizeBytes != 1000 || got.OwnerName != "Ann Archer" || got.UpdatedByName != "Ann Archer" {
		t.Errorf("MF-2: the listed file: %+v", got)
	}
	if got.Role != "owner" || got.Shared || got.LinkAccess != "none" {
		t.Errorf("a file in My files is the owner's, not shared, no link: %+v", got)
	}
	if time.Since(got.UpdatedAt) > time.Minute {
		t.Errorf("updatedAt is when it was uploaded: %v", got.UpdatedAt)
	}
	if len(view.Path) != 2 || view.Path[0].Name != "My files" || view.Path[1].ID != plans.ID || view.Path[1].Name != "Plans" {
		t.Errorf("the path to Plans: %+v", view.Path)
	}
	if after := w.used(w.ann); after != before+1000 {
		t.Errorf("MF-2: usage rises by 1,000: before %d, after %d", before, after)
	}
	// The folder in the root shows with no size of its own.
	root2 := w.list(w.ann, root)
	if len(root2.Items) != 1 || root2.Items[0].ID != plans.ID || root2.Items[0].SizeBytes != 0 {
		t.Errorf("My files lists Plans: %+v", root2.Items)
	}
}

// Folders come before files, each in name order ignoring case.
func TestAFolderListsFoldersFirstThenFilesByName(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	w.upload(w.ann, root, "beta.txt", bytesOf(3))
	w.mkdir(w.ann, root, "zeta")
	w.upload(w.ann, root, "Alpha.txt", bytesOf(3))
	w.mkdir(w.ann, root, "Archive")
	got := w.names(w.ann, root)
	want := []string{"Archive", "zeta", "Alpha.txt", "beta.txt"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("order: got %v, want %v", got, want)
	}
}

// MF-3: the recorded size is what storage holds: a single PUT whose body is not
// the declared size is refused by storage, and nothing is recorded.
func TestMF3StorageRefusesABodyOfAnotherSizeAndNothingIsRecorded(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	before := w.used(w.ann)

	rec := w.ask(w.ann, root, "short.bin", 1000)
	expectCode(t, rec, http.StatusCreated, "ask")
	up := decode[uploadJSON](t, rec)
	if up.UploadURL == "" || up.Multipart != nil || up.UploadID == uuid.Nil {
		t.Fatalf("a 1,000-byte file goes up in one PUT: %+v", up)
	}
	if time.Until(up.ExpiresAt) <= 0 {
		t.Errorf("the PUT link has a future expiry: %v", up.ExpiresAt)
	}
	for _, size := range []int{999, 1001} {
		if code := w.put(up.UploadURL, up.Headers, bytesOf(size)); code >= 200 && code < 300 {
			t.Fatalf("MF-3: storage took %d bytes for a declared 1,000 (answered %d)", size, code)
		}
	}
	done := w.complete(w.ann, up.UploadID)
	if done.Code >= 200 && done.Code < 300 {
		t.Fatalf("MF-3: completing an upload storage refused must fail, got %d: %s", done.Code, done.Body.String())
	}
	if w.exists(up.UploadID) {
		t.Error("MF-3: nothing is recorded")
	}
	if n := len(w.list(w.ann, root).Items); n != 0 {
		t.Errorf("MF-3: My files is still empty, has %d", n)
	}
	if after := w.used(w.ann); after != before {
		t.Errorf("MF-3: usage unchanged: %d -> %d", before, after)
	}
}

// MF-4: a file's key starts org-<org>/drive/<itemId>/ and does not change
// after rename, move, or a trip to the trash and back.
func TestMF4TheKeyIsUnderTheItemAndNeverChanges(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	plans := w.mkdir(w.ann, root, "Plans")
	file := w.upload(w.ann, root, "q4.pdf", bytesOf(64))

	key := w.keyOf(file.ID)
	prefix := "org-" + w.org.ID.String() + "/drive/" + file.ID.String() + "/"
	if !strings.HasPrefix(key, prefix) {
		t.Fatalf("MF-4: key %q does not start %q", key, prefix)
	}
	if rest := strings.TrimPrefix(key, prefix); strings.Contains(rest, "/") || !strings.HasSuffix(rest, "q4.pdf") {
		t.Errorf("MF-4: the key ends <time>-<random>-<name>: %q", rest)
	}
	if !w.stored(key) {
		t.Fatal("the bytes are in the bucket under that key")
	}

	expectCode(t, w.rename(w.ann, file.ID, "Q4 final.pdf"), http.StatusOK, "rename")
	expectCode(t, w.move(w.ann, plans.ID, file.ID), http.StatusOK, "move")
	expectCode(t, w.trash(w.ann, file.ID), http.StatusOK, "trash")
	expectCode(t, w.restore(w.ann, file.ID), http.StatusOK, "restore")
	if got := w.keyOf(file.ID); got != key {
		t.Errorf("MF-4: the key changed from %q to %q", key, got)
	}
	if !w.stored(key) {
		t.Error("MF-4: the bytes never moved")
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE object_key LIKE $1`, "org-"+w.org.ID.String()+"/drive/%"); n != 1 {
		t.Errorf("no copy was made: %d file rows", n)
	}
}

// MF-6: "a.pdf" into a folder holding "A.PDF" becomes "a (2).pdf", and again
// "a (3).pdf"; nothing is replaced.
func TestMF6AnUploadWithATakenNameIsNumbered(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Docs")
	first := w.upload(w.ann, folder.ID, "A.PDF", bytesOf(10))
	second := w.upload(w.ann, folder.ID, "a.pdf", bytesOf(20))
	third := w.upload(w.ann, folder.ID, "a.pdf", bytesOf(30))
	if first.Name != "A.PDF" || second.Name != "a (2).pdf" || third.Name != "a (3).pdf" {
		t.Errorf("MF-6: names %q, %q, %q; want A.PDF, a (2).pdf, a (3).pdf", first.Name, second.Name, third.Name)
	}
	got := w.names(w.ann, folder.ID)
	sort.Strings(got)
	if strings.Join(got, "|") != "A.PDF|a (2).pdf|a (3).pdf" {
		t.Errorf("MF-6: all three kept: %v", got)
	}
	// The same name in another folder is no clash.
	other := w.upload(w.ann, root, "a.pdf", bytesOf(5))
	if other.Name != "a.pdf" {
		t.Errorf("a name is unique within its folder only: %q", other.Name)
	}
}

// MF-7: renaming to a taken name, ignoring case, is 409 with the sentence;
// a bad name is 400. Making a folder with a taken name is 409 too.
func TestMF7RenamingToATakenOrBadNameIsRefused(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	w.mkdir(w.ann, root, "Plans")
	notes := w.mkdir(w.ann, root, "Notes")
	file := w.upload(w.ann, root, "draft.txt", bytesOf(5))

	rec := w.rename(w.ann, notes.ID, "Plans")
	expectCode(t, rec, http.StatusConflict, "rename to a taken name")
	if got := errorOf(t, rec); got != "There is already something called Plans in this folder." {
		t.Errorf("MF-7: message %q", got)
	}
	expectCode(t, w.rename(w.ann, file.ID, "PLANS"), http.StatusConflict, "rename to a taken name in other case")

	rec = w.do(w.ann, http.MethodPost, "/api/drive/folders", map[string]any{"parentId": root, "name": "plans"})
	expectCode(t, rec, http.StatusConflict, "new folder with a taken name")
	if got := errorOf(t, rec); got != "There is already something called plans in this folder." {
		t.Errorf("the clash names the name asked for: %q", got)
	}

	for _, bad := range []string{"", "   ", "a/b", ".", "..", strings.Repeat("x", 256)} {
		rec := w.rename(w.ann, notes.ID, bad)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("MF-7: rename to %q: want 400, got %d: %s", bad, rec.Code, rec.Body.String())
		}
		rec = w.do(w.ann, http.MethodPost, "/api/drive/folders", map[string]any{"parentId": root, "name": bad})
		if rec.Code != http.StatusBadRequest {
			t.Errorf("new folder %q: want 400, got %d", bad, rec.Code)
		}
	}
	if got := w.names(w.ann, root); strings.Join(got, "|") != "Notes|Plans|draft.txt" {
		t.Errorf("nothing changed: %v", got)
	}

	// A good rename is trimmed, and changing only the case of its own name is fine.
	rec = w.rename(w.ann, notes.ID, "  Meeting notes ")
	expectCode(t, rec, http.StatusOK, "rename")
	if got := decode[itemJSON](t, rec); got.Name != "Meeting notes" || got.ID != notes.ID {
		t.Errorf("the renamed item: %+v", got)
	}
	expectCode(t, w.rename(w.ann, notes.ID, "MEETING NOTES"), http.StatusOK, "rename to its own name in other case")
	// An upload with a bad name is refused before any URL is signed.
	if rec := w.ask(w.ann, root, "a/b.txt", 5); rec.Code != http.StatusBadRequest {
		t.Errorf("an upload named a/b.txt: want 400, got %d", rec.Code)
	}
}

// MF-8: folders nest at most 20 deep; the 21st level is refused.
func TestMF8FoldersNestAtMostTwentyDeep(t *testing.T) {
	w := newWorld(t)
	parent := w.root(w.ann)
	var chain []uuid.UUID
	for depth := 1; depth <= 20; depth++ {
		f := w.mkdir(w.ann, parent, "level")
		chain = append(chain, f.ID)
		parent = f.ID
	}
	rec := w.do(w.ann, http.MethodPost, "/api/drive/folders", map[string]any{"parentId": parent, "name": "level"})
	expectCode(t, rec, http.StatusBadRequest, "the 21st level")
	if got := errorOf(t, rec); got != "Folders can be at most 20 deep." {
		t.Errorf("MF-8: message %q", got)
	}
	// A file may sit in the 20th level.
	w.upload(w.ann, parent, "deep.txt", bytesOf(4))

	// A move that would take something past 20 deep is refused the same way.
	root := w.root(w.ann)
	two := w.mkdir(w.ann, root, "two")
	w.mkdir(w.ann, two.ID, "inner")
	rec = w.move(w.ann, chain[18], two.ID) // two at 20, inner at 21
	expectCode(t, rec, http.StatusBadRequest, "a move past 20 deep")
	if got := errorOf(t, rec); got != "Folders can be at most 20 deep." {
		t.Errorf("MF-8: move message %q", got)
	}
	if view := w.list(w.ann, root); !containsItem(view.Items, two.ID) {
		t.Error("nothing moved")
	}
	expectCode(t, w.move(w.ann, chain[17], two.ID), http.StatusOK, "a move to exactly 20 deep")
}

func containsItem(items []itemJSON, id uuid.UUID) bool {
	for _, it := range items {
		if it.ID == id {
			return true
		}
	}
	return false
}

// MF-9: a folder cannot move into itself or below itself.
func TestMF9AFolderCannotMoveIntoItsOwnSubfolder(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	a := w.mkdir(w.ann, root, "A")
	b := w.mkdir(w.ann, a.ID, "B")
	c := w.mkdir(w.ann, b.ID, "C")
	for _, dest := range []uuid.UUID{a.ID, b.ID, c.ID} {
		rec := w.move(w.ann, dest, a.ID)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("MF-9: moving A into %s: want 400, got %d: %s", dest, rec.Code, rec.Body.String())
		}
	}
	if got := w.list(w.ann, root); len(got.Items) != 1 || got.Items[0].ID != a.ID {
		t.Errorf("MF-9: nothing moved: %+v", got.Items)
	}
	if got := w.list(w.ann, b.ID); len(got.Items) != 1 || got.Items[0].ID != c.ID {
		t.Errorf("MF-9: B still holds only C: %+v", got.Items)
	}
}

// MF-10: moving two items where one name clashes moves neither, with 409.
func TestMF10AMoveIsAllOrNothing(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	dest := w.mkdir(w.ann, root, "Dest")
	w.upload(w.ann, dest.ID, "report.pdf", bytesOf(5))
	clash := w.upload(w.ann, root, "Report.PDF", bytesOf(6))
	fine := w.upload(w.ann, root, "fine.txt", bytesOf(7))

	rec := w.move(w.ann, dest.ID, fine.ID, clash.ID)
	expectCode(t, rec, http.StatusConflict, "a move with a clash")
	if got := errorOf(t, rec); got != "There is already something called Report.PDF in this folder." {
		t.Errorf("MF-10: message %q", got)
	}
	got := w.names(w.ann, root)
	if !contains(got, "fine.txt") || !contains(got, "Report.PDF") {
		t.Errorf("MF-10: neither moved: My files has %v", got)
	}
	if n := len(w.list(w.ann, dest.ID).Items); n != 1 {
		t.Errorf("MF-10: Dest unchanged, has %d", n)
	}

	// Without the clash, both go, and the answer has them where they now are.
	other := w.mkdir(w.ann, root, "Other")
	rec = w.move(w.ann, other.ID, fine.ID, clash.ID)
	expectCode(t, rec, http.StatusOK, "a move without a clash")
	moved := decode[struct {
		Items []itemJSON `json:"items"`
	}](t, rec).Items
	if len(moved) != 2 {
		t.Fatalf("the answer lists both moved items: %+v", moved)
	}
	for _, it := range moved {
		if it.ParentID == nil || *it.ParentID != other.ID {
			t.Errorf("moved into Other: %+v", it)
		}
	}
	if n := len(w.list(w.ann, other.ID).Items); n != 2 {
		t.Errorf("Other holds both, has %d", n)
	}
}

// MF-24: a space's root cannot be renamed, moved or trashed.
func TestMF24RootsCannotBeRenamedMovedOrTrashed(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Inside")
	expectCode(t, w.rename(w.ann, root, "Mine"), http.StatusBadRequest, "rename the root")
	expectCode(t, w.move(w.ann, folder.ID, root), http.StatusBadRequest, "move the root")
	expectCode(t, w.trash(w.ann, root), http.StatusBadRequest, "trash the root")
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE id = $1 AND parent_id IS NULL AND trashed_at IS NULL`, root); n != 1 {
		t.Error("MF-24: the root is untouched")
	}
	if view := w.list(w.ann, root); view.Path[0].Name != "My files" {
		t.Errorf("still called My files: %+v", view.Path)
	}
}

// A big file goes up in parts through the generic multipart routes, with
// Drive's record step at the end (spec: "Multipart reuses internal/files").
func TestALargeFileGoesUpInPartsAndIsRecordedByDrive(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	size := 2 << 20 // over the 1 MiB threshold these tests use
	rec := w.ask(w.ann, root, "recording.webm", int64(size))
	expectCode(t, rec, http.StatusCreated, "ask for a large upload")
	up := decode[uploadJSON](t, rec)
	if up.Multipart == nil || up.UploadURL != "" {
		t.Fatalf("a file over the threshold gets a multipart plan: %s", rec.Body.String())
	}
	if up.Multipart.TotalBytes != int64(size) || up.Multipart.PartCount < 1 {
		t.Errorf("the plan: %+v", up.Multipart)
	}
	var mpCategory, mpRef string
	if err := w.pool.QueryRow(w.ctx(), `SELECT category, ref_id FROM multipart_uploads WHERE id = $1`, up.Multipart.ID).Scan(&mpCategory, &mpRef); err != nil {
		t.Fatalf("the plan is a multipart_uploads row: %v", err)
	}
	if mpCategory != "drive" || mpRef != root.String() {
		t.Errorf("the plan's category is drive and its ref the parent folder: %s %s", mpCategory, mpRef)
	}

	signed := w.do(w.ann, http.MethodPost, "/api/files/multipart/"+up.Multipart.ID.String()+"/parts", map[string]any{"partNumbers": []int{}})
	expectCode(t, signed, http.StatusOK, "sign the parts")
	parts := decode[struct {
		Parts []struct {
			PartNumber    int    `json:"partNumber"`
			URL           string `json:"url"`
			ContentLength int64  `json:"contentLength"`
		} `json:"parts"`
	}](t, signed).Parts
	if len(parts) != up.Multipart.PartCount {
		t.Fatalf("every missing part is signed: %d of %d", len(parts), up.Multipart.PartCount)
	}
	body := testsupport.Genuine("recording.webm", size)
	offset := int64(0)
	for _, p := range parts {
		chunk := body[offset : offset+p.ContentLength]
		if code := w.put(p.URL, nil, chunk); code != http.StatusOK {
			t.Fatalf("PUT part %d: %d", p.PartNumber, code)
		}
		offset += p.ContentLength
	}
	done := w.complete(w.ann, up.UploadID)
	expectCode(t, done, http.StatusCreated, "complete a multipart upload")
	item := decode[itemJSON](t, done)
	if item.ID != up.UploadID || item.SizeBytes != int64(size) || item.Name != "recording.webm" {
		t.Errorf("the recorded file: %+v", item)
	}
	if !strings.HasPrefix(w.keyOf(item.ID), "org-"+w.org.ID.String()+"/drive/"+item.ID.String()+"/") {
		t.Errorf("MF-4: a multipart upload's key is under its item too: %s", w.keyOf(item.ID))
	}
	if w.used(w.ann) != int64(size) {
		t.Errorf("usage is the assembled size: %d", w.used(w.ann))
	}
	// The generic completion is not Drive's record step: nothing is recorded twice.
	if n := w.count(`SELECT COUNT(*) FROM attachments WHERE object_key = $1`, w.keyOf(item.ID)); n != 0 {
		t.Errorf("a Drive upload writes no attachments row, found %d", n)
	}
}

// DELETE /uploads/:id throws away an upload not yet completed; only its
// uploader may, and it cannot then be completed.
func TestAnUploadNotYetCompletedCanBeThrownAway(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	rec := w.ask(w.ann, root, "oops.txt", 12)
	expectCode(t, rec, http.StatusCreated, "ask")
	up := decode[uploadJSON](t, rec)
	if code := w.put(up.UploadURL, up.Headers, bytesOf(12)); code != http.StatusOK {
		t.Fatalf("PUT: %d", code)
	}
	expectCode(t, w.do(w.bob, http.MethodDelete, "/api/drive/uploads/"+up.UploadID.String(), nil), http.StatusNotFound, "somebody else throws it away")
	expectCode(t, w.complete(w.bob, up.UploadID), http.StatusNotFound, "somebody else completes it")
	expectCode(t, w.do(w.ann, http.MethodDelete, "/api/drive/uploads/"+up.UploadID.String(), nil), http.StatusNoContent, "the uploader throws it away")
	if rec := w.complete(w.ann, up.UploadID); rec.Code != http.StatusNotFound {
		t.Errorf("a thrown-away upload cannot be completed: %d", rec.Code)
	}
	if w.exists(up.UploadID) {
		t.Error("nothing recorded")
	}
	key := "org-" + w.org.ID.String() + "/drive/" + up.UploadID.String() + "/"
	if left := w.objectsUnder(key); len(left) > 0 {
		t.Errorf("the thrown-away bytes are removed from the bucket: %v", left)
	}
}

// Migration 0070 exists under its name, and its rules hold in the database.
func TestMigration0070HoldsTheRules(t *testing.T) {
	matches, err := filepath.Glob(filepath.Join("..", "..", "migrations", "0070_*.up.sql"))
	if err != nil || len(matches) != 1 || filepath.Base(matches[0]) != "0070_drive_items.up.sql" {
		t.Fatalf("one migration 0070_drive_items.up.sql, found %v (%v)", matches, err)
	}
	if _, err := os.Stat(strings.Replace(matches[0], ".up.sql", ".down.sql", 1)); err != nil {
		t.Errorf("and its down migration: %v", err)
	}

	w := newWorld(t)
	root := w.root(w.ann)
	insert := func(parent uuid.UUID, kind, name string, key *string, size int64) error {
		_, err := w.pool.Exec(w.ctx(), `
			INSERT INTO drive_items (org_id, space_kind, space_user_id, parent_id, kind, name, owner_id, object_key, size_bytes)
			VALUES ($1, 'personal', $2, $3, $4, $5, $2, $6, $7)`, w.org.ID, w.ann, parent, kind, name, key, size)
		return err
	}
	if err := insert(root, "folder", "Same", nil, 0); err != nil {
		t.Fatalf("a folder: %v", err)
	}
	if err := insert(root, "folder", "SAME", nil, 0); err == nil {
		t.Error("names are unique in a folder ignoring case")
	}
	if err := insert(root, "folder", "WithBytes", nil, 10); err == nil {
		t.Error("a folder owns no bytes")
	}
	if err := insert(root, "file", "nokey.txt", nil, 10); err == nil {
		t.Error("a file has an object key")
	}
	k := "org-" + w.org.ID.String() + "/drive/x/y"
	if err := insert(root, "folder", "WithKey", &k, 0); err == nil {
		t.Error("a folder has no object key")
	}
	_, err = w.pool.Exec(w.ctx(), `
		INSERT INTO drive_items (org_id, space_kind, parent_id, kind, name) VALUES ($1, 'personal', NULL, 'folder', 'Orphan')`, w.org.ID)
	if err == nil {
		t.Error("a personal item names its person")
	}
	// A trashed item's name no longer blocks the same name.
	w.exec(`UPDATE drive_items SET trashed_at = NOW(), trash_root_id = id WHERE parent_id = $1 AND name = 'Same'`, root)
	if err := insert(root, "folder", "same", nil, 0); err != nil {
		t.Errorf("a name in the trash is free again: %v", err)
	}
}
