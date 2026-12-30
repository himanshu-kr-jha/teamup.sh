package mailimport

// Mail stage 10, slice 10c: the limits a file is read within, and whose
// mailbox it goes into. From .scratch/mail/spec.md section 10, "Sources",
// "Untrusted input" and "Limits", and the review of slice 10c.

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/files"
)

// rawZip is a zip whose entries declare the sizes given, whatever their
// bytes are: each entry is {name, declared uncompressed size, the bytes to
// deflate}.
type rawEntry struct {
	name     string
	declared uint64
	data     []byte
}

func rawZip(t *testing.T, entries ...rawEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		var packed bytes.Buffer
		fw, err := flate.NewWriter(&packed, flate.BestCompression)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(e.data); err != nil {
			t.Fatal(err)
		}
		if err := fw.Close(); err != nil {
			t.Fatal(err)
		}
		w, err := zw.CreateRaw(&zip.FileHeader{Name: e.name, Method: zip.Deflate,
			CompressedSize64: uint64(packed.Len()), UncompressedSize64: e.declared})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(packed.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (w *world) refused(im Import) {
	w.t.Helper()
	got := w.row(im.ID)
	if got.State != StateFailed || got.Sentence != SentenceNotAnArchive {
		w.t.Fatalf("failed with %q: %+v", SentenceNotAnArchive, got)
	}
}

// The spec's Sources table: a file is "the person, for their own mailbox".
// mail.manage starts other sources for others, never a file.
func TestFileImportOnlyIntoOwnMailbox(t *testing.T) {
	w := newWorld(t)
	_, up := w.stage(w.mia, "planted.mbox", []byte(plainMsg(1, "Planted", time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC))))
	rec := w.raw(w.mia, true, http.MethodPost, "/api/mail/imports",
		map[string]any{"mailboxId": w.box(w.asha), "source": SourceFile, "uploadId": up})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("a file into another person's mailbox answers 403, got %d %s", rec.Code, rec.Body)
	}
	if n := w.count(`SELECT count(*) FROM mail_imports`); n != 0 {
		t.Errorf("no import is made: %d", n)
	}
	w.drain()
	if n := len(w.bySubject(w.asha, "Planted")); n != 0 {
		t.Errorf("nothing lands in Asha's mailbox: %d", n)
	}
}

// Owner decision 4 for TeamUp's own export: Trash only when ticked, Spam
// never, whatever the manifest says.
func TestOwnExportTrashOnlyWhenTicked(t *testing.T) {
	at := func(n int) time.Time { return time.Date(2021, 2, 3, 4, n, 6, 0, time.UTC) }
	list := []exportMsg{
		{"Inbox.mbox", "t-a@x.test", "T inbox", at(1), []string{"$seen"}, []string{"Inbox"}},
		{"Inbox.mbox", "t-b@x.test", "T inbox and trash", at(2), []string{"$seen"}, []string{"Inbox", "Trash"}},
		{"Trash.mbox", "t-c@x.test", "T trash only", at(3), []string{"$seen"}, []string{"Trash"}},
		{"Spam.mbox", "t-d@x.test", "T spam", at(4), nil, []string{"Spam"}},
		{"Junk.mbox", "t-e@x.test", "T junk", at(5), nil, []string{"Junk"}},
	}
	for _, trash := range []bool{false, true} {
		t.Run(fmt.Sprintf("trash=%v", trash), func(t *testing.T) {
			w := newWorld(t)
			im, _ := w.startFile(w.asha, "export.zip", ownExportOf(t, list), Options{Trash: trash})
			w.drain()
			if got := w.row(im.ID); got.State != StateDone {
				t.Fatalf("done: %+v", got)
			}
			f := w.folders(w.asha)
			for _, s := range []string{"T spam", "T junk"} {
				if n := len(w.bySubject(w.asha, s)); n != 0 {
					t.Errorf("%q is never brought: %d", s, n)
				}
			}
			w.onlyIn(w.one(w.asha, "T inbox"), f["inbox"])
			if !trash {
				w.onlyIn(w.one(w.asha, "T inbox and trash"), f["inbox"])
				if n := len(w.bySubject(w.asha, "T trash only")); n != 0 {
					t.Errorf("a message only in Trash is left out: %d", n)
				}
				return
			}
			w.onlyIn(w.one(w.asha, "T inbox and trash"), f["inbox"], f["trash"])
			w.onlyIn(w.one(w.asha, "T trash only"), f["trash"])
		})
	}
}

// A plain zip's Junk and Spam are never brought, and its Trash only when
// ticked.
func TestPlainZipLeavesSpamAndTrashOut(t *testing.T) {
	at := time.Date(2016, 6, 7, 8, 9, 10, 0, time.UTC)
	archive := zipOf(t,
		[2]string{"Inbox.mbox", plainMsg(1, "P inbox", at)},
		[2]string{"Junk.mbox", plainMsg(2, "P junk", at)},
		[2]string{"Spam/one.eml", emlMsg(3, "P spam", at)},
		[2]string{"Trash.mbox", plainMsg(4, "P trash", at)},
		[2]string{"Deleted Items/two.eml", emlMsg(5, "P deleted", at)})
	w := newWorld(t)
	im, _ := w.startFile(w.asha, "thunderbird.zip", archive, Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 1 {
		t.Fatalf("only the inbox: %+v", got)
	}
	w.one(w.asha, "P inbox")
	w2 := newWorld(t)
	im, _ = w2.startFile(w2.asha, "thunderbird.zip", archive, Options{Trash: true})
	w2.drain()
	if got := w2.row(im.ID); got.State != StateDone || got.Written != 3 {
		t.Fatalf("the inbox and both trashes, never spam: %+v", got)
	}
}

// A manifest past its limit, or expanding more than 100 to 1, is refused
// before it is decoded.
func TestManifestOverItsLimitRefused(t *testing.T) {
	mbox := plainMsg(1, "M one", time.Date(2019, 1, 2, 3, 4, 5, 0, time.UTC))
	for name, entry := range map[string]rawEntry{
		"too large": {"manifest.json", manifestMaxBytes + 1, []byte(`{"version":1,"messages":[]}`)},
		"ratio":     {"manifest.json", 8 << 20, make([]byte, 8<<20)},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			archive := rawZip(t, entry, rawEntry{"Inbox.mbox", uint64(len(mbox)), []byte(mbox)})
			im, st := w.startFile(w.asha, "export.zip", archive, Options{})
			w.drain()
			w.refused(im)
			if st.bytesRead() > int64(len(archive))+(64<<10) {
				t.Errorf("read %d bytes", st.bytesRead())
			}
		})
	}
}

// A manifest's message lists no more folders than the cap; the rest are
// left out, not made.
func TestManifestFoldersPerMessageCapped(t *testing.T) {
	at := time.Date(2022, 3, 4, 5, 6, 7, 0, time.UTC)
	var folders []string
	for i := range maxManifestFolders + 5 {
		folders = append(folders, fmt.Sprintf("F%03d", i))
	}
	w := newWorld(t)
	archive := ownExportOf(t, []exportMsg{{"Inbox.mbox", "cap@x.test", "C many", at, nil, append([]string{"Inbox"}, folders...)}})
	im, _ := w.startFile(w.asha, "export.zip", archive, Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone {
		t.Fatalf("done: %+v", got)
	}
	if n := len(w.one(w.asha, "C many").MailboxIDs); n != maxManifestFolders {
		t.Errorf("in %d folders, want the cap %d", n, maxManifestFolders)
	}
}

// Many entries each under the 1 MiB floor, together expanding far more than
// 100 to 1, are a zip bomb too.
func TestManySmallEntriesBombRefused(t *testing.T) {
	var entries []rawEntry
	for i := range 40 {
		entries = append(entries, rawEntry{fmt.Sprintf("d%02d/m.eml", i), 1 << 20, make([]byte, 1<<20)})
	}
	w := newWorld(t)
	im, st := w.startFile(w.asha, "small-bombs.zip", rawZip(t, entries...), Options{})
	w.drain()
	w.refused(im)
	if n := len(w.engineEmails(w.asha)); n != 0 {
		t.Errorf("nothing was written: %d", n)
	}
	if st.bytesRead() > 256<<10 {
		t.Errorf("read %d bytes: the directory and no more", st.bytesRead())
	}
}

// An entry that holds more than it declared stops at its declared size.
func TestEntryLargerThanDeclaredRefused(t *testing.T) {
	at := time.Date(2015, 5, 6, 7, 8, 9, 0, time.UTC)
	body := plainMsg(1, "L one", at) + strings.Repeat("x", 200<<10) + "\n"
	w := newWorld(t)
	im, _ := w.startFile(w.asha, "liar.zip", rawZip(t, rawEntry{"Inbox.mbox", 600, []byte(body)}), Options{})
	w.drain()
	w.refused(im)
	if n := len(w.engineEmails(w.asha)); n != 0 {
		t.Errorf("nothing was written: %d", n)
	}
	w2 := newWorld(t)
	im, _ = w2.startFile(w2.asha, "liar-eml.zip", rawZip(t, rawEntry{"in/one.eml", 100, []byte(emlMsg(1, "L eml", at) + strings.Repeat("y", 64<<10))}), Options{})
	w2.drain()
	w2.refused(im)
}

// The end of a zip's directory is read before the directory: one too large
// or with too many entries is refused without parsing it.
func TestZipDirectoryCheckedFirst(t *testing.T) {
	good := zipOf(t, [2]string{"a.eml", "Subject: a\r\n\r\nx\r\n"})
	if err := checkZipDirectory(&memFile{m: newMemStaging(), data: good}); err != nil {
		t.Fatalf("a plain zip passes: %v", err)
	}
	end := bytes.LastIndex(good, []byte("PK\x05\x06"))
	if end < 0 {
		t.Fatal("no end of directory")
	}
	big := bytes.Clone(good)
	binary.LittleEndian.PutUint32(big[end+12:], uint32(maxZipDirectory+1))
	if err := checkZipDirectory(&memFile{m: newMemStaging(), data: big}); err == nil {
		t.Error("a directory over the limit is refused")
	}
	many := bytes.Clone(good)
	binary.LittleEndian.PutUint16(many[end+8:], 0xFFFF)
	binary.LittleEndian.PutUint16(many[end+10:], 0xFFFF)
	// 0xFFFF entries means zip64; without its records that is not a zip.
	if err := checkZipDirectory(&memFile{m: newMemStaging(), data: many}); err == nil {
		t.Error("a zip64 count without its record is refused")
	}
}

// Storage failing again and again ends the import, but keeps the file for
// Resume until the 7-day sweep, and says what failed in its own words.
func TestStorageFailuresKeepTheFile(t *testing.T) {
	w := newWorld(t)
	at := time.Date(2018, 8, 9, 10, 11, 12, 0, time.UTC)
	im, st := w.startFile(w.asha, "flaky.mbox", []byte(plainMsg(1, "F one", at)), Options{})
	st.failOpen = 1000
	w.drain()
	got := w.row(im.ID)
	if got.State != StatePaused || strings.Contains(got.Sentence, "old mail server") || !strings.Contains(got.Sentence, "file") {
		t.Fatalf("paused, in words about the file: %+v", got)
	}
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_imports SET failures = $2, resume_at = $3 WHERE id = $1`, im.ID, maxFailures-1, w.now); err != nil {
		t.Fatal(err)
	}
	w.drain()
	got = w.row(im.ID)
	if got.State != StateFailed || strings.Contains(got.Sentence, "old mail server") || strings.Contains(got.Sentence, "storage down") {
		t.Fatalf("failed, in words about the file and without the error text: %+v", got)
	}
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	if len(st.gone()) != 0 {
		t.Fatalf("the file is kept for Resume: %v", st.gone())
	}
	st.failOpen = 0
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/resume", map[string]any{}, nil)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 1 {
		t.Fatalf("Resume finishes it: %+v", got)
	}
	if len(st.gone()) != 1 {
		t.Errorf("and the file goes once it is done: %v", st.gone())
	}
}

// A failed file import whose file was kept goes with the 7-day sweep.
func TestFailedImportsFileGoesAfterSevenDays(t *testing.T) {
	w := newWorld(t)
	at := time.Date(2018, 8, 9, 10, 11, 12, 0, time.UTC)
	im, st := w.startFile(w.asha, "flaky.mbox", []byte(plainMsg(1, "F one", at)), Options{})
	st.failOpen = 1000
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_imports SET failures = $2 WHERE id = $1`, im.ID, maxFailures-1); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if got := w.row(im.ID); got.State != StateFailed {
		t.Fatalf("failed: %+v", got)
	}
	w.now = w.now.Add(StagedKept + time.Hour)
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	if len(st.gone()) != 1 {
		t.Errorf("gone after 7 days: %v", st.gone())
	}
}

// A file over the message limit stops in its own words.
func TestTooManyMessagesInAFile(t *testing.T) {
	old := maxFileMessages
	maxFileMessages = 2
	t.Cleanup(func() { maxFileMessages = old })
	at := func(n int) time.Time { return time.Date(2014, 4, 5, 6, n, 8, 0, time.UTC) }
	w := newWorld(t)
	im, _ := w.startFile(w.asha, "big.mbox", []byte(plainMsg(1, "N one", at(1))+plainMsg(2, "N two", at(2))+plainMsg(3, "N three", at(3))), Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateFailed || got.Sentence != SentenceTooManyMessages {
		t.Fatalf("failed with %q: %+v", SentenceTooManyMessages, got)
	}
}

// Folder names from a zip's directories lose what is not a name: control
// characters, "." and "..".
func TestUnsafeFolderNamesAreCleaned(t *testing.T) {
	at := time.Date(2013, 3, 4, 5, 6, 7, 0, time.UTC)
	archive := zipOf(t,
		[2]string{"../evil/one.eml", emlMsg(1, "U one", at)},
		[2]string{"bad\x01name/./two.eml", emlMsg(2, "U two", at)})
	w := newWorld(t)
	im, _ := w.startFile(w.asha, "odd.zip", archive, Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 2 {
		t.Fatalf("both: %+v", got)
	}
	f := w.folders(w.asha)
	w.onlyIn(w.one(w.asha, "U one"), f["Imported files/evil"])
	w.onlyIn(w.one(w.asha, "U two"), f["Imported files/badname"])
}

// A zip with more folders than the cap is refused before a message is read.
func TestTooManyFoldersRefused(t *testing.T) {
	old := maxFileFolders
	maxFileFolders = 2
	t.Cleanup(func() { maxFileFolders = old })
	at := time.Date(2013, 3, 4, 5, 6, 7, 0, time.UTC)
	archive := zipOf(t,
		[2]string{"a/one.eml", emlMsg(1, "V one", at)},
		[2]string{"b/two.eml", emlMsg(2, "V two", at)},
		[2]string{"c/three.eml", emlMsg(3, "V three", at)})
	w := newWorld(t)
	im, _ := w.startFile(w.asha, "folders.zip", archive, Options{})
	w.drain()
	w.refused(im)
	if n := len(w.engineEmails(w.asha)); n != 0 {
		t.Errorf("nothing was written: %d", n)
	}
}

// An mbox named x.mbox and a directory named x.mbox keep their own cursors.
func TestMboxAndDirectoryOfOneNameKeepTheirOwnCursors(t *testing.T) {
	at := func(n int) time.Time { return time.Date(2012, 2, 3, 4, n, 6, 0, time.UTC) }
	archive := zipOf(t,
		[2]string{"x.mbox", plainMsg(1, "X mbox", at(1))},
		[2]string{"x.mbox/one.eml", emlMsg(2, "X eml", at(2))})
	w := newWorld(t)
	im, _ := w.startFile(w.asha, "same.zip", archive, Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 2 {
		t.Fatalf("both: %+v", got)
	}
	if n := w.count(`SELECT count(*) FROM mail_import_folders WHERE import_id = $1`, im.ID); n != 2 {
		t.Errorf("two cursors: %d", n)
	}
}

var _ files.StoredFile = (*memFile)(nil)
