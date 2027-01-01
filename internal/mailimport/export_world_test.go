package mailimport

// What the export tests need beyond the import world: a stand-in for the
// bucket that records what is put in it and what is signed, mail put into a
// person's account through the engine, and readers for the zip and the
// mbox files an export makes. From .scratch/mail/spec.md section 10, "Export",
// and .scratch/mail/stage-10-test-contract.md, IE-22 to IE-24.

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
)

type signedLink struct {
	Key, Filename string
	Expiry        time.Duration
}

// fakeStore is the bucket: objects by key, the links it signed, and a
// failure to hand out.
type fakeStore struct {
	mu      sync.Mutex
	objects map[string][]byte
	signed  []signedLink
	removed []string
	fail    error
	// chunks is how many reads the largest put took, so a test can see the
	// export streamed in rather than arriving as one buffer.
	chunks int
	// failAfter, when above zero, makes a put fail once it has read that
	// many bytes, as a bucket that goes away in the middle of an upload.
	failAfter int
	// aborted is the incomplete uploads the sweep asked to be cleared.
	aborted []abortedUploads
}

type abortedUploads struct {
	Prefix string
	Before time.Time
}

func newFakeStore() *fakeStore { return &fakeStore{objects: map[string][]byte{}} }

func (s *fakeStore) PutExport(ctx context.Context, key string, body io.Reader) (int64, error) {
	var buf bytes.Buffer
	chunk := make([]byte, 32<<10)
	reads := 0
	for {
		n, err := body.Read(chunk)
		buf.Write(chunk[:n])
		if s.failAfter > 0 && buf.Len() >= s.failAfter {
			return 0, errBucketDown
		}
		if n > 0 {
			reads++
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return 0, s.fail
	}
	s.objects[key] = buf.Bytes()
	if reads > s.chunks {
		s.chunks = reads
	}
	return int64(buf.Len()), nil
}

func (s *fakeStore) PresignExport(ctx context.Context, key, filename string, expiry time.Duration) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signed = append(s.signed, signedLink{Key: key, Filename: filename, Expiry: expiry})
	return "https://store.test/" + key + "?signed=1", nil
}

func (s *fakeStore) DeleteStored(ctx context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)
	s.removed = append(s.removed, key)
	return nil
}

func (s *fakeStore) AbortIncompleteExports(ctx context.Context, prefix string, before time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.aborted = append(s.aborted, abortedUploads{prefix, before})
	return nil
}

func (s *fakeStore) object(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.objects[key]
	return b, ok
}

func (s *fakeStore) lastLink() (signedLink, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.signed) == 0 {
		return signedLink{}, false
	}
	return s.signed[len(s.signed)-1], true
}

// seeded is one message the tests put in Asha's account.
type seeded struct {
	messageID string
	folders   []string // keys of w.folders
	keywords  []string
	at        time.Time
	raw       []byte
}

// exportMessage is a message with an explicit Message-ID and body.
func exportMessage(id, subject, body string) []byte {
	return []byte(fmt.Sprintf("From: Old Friend <friend@elsewhere.test>\r\nTo: asha@example.test\r\nSubject: %s\r\n"+
		"Date: Mon, 07 Jun 2021 08:00:00 +0000\r\nMessage-ID: <%s>\r\nContent-Type: text/plain\r\n\r\n%s\r\n", subject, id, body))
}

// put writes a message into the person's account through the engine, as an
// import does, and answers what it was given.
func (w *world) put(user uuid.UUID, s seeded) {
	w.t.Helper()
	acct := w.accountID(user)
	f := w.folders(user)
	up, err := w.engine.Upload(w.ctx(), acct, bytes.NewReader(s.raw), "message/rfc822")
	if err != nil {
		w.t.Fatalf("upload %s: %v", s.messageID, err)
	}
	var ids []string
	for _, k := range s.folders {
		id := f[k]
		if id == "" {
			w.t.Fatalf("the account has no folder %q: %v", k, f)
		}
		ids = append(ids, id)
	}
	if _, err := w.engine.ImportEmailAt(w.ctx(), acct, up.BlobID, ids, s.keywords, s.at); err != nil {
		w.t.Fatalf("import %s: %v", s.messageID, err)
	}
}

// archive2024 makes Archive (a person's account has none until something
// is archived) and Archive/2024 in the person's account.
func (w *world) archive2024(user uuid.UUID) {
	w.t.Helper()
	acct := w.accountID(user)
	f := w.folders(user)
	if f["archive"] == "" {
		id, err := w.engine.MakeFolder(w.ctx(), acct, "Archive", "archive")
		if err != nil {
			w.t.Fatalf("make Archive: %v", err)
		}
		f["archive"] = id
	}
	if _, err := w.engine.MakeFolderUnder(w.ctx(), acct, "2024", f["archive"]); err != nil {
		w.t.Fatalf("make Archive/2024: %v", err)
	}
}

// exportFixture fills Asha's mailbox: Inbox, Sent, Archive, Archive/2024, a
// message in two folders, a body with lines that look like mbox separators,
// and a Spam message that must never leave.
func (w *world) exportFixture() []seeded {
	w.t.Helper()
	w.archive2024(w.asha)
	day := func(n int) time.Time { return time.Date(2021, 6, n, 8, 0, 0, 0, time.UTC) }
	list := []seeded{
		{messageID: "in-1@old.test", folders: []string{"inbox"}, keywords: []string{"$seen"}, at: day(1),
			raw: exportMessage("in-1@old.test", "Inbox one", "Plain.")},
		{messageID: "in-2@old.test", folders: []string{"inbox"}, keywords: []string{"$flagged"}, at: day(2),
			raw: exportMessage("in-2@old.test", "Inbox two", "From the desk of nobody\r\n>From a quoted line\r\n>>From a twice quoted line\r\nFromage is not a separator")},
		{messageID: "sent-1@old.test", folders: []string{"sent"}, keywords: []string{"$seen"}, at: day(3),
			raw: exportMessage("sent-1@old.test", "Sent one", "Sent.")},
		{messageID: "arch-1@old.test", folders: []string{"archive"}, keywords: []string{"$seen", "$answered"}, at: day(4),
			raw: exportMessage("arch-1@old.test", "Archive one", "Archived.")},
		{messageID: "both-1@old.test", folders: []string{"archive", "Archive/2024"}, keywords: []string{"$flagged", mailhost.KeywordImported}, at: day(5),
			raw: exportMessage("both-1@old.test", "In two folders", "Two places.")},
		{messageID: "y24-1@old.test", folders: []string{"Archive/2024"}, keywords: []string{"$seen"}, at: day(6),
			raw: exportMessage("y24-1@old.test", "Year one", "Twenty twenty four.")},
		{messageID: "spam-1@old.test", folders: []string{"junk"}, at: day(7),
			raw: exportMessage("spam-1@old.test", "Buy now", "Spam.")},
	}
	for _, s := range list {
		w.put(w.asha, s)
	}
	return list
}

// ask requests an export as the person, answers it.
func (w *world) ask(user uuid.UUID, folders []string) Export {
	w.t.Helper()
	var ex Export
	w.must(201, user, false, "POST", "/api/mail/exports", ExportRequest{Folders: folders}, &ex)
	return ex
}

// buildExports runs the export worker until nothing is due.
func (w *world) buildExports() {
	w.t.Helper()
	for range 20 {
		did, err := w.svc.RunExportOnce(w.ctx())
		if err != nil {
			w.t.Fatalf("run the export worker: %v", err)
		}
		if !did {
			return
		}
	}
	w.t.Fatal("the export worker never ran out of work")
}

func (w *world) exportRow(id uuid.UUID) (state, key string, size int64) {
	w.t.Helper()
	var k *string
	var sz *int64
	if err := w.pool.QueryRow(w.ctx(), `SELECT state, object_key, size FROM mail_exports WHERE id = $1`, id).Scan(&state, &k, &sz); err != nil {
		w.t.Fatalf("read the export row: %v", err)
	}
	if k != nil {
		key = *k
	}
	if sz != nil {
		size = *sz
	}
	return
}

// readyZip is the zip of a ready export, as the bucket holds it.
func (w *world) readyZip(id uuid.UUID) map[string][]byte {
	w.t.Helper()
	state, key, _ := w.exportRow(id)
	if state != "ready" {
		w.t.Fatalf("the export is ready: %s", state)
	}
	data, ok := w.store.object(key)
	if !ok {
		w.t.Fatalf("the bucket holds %s", key)
	}
	return unzip(w.t, data)
}

func unzip(t *testing.T, data []byte) map[string][]byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("the export is a zip: %v", err)
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = b
	}
	return out
}

// exportedMessage is one message of an exported mbox: where its From line
// starts and its bytes with the quoting undone.
type exportedMessage struct {
	Offset int64
	Raw    []byte
}

// readMboxMessages splits an mbox into its messages, undoing mboxrd's
// quoting the way a reader does: a line "From " starts a message, a line of
// ">"s then "From " loses one ">", and the blank line after each message
// goes.
func readMboxMessages(data []byte) []exportedMessage {
	var out []exportedMessage
	var cur []byte
	var at int64
	started := false
	pos := int64(0)
	flush := func() {
		if started {
			out = append(out, exportedMessage{Offset: at, Raw: bytes.TrimSuffix(cur, []byte("\n"))})
		}
	}
	rest := data
	for len(rest) > 0 {
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line = rest[:i+1]
		}
		rest = rest[len(line):]
		lineAt := pos
		pos += int64(len(line))
		if bytes.HasPrefix(line, []byte("From ")) {
			flush()
			cur, at, started = nil, lineAt, true
			continue
		}
		if trimmed := bytes.TrimLeft(line, ">"); len(trimmed) < len(line) && bytes.HasPrefix(trimmed, []byte("From ")) {
			line = line[1:]
		}
		cur = append(cur, line...)
	}
	flush()
	return out
}

// readMbox is the messages of an mbox without their offsets.
func readMbox(data []byte) [][]byte {
	var out [][]byte
	for _, m := range readMboxMessages(data) {
		out = append(out, m.Raw)
	}
	return out
}

// engineBytes is the message as /jmap/download gives it.
func (w *world) engineBytes(user uuid.UUID, blobID string) []byte {
	w.t.Helper()
	b, err := w.engine.Download(w.ctx(), w.accountID(user), blobID, "message.eml", "message/rfc822")
	if err != nil {
		w.t.Fatalf("download %s: %v", blobID, err)
	}
	defer func() { _ = b.Body.Close() }()
	raw, err := io.ReadAll(b.Body)
	if err != nil {
		w.t.Fatal(err)
	}
	return raw
}

// byMessageID finds the person's engine message with that Message-ID.
func (w *world) byMessageID(user uuid.UUID, id string) (mailhost.Email, bool) {
	for _, e := range w.engineEmails(user) {
		if len(e.MessageID) > 0 && strings.Trim(e.MessageID[0], "<>") == id {
			return e, true
		}
	}
	return mailhost.Email{}, false
}

var errBucketDown = errors.New("the bucket is down")
