package mailimport

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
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
		t.Errorf("the zip went into the bucket")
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
	if m.Mailbox != w.address(w.asha) {
		t.Errorf("the manifest names the mailbox %s: %q", w.address(w.asha), m.Mailbox)
	}
	if m.ExportedAt.IsZero() || m.ExportedAt.Sub(w.now).Abs() > time.Minute {
		t.Errorf("the manifest says when it was made: %v", m.ExportedAt)
	}
	var raw map[string]any
	_ = json.Unmarshal(files["manifest.json"], &raw)
	first := raw["messages"].([]any)[0].(map[string]any)
	for _, key := range []string{"file", "offset", "messageId", "receivedAt", "keywords", "folders"} {
		if _, ok := first[key]; !ok {
			t.Errorf("every manifest entry has %q as the spec writes it: %v", key, first)
		}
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
		if len(e.Folders) != len(s.folders) {
			t.Errorf("%s names %d folders, want %d: %v", s.messageID, len(e.Folders), len(s.folders), e.Folders)
		}
		data, ok := files[e.File]
		if !ok || e.Offset < 0 || int(e.Offset) >= len(data) || !bytes.HasPrefix(data[e.Offset:], []byte("From ")) ||
			!bytes.Contains(data[e.Offset:min(len(data), int(e.Offset)+600)], []byte(s.messageID)) {
			t.Errorf("%s: offset %d of %s is the start of its own From line", s.messageID, e.Offset, e.File)
		}
	}
	both := append([]string{}, by["both-1@old.test"].Folders...)
	sort.Strings(both)
	if strings.Join(both, ",") != "Archive,Archive/2024" {
		t.Errorf("a message in two folders is one entry naming both: %v", both)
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
	if want := w.address(w.asha) + "-mail-" + w.now.Format("2006-01-02") + ".zip"; link.Filename != want {
		t.Errorf("the file is named after the address and the day: %q, want %q", link.Filename, want)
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
		for _, f := range e.Folders {
			if f != "Sent" && f != "Archive/2024" {
				t.Errorf("a folder outside the chosen folders: %v", e.Folders)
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

// IE-24: Asha's export, imported as a file into Ravi's mailbox, gives the
// same messages in the same folders with the same keywords and dates
// (compared by Message-ID through the engine), and nothing but Spam stays
// behind.
func TestExportThenImportRoundTrip(t *testing.T) {
	w := newWorld(t)
	list := w.exportFixture()
	data := w.exportedZip(w.asha)
	im, _ := w.startFile(w.ravi, w.address(w.asha)+"-mail-2026-12-29.zip", data, Options{Trash: true})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != len(list)-1 {
		t.Fatalf("every message but Spam written: %+v", got)
	}
	if a, b := len(w.engineEmails(w.asha)), len(w.engineEmails(w.ravi)); b != a-1 {
		t.Errorf("Ravi's mailbox holds %d messages, Asha's %d less Spam", b, a)
	}
	w.cameBack(list, w.asha, w.ravi)
}

// cameBack checks every seeded message but Spam is in to's mailbox as it is
// in from's: the same date, keywords and folders, and marked imported.
func (w *world) cameBack(list []seeded, from, to uuid.UUID) {
	w.t.Helper()
	for _, s := range list {
		if s.messageID == "spam-1@old.test" {
			if _, ok := w.byMessageID(to, s.messageID); ok {
				w.t.Errorf("Spam did not travel")
			}
			continue
		}
		a, _ := w.byMessageID(from, s.messageID)
		b, ok := w.byMessageID(to, s.messageID)
		if !ok {
			w.t.Errorf("%s arrived", s.messageID)
			continue
		}
		if !a.ReceivedAt.Equal(b.ReceivedAt) {
			w.t.Errorf("%s receivedAt %v, want %v", s.messageID, b.ReceivedAt, a.ReceivedAt)
		}
		if got, want := keys(withoutImported(b.Keywords)), keys(withoutImported(a.Keywords)); got != want {
			w.t.Errorf("%s keywords %s, want %s", s.messageID, got, want)
		}
		if !b.Keywords[mailhost.KeywordImported] {
			w.t.Errorf("%s is marked %s", s.messageID, mailhost.KeywordImported)
		}
		if got, want := w.paths(to, b.MailboxIDs), w.paths(from, a.MailboxIDs); got != want {
			w.t.Errorf("%s folders %s, want %s", s.messageID, got, want)
		}
	}
}

// Owner decision of 30 December 2026: manifest.json stays within 64 MiB
// (about 400,000 messages), so an export whose manifest would pass the cap
// splits it into manifest.json, manifest-2.json and on, each within the cap,
// each saying which part of how many it is, every message in exactly one.
func TestExportSplitsItsManifest(t *testing.T) {
	w := newWorld(t)
	w.svc.manifestPart = 700
	list := w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	files := w.readyZip(ex.ID)
	parts := manifestParts(files)
	if len(parts) < 3 {
		t.Fatalf("six messages at 700 bytes a part make three parts or more: %v", mapKeys(files))
	}
	seen := map[string]int{}
	for i, name := range parts {
		if len(files[name]) > 700 {
			t.Errorf("%s is %d bytes, over the cap", name, len(files[name]))
		}
		var m Manifest
		if err := json.Unmarshal(files[name], &m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m.Version != 1 || m.Part != i+1 || m.Parts != len(parts) || m.Mailbox != w.address(w.asha) {
			t.Errorf("%s says it is part %d of %d of %s, version %d", name, m.Part, m.Parts, m.Mailbox, m.Version)
		}
		for _, e := range m.Messages {
			seen[e.MessageID]++
		}
	}
	for _, s := range list {
		want := 1
		if s.messageID == "spam-1@old.test" {
			want = 0
		}
		if seen[s.messageID] != want {
			t.Errorf("%s is in %d parts, want %d", s.messageID, seen[s.messageID], want)
		}
	}
	// Under the cap there is one manifest.json, as before, and it names no parts.
	w.svc.manifestPart = 0
	again := w.ask(w.asha, nil)
	w.buildExports()
	one := w.readyZip(again.ID)
	if got := manifestParts(one); len(got) != 1 {
		t.Errorf("a small export has one manifest: %v", got)
	}
	if strings.Contains(string(one["manifest.json"]), `"parts"`) {
		t.Errorf("a whole manifest names no parts")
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

// withoutImported leaves out the keyword every import adds, which an export
// need not bring back.
func withoutImported(m map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k, v := range m {
		if k != mailhost.KeywordImported {
			out[k] = v
		}
	}
	return out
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

// A message deleted, or one that makes the folder shift, while the export
// lists a folder must not make another message vanish from the export.
func TestExportSurvivesChangesWhileListing(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	w.put(w.asha, seeded{messageID: "in-3@old.test", folders: []string{"inbox"}, keywords: []string{"$seen"},
		at: time.Date(2021, 6, 3, 8, 0, 0, 0, time.UTC), raw: exportMessage("in-3@old.test", "Inbox three", "Third.")})
	w.svc.exportIDPage = 1
	deleted := false
	w.svc.afterExportIDPage = func(folder string) {
		if folder != "Inbox" || deleted {
			return
		}
		deleted = true
		if m, ok := w.byMessageID(w.asha, "in-1@old.test"); ok {
			if err := w.engine.DestroyEmails(w.ctx(), w.accountID(w.asha), []string{m.ID}); err != nil {
				t.Errorf("delete a message while it is listed: %v", err)
			}
		}
	}
	ex := w.ask(w.asha, []string{"Inbox"})
	w.buildExports()
	if !deleted {
		t.Fatal("the listing was interrupted")
	}
	var m Manifest
	if err := json.Unmarshal(w.readyZip(ex.ID)["manifest.json"], &m); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, e := range m.Messages {
		got[e.MessageID]++
	}
	if got["in-2@old.test"] != 1 || got["in-3@old.test"] != 1 || got["in-1@old.test"] > 1 || len(m.Messages) < 2 {
		t.Errorf("the messages that stayed are each in the export once: %v", got)
	}
}

// Asking again replaces the last download, so a person never keeps more than
// one file in the bucket.
func TestNewExportReplacesTheOld(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	first := w.ask(w.asha, nil)
	w.buildExports()
	_, oldKey, _ := w.exportRow(first.ID)
	second := w.ask(w.asha, nil)
	if state, key, _ := w.exportRow(first.ID); state != "deleted" || key != "" {
		t.Errorf("the earlier download is deleted when a new one is asked for: %s %q", state, key)
	}
	if _, ok := w.store.object(oldKey); ok {
		t.Errorf("its file left the bucket")
	}
	w.buildExports()
	var list struct {
		Exports []Export `json:"exports"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/exports", nil, &list)
	if len(list.Exports) != 1 || list.Exports[0].ID != second.ID || list.Exports[0].State != "ready" {
		t.Errorf("one download is kept: %+v", list.Exports)
	}
}

// A person who is no longer the owner of an active personal mailbox cannot
// have it built or downloaded, whatever they asked for earlier.
func TestExportNeedsTheMailboxStillTheirs(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	queued := w.ask(w.asha, nil)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mailboxes SET state = 'leaver' WHERE user_id = $1 AND kind = 'personal'`, w.asha); err != nil {
		t.Fatal(err)
	}
	w.buildExports()
	if state, key, _ := w.exportRow(queued.ID); state != "failed" || key != "" {
		t.Errorf("a leaver's mailbox is not built for the person who asked earlier: %s %q", state, key)
	}
	if len(w.store.objects) != 0 {
		t.Errorf("nothing was put in the bucket: %v", w.store.objects)
	}

}

func TestExportDownloadNeedsTheMailboxStillTheirs(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mailboxes SET state = 'leaver' WHERE user_id = $1 AND kind = 'personal'`, w.asha); err != nil {
		t.Fatal(err)
	}
	if rec := w.raw(w.asha, false, http.MethodGet, "/api/mail/exports/"+ex.ID.String()+"/download", nil); rec.Code != http.StatusNotFound {
		t.Errorf("a ready download of a mailbox that is no longer theirs is refused: %d", rec.Code)
	}
}

// A worker that stalled past its lease must not settle, or undo, what the
// worker that took over is doing.
func TestExportStaleWorkerCannotSettle(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	ctx := w.ctx()
	a, err := w.svc.claimExport(ctx)
	if err != nil || a == nil {
		t.Fatalf("the first worker claims it: %v", err)
	}
	if _, err := w.pool.Exec(ctx, `UPDATE mail_exports SET lease_until = $2 WHERE id = $1`, ex.ID, w.now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	b, err := w.svc.claimExport(ctx)
	if err != nil || b == nil {
		t.Fatalf("the second worker takes over the lapsed lease: %v", err)
	}
	key := ExportKeyPrefix + w.org.ID.String() + "/" + ex.ID.String() + ".zip"
	w.store.objects[key] = []byte("written by the second worker")

	if err := w.svc.settleExport(ctx, ctx, a, key, 6, 100, errBucketDown); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := w.exportRow(ex.ID); state != "running" {
		t.Errorf("the first worker's failure does not fail the second's export: %s", state)
	}
	if _, ok := w.store.object(key); !ok {
		t.Errorf("nor does it delete the second worker's file")
	}
	if err := w.svc.settleExport(ctx, ctx, a, key, 6, 100, nil); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := w.exportRow(ex.ID); state != "running" {
		t.Errorf("the first worker's success does not settle the second's export: %s", state)
	}
	if _, ok := w.store.object(key); !ok {
		t.Errorf("and the file stays")
	}
	if err := w.svc.settleExport(ctx, ctx, b, key, 6, 100, nil); err != nil {
		t.Fatal(err)
	}
	if state, _, _ := w.exportRow(ex.ID); state != "ready" {
		t.Errorf("the worker that holds the lease settles it: %s", state)
	}
}

func TestExportDeletedWhileBuilding(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	ctx := w.ctx()
	r, err := w.svc.claimExport(ctx)
	if err != nil || r == nil {
		t.Fatal(err)
	}
	w.must(http.StatusNoContent, w.asha, false, http.MethodDelete, "/api/mail/exports/"+ex.ID.String(), nil, nil)
	messages, size, key, buildErr := w.svc.buildExport(ctx, r)
	if err := w.svc.settleExport(ctx, ctx, r, key, messages, size, buildErr); err != nil {
		t.Fatal(err)
	}
	if state, k, _ := w.exportRow(ex.ID); state != "deleted" || k != "" {
		t.Errorf("a download deleted while it was built stays deleted: %s %q", state, k)
	}
	if _, ok := w.store.object(key); ok {
		t.Errorf("and leaves no file behind")
	}
}

func TestExportBucketFailsMidUpload(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	w.store.failAfter = 100
	ex := w.ask(w.asha, nil)
	done := make(chan struct{})
	go func() {
		w.buildExports()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("a bucket that fails mid-upload leaves the build waiting for ever")
	}
	got := w.exportRowOf(ex.ID)
	if got.State != "failed" || got.StateReason != SentenceExportFailed {
		t.Errorf("it says it failed: %+v", got)
	}
	if len(w.store.objects) != 0 {
		t.Errorf("nothing is left in the bucket: %v", w.store.objects)
	}
}

func TestExportKeepsTrashAndLeavesSpamSubfolders(t *testing.T) {
	w := newWorld(t)
	acct := w.accountID(w.asha)
	f := w.folders(w.asha)
	if _, err := w.engine.MakeFolderUnder(w.ctx(), acct, "Old junk", f["junk"]); err != nil {
		t.Fatal(err)
	}
	deep := ""
	for k := range w.folders(w.asha) {
		if strings.HasSuffix(k, "/Old junk") {
			deep = k
		}
	}
	if deep == "" {
		t.Fatalf("the folder inside Spam exists: %v", w.folders(w.asha))
	}
	at := time.Date(2021, 6, 1, 8, 0, 0, 0, time.UTC)
	w.put(w.asha, seeded{messageID: "trash-1@old.test", folders: []string{"trash"}, at: at, raw: exportMessage("trash-1@old.test", "Deleted", "Gone.")})
	w.put(w.asha, seeded{messageID: "deep-1@old.test", folders: []string{deep}, at: at, raw: exportMessage("deep-1@old.test", "Deep spam", "Spam.")})
	ex := w.ask(w.asha, nil)
	w.buildExports()
	files := w.readyZip(ex.ID)
	if _, ok := files["Trash.mbox"]; !ok {
		t.Errorf("Trash is part of one's own mail: %v", mapKeys(files))
	}
	for name := range files {
		if strings.Contains(strings.ToLower(name), "junk") || strings.Contains(strings.ToLower(name), "spam") {
			t.Errorf("nothing from Spam or inside it travels: %s", name)
		}
	}
	if rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/exports", ExportRequest{Folders: []string{"Spam/Old junk"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("a folder inside Spam cannot be asked for: %d", rec.Code)
	}
}

func mapKeys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestTwoAsksAtOnceMakeOneExport(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = w.svc.StartExport(w.ctx(), w.org.ID, w.asha, ExportRequest{})
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range results {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Errorf("exactly one of two asks at once is taken: %v", results)
	}
	if n := w.count(`SELECT count(*) FROM mail_exports WHERE requested_by = $1 AND state = 'queued'`, w.asha); n != 1 {
		t.Errorf("one export is queued: %d", n)
	}
}

func TestExportOfAnotherOrganizationIsNotFound(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	other := uuid.New()
	if _, err := w.svc.GetExport(w.ctx(), other, w.asha, ex.ID); err == nil {
		t.Errorf("another organization does not see it")
	}
	if _, err := w.svc.ExportLink(w.ctx(), other, w.asha, ex.ID, false); err == nil {
		t.Errorf("another organization gets no link")
	}
	if err := w.svc.DeleteExport(w.ctx(), other, w.asha, ex.ID, false); err == nil {
		t.Errorf("another organization cannot delete it")
	}
	if state, _, _ := w.exportRow(ex.ID); state != "ready" {
		t.Errorf("it is untouched: %s", state)
	}
}

// The sweep clears uploads a killed build left half done, and the steps of
// the sweep do not hold each other up.
func TestSweepClearsIncompleteExportUploads(t *testing.T) {
	w := newWorld(t)
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	if len(w.store.aborted) != 1 || w.store.aborted[0].Prefix != ExportKeyPrefix ||
		!w.store.aborted[0].Before.Equal(w.now.Add(-24*time.Hour)) {
		t.Errorf("uploads of exports older than a day are aborted: %+v", w.store.aborted)
	}
}

func TestSweepStepsDoNotBlockEachOther(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	for _, q := range []string{
		`CREATE OR REPLACE FUNCTION test_sweep_fails() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'sweep step failed'; END $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER test_sweep_fails BEFORE DELETE ON mail_import_problems FOR EACH STATEMENT EXECUTE FUNCTION test_sweep_fails()`,
	} {
		if _, err := w.pool.Exec(w.ctx(), q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = w.pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS test_sweep_fails ON mail_import_problems`)
		_, _ = w.pool.Exec(context.Background(), `DROP FUNCTION IF EXISTS test_sweep_fails()`)
	})
	w.now = w.now.Add(8 * 24 * time.Hour)
	if err := w.svc.Sweep(w.ctx()); err == nil {
		t.Errorf("the failure is still reported")
	}
	if state, _, _ := w.exportRow(ex.ID); state != "deleted" {
		t.Errorf("an expired download is deleted although an earlier step failed: %s", state)
	}
}

// The screen lists what can be chosen: every folder but Spam and what is
// inside it, with how many messages each holds.
func TestExportFolderChoices(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	var got struct {
		Folders []ExportFolderChoice `json:"folders"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/exports/folders", nil, &got)
	count := map[string]int{}
	var paths []string
	for _, f := range got.Folders {
		count[f.Path] = f.Messages
		paths = append(paths, f.Path)
	}
	if !sort.StringsAreSorted(paths) || count["Inbox"] != 2 || count["Archive/2024"] != 2 || count["Sent"] != 1 {
		t.Errorf("each folder with its messages, in order: %v %v", paths, count)
	}
	for _, p := range paths {
		if strings.Contains(strings.ToLower(p), "spam") || strings.Contains(strings.ToLower(p), "junk") {
			t.Errorf("Spam cannot be chosen: %s", p)
		}
	}
	if rec := w.raw(w.ravi, false, http.MethodGet, "/api/mail/exports/folders", nil); rec.Code != http.StatusOK {
		t.Errorf("a person with an empty mailbox gets their own list: %d", rec.Code)
	}
}

// The screen is signed in with a header, which a browser does not carry
// through a redirect to the bucket, so it asks for the link as JSON and opens
// it itself.
func TestExportDownloadAsLink(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	ex := w.ask(w.asha, nil)
	w.buildExports()
	var got struct {
		URL string `json:"url"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/exports/"+ex.ID.String()+"/download?as=link", nil, &got)
	link, ok := w.store.lastLink()
	if !ok || got.URL != "https://store.test/"+link.Key+"?signed=1" || link.Expiry != 10*time.Minute {
		t.Errorf("the link is the signed one: %q %+v", got.URL, link)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE org_id = $1 AND action = 'mail.export_downloaded' AND resource_id = $2`, w.org.ID, ex.ID); n != 1 {
		t.Errorf("it is recorded as a press of Download: %d", n)
	}
	if rec := w.raw(w.ravi, false, http.MethodGet, "/api/mail/exports/"+ex.ID.String()+"/download?as=link", nil); rec.Code != http.StatusNotFound {
		t.Errorf("only for the requester: %d", rec.Code)
	}
}

// A mailbox bigger than anything held in memory goes into the bucket in
// pieces as it is made.
func TestExportStreamsALargeMailbox(t *testing.T) {
	w := newWorld(t)
	rnd := rand.New(rand.NewSource(7))
	var body strings.Builder
	for body.Len() < 600<<10 {
		line := make([]byte, 57)
		rnd.Read(line)
		body.WriteString(base64.StdEncoding.EncodeToString(line))
		body.WriteString("\r\n")
	}
	for n := 1; n <= 2; n++ {
		id := fmt.Sprintf("big-%d@old.test", n)
		w.put(w.asha, seeded{messageID: id, folders: []string{"inbox"}, at: time.Date(2021, 6, n, 8, 0, 0, 0, time.UTC),
			raw: exportMessage(id, "A large one", body.String())})
	}
	ex := w.ask(w.asha, nil)
	w.buildExports()
	if got := w.exportRowOf(ex.ID); got.State != "ready" || got.Messages != 2 {
		t.Fatalf("both large messages are in: %+v", got)
	}
	if w.store.chunks < 4 {
		t.Errorf("the zip reached the bucket in pieces, not as one buffer: %d reads", w.store.chunks)
	}
}
