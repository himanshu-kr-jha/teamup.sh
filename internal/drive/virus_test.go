package drive

// AV-8, AV-11 and AV-12 for Drive (.scratch/mail/spec.md, section 11;
// .scratch/mail/stage-11-test-contract.md): an upload, simple and in parts,
// and Save to Drive from mail carrying EICAR are refused with the sentence,
// with no item, no upload record and no bytes left; while the scanner does
// not answer the completion is refused with words and works once it does;
// copies keep their scan mark. TestDriveUploadWithVirusRefused uses the real
// clamd.

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

const driveInfected = "eicar.png carries a virus (" + virusscantest.Signature + ") and was not added."

func (w *world) blocks() []string {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx(), `SELECT source || '/' || COALESCE(signature, '') FROM virus_blocks WHERE org_id = $1 ORDER BY id`, w.org.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func (w *world) scanOfItem(id uuid.UUID) *string {
	w.t.Helper()
	var scan *string
	if err := w.pool.QueryRow(w.ctx(), `SELECT scan FROM drive_items WHERE id = $1`, id).Scan(&scan); err != nil {
		w.t.Fatalf("the scan of %s: %v", id, err)
	}
	return scan
}

func wantScan(t *testing.T, what string, got *string, want string) {
	t.Helper()
	if got == nil || *got != want {
		t.Errorf("%s: scan %v, want %q", what, got, want)
	}
}

// bigPNG is size bytes that start as the EICAR picture when infected, or as
// a clean picture otherwise.
func bigPNG(size int, infected bool) []byte {
	png := virusscantest.EICARPNG()
	if !infected {
		png = png[:len(png)-len(virusscantest.EICAR())]
	}
	return append(append([]byte{}, png...), bytes.Repeat([]byte{0}, size-len(png))...)
}

// putInParts asks for a large upload of body and puts every part, as the
// browser does, without completing.
func (w *world) putInParts(who, parent uuid.UUID, name string, body []byte) uploadJSON {
	w.t.Helper()
	rec := w.ask(who, parent, name, int64(len(body)))
	expectCode(w.t, rec, http.StatusCreated, "ask for a large upload")
	up := decode[uploadJSON](w.t, rec)
	if up.Multipart == nil {
		w.t.Fatalf("a %d-byte file goes up in parts", len(body))
	}
	signed := w.do(who, http.MethodPost, "/api/files/multipart/"+up.Multipart.ID.String()+"/parts", map[string]any{"partNumbers": []int{}})
	expectCode(w.t, signed, http.StatusOK, "sign the parts")
	parts := decode[struct {
		Parts []struct {
			PartNumber    int    `json:"partNumber"`
			URL           string `json:"url"`
			ContentLength int64  `json:"contentLength"`
		} `json:"parts"`
	}](w.t, signed).Parts
	offset := int64(0)
	for _, p := range parts {
		if code := w.put(p.URL, nil, body[offset:offset+p.ContentLength]); code != http.StatusOK {
			w.t.Fatalf("PUT part %d: %d", p.PartNumber, code)
		}
		offset += p.ContentLength
	}
	return up
}

func TestDriveUploadWithVirusRefused(t *testing.T) {
	w := newWorld(t)
	w.files.SetScanner(virusscantest.Clamd(t), 0)
	root := w.root(w.ann)

	up, key := w.askAndPut(w.ann, root, "eicar.png", virusscantest.EICARPNG())
	rec := w.complete(w.ann, up.UploadID)
	expectCode(t, rec, http.StatusUnprocessableEntity, "complete eicar.png")
	got := decode[mismatchJSON](t, rec)
	if got.Error != driveInfected || got.Code != "INFECTED" || got.Filename != "eicar.png" {
		t.Errorf("the refusal: %s", rec.Body.String())
	}
	if w.exists(up.UploadID) || w.count(`SELECT COUNT(*) FROM drive_uploads WHERE id = $1`, up.UploadID) != 0 {
		t.Error("no item, and the upload record is gone")
	}
	if w.stored(key) {
		t.Error("the bytes are gone from MinIO")
	}
	if b := w.blocks(); len(b) != 1 || b[0] != "drive/"+virusscantest.Signature {
		t.Errorf("one count under drive: %v", b)
	}
	if names := w.names(w.ann, root); len(names) != 0 {
		t.Errorf("the folder lists nothing new: %v", names)
	}
}

func TestDriveMultipartWithVirusRefused(t *testing.T) {
	w := newWorld(t)
	w.files.SetScanner(&virusscantest.Fake{}, 0)
	root := w.root(w.ann)

	up := w.putInParts(w.ann, root, "eicar.png", bigPNG(2<<20, true))
	var key string
	if err := w.pool.QueryRow(w.ctx(), `SELECT object_key FROM drive_uploads WHERE id = $1`, up.UploadID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	rec := w.complete(w.ann, up.UploadID)
	expectCode(t, rec, http.StatusUnprocessableEntity, "complete eicar.png in parts")
	if got := decode[mismatchJSON](t, rec); got.Error != driveInfected || got.Code != "INFECTED" {
		t.Errorf("the refusal: %s", rec.Body.String())
	}
	if w.exists(up.UploadID) || w.count(`SELECT COUNT(*) FROM drive_uploads WHERE id = $1`, up.UploadID) != 0 {
		t.Error("no item, and the upload record is gone")
	}
	if w.count(`SELECT COUNT(*) FROM multipart_uploads WHERE id = $1`, up.Multipart.ID) != 0 {
		t.Error("the multipart record is gone")
	}
	if w.stored(key) {
		t.Error("the bytes are gone from MinIO")
	}
}

// Save to Drive of a mail's attachment carrying EICAR: the bytes the engine
// streams are refused the same way.
func TestSaveToDriveWithVirusRefused(t *testing.T) {
	w := newWorld(t)
	w.files.SetScanner(&virusscantest.Fake{}, 0)
	root := w.root(w.ann)
	zip := virusscantest.EICARZip()

	_, err := w.svc.SaveFromMail(w.ctx(), w.org.ID, w.ann, root, "eicar.zip", "application/zip", int64(len(zip)), bytes.NewReader(zip))
	want := "eicar.zip carries a virus (" + virusscantest.Signature + ") and was not added."
	if err == nil || err.Error() != "INFECTED: "+want {
		t.Fatalf("refused with the sentence: %v", err)
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE org_id = $1 AND kind = 'file'`, w.org.ID); n != 0 {
		t.Errorf("no item: %d", n)
	}
	if left := w.objectsUnder("org-" + w.org.ID.String() + "/drive/"); len(left) != 0 {
		t.Errorf("no bytes left: %v", left)
	}
	if b := w.blocks(); len(b) != 1 || b[0] != "drive/"+virusscantest.Signature {
		t.Errorf("one count under drive: %v", b)
	}

	// A clean attachment is saved, marked clean.
	it, err := w.svc.SaveFromMail(w.ctx(), w.org.ID, w.ann, root, "notes.txt", "text/plain", 5, bytes.NewReader([]byte("notes")))
	if err != nil {
		t.Fatal(err)
	}
	wantScan(t, "a clean attachment saved", w.scanOfItem(it.ID), "clean")
}

// AV-11: the completion, simple and in parts, answers 503 with the sentence
// and keeps the bytes and the upload while the scanner is down, and the
// same completion works once it answers.
func TestDriveCompletionWhileScannerDown(t *testing.T) {
	w := newWorld(t)
	fake := &virusscantest.Fake{}
	w.files.SetScanner(fake, 0)
	root := w.root(w.ann)
	fake.Down(true)

	simple, key := w.askAndPut(w.ann, root, "plan.png", bigPNG(4096, false))
	parts := w.putInParts(w.ann, root, "film.png", bigPNG(2<<20, false))
	for _, up := range []uuid.UUID{simple.UploadID, parts.UploadID} {
		rec := w.complete(w.ann, up)
		expectCode(t, rec, http.StatusServiceUnavailable, "complete while the scanner is down")
		got := decode[mismatchJSON](t, rec)
		if got.Error != "TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes." || got.Code != "SCANNER_UNAVAILABLE" {
			t.Errorf("the refusal: %s", rec.Body.String())
		}
		if w.exists(up) || w.count(`SELECT COUNT(*) FROM drive_uploads WHERE id = $1`, up) != 1 {
			t.Error("no item yet, and the upload is kept")
		}
	}
	if !w.stored(key) {
		t.Error("the bytes stay for a retry")
	}

	fake.Down(false)
	for _, up := range []uuid.UUID{simple.UploadID, parts.UploadID} {
		rec := w.complete(w.ann, up)
		expectCode(t, rec, http.StatusCreated, "complete once the scanner answers")
		item := decode[struct {
			ID   uuid.UUID `json:"id"`
			Scan *string   `json:"scan"`
		}](t, rec)
		wantScan(t, "the item answered", item.Scan, "clean")
		wantScan(t, "the row", w.scanOfItem(item.ID), "clean")
	}
	if len(w.blocks()) != 0 {
		t.Error("nothing is counted")
	}
}

// AV-12: over the scan limit, stored too_large and not scanned.
func TestDriveTooLargeFileMarked(t *testing.T) {
	w := newWorld(t)
	fake := &virusscantest.Fake{}
	w.files.SetScanner(fake, 1000)
	item := w.upload(w.ann, w.root(w.ann), "big.pdf", bytesOf(2048))
	wantScan(t, "a file over the limit", w.scanOfItem(item.ID), "too_large")
	if fake.Streams() != 0 {
		t.Errorf("the scanner was given nothing: %d", fake.Streams())
	}
}

// Copies keep the mark of what they copy and are not scanned again: a Drive
// file sent into chat, and a chat file saved into Drive.
func TestCopiesKeepTheirMark(t *testing.T) {
	w := newConvWorld(t)
	fake := &virusscantest.Fake{}
	w.files.SetScanner(fake, 0)
	file, _ := w.annsFile("pitch.pdf", 2048)
	w.exec(`UPDATE drive_items SET scan = 'too_large' WHERE id = $1`, file.ID)
	ch := w.channel("marketing", w.ann, w.bob)
	expectCode(t, w.sendToChannels(w.ann, file.ID, "pitch", ch), http.StatusCreated, "send into chat")
	var scan *string
	if err := w.pool.QueryRow(w.ctx(), `SELECT scan FROM attachments WHERE ref_id = $1`, ch.String()).Scan(&scan); err != nil {
		t.Fatal(err)
	}
	wantScan(t, "the copy in chat", scan, "too_large")

	sent := w.sendChatFile(w.bob, ch, "notes.pdf", 1024)
	w.exec(`UPDATE attachments SET scan = NULL WHERE id = $1`, sent.id)
	before := fake.Streams()
	rec := w.save(w.bob, "chat", sent.id, w.root(w.bob))
	expectCode(t, rec, http.StatusCreated, "save a chat file into Drive")
	saved := decode[itemJSON](t, rec)
	if got := w.scanOfItem(saved.ID); got != nil {
		t.Errorf("a file from before stage 11 keeps NULL in Drive: %v", *got)
	}
	if fake.Streams() != before {
		t.Errorf("no copy is scanned: %d then %d", before, fake.Streams())
	}
}
