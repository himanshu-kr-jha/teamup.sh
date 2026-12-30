package mailimport

// Mail stage 10, slice 10c: a file brought in (IE-17), against the real
// engine and an in-memory stand-in for the staged object. From
// .scratch/mail/spec.md section 10, "Folders and labels", "Untrusted input"
// and "Limits", and .scratch/mail/stage-10-test-contract.md.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// memStaging is where an uploaded file waits, in memory, with a count of the
// bytes the importer read from it.
type memStaging struct {
	mu      sync.Mutex
	uploads map[uuid.UUID]*stagedUpload
	blobs   map[string][]byte
	removed []string
	read    int64
	// failOpen is how many opens fail as storage that does not answer.
	failOpen int
}

type stagedUpload struct {
	org, user uuid.UUID
	name      string
	size      int64
	key       string
	done      bool
}

func newMemStaging() *memStaging {
	return &memStaging{uploads: map[uuid.UUID]*stagedUpload{}, blobs: map[string][]byte{}}
}

// put is a finished upload by user, as the person's browser would leave it.
func (m *memStaging) put(org, user uuid.UUID, name string, data []byte) uuid.UUID {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := uuid.New()
	key := "org-" + org.String() + "/mail_import/" + id.String() + "/" + name
	m.uploads[id] = &stagedUpload{org: org, user: user, name: name, size: int64(len(data)), key: key, done: true}
	m.blobs[key] = data
	return id
}

func (m *memStaging) StartMailImportUpload(_ context.Context, org, user uuid.UUID, name string, size int64) (*files.MultipartUpload, error) {
	if size <= 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "an upload has to declare how large it is")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	id := uuid.New()
	m.uploads[id] = &stagedUpload{org: org, user: user, name: name, size: size, key: "org-" + org.String() + "/mail_import/" + id.String() + "/" + name}
	return &files.MultipartUpload{ID: id, OrgID: org, CreatedBy: user, Category: files.MailImportCategory, Filename: name, TotalBytes: size, PartSize: size, PartCount: 1}, nil
}

func (m *memStaging) find(org, user, id uuid.UUID) (*stagedUpload, error) {
	u := m.uploads[id]
	if u == nil || u.org != org || u.user != user {
		return nil, apperrors.New(apperrors.CodeNotFound, "no upload in progress with that id")
	}
	return u, nil
}

func (m *memStaging) CompleteMailImportUpload(_ context.Context, org, user, id uuid.UUID) (*files.MailImportFile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, err := m.find(org, user, id)
	if err != nil {
		return nil, err
	}
	u.done = true
	if _, ok := m.blobs[u.key]; !ok {
		m.blobs[u.key] = make([]byte, u.size)
	}
	return &files.MailImportFile{ID: id, Key: u.key, Filename: u.name, Size: u.size}, nil
}

func (m *memStaging) ClaimMailImportUpload(_ context.Context, _ files.RowQuerier, org, user, id uuid.UUID) (*files.MailImportFile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, err := m.find(org, user, id)
	if err != nil || !u.done {
		return nil, apperrors.New(apperrors.CodeNotFound, "no finished upload with that id")
	}
	delete(m.uploads, id)
	return &files.MailImportFile{ID: id, Key: u.key, Filename: u.name, Size: u.size}, nil
}

// FinishedMailImportUpload answers a finished upload without taking it.
func (m *memStaging) FinishedMailImportUpload(_ context.Context, org, user, id uuid.UUID) (*files.MailImportFile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, err := m.find(org, user, id)
	if err != nil || !u.done {
		return nil, apperrors.New(apperrors.CodeNotFound, "no finished upload with that id")
	}
	return &files.MailImportFile{ID: id, Key: u.key, Filename: u.name, Size: u.size}, nil
}

func (m *memStaging) OpenMailImportFile(_ context.Context, key string) (files.StoredFile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failOpen > 0 {
		m.failOpen--
		return nil, errors.New("storage down")
	}
	data, ok := m.blobs[key]
	if !ok {
		return nil, files.ErrStoredFileMissing
	}
	return &memFile{m: m, data: data}, nil
}

func (m *memStaging) DeleteStored(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.blobs, key)
	m.removed = append(m.removed, key)
	return nil
}

func (m *memStaging) bytesRead() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.read
}

func (m *memStaging) gone() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.removed...)
}

type memFile struct {
	m    *memStaging
	data []byte
}

func (f *memFile) ReadAt(p []byte, off int64) (int, error) {
	if off >= int64(len(f.data)) {
		return 0, io.EOF
	}
	n := copy(p, f.data[off:])
	f.m.mu.Lock()
	f.m.read += int64(n)
	f.m.mu.Unlock()
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
func (f *memFile) Size() int64  { return int64(len(f.data)) }
func (f *memFile) Close() error { return nil }

// stage hands the importer a file as a finished upload by user.
func (w *world) stage(user uuid.UUID, name string, data []byte) (*memStaging, uuid.UUID) {
	w.t.Helper()
	st := newMemStaging()
	w.svc.SetStaging(st)
	return st, st.put(w.org.ID, user, name, data)
}

// startFile uploads and starts an import of a file into user's own mailbox.
func (w *world) startFile(user uuid.UUID, name string, data []byte, opts Options) (Import, *memStaging) {
	w.t.Helper()
	st, up := w.stage(user, name, data)
	var im Import
	w.must(http.StatusCreated, user, false, http.MethodPost, "/api/mail/imports",
		map[string]any{"mailboxId": w.box(user), "source": SourceFile, "uploadId": up, "options": opts}, &im)
	return im, st
}

// rawOf is a message as the engine keeps it.
func (w *world) rawOf(user uuid.UUID, e mailhost.Email) string {
	w.t.Helper()
	b, err := w.engine.Download(w.ctx(), w.accountID(user), e.BlobID, "m.eml", "message/rfc822")
	if err != nil {
		w.t.Fatal(err)
	}
	defer b.Body.Close()
	raw, err := io.ReadAll(b.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(raw)
}

// zipOf is a .zip with the given entries in order.
func zipOf(t *testing.T, entries ...[2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		fw, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// takeoutMsg is one message of a Takeout mbox: its From line, then
// X-GM-THRID and X-Gmail-Labels first, with LF line ends.
func takeoutMsg(n int, labels, subject string, at time.Time) string {
	return fmt.Sprintf("From %d@xxx %s\nX-GM-THRID: %d\nX-Gmail-Labels: %s\nFrom: Old Friend <friend@elsewhere.test>\nTo: old@old.test\n"+
		"Subject: %s\nDate: %s\nMessage-ID: <takeout-%d@elsewhere.test>\nContent-Type: text/plain\n\nTakeout mail %d.\n\n",
		n, at.UTC().Format("Mon Jan 02 15:04:05 +0000 2006"), 1000+n, labels, subject, at.UTC().Format(time.RFC1123Z), n, n)
}

// plainMsg is one message of a Thunderbird mbox, "From - date", LF ends.
func plainMsg(n int, subject string, at time.Time) string {
	return fmt.Sprintf("From - %s\nFrom: Old Friend <friend@elsewhere.test>\nTo: old@old.test\nSubject: %s\nDate: %s\n"+
		"Message-ID: <plain-%d@elsewhere.test>\nContent-Type: text/plain\n\nPlain mail %d.\n\n",
		at.UTC().Format("Mon Jan 02 15:04:05 2006"), subject, at.UTC().Format(time.RFC1123Z), n, n)
}

func emlMsg(n int, subject string, at time.Time) string {
	return fmt.Sprintf("From: Old Friend <friend@elsewhere.test>\r\nTo: old@old.test\r\nSubject: %s\r\nDate: %s\r\n"+
		"Message-ID: <eml-%d@elsewhere.test>\r\nContent-Type: text/plain\r\n\r\nEml mail %d.\r\n", subject, at.UTC().Format(time.RFC1123Z), n, n)
}

func (w *world) one(user uuid.UUID, subject string) mailhost.Email {
	w.t.Helper()
	got := w.bySubject(user, subject)
	if len(got) != 1 {
		w.t.Fatalf("%q: %d messages in the engine, want 1", subject, len(got))
	}
	return got[0]
}

func (w *world) onlyIn(e mailhost.Email, ids ...string) {
	w.t.Helper()
	if len(e.MailboxIDs) != len(ids) {
		w.t.Errorf("%q is in %v, want %v", e.Subject, e.MailboxIDs, ids)
		return
	}
	for _, id := range ids {
		if id == "" || !e.MailboxIDs[id] {
			w.t.Errorf("%q is in %v, want %v", e.Subject, e.MailboxIDs, ids)
		}
	}
}

func (w *world) keywords(e mailhost.Email, want ...string) {
	w.t.Helper()
	for _, k := range want {
		if !e.Keywords[k] {
			w.t.Errorf("%q lacks %s: %v", e.Subject, k, e.Keywords)
		}
	}
	for _, k := range []string{"$seen", "$flagged", "$draft", "$answered"} {
		if e.Keywords[k] && !contains(want, k) {
			w.t.Errorf("%q has %s it should not: %v", e.Subject, k, e.Keywords)
		}
	}
	if !e.Keywords[mailhost.KeywordImported] {
		w.t.Errorf("%q is not marked %s", e.Subject, mailhost.KeywordImported)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// IE-17 (TestTakeoutZip): the labels as Gmail's IMAP labels; Opened gives
// $seen and Unread clears it; Spam skipped; Trash only when ticked; the
// category dropped; the X-Gmail-Labels and X-GM-THRID headers gone.
func TestTakeoutZip(t *testing.T) {
	w := newWorld(t)
	at := func(n int) time.Time { return time.Date(2019, 3, 4, 5, n, 7, 0, time.UTC) }
	mbox := takeoutMsg(1, "Inbox,Important,Category Promotions,Opened", "T inbox", at(1)) +
		takeoutMsg(2, "Sent,Opened", "T sent", at(2)) +
		takeoutMsg(3, "Inbox,Starred,Unread", "T starred unread", at(3)) +
		takeoutMsg(4, "Work,Work/2024,Opened", "T labelled", at(4)) +
		takeoutMsg(5, "Archived,Opened", "T archived", at(5)) +
		takeoutMsg(6, "Spam,Unread", "T spam", at(6)) +
		takeoutMsg(7, "Trash,Opened", "T trash", at(7)) +
		takeoutMsg(8, "Drafts,Opened", "T draft", at(8))
	archive := zipOf(t,
		[2]string{"Takeout/archive_browser.html", "<html>not mail</html>"},
		[2]string{"Takeout/Mail/All mail Including Spam and Trash.mbox", mbox})
	im, st := w.startFile(w.asha, "takeout-20261229.zip", archive, Options{})
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Found != 6 || got.Written != 6 {
		t.Fatalf("found 6, written 6 (Spam and Trash left out): %+v", got)
	}
	f := w.folders(w.asha)
	work, work24 := f["Imported from Gmail/Work"], f["Imported from Gmail/Work/2024"]
	if work == "" || work24 == "" {
		t.Fatalf("a folder per user label: %v", f)
	}
	w.onlyIn(w.one(w.asha, "T inbox"), f["inbox"])
	w.keywords(w.one(w.asha, "T inbox"), "$seen")
	w.onlyIn(w.one(w.asha, "T sent"), f["sent"])
	w.keywords(w.one(w.asha, "T sent"), "$seen")
	w.onlyIn(w.one(w.asha, "T starred unread"), f["inbox"])
	w.keywords(w.one(w.asha, "T starred unread"), "$flagged")
	w.onlyIn(w.one(w.asha, "T labelled"), f["archive"], work, work24)
	w.keywords(w.one(w.asha, "T labelled"), "$seen")
	w.onlyIn(w.one(w.asha, "T archived"), f["archive"])
	w.onlyIn(w.one(w.asha, "T draft"), f["drafts"])
	w.keywords(w.one(w.asha, "T draft"), "$seen", "$draft")
	for _, gone := range []string{"T spam", "T trash"} {
		if n := len(w.bySubject(w.asha, gone)); n != 0 {
			t.Errorf("%q was brought: %d", gone, n)
		}
	}
	first := w.one(w.asha, "T inbox")
	if !first.ReceivedAt.Equal(at(1)) {
		t.Errorf("received at the From line's date %s, got %s", at(1), first.ReceivedAt)
	}
	raw := w.rawOf(w.asha, first)
	if strings.Contains(raw, "X-Gmail-Labels") || strings.Contains(raw, "X-GM-THRID") {
		t.Errorf("Takeout's headers are taken off before writing:\n%s", raw)
	}
	if len(st.gone()) != 1 {
		t.Errorf("the staged file is deleted when the import is done: %v", st.gone())
	}

	// With "Also bring Trash", the same file into Ravi's mailbox brings it.
	im2, _ := w.startFile(w.ravi, "takeout-20261229.zip", archive, Options{Trash: true})
	w.drain()
	if got := w.row(im2.ID); got.State != StateDone || got.Written != 7 {
		t.Fatalf("with Trash: written 7: %+v", got)
	}
	w.onlyIn(w.one(w.ravi, "T trash"), w.folders(w.ravi)["trash"])
	if n := len(w.bySubject(w.ravi, "T spam")); n != 0 {
		t.Errorf("Spam is never brought: %d", n)
	}
}

// IE-17 (TestPlainMbox): a Thunderbird mbox becomes "Imported files/<file
// name>", every message read, dated by its From line.
func TestPlainMbox(t *testing.T) {
	w := newWorld(t)
	at := func(n int) time.Time { return time.Date(2018, 8, 9, 10, n, 11, 0, time.UTC) }
	mbox := plainMsg(1, "P one", at(1)) + plainMsg(2, "P two", at(2)) + plainMsg(3, "P three", at(3))
	im, _ := w.startFile(w.asha, "Old Thunderbird.mbox", []byte(mbox), Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Found != 3 || got.Written != 3 {
		t.Fatalf("3 written: %+v", got)
	}
	folder := w.folders(w.asha)["Imported files/Old Thunderbird"]
	if folder == "" {
		t.Fatalf("Imported files/Old Thunderbird was made: %v", w.folders(w.asha))
	}
	for n, subject := range []string{"P one", "P two", "P three"} {
		e := w.one(w.asha, subject)
		w.onlyIn(e, folder)
		w.keywords(e, "$seen")
		if !e.ReceivedAt.Equal(at(n + 1)) {
			t.Errorf("%q was received at %s, want %s", subject, e.ReceivedAt, at(n+1))
		}
	}
}

// IE-17 (TestMboxrdUnquoting): ">From " lines lose exactly one ">" and are
// not taken for separators.
func TestMboxrdUnquoting(t *testing.T) {
	w := newWorld(t)
	at := time.Date(2018, 8, 9, 10, 11, 12, 0, time.UTC)
	body := "From - " + at.Format("Mon Jan 02 15:04:05 2006") + "\nFrom: a@b.test\nTo: old@old.test\nSubject: Quoted\nDate: " + at.Format(time.RFC1123Z) +
		"\nMessage-ID: <quoted@elsewhere.test>\n\n>From one\n>>From two\n>>>From three\n\n"
	mbox := body + plainMsg(2, "After quoted", at.Add(time.Hour))
	im, _ := w.startFile(w.asha, "rd.mbox", []byte(mbox), Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 2 {
		t.Fatalf("2 messages, not split at the quoted lines: %+v", got)
	}
	raw := w.rawOf(w.asha, w.one(w.asha, "Quoted"))
	for _, want := range []string{"\r\nFrom one\r\n", "\r\n>From two\r\n", "\r\n>>From three\r\n"} {
		if !strings.Contains(raw, want) {
			t.Errorf("one level of quoting is taken off, missing %q in %q", want, raw)
		}
	}
}

// IE-17 (TestEmlZip): one folder per directory under "Imported files".
func TestEmlZip(t *testing.T) {
	w := newWorld(t)
	at := func(n int) time.Time { return time.Date(2017, 2, 3, 4, n, 5, 0, time.UTC) }
	archive := zipOf(t,
		[2]string{"inbox/one.eml", emlMsg(1, "E one", at(1))},
		[2]string{"inbox/two.eml", emlMsg(2, "E two", at(2))},
		[2]string{"projects/acme/three.eml", emlMsg(3, "E three", at(3))},
		[2]string{"root.eml", emlMsg(4, "E root", at(4))},
		[2]string{"notes/readme.txt", "not mail"},
		[2]string{"__MACOSX/inbox/._one.eml", "resource fork"})
	im, _ := w.startFile(w.asha, "mail.zip", archive, Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Found != 4 || got.Written != 4 {
		t.Fatalf("4 messages: %+v", got)
	}
	f := w.folders(w.asha)
	for subject, folder := range map[string]string{"E one": "Imported files/inbox", "E two": "Imported files/inbox",
		"E three": "Imported files/projects/acme", "E root": "Imported files/mail"} {
		e := w.one(w.asha, subject)
		w.onlyIn(e, f[folder])
		w.keywords(e, "$seen")
	}
	if e := w.one(w.asha, "E three"); !e.ReceivedAt.Equal(at(3)) {
		t.Errorf("an .eml is dated by its Date header: %s", e.ReceivedAt)
	}
}

// ownExport is what slice 10e's export writes, by hand: one .mbox per folder
// and manifest.json, each message once in the manifest with its folders.
func ownExport(t *testing.T) []byte {
	t.Helper()
	at := func(n int) time.Time { return time.Date(2020, 5, 6, 7, n, 9, 0, time.UTC) }
	return ownExportOf(t, []exportMsg{
		{"Inbox.mbox", "own-a@x.test", "O inbox only", at(1), []string{"$seen"}, []string{"Inbox"}},
		{"Inbox.mbox", "own-b@x.test", "O two folders", at(2), []string{"$flagged", "$seen"}, []string{"Inbox", "Archive/2024"}},
		{"Sent.mbox", "own-c@x.test", "O sent", at(3), []string{"$seen", "$answered"}, []string{"Sent"}},
		{"Archive.mbox", "own-d@x.test", "O archived", at(4), nil, []string{"Archive"}},
		{"Archive/2024.mbox", "own-e@x.test", "O only 2024", at(5), []string{"$seen"}, []string{"Archive/2024"}},
	})
}

// exportMsg is one message of a hand-made export.
type exportMsg struct {
	file, id, subject string
	at                time.Time
	keywords, folders []string
}

// ownExportOf is an export of the messages, one .mbox per folder in the
// order they first appear.
func ownExportOf(t *testing.T, list []exportMsg) []byte {
	t.Helper()
	files := map[string]*bytes.Buffer{}
	var order []string
	add := func(f string) {
		if files[f] == nil {
			files[f] = &bytes.Buffer{}
			order = append(order, f)
		}
	}
	for _, m := range list {
		add(m.file)
		for _, f := range m.folders {
			add(f + ".mbox")
		}
	}
	write := func(file string, m exportMsg) int {
		off := files[file].Len()
		fmt.Fprintf(files[file], "From MAILER-DAEMON %s\r\n", m.at.Format("Mon Jan 02 15:04:05 2006"))
		fmt.Fprintf(files[file], "From: a@b.test\r\nTo: asha@x.test\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s>\r\n\r\nBody of %s.\r\n\r\n",
			m.subject, m.at.Format(time.RFC1123Z), m.id, m.subject)
		return off
	}
	type entry struct {
		File      string   `json:"file"`
		Offset    int      `json:"offset"`
		MessageID string   `json:"messageId"`
		Received  string   `json:"receivedAt"`
		Keywords  []string `json:"keywords"`
		Folders   []string `json:"folders"`
	}
	var manifest []entry
	for _, m := range list {
		off := write(m.file, m)
		for _, extra := range m.folders {
			if f := extra + ".mbox"; f != m.file {
				write(f, m)
			}
		}
		manifest = append(manifest, entry{m.file, off, m.id, m.at.Format(time.RFC3339), m.keywords, m.folders})
	}
	mj, err := json.Marshal(map[string]any{"version": 1, "mailbox": "asha@x.test", "exportedAt": "2026-12-29T09:00:00Z", "messages": manifest})
	if err != nil {
		t.Fatal(err)
	}
	var entries [][2]string
	entries = append(entries, [2]string{"manifest.json", string(mj)})
	for _, f := range order {
		entries = append(entries, [2]string{f, files[f].String()})
	}
	return zipOf(t, entries...)
}

// A zip in the shape of TeamUp's own export, made by hand, brings folders,
// keywords and dates back from its manifest, a message in two folders once.
func TestHandMadeExportZip(t *testing.T) {
	w := newWorld(t)
	im, _ := w.startFile(w.asha, "asha-mail-2026-12-29.zip", ownExport(t), Options{})
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Found != 5 || got.Written != 5 || got.Duplicates != 0 {
		t.Fatalf("5 messages, the two-folder one once: %+v", got)
	}
	f := w.folders(w.asha)
	a2024 := f["Archive/2024"]
	if a2024 == "" || f["archive"] == "" {
		t.Fatalf("Archive and its child 2024: %v", f)
	}
	at := func(n int) time.Time { return time.Date(2020, 5, 6, 7, n, 9, 0, time.UTC) }
	cases := []struct {
		subject  string
		folders  []string
		keywords []string
		at       time.Time
	}{
		{"O inbox only", []string{f["inbox"]}, []string{"$seen"}, at(1)},
		{"O two folders", []string{f["inbox"], a2024}, []string{"$flagged", "$seen"}, at(2)},
		{"O sent", []string{f["sent"]}, []string{"$seen", "$answered"}, at(3)},
		{"O archived", []string{f["archive"]}, nil, at(4)},
		{"O only 2024", []string{a2024}, []string{"$seen"}, at(5)},
	}
	for _, c := range cases {
		e := w.one(w.asha, c.subject)
		w.onlyIn(e, c.folders...)
		w.keywords(e, c.keywords...)
		if !e.ReceivedAt.Equal(c.at) {
			t.Errorf("%q was received at %s, want %s", c.subject, e.ReceivedAt, c.at)
		}
	}
}

// IE-17 (TestZipBombRefused): an entry declaring 1 GB in 1 KB stops the
// import with the sentence, after reading next to nothing.
func TestZipBombRefused(t *testing.T) {
	w := newWorld(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fw, err := zw.CreateRaw(&zip.FileHeader{Name: "bomb.mbox", Method: zip.Deflate, CompressedSize64: 1024, UncompressedSize64: 1 << 30})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	im, st := w.startFile(w.asha, "bomb.zip", buf.Bytes(), Options{})
	w.drain()
	got := w.row(im.ID)
	if got.State != StateFailed || got.Sentence != SentenceNotAnArchive {
		t.Fatalf("failed with %q: %+v", SentenceNotAnArchive, got)
	}
	if st.bytesRead() > 64<<10 {
		t.Errorf("read %d bytes of a 1 GB archive's few KB, the directory and no more", st.bytesRead())
	}
	if n := len(w.engineEmails(w.asha)); n != 0 {
		t.Errorf("nothing was written: %d", n)
	}
	if len(st.gone()) != 1 {
		t.Errorf("a failed import's staged file is deleted: %v", st.gone())
	}
}

// A file that is not a mail archive at all, and a zip with no mail in it.
func TestNotAMailArchive(t *testing.T) {
	w := newWorld(t)
	for name, data := range map[string][]byte{
		"notes.txt":  []byte("just some words, no mail here"),
		"empty.mbox": nil,
		"photos.zip": zipOf(t, [2]string{"a.jpg", "jpeg"}, [2]string{"b/c.txt", "text"}),
		"broken.zip": []byte("PK\x03\x04 and then nothing a zip could use"),
	} {
		if len(data) == 0 {
			data = []byte("\n")
		}
		im, _ := w.startFile(w.asha, name, data, Options{})
		w.drain()
		if got := w.row(im.ID); got.State != StateFailed || got.Sentence != SentenceNotAnArchive {
			t.Errorf("%s: failed with %q: %+v", name, SentenceNotAnArchive, got)
		}
	}
}

// IE-17 (TestStagedFileDeleted): the staged object goes when the import is
// done, cancelled or failed, and its row no longer names it.
func TestStagedFileDeleted(t *testing.T) {
	w := newWorld(t)
	at := time.Date(2018, 8, 9, 10, 11, 12, 0, time.UTC)
	mbox := plainMsg(1, "D one", at) + plainMsg(2, "D two", at.Add(time.Hour))
	done, st := w.startFile(w.asha, "done.mbox", []byte(mbox), Options{})
	w.drain()
	if len(st.gone()) != 1 || w.count(`SELECT COUNT(*) FROM mail_imports WHERE id = $1 AND upload_key IS NULL`, done.ID) != 1 {
		t.Errorf("done: the staged object is gone and the row forgets it: %v", st.gone())
	}
	cancelled, st2 := w.startFile(w.ravi, "cancel.mbox", []byte(mbox), Options{})
	w.must(http.StatusOK, w.ravi, false, http.MethodPost, "/api/mail/imports/"+cancelled.ID.String()+"/cancel", nil, nil)
	if len(st2.gone()) != 1 || w.count(`SELECT COUNT(*) FROM mail_imports WHERE id = $1 AND upload_key IS NULL`, cancelled.ID) != 1 {
		t.Errorf("cancelled: the staged object is gone: %v", st2.gone())
	}
}

// A file not finished in 7 days is deleted by the daily sweep, and an import
// still waiting on it fails with words.
func TestStagedFileExpiresAfterSevenDays(t *testing.T) {
	w := newWorld(t)
	at := time.Date(2018, 8, 9, 10, 11, 12, 0, time.UTC)
	im, st := w.startFile(w.asha, "slow.mbox", []byte(plainMsg(1, "S one", at)), Options{})
	w.now = w.now.Add(6 * 24 * time.Hour)
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	if len(st.gone()) != 0 {
		t.Fatalf("kept for 7 days: %v", st.gone())
	}
	w.now = w.now.Add(2 * 24 * time.Hour)
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	got := w.row(im.ID)
	if len(st.gone()) != 1 || got.State != StateFailed || got.Sentence != SentenceFileExpired {
		t.Errorf("deleted after 7 days, the import failed with %q: %v %+v", SentenceFileExpired, st.gone(), got)
	}
}

// A stopped file import carries on at its offset: nothing twice, nothing
// lost.
func TestFileImportResumesAtItsOffset(t *testing.T) {
	w := newWorld(t)
	var mbox strings.Builder
	for n := range 30 {
		mbox.WriteString(plainMsg(n, fmt.Sprintf("R %02d", n), time.Date(2018, 8, 9, 10, n, 0, 0, time.UTC)))
	}
	im, _ := w.startFile(w.asha, "thirty.mbox", []byte(mbox.String()), Options{})
	w.svc.SetAfterEngine(func(_ uuid.UUID, n int) error {
		if n == 10 {
			return errors.New("the server went away")
		}
		return nil
	})
	if _, err := w.svc.RunOnce(w.ctx()); err != nil {
		t.Fatal(err)
	}
	w.svc.SetAfterEngine(nil)
	if got := w.row(im.ID); got.State != StateRunning || got.Written != 9 {
		t.Fatalf("stopped after 9 recorded: %+v", got)
	}
	if w.count(`SELECT COALESCE(MAX(file_offset), 0) FROM mail_import_folders WHERE import_id = $1`, im.ID) == 0 {
		t.Error("the folder's cursor is a file offset")
	}
	w.now = w.now.Add(2 * leaseFor)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 30 || got.Duplicates != 0 {
		t.Errorf("done with written 30: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 30 {
		t.Errorf("the engine has %d messages, want 30", n)
	}
}

// A message over 50,000,000 bytes in a file is listed, not written.
func TestOversizedMessageInMboxIsListed(t *testing.T) {
	w := newWorld(t)
	at := time.Date(2018, 8, 9, 10, 11, 12, 0, time.UTC)
	huge := fmt.Sprintf("From - %s\nFrom: a@b.test\nSubject: The huge one\nDate: %s\nMessage-ID: <huge@x.test>\n\n%s\n",
		at.Format("Mon Jan 02 15:04:05 2006"), at.Format(time.RFC1123Z), strings.Repeat("0123456789abcdef\n", MaxMessageBytes/17+10))
	mbox := plainMsg(1, "Small one", at) + huge + plainMsg(3, "Small three", at.Add(time.Hour))
	im, _ := w.startFile(w.asha, "big.mbox", []byte(mbox), Options{})
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Found != 3 || got.Written != 2 || got.TooLarge != 1 {
		t.Fatalf("2 written, 1 too large: %+v", got)
	}
	var out struct {
		Problems []Problem `json:"problems"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/imports/"+im.ID.String()+"/problems", nil, &out)
	if len(out.Problems) != 1 || out.Problems[0].Reason != ProblemTooLarge || out.Problems[0].Subject != "The huge one" ||
		out.Problems[0].Size <= MaxMessageBytes || out.Problems[0].Folder == "" {
		t.Errorf("the problem row: %+v", out.Problems)
	}
}

// The upload's routes: start, finish, then an import by its id; only the
// person who uploaded can use it, once.
func TestUploadRoutesStageAFile(t *testing.T) {
	w := newWorld(t)
	st := newMemStaging()
	w.svc.SetStaging(st)
	var up struct {
		ID uuid.UUID `json:"id"`
	}
	w.must(http.StatusCreated, w.asha, false, http.MethodPost, "/api/mail/imports/uploads",
		map[string]any{"filename": "old.mbox", "size": 123}, &up)
	if up.ID == uuid.Nil {
		t.Fatal("the upload has an id")
	}
	w.must(http.StatusNotFound, w.ravi, false, http.MethodPost, "/api/mail/imports/uploads/"+up.ID.String()+"/complete", nil, nil)
	var done struct {
		ID       uuid.UUID `json:"id"`
		Filename string    `json:"filename"`
		Size     int64     `json:"size"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/uploads/"+up.ID.String()+"/complete", nil, &done)
	if done.ID != up.ID || done.Filename != "old.mbox" || done.Size != 123 {
		t.Errorf("the finished upload: %+v", done)
	}
	start := map[string]any{"mailboxId": w.box(w.ravi), "source": SourceFile, "uploadId": up.ID}
	w.must(http.StatusNotFound, w.ravi, false, http.MethodPost, "/api/mail/imports", start, nil)
	w.must(http.StatusBadRequest, w.asha, false, http.MethodPost, "/api/mail/imports/uploads",
		map[string]any{"filename": "", "size": 123}, nil)
	w.must(http.StatusBadRequest, w.asha, false, http.MethodPost, "/api/mail/imports/uploads",
		map[string]any{"filename": "x.mbox", "size": 0}, nil)
}

// A file import without a finished upload is refused.
func TestFileImportNeedsAnUpload(t *testing.T) {
	w := newWorld(t)
	w.svc.SetStaging(newMemStaging())
	box := w.box(w.asha)
	w.must(http.StatusBadRequest, w.asha, false, http.MethodPost, "/api/mail/imports",
		map[string]any{"mailboxId": box, "source": SourceFile}, nil)
	w.must(http.StatusNotFound, w.asha, false, http.MethodPost, "/api/mail/imports",
		map[string]any{"mailboxId": box, "source": SourceFile, "uploadId": uuid.New()}, nil)
}

// exportedZip is the person's own export (IE-22) as the bucket holds it.
func (w *world) exportedZip(user uuid.UUID) []byte {
	w.t.Helper()
	ex := w.ask(user, nil)
	w.buildExports()
	state, key, _ := w.exportRow(ex.ID)
	if state != "ready" {
		w.t.Fatalf("the export is ready: %s", state)
	}
	data, ok := w.store.object(key)
	if !ok {
		w.t.Fatalf("the bucket holds %s", key)
	}
	return data
}

// IE-17 (TestOwnExportZip): a zip made by TeamUp's own export (IE-22), read
// back through the file import, writes each message once, marked
// $teamup-imported, leaves Trash out unless ticked and deletes the staged
// file; importing it again with Trash ticked adds only the Trash.
func TestOwnExportZip(t *testing.T) {
	w := newWorld(t)
	list := w.exportFixture()
	w.put(w.asha, seeded{messageID: "trash-1@old.test", folders: []string{"trash"}, keywords: []string{"$seen"},
		at: time.Date(2021, 6, 8, 8, 0, 0, 0, time.UTC), raw: exportMessage("trash-1@old.test", "Thrown away", "Deleted.")})
	data := w.exportedZip(w.asha)
	name := w.address(w.asha) + "-mail-2026-12-29.zip"

	im, st := w.startFile(w.ravi, name, data, Options{})
	w.drain()
	// Seven messages left Asha's mailbox (Spam stays): six come in, Trash
	// waits for the tick.
	got := w.row(im.ID)
	if got.State != StateDone || got.Found != 6 || got.Written != 6 || got.Duplicates != 0 || got.TooLarge+got.Unreadable != 0 {
		t.Fatalf("six written, Trash left out: %+v", got)
	}
	if len(st.gone()) != 1 {
		t.Errorf("the staged file is deleted after Done: %v", st.gone())
	}
	for _, s := range list {
		e, ok := w.byMessageID(w.ravi, s.messageID)
		if s.messageID == "spam-1@old.test" {
			if ok {
				t.Errorf("Spam never travels")
			}
			continue
		}
		if !ok {
			t.Errorf("%s came in", s.messageID)
			continue
		}
		if !e.Keywords[mailhost.KeywordImported] {
			t.Errorf("%s is marked %s", s.messageID, mailhost.KeywordImported)
		}
	}
	if _, ok := w.byMessageID(w.ravi, "trash-1@old.test"); ok {
		t.Errorf("Trash comes only when ticked")
	}

	again, _ := w.startFile(w.ravi, name, data, Options{Trash: true})
	w.drain()
	if got := w.row(again.ID); got.State != StateDone || got.Written != 1 || got.Duplicates != 6 {
		t.Errorf("again with Trash ticked: the Trash written, the rest already there: %+v", got)
	}
	e, ok := w.byMessageID(w.ravi, "trash-1@old.test")
	if !ok || w.paths(w.ravi, e.MailboxIDs) != "trash" {
		t.Errorf("the Trash message is in Trash: %v %v", ok, e.MailboxIDs)
	}
}

// Owner decision of 30 December 2026: an export whose manifest is split
// (manifest.json, manifest-2.json and on) is read whole, every part's
// messages placed by their own entries.
func TestImportReadsEveryManifestPart(t *testing.T) {
	w := newWorld(t)
	w.svc.manifestPart = 700
	list := w.exportFixture()
	data := w.exportedZip(w.asha)
	if n := len(manifestParts(unzip(t, data))); n < 2 {
		t.Fatalf("the export's manifest is in several parts: %d", n)
	}
	im, _ := w.startFile(w.ravi, "split.zip", data, Options{Trash: true})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 6 {
		t.Fatalf("every exported message written: %+v", got)
	}
	w.cameBack(list, w.asha, w.ravi)
}

// A split manifest with a part missing is not one TeamUp wrote: the import
// stops with the sentence rather than guess where the rest go.
func TestImportRefusesAMissingManifestPart(t *testing.T) {
	w := newWorld(t)
	w.svc.manifestPart = 700
	w.exportFixture()
	files := unzip(t, w.exportedZip(w.asha))
	var entries [][2]string
	for _, name := range mapKeys(files) {
		if name != "manifest-2.json" {
			entries = append(entries, [2]string{name, string(files[name])})
		}
	}
	im, _ := w.startFile(w.ravi, "broken.zip", zipOf(t, entries...), Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateFailed || got.Sentence != SentenceNotAnArchive || got.Written != 0 {
		t.Errorf("a missing part stops the import before a message is written: %+v", got)
	}
}

// manifestParts are the names of an export's manifest parts, in order.
func manifestParts(files map[string][]byte) []string {
	var out []string
	if _, ok := files["manifest.json"]; ok {
		out = append(out, "manifest.json")
	}
	for n := 2; ; n++ {
		name := fmt.Sprintf("manifest-%d.json", n)
		if _, ok := files[name]; !ok {
			return out
		}
		out = append(out, name)
	}
}

// A file's dry run answers its estimate, its own size and the room left,
// without taking the upload or queueing anything; Start then takes it.
func TestFileDryRunGivesItsSize(t *testing.T) {
	w := newWorld(t)
	data := []byte(plainMsg(1, "Counted file", time.Date(2019, 3, 4, 5, 6, 7, 0, time.UTC)))
	_, up := w.stage(w.asha, "old.mbox", data)
	body := map[string]any{"mailboxId": w.box(w.asha), "source": SourceFile, "uploadId": up, "dryRun": true}
	var est Import
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports", body, &est)
	if est.ID != uuid.Nil || est.EstimateBytes != int64(len(data)) || est.SourceAddress != "old.mbox" || !est.Mine || est.Source != SourceFile {
		t.Errorf("the dry run answers the file's name and size: %+v", est)
	}
	if n := w.count(`SELECT count(*) FROM mail_imports WHERE mailbox_id = $1`, w.box(w.asha)); n != 0 {
		t.Errorf("a dry run queues nothing: %d imports", n)
	}
	// Somebody else's upload is not theirs to count.
	rec := w.raw(w.ravi, false, http.MethodPost, "/api/mail/imports", map[string]any{"mailboxId": w.box(w.ravi), "source": SourceFile, "uploadId": up, "dryRun": true})
	if rec.Code != http.StatusNotFound {
		t.Errorf("another person's upload answers 404: %d %s", rec.Code, rec.Body)
	}
	delete(body, "dryRun")
	var im Import
	w.must(http.StatusCreated, w.asha, false, http.MethodPost, "/api/mail/imports", body, &im)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 1 {
		t.Errorf("the upload counted is still there to start from: %+v", got)
	}
}

// A file import's progress is measured against the mail inside: once the
// worker has looked in the file, estimate_bytes is what the mail entries
// expand to, not the packed size the queued import showed.
func TestFileImportMeasuresTheMailInside(t *testing.T) {
	w := newWorld(t)
	at := time.Date(2019, 3, 4, 5, 6, 7, 0, time.UTC)
	mbox := plainMsg(1, "Inside one", at) + plainMsg(2, "Inside two", at.Add(time.Hour)) + plainMsg(3, "Inside three", at.Add(2*time.Hour))
	data := zipOf(t, [2]string{"Mail/Old.mbox", mbox}, [2]string{"notes.txt", "not mail"})
	im, _ := w.startFile(w.asha, "old.zip", data, Options{})
	if im.EstimateBytes != int64(len(data)) {
		t.Errorf("queued, the estimate is the file's own size: %d, want %d", im.EstimateBytes, len(data))
	}
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 3 || got.EstimateBytes != int64(len(mbox)) {
		t.Errorf("read, the estimate is the mail inside (%d bytes): %+v", len(mbox), got)
	}
}

// The state sentences mark thousands, and a file, whose count is known only
// as it is read, says how many so far rather than "of" a number that grows.
func TestImportSentences(t *testing.T) {
	cases := []struct {
		im   Import
		want string
	}{
		{Import{State: StateRunning, Source: SourceIMAP, Written: 1204, EstimateCount: 4210}, "Copying, 1,204 of 4,210"},
		{Import{State: StateRunning, Source: SourceIMAP, Written: 12, Found: 30, EstimateCount: 20}, "Copying, 12 of 30"},
		{Import{State: StateRunning, Source: SourceFile}, "Copying"},
		{Import{State: StateRunning, Source: SourceFile, Written: 1, Found: 1}, "Copying, 1 message so far"},
		{Import{State: StateRunning, Source: SourceFile, Written: 103250, Found: 103251}, "Copying, 103,250 messages so far"},
		{Import{State: StateDone, TooLarge: 1000, Unreadable: 2}, "Done, 1,002 messages not copied"},
		{Import{State: StateCancelled, Written: 1000000}, "Cancelled, 1,000,000 messages copied"},
	}
	for _, c := range cases {
		if got := sentenceOf(&c.im); got != c.want {
			t.Errorf("%+v: %q, want %q", c.im, got, c.want)
		}
	}
}
