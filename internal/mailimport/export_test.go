package mailimport

import (
	"bytes"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// IE-22 and IE-24 for the person's own export (slice 10e): "Download my
// mail". The administrator's export is slice 10f.

func TestOwnExportMboxPerFolder(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	if ex.State != "queued" || ex.Kind != "own" {
		t.Fatalf("a new export is queued and own: %+v", ex)
	}
	w.buildExports()
	files := w.readyZip(ex.ID)
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	want := []string{"Archive.mbox", "Archive/2024.mbox", "Inbox.mbox", "Sent.mbox", "manifest.json"}
	sort.Strings(want)
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("the zip holds one .mbox per folder but Spam, and the manifest: %v", names)
	}
	if got := w.exportRowOf(ex.ID); got.State != "ready" || got.Messages != 6 || got.Size <= 0 || got.ExpiresAt == nil ||
		!got.ExpiresAt.Equal(w.now.Add(7*24*time.Hour)) {
		t.Errorf("a ready export has its size, its 6 messages and expires in 7 days: %+v", got)
	}
	if w.store.chunks < 1 {
		t.Errorf("the zip went into the bucket as a stream")
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.exported' AND resource_id = $2 AND user_id = $3`,
		w.org.ID, ex.ID, w.asha); n != 1 {
		t.Errorf("mail.exported is recorded once: %d", n)
	}
	if n := w.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND type = $2`, w.asha, SentenceNotifyExport); n != 1 {
		t.Errorf("the person is told when it is ready: %d", n)
	}
}

func TestExportBytesUnchanged(t *testing.T) {
	w := newWorld(t)
	list := w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	files := w.readyZip(ex.ID)
	inbox := readMbox(files["Inbox.mbox"])
	if len(inbox) != 2 {
		t.Fatalf("Inbox.mbox holds 2 messages, got %d", len(inbox))
	}
	for _, s := range list {
		if s.folders[0] != "inbox" {
			continue
		}
		e, ok := w.byMessageID(w.asha, s.messageID)
		if !ok {
			t.Fatalf("the engine has %s", s.messageID)
		}
		want := w.engineBytes(w.asha, e.BlobID)
		found := false
		for _, m := range inbox {
			if bytes.Equal(m, want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is in Inbox.mbox byte for byte what /jmap/download gives, with only mboxrd quoting", s.messageID)
		}
	}
	// The separator-like lines of the body are quoted once more in the file.
	if !bytes.Contains(files["Inbox.mbox"], []byte("\r\n>From the desk of nobody")) ||
		!bytes.Contains(files["Inbox.mbox"], []byte("\r\n>>From a quoted line")) ||
		!bytes.Contains(files["Inbox.mbox"], []byte("\r\n>>>From a twice quoted line")) ||
		!bytes.Contains(files["Inbox.mbox"], []byte("\r\nFromage is not a separator")) {
		t.Errorf("lines that begin with any number of > and From get one more >: %q", files["Inbox.mbox"])
	}
	if bytes.Contains(files["Inbox.mbox"], []byte("buy")) || bytes.Contains(joinAll(files), []byte("Buy now")) {
		t.Errorf("the Spam message is not in any file")
	}
}

func joinAll(files map[string][]byte) []byte {
	var out []byte
	for _, b := range files {
		out = append(out, b...)
	}
	return out
}

func TestExportManifest(t *testing.T) {
	w := newWorld(t)
	list := w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	files := w.readyZip(ex.ID)
	var m Manifest
	if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatalf("manifest.json is JSON: %v", err)
	}
	if m.Version != 1 || len(m.Messages) != 6 {
		t.Fatalf("version 1 and one entry per message but Spam's (a message in two folders once): %d entries", len(m.Messages))
	}
	by := map[string]ManifestMessage{}
	for _, e := range m.Messages {
		by[e.MessageID] = e
	}
	for _, s := range list {
		if s.messageID == "spam-1@old.test" {
			if _, ok := by[s.messageID]; ok {
				t.Errorf("Spam is not in the manifest")
			}
			continue
		}
		e, ok := by[s.messageID]
		if !ok {
			t.Errorf("%s is in the manifest", s.messageID)
			continue
		}
		if !e.ReceivedAt.Equal(s.at) {
			t.Errorf("%s receivedAt %v, want %v", s.messageID, e.ReceivedAt, s.at)
		}
		have := map[string]bool{}
		for _, k := range e.Keywords {
			have[k] = true
		}
		for _, k := range s.keywords {
			if !have[k] {
				t.Errorf("%s lacks the keyword %s: %v", s.messageID, k, e.Keywords)
			}
		}
		if have["$hasattachment"] || have["$hasnoattachment"] {
			t.Errorf("%s carries a keyword the engine derives: %v", s.messageID, e.Keywords)
		}
		if len(e.Locations) != len(s.folders) {
			t.Errorf("%s is in %d files, want %d: %+v", s.messageID, len(e.Locations), len(s.folders), e.Locations)
		}
		for _, loc := range e.Locations {
			data, ok := files[loc.File]
			if !ok || loc.Offset < 0 || int(loc.Offset) >= len(data) || !bytes.HasPrefix(data[loc.Offset:], []byte("From ")) {
				t.Errorf("%s: offset %d of %s is the start of its From line", s.messageID, loc.Offset, loc.File)
			}
		}
	}
	both := by["both-1@old.test"]
	folders := []string{}
	for _, loc := range both.Locations {
		folders = append(folders, loc.Folder)
	}
	sort.Strings(folders)
	if strings.Join(folders, ",") != "Archive,Archive/2024" {
		t.Errorf("a message in two folders is one entry naming both: %v", folders)
	}
	if n := bytes.Count(files["Archive.mbox"], []byte("both-1@old.test")) + bytes.Count(files["Archive/2024.mbox"], []byte("both-1@old.test")); n != 2 {
		t.Errorf("it is written in each folder's file: %d", n)
	}
}

func TestExportOnlyForRequester(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	id := ex.ID.String()
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/api/mail/exports/" + id}, {http.MethodGet, "/api/mail/exports/" + id + "/download"},
		{http.MethodDelete, "/api/mail/exports/" + id},
	} {
		for name, user := range map[string]uuid.UUID{"another member": w.ravi, "the mail administrator": w.mia} {
			if rec := w.raw(user, user == w.mia, c.method, c.path, nil); rec.Code != http.StatusNotFound {
				t.Errorf("%s: %s %s answers 404: %d", name, c.method, c.path, rec.Code)
			}
		}
	}
	var list struct {
		Exports []Export `json:"exports"`
	}
	w.must(http.StatusOK, w.ravi, false, http.MethodGet, "/api/mail/exports", nil, &list)
	if len(list.Exports) != 0 {
		t.Errorf("Ravi lists none of Asha's: %+v", list.Exports)
	}
	rec := w.raw(w.asha, false, http.MethodGet, "/api/mail/exports/"+id+"/download", nil)
	if rec.Code != http.StatusFound {
		t.Fatalf("the requester's download answers 302: %d %s", rec.Code, rec.Body)
	}
	link, ok := w.store.lastLink()
	if !ok || link.Expiry != 10*time.Minute || !strings.HasSuffix(link.Filename, ".zip") ||
		rec.Header().Get("Location") != "https://store.test/"+link.Key+"?signed=1" {
		t.Errorf("the link is signed for 10 minutes for a .zip and is where it points: %+v %q", link, rec.Header().Get("Location"))
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.export_downloaded' AND resource_id = $2 AND user_id = $3`,
		w.org.ID, ex.ID, w.asha); n != 1 {
		t.Errorf("each press of Download is recorded: %d", n)
	}
}

func TestExportExpires(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	_, key, size := w.exportRow(ex.ID)
	if _, ok := w.store.object(key); !ok {
		t.Fatal("the object is in the bucket")
	}
	w.now = w.now.Add(7*24*time.Hour - time.Hour)
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := w.exportRow(ex.ID); state != "ready" {
		t.Errorf("it is kept for 7 days: %s", state)
	}
	w.now = w.now.Add(2 * time.Hour)
	// Past its time the link is refused even before the sweep has run.
	if rec := w.raw(w.asha, false, http.MethodGet, "/api/mail/exports/"+ex.ID.String()+"/download", nil); rec.Code != http.StatusNotFound {
		t.Errorf("an expired export has no download: %d", rec.Code)
	}
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	state, gone, kept := w.exportRow(ex.ID)
	if state != "deleted" || gone != "" || kept != size {
		t.Errorf("the sweep deletes the file and keeps the row with its size: %s %q %d", state, gone, kept)
	}
	if _, ok := w.store.object(key); ok {
		t.Errorf("the object is gone from the bucket")
	}
}

func TestExportDeleteNow(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	_, key, _ := w.exportRow(ex.ID)
	w.must(http.StatusNoContent, w.asha, false, http.MethodDelete, "/api/mail/exports/"+ex.ID.String(), nil, nil)
	if state, k, _ := w.exportRow(ex.ID); state != "deleted" || k != "" {
		t.Errorf("Delete removes the file and keeps the row: %s %q", state, k)
	}
	if _, ok := w.store.object(key); ok {
		t.Errorf("the object is gone")
	}
	var list struct {
		Exports []Export `json:"exports"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/exports", nil, &list)
	if len(list.Exports) != 0 {
		t.Errorf("a deleted export leaves the list: %+v", list.Exports)
	}
}

func TestExportChosenFolders(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, []string{"Sent", "Archive/2024"})
	w.buildExports()
	files := w.readyZip(ex.ID)
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "Archive/2024.mbox,Sent.mbox,manifest.json" {
		t.Errorf("only the chosen folders are written: %v", names)
	}
	var m Manifest
	_ = json.Unmarshal(files["manifest.json"], &m)
	if len(m.Messages) != 3 {
		t.Errorf("Sent one, the message in both and Year one: %d", len(m.Messages))
	}
	for _, e := range m.Messages {
		for _, loc := range e.Locations {
			if loc.Folder != "Sent" && loc.Folder != "Archive/2024" {
				t.Errorf("a location outside the chosen folders: %+v", loc)
			}
		}
	}
}

func TestExportRefusesWhatItCannotMake(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	for name, folders := range map[string][]string{"unknown": {"Nowhere"}, "spam": {"Spam"}} {
		if rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/exports", ExportRequest{Folders: folders}); rec.Code != http.StatusBadRequest {
			t.Errorf("%s folder answers 400: %d %s", name, rec.Code, rec.Body)
		}
	}
	w.ask(w.asha, nil)
	if rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/exports", ExportRequest{}); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), SentenceExportBusy) {
		t.Errorf("a second export while one is prepared answers 400 with its sentence: %d %s", rec.Code, rec.Body)
	}
}

func TestExportFailureIsShown(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	w.store.fail = errBucketDown
	ex := w.ask(w.asha, nil)
	w.buildExports()
	var got Export
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/exports/"+ex.ID.String(), nil, &got)
	if got.State != "failed" || got.StateReason != SentenceExportFailed {
		t.Errorf("a failed export says so in words: %+v", got)
	}
	if rec := w.raw(w.asha, false, http.MethodGet, "/api/mail/exports/"+ex.ID.String()+"/download", nil); rec.Code != http.StatusNotFound {
		t.Errorf("a failed export has no download: %d", rec.Code)
	}
	// A failed one does not block asking again.
	w.store.fail = nil
	again := w.ask(w.asha, nil)
	w.buildExports()
	if state, _, _ := w.exportRow(again.ID); state != "ready" {
		t.Errorf("asking again after a failure works: %s", state)
	}
}

func TestExportResumesAfterRestart(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	// A worker took it and died: it is running on a lease nobody renews.
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_exports SET state = 'running', lease_until = $2 WHERE id = $1`,
		ex.ID, w.now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	w.buildExports()
	if state, key, _ := w.exportRow(ex.ID); state != "ready" || key == "" {
		t.Errorf("the next start builds it again: %s %q", state, key)
	}
}

func TestExportKeyIsUnderItsOwnPrefix(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	_, key, _ := w.exportRow(ex.ID)
	if want := "mail-exports/" + w.org.ID.String() + "/" + ex.ID.String() + ".zip"; key != want {
		t.Errorf("the bucket key is %s, got %s", want, key)
	}
}

// IE-24 without slice 10b's file import: the export read back by a reader
// of the manifest gives the same messages, folders, keywords and dates.
func TestExportThenImportRoundTrip(t *testing.T) {
	w := newWorld(t)
	list := w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	files := w.readyZip(ex.ID)
	var m Manifest
	if err := json.Unmarshal(files["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	w.archive2024(w.ravi)
	rf := w.folders(w.ravi)
	for _, e := range m.Messages {
		first := e.Locations[0]
		var raw []byte
		for _, mm := range readMboxMessages(files[first.File]) {
			if mm.Offset == first.Offset {
				raw = mm.Raw
			}
		}
		if raw == nil {
			t.Fatalf("%s: no message at offset %d of %s", e.MessageID, first.Offset, first.File)
		}
		var ids []string
		for _, loc := range e.Locations {
			ids = append(ids, rf[folderKey(loc.Folder)])
		}
		up, err := w.engine.Upload(w.ctx(), w.accountID(w.ravi), bytes.NewReader(raw), "message/rfc822")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.engine.ImportEmailAt(w.ctx(), w.accountID(w.ravi), up.BlobID, ids, e.Keywords, e.ReceivedAt); err != nil {
			t.Fatalf("import %s: %v", e.MessageID, err)
		}
	}
	for _, s := range list {
		if s.messageID == "spam-1@old.test" {
			if _, ok := w.byMessageID(w.ravi, s.messageID); ok {
				t.Errorf("Spam did not travel")
			}
			continue
		}
		a, _ := w.byMessageID(w.asha, s.messageID)
		b, ok := w.byMessageID(w.ravi, s.messageID)
		if !ok {
			t.Errorf("%s arrived in Ravi's mailbox", s.messageID)
			continue
		}
		if !a.ReceivedAt.Equal(b.ReceivedAt) {
			t.Errorf("%s receivedAt %v, want %v", s.messageID, b.ReceivedAt, a.ReceivedAt)
		}
		if got, want := keys(b.Keywords), keys(a.Keywords); got != want {
			t.Errorf("%s keywords %s, want %s", s.messageID, got, want)
		}
		if got, want := w.paths(w.ravi, b.MailboxIDs), w.paths(w.asha, a.MailboxIDs); got != want {
			t.Errorf("%s folders %s, want %s", s.messageID, got, want)
		}
	}
}

// folderKey is the key w.folders gives a folder path.
func folderKey(path string) string {
	switch path {
	case "Inbox":
		return "inbox"
	case "Sent":
		return "sent"
	case "Drafts":
		return "drafts"
	case "Trash":
		return "trash"
	case "Archive":
		return "archive"
	}
	return path
}

func keys(m map[string]bool) string {
	var out []string
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// paths is the keys of the folders a message is in.
func (w *world) paths(user uuid.UUID, in map[string]bool) string {
	byID := map[string]string{}
	for k, id := range w.folders(user) {
		byID[id] = k
	}
	var out []string
	for id, ok := range in {
		if ok {
			out = append(out, byID[id])
		}
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// exportRowOf is an export as the route answers it.
func (w *world) exportRowOf(id uuid.UUID) Export {
	w.t.Helper()
	var ex Export
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/exports/"+id.String(), nil, &ex)
	return ex
}
