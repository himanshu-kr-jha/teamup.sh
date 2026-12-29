package mailimport

// Findings of the review of slice 10f: what an administrator's export leaves
// in the permanent trail, how many may wait, and how it reads to the person
// who asked for it.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// startAdmin asks for an administrator's export as the holder and answers it.
func (w *world) startAdmin(user uuid.UUID, reason string, ids ...uuid.UUID) (Export, int) {
	w.t.Helper()
	rec := w.asPerms(user, accessPerms, http.MethodPost, "/api/mail/exports", adminExportBody(reason, ids...))
	var ex Export
	_ = json.Unmarshal(rec.Body.Bytes(), &ex)
	return ex, rec.Code
}

func TestAdminExportDeletionIsRecorded(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	other := w.addPerson("Otto Otherholder", "member")
	ex, code := w.startAdmin(w.mia, "Investigation 2026-14", w.box(w.asha))
	if code != http.StatusCreated {
		t.Fatalf("start: %d", code)
	}
	w.buildExports()
	if rec := w.asPerms(other, accessPerms, http.MethodDelete, "/api/mail/exports/"+ex.ID.String(), nil); rec.Code != http.StatusNoContent {
		t.Fatalf("another holder deletes it: %d %s", rec.Code, rec.Body)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE org_id = $1 AND resource_type = 'mail_access' AND action = 'mail_access.export_deleted'
		AND resource_id = $2 AND user_id = $3`, w.org.ID, ex.ID, other); n != 1 {
		t.Errorf("who removed the file is written to the trail that cannot be changed: %d", n)
	}
	if _, err := w.pool.Exec(w.ctx(), `DELETE FROM audit_logs WHERE action = 'mail_access.export_deleted'`); err == nil {
		t.Errorf("and it cannot be deleted")
	}
	trail, err := w.svc.ExportTrail(w.ctx(), w.org.ID)
	if err != nil || len(trail) != 1 {
		t.Fatalf("the trail: %v %+v", err, trail)
	}
	if len(trail[0].Deletions) != 1 || trail[0].Deletions[0].ActorName != "Otto Otherholder" {
		t.Errorf("the record shows who removed the file: %+v", trail[0].Deletions)
	}
	// A second delete finds nothing and writes nothing.
	_ = w.asPerms(other, accessPerms, http.MethodDelete, "/api/mail/exports/"+ex.ID.String(), nil)
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE action = 'mail_access.export_deleted'`); n != 1 {
		t.Errorf("one deletion, one row: %d", n)
	}
	// A person's own download is theirs and is not part of the trail.
	own := w.ask(w.asha, nil)
	w.must(http.StatusNoContent, w.asha, false, http.MethodDelete, "/api/mail/exports/"+own.ID.String(), nil, nil)
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE action = 'mail_access.export_deleted'`); n != 1 {
		t.Errorf("an own download leaves nothing in it: %d", n)
	}
}

func TestOneAdminExportAtATimeForEachRequester(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	other := w.addPerson("Otto Otherholder", "member")
	if _, code := w.startAdmin(w.mia, "Investigation 2026-14", w.box(w.asha)); code != http.StatusCreated {
		t.Fatalf("the first: %d", code)
	}
	if _, code := w.startAdmin(w.mia, "Investigation 2026-15", w.box(w.asha)); code != http.StatusConflict {
		t.Errorf("a second while the first waits answers 409: %d", code)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE action = 'mail_access.exported'`); n != 1 {
		t.Errorf("and writes nothing: %d", n)
	}
	if _, code := w.startAdmin(other, "Investigation 2026-16", w.box(w.asha)); code != http.StatusCreated {
		t.Errorf("another holder is not held up by it: %d", code)
	}
	// A person's own download does not count against an administrator's.
	w.ask(w.mia, nil)
	w.buildExports()
	if _, code := w.startAdmin(w.mia, "Investigation 2026-17", w.box(w.asha)); code != http.StatusCreated {
		t.Errorf("once the first is built the next may be asked for: %d", code)
	}
}

func TestExportDirectoryNameIsNeverAPath(t *testing.T) {
	for _, c := range []struct{ address, name string }{
		{"", ".."}, {"", "."}, {"..", ""}, {"", "a\x00b\nc"}, {"", "CON"}, {"", "x."}, {"", ""},
	} {
		dir := exportDirName(c.address, c.name)
		entry := dir + "/Inbox.mbox"
		if dir == "" || dir == "." || dir == ".." || strings.HasPrefix(entry, "../") || strings.ContainsAny(dir, "/\\:\x00\n") {
			t.Errorf("%+v gives %q, which is not one plain directory", c, dir)
		}
		if strings.HasSuffix(dir, ".") || reservedName(dir) {
			t.Errorf("%+v gives %q, which some systems cannot make", c, dir)
		}
	}
}

func TestAdminExportIsWordedAsAnExport(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	w.put(w.ravi, seeded{messageID: "ravi-1@old.test", folders: []string{"inbox"}, at: w.now, raw: exportMessage("ravi-1@old.test", "Ravi's", "Ravi.")})
	ex, _ := w.startAdmin(w.mia, "Investigation 2026-14", w.box(w.asha))
	w.buildExports()
	var title, body string
	if err := w.pool.QueryRow(w.ctx(), `SELECT title, body FROM notifications WHERE user_id = $1 AND type = $2`, w.mia, SentenceNotifyExport).Scan(&title, &body); err != nil {
		t.Fatalf("the requester is told: %v", err)
	}
	if title != "Your export is ready" || !strings.Contains(body, "6 messages") {
		t.Errorf("it says export, not download of mail: %q %q", title, body)
	}
	_ = w.asPerms(w.mia, accessPerms, http.MethodGet, "/api/mail/exports/"+ex.ID.String()+"/download", nil)
	link, _ := w.store.lastLink()
	if want := w.address(w.asha) + "-mail-"; !strings.HasPrefix(link.Filename, want) || !strings.HasSuffix(link.Filename, ".zip") {
		t.Errorf("the file is named by the mailbox, %s...zip: %q", want, link.Filename)
	}
	// Several mailboxes have no one address.
	many, _ := w.startAdmin(w.mia, "Investigation 2026-15", w.box(w.asha), w.box(w.ravi))
	w.buildExports()
	_ = w.asPerms(w.mia, accessPerms, http.MethodGet, "/api/mail/exports/"+many.ID.String()+"/download", nil)
	link, _ = w.store.lastLink()
	if !strings.HasPrefix(link.Filename, "mailboxes-mail-") {
		t.Errorf("several mailboxes are named together: %q", link.Filename)
	}
}

func TestAdminExportKeepsTrashAndStopsWhenAMailboxChanges(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	w.put(w.asha, seeded{messageID: "trash-1@old.test", folders: []string{"trash"}, at: w.now, raw: exportMessage("trash-1@old.test", "In the bin", "Bin.")})
	ex, _ := w.startAdmin(w.mia, "Investigation 2026-14", w.box(w.asha))
	w.buildExports()
	files := w.readyZip(ex.ID)
	if !strings.Contains(string(files[w.address(w.asha)+"/Trash.mbox"]), "In the bin") {
		t.Errorf("Trash is in it, Spam is not: %v", keys2(files))
	}
	// The person becomes an owner after the request, before the build: the
	// owner's mailbox is not to be exported this way, whatever it was when asked.
	ex2, _ := w.startAdmin(w.mia, "Investigation 2026-15", w.box(w.ravi))
	if _, err := w.pool.Exec(w.ctx(), `INSERT INTO user_roles (user_id, role_id) SELECT $1, id FROM roles WHERE is_system AND name = 'owner' LIMIT 1`, w.ravi); err != nil {
		t.Fatal(err)
	}
	w.buildExports()
	if state, key, _ := w.exportRow(ex2.ID); state != "failed" || key != "" {
		t.Errorf("an owner's mailbox is not exported: %s %q", state, key)
	}
	// A mailbox that has left the engine stops the build as well, with the
	// plain sentence, and nothing is left in the bucket.
	ex3, _ := w.startAdmin(w.mia, "Investigation 2026-16", w.box(w.asha))
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mailboxes SET state = 'closed' WHERE id = $1`, w.box(w.asha)); err != nil {
		t.Fatal(err)
	}
	w.buildExports()
	if state, key, _ := w.exportRow(ex3.ID); state != "failed" || key != "" {
		t.Errorf("a removed mailbox is not exported: %s %q", state, key)
	}
}
