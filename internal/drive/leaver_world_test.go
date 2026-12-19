package drive

// What the Drive stage 7 tests add to the stage 5 world: Drive and the
// quota service wired into internal/org's deactivation, as cmd/teamup wires
// them, so DELETE /api/users/:id hands a leaver's Drive files over, and
// GET /api/users/:id/handover says what it would hand over.
//
// Written before the build, from .scratch/drive/spec.md section 7; the names
// the spec does not fix are in .scratch/drive/stage-7-test-contract.md.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/org"
	"github.com/teamup/teamup/internal/testsupport"
)

// Drive is what internal/org asks to hand a leaver's files over.
var _ org.LeaverFiles = (*Service)(nil)

// leaverWorld is the stage 5 world with Drive and the storage usage wired
// into deactivation.
type leaverWorld struct {
	*teamWorld
}

func newLeaverWorld(t *testing.T) *leaverWorld {
	t.Helper()
	w := newTeamWorld(t)
	w.orgs.SetLeaverFiles(w.svc)
	w.orgs.SetStorageUsage(w.quota)
	return &leaverWorld{teamWorld: w}
}

// ── The routes ───────────────────────────────────────────────────────────

type receiverJSON struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	UsedBytes  int64     `json:"usedBytes"`
	QuotaBytes *int64    `json:"quotaBytes"`
}

type userHandoverJSON struct {
	DefaultReceiverID uuid.UUID      `json:"defaultReceiverId"`
	FileCount         int            `json:"fileCount"`
	Bytes             int64          `json:"bytes"`
	Receivers         []receiverJSON `json:"receivers"`
}

func (w *leaverWorld) userHandover(who, user uuid.UUID) userHandoverJSON {
	w.t.Helper()
	rec := w.call(who, http.MethodGet, "/api/users/"+user.String()+"/handover", nil)
	expectCode(w.t, rec, http.StatusOK, "GET /users/:id/handover")
	got := decode[userHandoverJSON](w.t, rec)
	if got.Receivers == nil {
		w.t.Fatalf("GET /users/:id/handover answers receivers as a list, never null: %s", rec.Body.String())
	}
	return got
}

// leave is DELETE /api/users/:id, with ?filesTo= when filesTo is not empty
// (sent as given, so a test can send something that is not an id).
func (w *leaverWorld) leave(who, user uuid.UUID, filesTo string) *httptest.ResponseRecorder {
	w.t.Helper()
	path := "/api/users/" + user.String()
	if filesTo != "" {
		path += "?filesTo=" + filesTo
	}
	return w.call(who, http.MethodDelete, path, nil)
}

func (w *leaverWorld) active(user uuid.UUID) bool {
	return w.count(`SELECT COUNT(*) FROM users WHERE id = $1 AND is_active AND deleted_at IS NULL`, user) == 1
}

// ── Items with where they came from ──────────────────────────────────────

// leaverItemJSON is an Item with the fields stages 5 and 7 add.
type leaverItemJSON struct {
	itemJSON
	HandedOverFromTeam *namedJSON `json:"handedOverFromTeam"`
	HandedOverFrom     *namedJSON `json:"handedOverFrom"`
}

type leaverFolderJSON struct {
	Folder leaverItemJSON   `json:"folder"`
	Path   []crumb          `json:"path"`
	Role   string           `json:"role"`
	Items  []leaverItemJSON `json:"items"`
}

func (w *leaverWorld) folder(who, id uuid.UUID) leaverFolderJSON {
	w.t.Helper()
	rec := w.get(who, folderPath(id))
	expectCode(w.t, rec, http.StatusOK, "GET /drive/folders/"+id.String())
	return decode[leaverFolderJSON](w.t, rec)
}

func (w *leaverWorld) item(who, id uuid.UUID) leaverItemJSON {
	w.t.Helper()
	rec := w.get(who, itemPath(id))
	expectCode(w.t, rec, http.StatusOK, "GET /drive/items/"+id.String())
	return decode[struct {
		Item leaverItemJSON `json:"item"`
	}](w.t, rec).Item
}

// in finds an item in a folder by name, or fails.
func (f leaverFolderJSON) in(t *testing.T, name string) leaverItemJSON {
	t.Helper()
	for _, it := range f.Items {
		if it.Name == name {
			return it
		}
	}
	t.Fatalf("no %q in %s, which holds %v", name, f.Folder.Name, f.names())
	return leaverItemJSON{}
}

func (f leaverFolderJSON) holds(name string) bool {
	for _, it := range f.Items {
		if it.Name == name {
			return true
		}
	}
	return false
}

func (f leaverFolderJSON) names() []string {
	out := []string{}
	for _, it := range f.Items {
		out = append(out, it.Name)
	}
	return out
}

// handOverFolder finds the folder named after the leaver in somebody's My files.
func (w *leaverWorld) handOverFolder(who uuid.UUID, name string) leaverItemJSON {
	w.t.Helper()
	return w.folder(who, w.root(who)).in(w.t, name)
}

// leftInMyFiles counts what is still in somebody's My files, apart from its root.
func (w *leaverWorld) leftInMyFiles(who uuid.UUID) int {
	return w.count(`
		SELECT COUNT(*) FROM drive_items
		WHERE space_kind = 'personal' AND space_user_id = $1 AND parent_id IS NOT NULL`, who)
}

// ownedBy counts the items somebody owns, apart from their My files root.
func (w *leaverWorld) ownedBy(who uuid.UUID) int {
	return w.count(`SELECT COUNT(*) FROM drive_items WHERE owner_id = $1 AND parent_id IS NOT NULL`, who)
}

// itemIDs lists every item of the organization.
func (w *leaverWorld) itemIDs() []uuid.UUID {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx(), `SELECT id FROM drive_items WHERE org_id = $1`, w.org.ID)
	if err != nil {
		w.t.Fatalf("list items: %v", err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			w.t.Fatalf("list items: %v", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatalf("list items: %v", err)
	}
	return out
}

func (w *leaverWorld) ownerOf(item uuid.UUID) uuid.UUID {
	w.t.Helper()
	var owner *uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `SELECT owner_id FROM drive_items WHERE id = $1`, item).Scan(&owner); err != nil {
		w.t.Fatalf("owner of %s: %v", item, err)
	}
	if owner == nil {
		return uuid.Nil
	}
	return *owner
}

func (w *leaverWorld) parentOf(item uuid.UUID) uuid.UUID {
	w.t.Helper()
	var parent *uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `SELECT parent_id FROM drive_items WHERE id = $1`, item).Scan(&parent); err != nil {
		w.t.Fatalf("parent of %s: %v", item, err)
	}
	if parent == nil {
		return uuid.Nil
	}
	return *parent
}

// trashedAt is an item's trashed_at as the database holds it.
func (w *leaverWorld) trashedAt(item uuid.UUID) *time.Time {
	w.t.Helper()
	var at *time.Time
	if err := w.pool.QueryRow(w.ctx(), `SELECT trashed_at FROM drive_items WHERE id = $1`, item).Scan(&at); err != nil {
		w.t.Fatalf("trashed_at of %s: %v", item, err)
	}
	return at
}

// ── Asha, who leaves ─────────────────────────────────────────────────────

// asha is Asha Patel, on team Sales, which Mo runs, and her Drive:
//
//	My files/
//	  plan.txt       Asha's, 100 bytes, shared by her with Cy as a viewer
//	  Reports/       Asha's
//	    q1.txt       Asha's, 200 bytes, link access "viewer"
//	    Old/         Asha's, empty
//	  bob.txt        Bob's, 30 bytes (he put it into her folder)
//	  old.txt        Asha's, 50 bytes, in the trash (Asha trashed it)
//	Sales (team folder)/
//	  team.txt       Asha's, 400 bytes
//	  Drafts/        Asha's, empty
//	Bob's My files/
//	  bobs.txt       Bob's, 10 bytes, shared by Bob with Asha as an editor
//
// Asha owns four files, 750 bytes with the trash; Bob's file in her folder
// is not hers.
type asha struct {
	id, mo, sales, root, teamRoot  uuid.UUID
	plan, reports, q1, old, oldTxt itemJSON
	teamTxt, drafts, bobs          itemJSON
	bobTxt                         uuid.UUID
}

const (
	ashaName          = "Asha Patel"
	ashaFiles         = 4
	ashaBytes   int64 = 750
	bobTxtBytes int64 = 30
)

func (w *leaverWorld) asha() asha {
	w.t.Helper()
	a := asha{id: w.person(ashaName, "member"), mo: w.person("Mo Manager", "member")}
	a.sales = w.teamUnder("Sales", ptr(a.mo), nil, a.id, w.ann)
	a.root = w.root(a.id)
	a.plan = w.upload(a.id, a.root, "plan.txt", bytesOf(100))
	w.share(a.id, a.plan.ID, "none", toUser(w.cy, "viewer"))
	a.reports = w.mkdir(a.id, a.root, "Reports")
	a.q1 = w.upload(a.id, a.reports.ID, "q1.txt", bytesOf(200))
	w.share(a.id, a.q1.ID, "viewer")
	a.old = w.mkdir(a.id, a.reports.ID, "Old")
	a.bobTxt = w.foreignFile(a.root, w.bob, "bob.txt", int(bobTxtBytes))
	a.oldTxt = w.upload(a.id, a.root, "old.txt", bytesOf(50))
	expectCode(w.t, w.trash(a.id, a.oldTxt.ID), http.StatusOK, "trash old.txt")

	a.teamRoot = w.teamRootOf(a.id, a.sales)
	a.teamTxt = w.upload(a.id, a.teamRoot, "team.txt", bytesOf(400))
	a.drafts = w.mkdir(a.id, a.teamRoot, "Drafts")

	a.bobs = w.upload(w.bob, w.root(w.bob), "bobs.txt", bytesOf(10))
	w.share(w.bob, a.bobs.ID, "none", toUser(a.id, "editor"))
	return a
}

// conversationFiles gives a person a sent chat file, a task comment file and
// a meeting chat file, as stage 1's usage counts them, and answers their bytes.
func (w *leaverWorld) conversationFiles(who uuid.UUID) int64 {
	w.t.Helper()
	const chat, task, meeting = 1000, 2000, 4000
	channel := testsupport.SeedChannel(w.t, w.pool, w.org, "general-"+uuid.NewString()[:6], who)
	msg := uuid.New()
	w.exec(`INSERT INTO messages (id, org_id, channel_id, user_id, content, created_at)
		VALUES ($1, $2, $3, $4, 'here', NOW())`, msg, w.org.ID, channel, who)
	w.exec(`INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes, message_id)
		VALUES ($1, $2, 'chat', $3, $4, 'chat.bin', 'application/octet-stream', $5, $6)`,
		w.org.ID, who, channel.String(), fmt.Sprintf("org-%s/chat/%s/%s-chat.bin", w.org.ID, channel, uuid.NewString()[:8]), chat, msg)

	taskID, comment := uuid.New(), uuid.New()
	w.exec(`INSERT INTO tasks (id, org_id, reporter_id, title, status, priority, created_at)
		VALUES ($1, $2, $3, 'Task', 'todo', 'medium', NOW())`, taskID, w.org.ID, who)
	w.exec(`INSERT INTO task_comments (id, task_id, user_id, content, created_at) VALUES ($1, $2, $3, 'see file', NOW())`, comment, taskID, who)
	w.exec(`INSERT INTO attachments (org_id, uploaded_by, category, ref_id, object_key, filename, content_type, size_bytes, comment_id)
		VALUES ($1, $2, 'tasks', $3, $4, 'spec.pdf', 'application/pdf', $5, $6)`,
		w.org.ID, who, taskID.String(), fmt.Sprintf("org-%s/tasks/%s/%s-spec.pdf", w.org.ID, taskID, uuid.NewString()[:8]), task, comment)

	call, callMsg := uuid.New(), uuid.New()
	w.exec(`INSERT INTO calls (id, org_id, room_name, call_type, status, created_by)
		VALUES ($1, $2, $3, 'video', 'active', $4)`, call, w.org.ID, "room-"+call.String(), who)
	w.exec(`INSERT INTO call_messages (id, call_id, sender_user_id, sender_name, content) VALUES ($1, $2, $3, 'Member', '')`, callMsg, call, who)
	w.exec(`INSERT INTO call_message_files (org_id, call_id, message_id, uploaded_by_user, object_key, filename, content_type, size_bytes)
		VALUES ($1, $2, $3, $4, $5, 'deck.pdf', 'application/pdf', $6)`,
		w.org.ID, call, callMsg, who, fmt.Sprintf("org-%s/meetings/%s/%s-deck.pdf", w.org.ID, call, uuid.NewString()[:8]), meeting)
	return chat + task + meeting
}

// formerMembersBytes is what the Organization, Storage tab shows as "Former members".
func (w *leaverWorld) formerMembersBytes() int64 {
	w.t.Helper()
	people, err := w.quota.People(context.Background(), w.org.ID)
	if err != nil {
		w.t.Fatalf("people: %v", err)
	}
	return people.FormerMembersBytes
}

func (w *leaverWorld) listedOnStorage(who uuid.UUID) bool {
	w.t.Helper()
	people, err := w.quota.People(context.Background(), w.org.ID)
	if err != nil {
		w.t.Fatalf("people: %v", err)
	}
	for _, p := range people.People {
		if p.UserID == who {
			return true
		}
	}
	return false
}
