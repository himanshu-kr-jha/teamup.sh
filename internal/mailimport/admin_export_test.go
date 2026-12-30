package mailimport

// IE-23 (slice 10f): exporting somebody else's mail needs mail.access and a
// reason, is written to the stage 8 trail that cannot be changed, never
// reaches the owner's mailbox, and only the owner may export every mailbox.
// Spec section 10, "Export" and owner decisions 8 and 9.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// adminExportBody is the request an administrator makes.
func adminExportBody(reason string, ids ...uuid.UUID) map[string]any {
	return map[string]any{"kind": "admin", "mailboxIds": ids, "reason": reason}
}

// addPerson makes a person with a mailbox after mailboxes were turned on.
func (w *world) addPerson(name, role string) uuid.UUID {
	w.t.Helper()
	id := w.person(name, role)
	tx, err := w.pool.Begin(w.ctx())
	if err != nil {
		w.t.Fatal(err)
	}
	after, err := w.boxes.ProvisionTx(w.ctx(), tx, w.org.ID, id)
	if err != nil {
		_ = tx.Rollback(w.ctx())
		w.t.Fatalf("make the mailbox of %s: %v", name, err)
	}
	if err := tx.Commit(w.ctx()); err != nil {
		w.t.Fatal(err)
	}
	if after != nil {
		after(w.ctx())
	}
	w.jobs() // the account is made in the engine by the outbox
	return id
}

// rawWith is raw with the permissions given exactly.
func (w *world) rawWith(user uuid.UUID, perms []string, method, path string, body any) *httptest.ResponseRecorder {
	w.t.Helper()
	var buf io.Reader = http.NoBody
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewReader(b)
	}
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", w.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{"member"})
		c.Set("user_permissions", perms)
		c.Next()
	})
	RegisterRoutes(api, w.svc)
	req := httptest.NewRequest(method, path, buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// asPerms asks as user holding exactly perms ("*" for the owner).
func (w *world) asPerms(user uuid.UUID, perms []string, method, path string, body any) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.rawWith(user, perms, method, path, body)
}

var (
	accessPerms = []string{"mail.access"}
	everyPerm   = []string{"*"}
)

func TestAdminExportNeedsMailAccess(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	body := adminExportBody("Legal hold for the 2021 dispute", w.box(w.asha))
	// mail.manage is not enough (owner decision 8), and neither is no power at all.
	for name, perms := range map[string][]string{"mail.manage only": {"mail.manage"}, "no permission": {}} {
		if rec := w.asPerms(w.mia, perms, http.MethodPost, "/api/mail/exports", body); rec.Code != http.StatusForbidden {
			t.Errorf("%s answers 403: %d %s", name, rec.Code, rec.Body)
		}
	}
	if n := w.count(`SELECT count(*) FROM mail_exports WHERE kind <> 'own'`); n != 0 {
		t.Errorf("a refused request queues nothing: %d", n)
	}
	rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("mail.access starts it: %d %s", rec.Code, rec.Body)
	}
	var ex Export
	_ = json.Unmarshal(rec.Body.Bytes(), &ex)
	if ex.Kind != "admin" || ex.State != "queued" || ex.Reason != "Legal hold for the 2021 dispute" {
		t.Errorf("it is queued as an admin export with its reason: %+v", ex)
	}
	// The admin export list and the card's picker are for holders only.
	for _, p := range []string{"/api/mail/exports/mailboxes", "/api/mail/exports/log"} {
		if rec := w.asPerms(w.mia, []string{"mail.manage"}, http.MethodGet, p, nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s needs mail.access: %d", p, rec.Code)
		}
	}
}

func TestAdminExportNeedsReason(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	for _, reason := range []string{"", "short", "   padded    "} {
		rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports", adminExportBody(reason, w.box(w.asha)))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("reason %q answers 400: %d", reason, rec.Code)
		}
	}
	if rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports", adminExportBody("A reason that is long enough")); rec.Code != http.StatusBadRequest {
		t.Errorf("no mailbox chosen answers 400: %d", rec.Code)
	}
	if rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports", adminExportBody("A reason that is long enough", uuid.New())); rec.Code != http.StatusNotFound {
		t.Errorf("a mailbox of nobody answers 404: %d", rec.Code)
	}
	if n := w.count(`SELECT count(*) FROM mail_exports WHERE kind <> 'own'`); n != 0 {
		t.Errorf("none was queued: %d", n)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE resource_type = 'mail_access' AND action = 'mail_access.exported'`); n != 0 {
		t.Errorf("none was recorded: %d", n)
	}
}

func TestAdminExportBuildsPerMailbox(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	w.put(w.ravi, seeded{messageID: "ravi-1@old.test", folders: []string{"inbox"}, keywords: []string{"$seen"},
		at: w.now, raw: exportMessage("ravi-1@old.test", "Ravi's", "Ravi.")})
	rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports",
		adminExportBody("Investigation 2026-14", w.box(w.asha), w.box(w.ravi)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	var ex Export
	_ = json.Unmarshal(rec.Body.Bytes(), &ex)
	w.buildExports()
	files := w.readyZip(ex.ID)
	for _, name := range []string{"Inbox.mbox", "Sent.mbox", "Archive.mbox", "Archive/2024.mbox", "manifest.json"} {
		if _, ok := files[w.address(w.asha)+"/"+name]; !ok {
			t.Errorf("Asha's mail is in its own directory, with %s: %v", name, keys2(files))
		}
	}
	if _, ok := files[w.address(w.ravi)+"/Inbox.mbox"]; !ok {
		t.Errorf("Ravi's is a second directory: %v", keys2(files))
	}
	for name := range files {
		if strings.Contains(name, "Spam") || strings.Contains(name, "Junk") {
			t.Errorf("Spam is left out: %s", name)
		}
	}
	var m Manifest
	if err := json.Unmarshal(files[w.address(w.asha)+"/manifest.json"], &m); err != nil || len(m.Messages) != 6 {
		t.Errorf("each directory has its own manifest of its 6 messages: %v %d", err, len(m.Messages))
	}
	if state, _, size := w.exportRow(ex.ID); state != "ready" || size <= 0 || w.count(`SELECT messages FROM mail_exports WHERE id = $1`, ex.ID) != 7 {
		t.Errorf("the row is ready and counts every message: %s %d", state, size)
	}
	// The requester is told it is ready; the people are not told anything (decision 9).
	if n := w.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND type = $2`, w.mia, SentenceNotifyExport); n != 1 {
		t.Errorf("the requester is notified: %d", n)
	}
	for name, id := range map[string]uuid.UUID{"Asha": w.asha, "Ravi": w.ravi} {
		if n := w.count(`SELECT count(*) FROM notifications WHERE user_id = $1`, id); n != 0 {
			t.Errorf("%s is not told: %d", name, n)
		}
		if n := w.count(`SELECT count(*) FROM audit_logs WHERE user_id = $1 AND action LIKE 'mail.export%'`, id); n != 0 {
			t.Errorf("nothing about it is written under %s as an ordinary audit row: %d", name, n)
		}
	}
}

func keys2(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestAdminExportIsPermanentlyRecorded(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	reason := "Legal hold for the 2021 dispute"
	rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports", adminExportBody(reason, w.box(w.asha)))
	var ex Export
	_ = json.Unmarshal(rec.Body.Bytes(), &ex)
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE org_id = $1 AND resource_type = 'mail_access' AND action = 'mail_access.exported'
		AND resource_id = $2 AND user_id = $3 AND new_value->>'reason' = $4 AND new_value->>'mailboxId' = $5`,
		w.org.ID, ex.ID, w.mia, reason, w.box(w.asha).String()); n != 1 {
		t.Errorf("asking writes mail_access.exported with actor, mailbox and reason, before anything is built: %d", n)
	}
	w.buildExports()
	path := "/api/mail/exports/" + ex.ID.String() + "/download"
	for i := 1; i <= 2; i++ {
		if rec := w.asPerms(w.mia, accessPerms, http.MethodGet, path, nil); rec.Code != http.StatusFound {
			t.Fatalf("download %d: %d %s", i, rec.Code, rec.Body)
		}
		if n := w.count(`SELECT count(*) FROM audit_logs WHERE org_id = $1 AND resource_type = 'mail_access'
			AND action = 'mail_access.export_downloaded' AND resource_id = $2 AND user_id = $3`, w.org.ID, ex.ID, w.mia); n != i {
			t.Errorf("each press of Download is one row: %d of %d", n, i)
		}
	}
	// The stage 8 trigger: these rows cannot be changed or deleted, by anybody.
	for _, q := range []string{
		`UPDATE audit_logs SET new_value = '{}' WHERE resource_type = 'mail_access' AND action = 'mail_access.exported'`,
		`DELETE FROM audit_logs WHERE resource_type = 'mail_access' AND action = 'mail_access.exported'`,
		`UPDATE audit_logs SET action = 'x' WHERE resource_type = 'mail_access' AND action = 'mail_access.export_downloaded'`,
		`DELETE FROM audit_logs WHERE resource_type = 'mail_access' AND action = 'mail_access.export_downloaded'`,
	} {
		if _, err := w.pool.Exec(w.ctx(), q); err == nil {
			t.Errorf("%s was allowed", q)
		}
	}
}

func TestAdminExportDownloadOnlyForRequesterWhoStillHolds(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	other := w.addPerson("Otto Otherholder", "member")
	rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports", adminExportBody("Investigation 2026-14", w.box(w.asha)))
	var ex Export
	_ = json.Unmarshal(rec.Body.Bytes(), &ex)
	w.buildExports()
	path := "/api/mail/exports/" + ex.ID.String()
	if rec := w.asPerms(other, accessPerms, http.MethodGet, path+"/download", nil); rec.Code != http.StatusNotFound {
		t.Errorf("another accessPerms cannot download it: %d", rec.Code)
	}
	if rec := w.asPerms(w.mia, []string{"mail.manage"}, http.MethodGet, path+"/download", nil); rec.Code != http.StatusForbidden {
		t.Errorf("the requester who lost mail.access cannot either: %d", rec.Code)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE action = 'mail_access.export_downloaded'`); n != 0 {
		t.Errorf("a refused download is not a download: %d", n)
	}
	// Any accessPerms may delete the file at once (the row and the trail stay).
	if rec := w.asPerms(other, accessPerms, http.MethodDelete, path, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("another accessPerms may delete an admin export: %d %s", rec.Code, rec.Body)
	}
	if state, key, _ := w.exportRow(ex.ID); state != "deleted" || key != "" {
		t.Errorf("the file is gone and the row stays: %s %q", state, key)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE action = 'mail_access.exported'`); n != 1 {
		t.Errorf("the trail stays: %d", n)
	}
	// A person's own export is never deletable by a accessPerms.
	own := w.ask(w.asha, nil)
	if rec := w.asPerms(other, accessPerms, http.MethodDelete, "/api/mail/exports/"+own.ID.String(), nil); rec.Code != http.StatusNotFound {
		t.Errorf("a accessPerms cannot delete somebody's own download: %d", rec.Code)
	}
}

func TestOwnerMailboxNotExported(t *testing.T) {
	w := newWorld(t)
	boss := w.addPerson("Olive Owner", "owner")
	body := adminExportBody("Investigation 2026-14", w.box(boss))
	for name, c := range map[string]struct {
		user  uuid.UUID
		perms []string
	}{"a accessPerms": {w.mia, accessPerms}, "another owner": {w.addPerson("Omar Owner", "owner"), everyPerm}, "the owner herself": {boss, everyPerm}} {
		rec := w.asPerms(c.user, c.perms, http.MethodPost, "/api/mail/exports", body)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: the owner's mailbox answers 403: %d %s", name, rec.Code, rec.Body)
		} else if name == "a accessPerms" && !strings.Contains(rec.Body.String(), "The owner's mailbox cannot be exported this way.") {
			t.Errorf("with its sentence: %s", rec.Body)
		}
	}
	// One owner's box among several refuses the whole request.
	if rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports",
		adminExportBody("Investigation 2026-14", w.box(w.asha), w.box(boss))); rec.Code != http.StatusForbidden {
		t.Errorf("the request is refused as a whole: %d", rec.Code)
	}
	// Nor one's own mailbox: that is Download my mail.
	if rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports", adminExportBody("Investigation 2026-14", w.box(w.mia))); rec.Code != http.StatusBadRequest {
		t.Errorf("one's own mailbox is Download my mail: %d", rec.Code)
	}
	if n := w.count(`SELECT count(*) FROM mail_exports WHERE kind <> 'own'`); n != 0 {
		t.Errorf("nothing was queued: %d", n)
	}
	// The picker does not list it.
	var list struct {
		Mailboxes []ExportMailbox `json:"mailboxes"`
	}
	rec := w.asPerms(w.mia, accessPerms, http.MethodGet, "/api/mail/exports/mailboxes", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	var sawAsha bool
	for _, m := range list.Mailboxes {
		sawAsha = sawAsha || m.ID == w.box(w.asha)
		if m.ID == w.box(boss) || m.ID == w.box(w.mia) {
			t.Errorf("the owner's and the caller's mailboxes are not offered: %+v", m)
		}
	}
	if !sawAsha {
		t.Errorf("Asha is offered: %+v", list.Mailboxes)
	}
}

func TestExportAllOnlyOwner(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	boss := w.addPerson("Olive Owner", "owner")
	other := w.addPerson("Omar Owner", "owner")
	body := map[string]any{"kind": "all", "reason": "We are leaving TeamUp Mail for another provider"}
	// Holding mail.access is not enough for everything.
	if rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports", body); rec.Code != http.StatusForbidden {
		t.Errorf("a accessPerms who is not the owner answers 403: %d %s", rec.Code, rec.Body)
	}
	// A person with every permission but not the owner role is not the owner.
	if rec := w.asPerms(w.mia, everyPerm, http.MethodPost, "/api/mail/exports", body); rec.Code != http.StatusForbidden {
		t.Errorf("only the owner role, not the power, may: %d %s", rec.Code, rec.Body)
	}
	if rec := w.asPerms(boss, everyPerm, http.MethodPost, "/api/mail/exports", map[string]any{"kind": "all", "reason": "short"}); rec.Code != http.StatusBadRequest {
		t.Errorf("a reason is needed here too: %d", rec.Code)
	}
	rec := w.asPerms(boss, everyPerm, http.MethodPost, "/api/mail/exports", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("the owner may: %d %s", rec.Code, rec.Body)
	}
	var ex Export
	_ = json.Unmarshal(rec.Body.Bytes(), &ex)
	if ex.Kind != "all" {
		t.Errorf("kind all: %+v", ex)
	}
	// One row of the trail for each mailbox: everybody but another owner.
	want := w.count(`SELECT count(*) FROM mailboxes WHERE org_id = $1 AND kind IN ('personal', 'shared') AND state IN ('active', 'leaver')
		AND engine_id IS NOT NULL AND (user_id IS NULL OR user_id = $2 OR NOT EXISTS (SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
			WHERE ur.user_id = mailboxes.user_id AND r.is_system AND r.name = 'owner'))`, w.org.ID, boss)
	if want < 4 {
		t.Fatalf("the fixture has mailboxes for Mia, Asha, Ravi and the owner: %d", want)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE resource_type = 'mail_access' AND action = 'mail_access.exported' AND resource_id = $1`, ex.ID); n != want {
		t.Errorf("each mailbox has its row in the trail: %d of %d", n, want)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE resource_type = 'mail_access' AND action = 'mail_access.exported'
		AND resource_id = $1 AND new_value->>'mailboxId' = $2`, ex.ID, w.box(other).String()); n != 0 {
		t.Errorf("another owner's mailbox is not among them: %d", n)
	}
	w.buildExports()
	files := w.readyZip(ex.ID)
	if _, ok := files[w.address(w.asha)+"/Inbox.mbox"]; !ok {
		t.Errorf("everybody's mail is in it: %v", keys2(files))
	}
	if _, ok := files[w.address(other)+"/manifest.json"]; ok {
		t.Errorf("not another owner's: %v", keys2(files))
	}
	if _, ok := files[w.address(boss)+"/manifest.json"]; !ok {
		t.Errorf("the owner's own mail is hers to take: %v", keys2(files))
	}
}

func TestExportTrailShowsWhoAndWhy(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	reason := "Legal hold for the 2021 dispute"
	rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports", adminExportBody(reason, w.box(w.asha)))
	var ex Export
	_ = json.Unmarshal(rec.Body.Bytes(), &ex)
	w.buildExports()
	w.asPerms(w.mia, accessPerms, http.MethodGet, "/api/mail/exports/"+ex.ID.String()+"/download", nil)
	var got struct {
		Log []ExportTrailEntry `json:"log"`
	}
	rec = w.asPerms(w.addPerson("Otto Otherholder", "member"), accessPerms, http.MethodGet, "/api/mail/exports/log", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("a accessPerms reads the trail: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if len(got.Log) != 1 {
		t.Fatalf("one export in the trail: %+v", got.Log)
	}
	e := got.Log[0]
	if e.ActorName != "Mia Mailadmin" || e.Reason != reason || len(e.People) != 1 || e.People[0] != "Asha Patel" || e.Kind != "admin" || len(e.Downloads) != 1 {
		t.Errorf("who, whose mail, why, and each download: %+v", e)
	}
}

func TestAdminExportDownloadAsLink(t *testing.T) {
	w := newWorld(t)
	w.exportFixture()
	rec := w.asPerms(w.mia, accessPerms, http.MethodPost, "/api/mail/exports", adminExportBody("Investigation 2026-14", w.box(w.asha)))
	var ex Export
	_ = json.Unmarshal(rec.Body.Bytes(), &ex)
	w.buildExports()
	rec = w.asPerms(w.mia, accessPerms, http.MethodGet, "/api/mail/exports/"+ex.ID.String()+"/download?as=link", nil)
	var got struct {
		URL string `json:"url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	link, ok := w.store.lastLink()
	if rec.Code != http.StatusOK || !ok || got.URL != "https://store.test/"+link.Key+"?signed=1" {
		t.Errorf("a screen gets the link as data: %d %s", rec.Code, rec.Body)
	}
	if n := w.count(`SELECT count(*) FROM audit_logs WHERE action = 'mail_access.export_downloaded' AND resource_id = $1`, ex.ID); n != 1 {
		t.Errorf("and it is recorded the same: %d", n)
	}
}
