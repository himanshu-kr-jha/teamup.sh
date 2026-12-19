package drive

// Drive stage 3, folders out: a folder, or a selection, downloads as a zip
// streamed from the bucket. Written before the build, from
// .scratch/drive/spec.md section 3 ("Download a folder or a selection as a
// zip") and criteria FS-6 to FS-9; the names the spec does not fix are in
// .scratch/drive/stage-3-test-contract.md.

import (
	"archive/zip"
	"bytes"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

const tooMuch = "That is too much to download at once. Download the folders inside it one at a time."
const busy = "Another download is being prepared. Try again in a minute."

func (w *world) zipOf(who, folder uuid.UUID) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.do(who, http.MethodGet, "/api/drive/items/"+folder.String()+"/zip", nil)
}

func (w *world) zipSelection(who uuid.UUID, ids ...uuid.UUID) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.do(who, http.MethodPost, "/api/drive/zip", map[string]any{"ids": ids})
}

// unzip reads a zip answer: its file name, and what is in it, entry by entry.
type zipped struct {
	filename string
	entries  map[string][]byte // a folder's entry ends in "/" and holds nothing
	methods  map[string]uint16
	order    []string
}

func readZip(t *testing.T, rec *httptest.ResponseRecorder) zipped {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("want a zip (200), got %d: %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("Content-Type: %q, want application/zip", ct)
	}
	disp, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
	if err != nil || disp != "attachment" {
		t.Errorf("Content-Disposition %q: want an attachment (%v)", rec.Header().Get("Content-Disposition"), err)
	}
	body := rec.Body.Bytes()
	r, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	z := zipped{filename: params["filename"], entries: map[string][]byte{}, methods: map[string]uint16{}}
	for _, f := range r.File {
		if _, dup := z.entries[f.Name]; dup {
			t.Errorf("%s is in the zip twice", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		z.entries[f.Name] = b
		z.methods[f.Name] = f.Method
		z.order = append(z.order, f.Name)
	}
	return z
}

func (z zipped) files() []string {
	var out []string
	for name := range z.entries {
		if !strings.HasSuffix(name, "/") {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// refusedBeforeBytes checks a refusal is a plain JSON answer: no zip was begun.
func refusedBeforeBytes(t *testing.T, rec *httptest.ResponseRecorder, code int, words string) {
	t.Helper()
	expectCode(t, rec, code, "the refusal")
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("a refusal is JSON, not a zip begun: Content-Type %q", ct)
	}
	if d := rec.Header().Get("Content-Disposition"); d != "" {
		t.Errorf("a refusal names no file: %q", d)
	}
	if got := errorOf(t, rec); got != words {
		t.Errorf("the words:\n got %q\nwant %q", got, words)
	}
}

// ghostFiles puts n file rows into folder straight in the database, each
// size bytes, with no bytes in the bucket: for limits that refuse before
// anything is read.
func (w *world) ghostFiles(folder, owner uuid.UUID, n int, size int64) {
	w.t.Helper()
	w.exec(`
		INSERT INTO drive_items (org_id, space_kind, space_user_id, parent_id, kind, name, owner_id, object_key,
		                         content_type, size_bytes, created_by, updated_by)
		SELECT p.org_id, p.space_kind, p.space_user_id, p.id, 'file', 'ghost-' || g || '.bin', $2,
		       'org-' || p.org_id || '/drive/' || gen_random_uuid() || '/ghost-' || g || '.bin',
		       'application/octet-stream', $4, $2, $2
		FROM drive_items p, generate_series(1, $3::int) g WHERE p.id = $1`, folder, owner, n, size)
}

// FS-6: a folder's zip holds every file in it at its path inside the folder,
// byte for byte, stored without compression, with its empty folders, and
// skips what is in the trash.
func TestFS6AFoldersZipHoldsEveryFileAtItsPathByteForByte(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	photos := w.mkdir(w.ann, root, "Photos")
	y2024 := w.mkdir(w.ann, photos.ID, "2024")
	may := w.mkdir(w.ann, y2024.ID, "May")
	w.mkdir(w.ann, photos.ID, "Empty")

	big := make([]byte, 300<<10)
	for i := range big {
		big[i] = byte(i * 7)
	}
	want := map[string][]byte{
		"cover.png":           []byte("\x89PNG not really, but bytes"),
		"2024/notes.txt":      []byte("first of the year\n"),
		"2024/May/big.bin":    big,
		"2024/May/Résumé.pdf": []byte("%PDF-1.4 accents in the name"),
	}
	w.upload(w.ann, photos.ID, "cover.png", want["cover.png"])
	w.upload(w.ann, y2024.ID, "notes.txt", want["2024/notes.txt"])
	w.upload(w.ann, may.ID, "big.bin", want["2024/May/big.bin"])
	w.upload(w.ann, may.ID, "Résumé.pdf", want["2024/May/Résumé.pdf"])

	// In the trash: a file on its own, and a folder with a file in it.
	binnedFile := w.upload(w.ann, y2024.ID, "binned.txt", []byte("gone"))
	expectCode(t, w.trash(w.ann, binnedFile.ID), http.StatusOK, "trash a file")
	binnedFolder := w.mkdir(w.ann, photos.ID, "Binned")
	w.upload(w.ann, binnedFolder.ID, "inside.txt", []byte("gone too"))
	expectCode(t, w.trash(w.ann, binnedFolder.ID), http.StatusOK, "trash a folder")

	z := readZip(t, w.zipOf(w.ann, photos.ID))
	if z.filename != "Photos.zip" {
		t.Errorf("FS-6: the zip is named after the folder: %q", z.filename)
	}
	var wantNames []string
	for name := range want {
		wantNames = append(wantNames, name)
	}
	sort.Strings(wantNames)
	if strings.Join(z.files(), "|") != strings.Join(wantNames, "|") {
		t.Errorf("FS-6: the files in the zip, at their paths inside Photos:\n got %v\nwant %v", z.files(), wantNames)
	}
	for name, body := range want {
		if !bytes.Equal(z.entries[name], body) {
			t.Errorf("FS-6: %s is not byte for byte what was uploaded (%d bytes, want %d)", name, len(z.entries[name]), len(body))
		}
		if z.methods[name] != zip.Store {
			t.Errorf("FS-6: %s is stored without compression, got method %d", name, z.methods[name])
		}
	}
	if _, ok := z.entries["Empty/"]; !ok {
		t.Errorf("FS-6: an empty folder keeps its place in the tree as Empty/: %v", z.order)
	}
	for name := range z.entries {
		if strings.Contains(name, "binned") || strings.Contains(name, "Binned") || strings.Contains(name, "inside") {
			t.Errorf("FS-6: nothing in the trash is in the zip: %s", name)
		}
		if strings.HasPrefix(name, "Photos/") || strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
			t.Errorf("FS-6: paths are inside the folder, relative: %s", name)
		}
	}
}

// My files' root downloads as "My files.zip"; a file is not a folder.
func TestTheRootZipsAndAFileDoesNot(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	file := w.upload(w.ann, root, "a.txt", []byte("a"))
	z := readZip(t, w.zipOf(w.ann, root))
	if z.filename != "My files.zip" || strings.Join(z.files(), "|") != "a.txt" {
		t.Errorf("the root's zip: %q holding %v", z.filename, z.files())
	}
	expectCode(t, w.zipOf(w.ann, file.ID), http.StatusBadRequest, "a file asked for as a zip")
}

// A selection zips each chosen item at its own name, a folder with what is in
// it; names that clash across folders are numbered as uploads are.
func TestASelectionZipsEachItemAtItsName(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	plans := w.mkdir(w.ann, root, "Plans")
	inPlans := w.upload(w.ann, plans.ID, "a.txt", []byte("in plans"))
	w.upload(w.ann, plans.ID, "b.txt", []byte("b in plans"))
	loose := w.upload(w.ann, root, "a.txt", []byte("at the top"))
	other := w.mkdir(w.ann, root, "Other")
	w.upload(w.ann, other.ID, "c.txt", []byte("c"))

	z := readZip(t, w.zipSelection(w.ann, plans.ID, loose.ID, inPlans.ID))
	if z.filename != "Drive.zip" {
		t.Errorf("a selection's zip is Drive.zip: %q", z.filename)
	}
	want := map[string]string{
		"Plans/a.txt": "in plans",
		"Plans/b.txt": "b in plans",
		"a.txt":       "at the top",
		"a (2).txt":   "in plans",
	}
	if len(z.files()) != len(want) {
		t.Errorf("the selection's files: %v", z.files())
	}
	for name, body := range want {
		if string(z.entries[name]) != body {
			t.Errorf("%s: got %q, want %q (have %v)", name, z.entries[name], body, z.files())
		}
	}
	for _, rec := range []*httptest.ResponseRecorder{
		w.zipSelection(w.ann),
		w.do(w.ann, http.MethodPost, "/api/drive/zip", map[string]any{}),
	} {
		expectCode(t, rec, http.StatusBadRequest, "an empty selection")
	}
}

// FS-7: a zip needs viewer on the folder: its owner gets it, somebody with no
// access gets 404, also a holder of storage.manage, another organization's
// member, and a selection holding one such item.
func TestFS7AZipNeedsViewerAndOtherwiseIs404(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Private")
	file := w.upload(w.ann, folder.ID, "salary.pdf", []byte("numbers"))
	bobs := w.upload(w.bob, w.root(w.bob), "bob.txt", []byte("bob"))

	readZip(t, w.zipOf(w.ann, folder.ID))
	for _, who := range []uuid.UUID{w.bob, w.cy, w.hal, w.org.OwnerID} {
		expectCode(t, w.zipOf(who, folder.ID), http.StatusNotFound, "FS-7: a zip of Ann's folder by somebody with no access")
		expectCode(t, w.zipSelection(who, folder.ID), http.StatusNotFound, "FS-7: a selection of Ann's folder by somebody with no access")
		expectCode(t, w.zipSelection(who, file.ID), http.StatusNotFound, "FS-7: a selection of Ann's file by somebody with no access")
	}
	// One unseen item makes the whole selection 404, even with the caller's own.
	expectCode(t, w.zipSelection(w.bob, bobs.ID, file.ID), http.StatusNotFound, "FS-7: Bob's own file with Ann's")

	// A folder in the trash zips for nobody.
	expectCode(t, w.trash(w.ann, folder.ID), http.StatusOK, "trash")
	expectCode(t, w.zipOf(w.ann, folder.ID), http.StatusNotFound, "a trashed folder's zip")
	expectCode(t, w.zipSelection(w.ann, file.ID), http.StatusNotFound, "a trashed file in a selection")

	other := testsupport.SeedOrg(t, w.pool)
	stranger := session{org: other.ID, user: other.OwnerID, role: "owner", perms: []string{"*"}}
	r := router(w.files, w.svc, &stranger)
	if rec := send(t, r, http.MethodGet, "/api/drive/items/"+root.String()+"/zip", nil); rec.Code != http.StatusNotFound {
		t.Errorf("FS-7: another organization's member: want 404, got %d", rec.Code)
	}
	noSession := router(w.files, w.svc, nil)
	if rec := send(t, noSession, http.MethodGet, "/api/drive/items/"+root.String()+"/zip", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: want 401, got %d", rec.Code)
	}
	if rec := send(t, noSession, http.MethodPost, "/api/drive/zip", map[string]any{"ids": []uuid.UUID{root}}); rec.Code != http.StatusUnauthorized {
		t.Errorf("a selection without a session: want 401, got %d", rec.Code)
	}
}

// FS-7 and SH-1 (stage 4): Ann shares a folder with Bob as viewer, and Bob's
// GET /drive/items/:id/zip and POST /drive/zip of it answer the zip, holding
// what is in the folder and nothing of Ann's beside it. Cy, given nothing,
// gets 404 until Ann turns on link access, which makes him a viewer too.
func TestFS7AViewerOfASharedFolderGetsItsZip(t *testing.T) {
	w := newShareWorld(t)
	a := w.annsShare()
	binned := w.upload(w.ann, a.shared, "old.txt", []byte("old"))
	expectCode(t, w.trash(w.ann, binned.ID), http.StatusOK, "trash a file")
	w.share(w.ann, a.shared, "none", toUser(w.bob, "viewer"))

	z := readZip(t, w.zipOf(w.bob, a.shared))
	if z.filename != "Shared.zip" {
		t.Errorf("FS-7: Bob's zip is called %q, want Shared.zip", z.filename)
	}
	if got := strings.Join(z.files(), "|"); got != "Inner/notes.txt|plan.pdf" {
		t.Errorf("FS-7: Bob's zip holds the folder's live files and nothing else: %s", got)
	}
	if !bytes.Equal(z.entries["plan.pdf"], testsupport.Genuine("plan.pdf", 300)) || !bytes.Equal(z.entries["Inner/notes.txt"], bytesOf(40)) {
		t.Errorf("FS-7: Bob's zip has the files byte for byte")
	}

	sel := readZip(t, w.zipSelection(w.bob, a.shared, a.notes.ID))
	if got := strings.Join(sel.files(), "|"); got != "Shared/Inner/notes.txt|Shared/plan.pdf|notes.txt" {
		t.Errorf("FS-7: Bob's selection holds the shared folder and the file he chose: %s", got)
	}
	// Ann's folder beside the shared one is still not Bob's to zip.
	expectCode(t, w.zipOf(w.bob, a.kept), http.StatusNotFound, "FS-7: Bob zips the folder Ann kept")
	expectCode(t, w.zipSelection(w.bob, a.shared, a.kept), http.StatusNotFound, "FS-7: a selection with the folder Ann kept")
	expectCode(t, w.zipOf(w.bob, a.root), http.StatusNotFound, "FS-7: Bob zips Ann's My files")

	expectCode(t, w.zipOf(w.cy, a.shared), http.StatusNotFound, "FS-7: Cy, given nothing, zips the folder")
	w.share(w.ann, a.shared, "viewer", toUser(w.bob, "viewer"))
	if got := strings.Join(readZip(t, w.zipOf(w.cy, a.shared)).files(), "|"); got != "Inner/notes.txt|plan.pdf" {
		t.Errorf("FS-7: with link access Cy, a viewer, zips the folder: %s", got)
	}

	// Removing the grant and the link takes the zip away again.
	w.share(w.ann, a.shared, "none")
	expectCode(t, w.zipOf(w.bob, a.shared), http.StatusNotFound, "FS-7: Bob, once the grant is removed")
	expectCode(t, w.zipOf(w.cy, a.shared), http.StatusNotFound, "FS-7: Cy, once link access is off")
}

// FS-8: a zip of 2,001 files, or of more than 4 GB, is refused with the words
// before any bytes are sent.
func TestFS8TooManyFilesOrTooManyBytesIsRefusedBeforeAnyBytes(t *testing.T) {
	w := newWorld(t)
	if MaxZipFiles != 2000 || MaxZipBytes != 4<<30 {
		t.Errorf("the spec's limits: MaxZipFiles = %d, MaxZipBytes = %d", MaxZipFiles, MaxZipBytes)
	}
	root := w.root(w.ann)

	many := w.mkdir(w.ann, root, "Many")
	sub := w.mkdir(w.ann, many.ID, "Sub")
	w.ghostFiles(many.ID, w.ann, 1000, 1)
	w.ghostFiles(sub.ID, w.ann, 1001, 1) // the files under sub-folders count too
	refusedBeforeBytes(t, w.zipOf(w.ann, many.ID), http.StatusBadRequest, tooMuch)
	refusedBeforeBytes(t, w.zipSelection(w.ann, many.ID), http.StatusBadRequest, tooMuch)

	heavy := w.mkdir(w.ann, root, "Heavy")
	w.ghostFiles(heavy.ID, w.ann, 2, 2<<30+1) // 4 GB and 2 bytes
	refusedBeforeBytes(t, w.zipOf(w.ann, heavy.ID), http.StatusBadRequest, tooMuch)
	refusedBeforeBytes(t, w.zipSelection(w.ann, heavy.ID), http.StatusBadRequest, tooMuch)

	// A selection is counted whole, across its items.
	half1 := w.mkdir(w.ann, root, "Half one")
	half2 := w.mkdir(w.ann, root, "Half two")
	w.ghostFiles(half1.ID, w.ann, 1000, 1)
	w.ghostFiles(half2.ID, w.ann, 1001, 1)
	refusedBeforeBytes(t, w.zipSelection(w.ann, half1.ID, half2.ID), http.StatusBadRequest, tooMuch)

	// Files in the trash are not counted: they are not in the zip.
	trimmed := w.mkdir(w.ann, root, "Trimmed")
	w.upload(w.ann, trimmed.ID, "kept.txt", []byte("kept"))
	binned := w.mkdir(w.ann, trimmed.ID, "Binned")
	w.ghostFiles(binned.ID, w.ann, 2001, 1)
	expectCode(t, w.trash(w.ann, binned.ID), http.StatusOK, "trash the heavy part")
	z := readZip(t, w.zipOf(w.ann, trimmed.ID))
	if strings.Join(z.files(), "|") != "kept.txt" {
		t.Errorf("the trimmed folder's zip: %v", z.files())
	}
}

// FS-9: with two zips being built, a third answers 429; once one is done, the
// next is built. Two zips at once are held with TakeZipSlot, the same slots a
// zip being streamed holds.
func TestFS9AThirdZipAtOnceIs429(t *testing.T) {
	w := newWorld(t)
	if MaxZipsAtOnce != 2 {
		t.Errorf("MaxZipsAtOnce = %d, want 2", MaxZipsAtOnce)
	}
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Folder")
	w.upload(w.ann, folder.ID, "a.txt", []byte("a"))

	// Finished zips give their slot back: three one after another all work.
	for i := 0; i < 3; i++ {
		readZip(t, w.zipOf(w.ann, folder.ID))
	}

	release1, ok1 := w.svc.TakeZipSlot()
	release2, ok2 := w.svc.TakeZipSlot()
	if !ok1 || !ok2 {
		t.Fatalf("two slots are free when no zip is being built: %v %v", ok1, ok2)
	}
	if release, ok := w.svc.TakeZipSlot(); ok {
		release()
		t.Fatal("FS-9: a third slot is not free while two zips are being built")
	}
	refusedBeforeBytes(t, w.zipOf(w.ann, folder.ID), http.StatusTooManyRequests, busy)
	refusedBeforeBytes(t, w.zipSelection(w.ann, folder.ID), http.StatusTooManyRequests, busy)
	// Somebody else is refused too: the limit is the server's, not the person's.
	bobFolder := w.mkdir(w.bob, w.root(w.bob), "Bob's")
	refusedBeforeBytes(t, w.zipOf(w.bob, bobFolder.ID), http.StatusTooManyRequests, busy)

	release1()
	readZip(t, w.zipOf(w.ann, folder.ID))
	release2()
	release2() // releasing twice frees one slot, not two
	r1, ok1 := w.svc.TakeZipSlot()
	r2, ok2 := w.svc.TakeZipSlot()
	_, ok3 := w.svc.TakeZipSlot()
	if !ok1 || !ok2 || ok3 {
		t.Errorf("FS-9: exactly two slots after both are released: %v %v %v", ok1, ok2, ok3)
	}
	r1()
	r2()

	// A refusal for size holds no slot.
	heavy := w.mkdir(w.ann, root, "Heavy")
	w.ghostFiles(heavy.ID, w.ann, 2001, 1)
	for i := 0; i < 3; i++ {
		refusedBeforeBytes(t, w.zipOf(w.ann, heavy.ID), http.StatusBadRequest, tooMuch)
	}
	readZip(t, w.zipOf(w.ann, folder.ID))
	readZip(t, w.zipOf(w.ann, folder.ID))
}
