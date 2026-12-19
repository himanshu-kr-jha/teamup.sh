package drive

// Drive stage 5: deleting a team hands its folder over. Written before the
// build, from .scratch/drive/spec.md section 5, criteria TF-8 and TF-13 to
// TF-15; the names the spec does not fix are in
// .scratch/drive/stage-5-test-contract.md. A hand-over forced to fail half
// way is in internal/org/team_folder_handover_test.go, with a stand-in Drive.

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

const handoverAction = "drive.team_folder_handed_over"

// salesFolder is team Sales, run by Mo, with Ann and Bob on it, and its folder:
//
//	Sales/
//	  a.txt          Ann's, 100 bytes
//	  c.txt          Ann's, 50 bytes, in the trash (Ann trashed it)
//	  Q1/            made by Bob, shared with Cy as a viewer
//	    b.txt        Bob's, 200 bytes
type salesFolder struct {
	team, mo, root uuid.UUID
	a, b, c, q1    itemJSON
}

const salesFiles, salesBytes = 3, 350

func (w *teamWorld) salesFolder() salesFolder {
	w.t.Helper()
	s := salesFolder{mo: w.person("Mo Manager", "member")}
	s.team = w.teamUnder("Sales", ptr(s.mo), nil, w.ann, w.bob)
	s.root = w.teamRootOf(w.ann, s.team)
	s.a = w.upload(w.ann, s.root, "a.txt", bytesOf(100))
	s.c = w.upload(w.ann, s.root, "c.txt", bytesOf(50))
	expectCode(w.t, w.trash(w.ann, s.c.ID), http.StatusOK, "trash c.txt")
	s.q1 = w.mkdir(w.bob, s.root, "Q1")
	s.b = w.upload(w.bob, s.q1.ID, "b.txt", bytesOf(200))
	w.share(w.ann, s.q1.ID, "none", toUser(w.cy, "viewer"))
	return s
}

// handedFolder finds the hand-over folder in somebody's My files by name.
func (w *teamWorld) handedFolder(who uuid.UUID, name string) handedItemJSON {
	w.t.Helper()
	return w.open(who, w.root(who)).child(w.t, name)
}

// GET /teams/:id/folder-handover says what deleting the team would hand
// over, and to whom by default, without making or moving anything.
func TestTheHandoverSaysWhatWouldMoveAndToWhom(t *testing.T) {
	w := newTeamWorld(t)
	s := w.salesFolder()
	before := w.count(`SELECT COUNT(*) FROM drive_items`)

	got := w.handoverOf(w.org.OwnerID, s.team)
	if got.DefaultReceiverID != s.mo || got.FileCount != salesFiles || got.Bytes != salesBytes {
		t.Errorf("the team's manager by default, 3 files and 350 bytes with the trash: %+v", got)
	}
	if after := w.count(`SELECT COUNT(*) FROM drive_items`); after != before {
		t.Errorf("asking moves and makes nothing: %d items, then %d", before, after)
	}

	// With no manager, the person asking.
	lone := w.team("Lone", w.ann)
	w.teamRootOf(w.ann, lone)
	if got := w.handoverOf(w.org.OwnerID, lone); got.DefaultReceiverID != w.org.OwnerID || got.FileCount != 0 || got.Bytes != 0 {
		t.Errorf("no manager: the person deleting, and an empty folder: %+v", got)
	}
	// A team whose folder was never listed has nothing to hand over, and asking does not make one.
	never := w.team("Never", w.bob)
	if got := w.handoverOf(w.org.OwnerID, never); got.FileCount != 0 || got.Bytes != 0 {
		t.Errorf("a folder never made holds nothing: %+v", got)
	}
	if n := w.teamItems(never); n != 0 {
		t.Errorf("asking makes no root: %d", n)
	}
	// Only whoever may delete the team asks.
	if rec := w.call(w.hal, http.MethodGet, "/api/teams/"+s.team.String()+"/folder-handover", nil); rec.Code != http.StatusForbidden {
		t.Errorf("without teams.manage: want 403, got %d", rec.Code)
	}
	if rec := w.call(w.org.OwnerID, http.MethodGet, "/api/teams/"+uuid.NewString()+"/folder-handover", nil); rec.Code != http.StatusNotFound {
		t.Errorf("a team that does not exist: want 404, got %d", rec.Code)
	}
}

// TF-8: deleting Sales, run by Mo, without folderTo moves its folder's whole
// tree, trash included, into Mo's My files as "Sales (team folder)"; its
// former members then get 404 for it unless a grant or link access gives
// them access; every file still counts against the same owner; one audit row
// is written and Mo gets one notification.
func TestTF8DeletingATeamHandsItsFolderToItsManager(t *testing.T) {
	w := newTeamWorld(t)
	s := w.salesFolder()
	keys := map[uuid.UUID]string{s.a.ID: w.keyOf(s.a.ID), s.b.ID: w.keyOf(s.b.ID), s.c.ID: w.keyOf(s.c.ID)}
	annUsed, bobUsed, moUsed := w.used(w.ann), w.used(w.bob), w.used(s.mo)
	w.forgetNotes()

	rec := w.deleteTeam(w.org.OwnerID, s.team, "")
	expectCode(t, rec, http.StatusOK, "TF-8: DELETE /teams/:id")
	if !w.teamDeleted(s.team) {
		t.Fatal("TF-8: the team is deleted")
	}
	if n := w.teamItems(s.team); n != 0 {
		t.Errorf("TF-8: nothing is left in the team's space: %d items", n)
	}

	// Mo's My files holds the tree, under the team folder's old root.
	handed := w.handedFolder(s.mo, "Sales (team folder)")
	if handed.ID != s.root || handed.Kind != "folder" || handed.Role != "owner" {
		t.Errorf("TF-8: the team's root, now Mo's folder Sales (team folder): %+v", handed)
	}
	if handed.HandedOverFromTeam == nil || handed.HandedOverFromTeam.ID != s.team || handed.HandedOverFromTeam.Name != "Sales" {
		t.Errorf("TF-8: it says it came from the Sales team folder: %+v", handed.HandedOverFromTeam)
	}
	inside := w.open(s.mo, s.root)
	if len(inside.Items) != 2 || inside.child(t, "a.txt").ID != s.a.ID || inside.child(t, "Q1").ID != s.q1.ID {
		t.Errorf("TF-8: a.txt and Q1, as they were: %+v", inside.Items)
	}
	if len(inside.Path) != 2 || inside.Path[0].Name != "My files" || inside.Path[1].Name != "Sales (team folder)" {
		t.Errorf("TF-8: it sits in Mo's My files: %+v", inside.Path)
	}
	a := inside.child(t, "a.txt")
	if a.Role != "editor" || a.OwnerName != "Ann Archer" || a.HandedOverFromTeam == nil || a.HandedOverFromTeam.ID != s.team {
		t.Errorf("TF-8: a.txt is still Ann's, Mo edits it, and it says where it came from: %+v", a)
	}
	q1 := w.open(s.mo, s.q1.ID)
	if q1.Folder.Role != "owner" || q1.child(t, "b.txt").ID != s.b.ID || q1.child(t, "b.txt").OwnerName != "Bob Baker" {
		t.Errorf("TF-8: Q1 is now Mo's folder, b.txt still Bob's: %+v", q1)
	}
	// The trashed file came too, still in the trash, with the same time.
	if n := w.count(`
		SELECT COUNT(*) FROM drive_items
		WHERE id = $1 AND space_kind = 'personal' AND space_user_id = $2 AND trashed_at IS NOT NULL
		  AND owner_id = $3 AND handed_over_from_team = $4`, s.c.ID, s.mo, w.ann, s.team); n != 1 {
		t.Error("TF-8: c.txt moved still in the trash, still Ann's, marked as from Sales")
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE handed_over_from_team = $1`, s.team); n != 5 {
		t.Errorf("TF-8: every item of the tree, the root included, is marked as from Sales: %d of 5", n)
	}
	// Bytes stay where they were.
	for id, key := range keys {
		if w.keyOf(id) != key || !w.stored(key) {
			t.Errorf("TF-8: %s keeps its key and its bytes", id)
		}
	}

	// Nobody's usage changes.
	if w.used(w.ann) != annUsed || w.used(w.bob) != bobUsed || w.used(s.mo) != moUsed {
		t.Errorf("TF-8: usage is unchanged: Ann %d->%d, Bob %d->%d, Mo %d->%d",
			annUsed, w.used(w.ann), bobUsed, w.used(w.bob), moUsed, w.used(s.mo))
	}

	// The former members lose it, but for what they own; Cy keeps his grant.
	if hasID(teamIDs(w.spacesOf(w.ann).Teams), s.team) {
		t.Error("TF-8: Ann is no longer given the deleted team's folder")
	}
	for _, who := range []uuid.UUID{w.ann, w.bob} {
		expectCode(t, w.get(who, folderPath(s.root)), http.StatusNotFound, "TF-8: a former member opens the handed-over folder")
	}
	expectCode(t, w.get(w.ann, folderPath(s.q1.ID)), http.StatusNotFound, "TF-8: Ann opens Q1, which Bob made")
	expectCode(t, w.get(w.bob, folderPath(s.q1.ID)), http.StatusNotFound, "TF-8: Bob opens Q1, now Mo's folder")
	expectCode(t, w.get(w.ann, itemPath(s.b.ID)), http.StatusNotFound, "TF-8: Ann opens Bob's file")
	expectCode(t, w.get(w.bob, itemPath(s.a.ID)), http.StatusNotFound, "TF-8: Bob opens Ann's file")
	expectCode(t, w.get(w.ann, itemPath(s.a.ID)), http.StatusOK, "TF-8: Ann still opens the file she owns")
	if got := w.open(w.cy, s.q1.ID); got.Role != "viewer" || !got.has("b.txt") {
		t.Errorf("TF-8: Cy's grant on Q1 stayed: %s", got.Role)
	}
	if g := w.sharing(s.mo, s.q1.ID).grantFor(w.cy); g == nil || g.Role != "viewer" || g.Inherited {
		t.Errorf("TF-8: the grant itself is unchanged: %+v", g)
	}

	// One audit row.
	rows := w.audits(handoverAction)
	if len(rows) != 1 {
		t.Fatalf("TF-8: one %s row, found %d", handoverAction, len(rows))
	}
	r := rows[0]
	if r.ActorID == nil || *r.ActorID != w.org.OwnerID || r.ResourceType != "team" || r.ResourceID == nil || *r.ResourceID != s.team {
		t.Errorf("TF-8: the row names who deleted the team and the team: %+v", r)
	}
	if r.New["receiverId"] != s.mo.String() || r.New["teamId"] != s.team.String() || r.New["teamName"] != "Sales" ||
		r.New["folderId"] != s.root.String() || r.New["fileCount"] != float64(salesFiles) || r.New["bytes"] != float64(salesBytes) {
		t.Errorf("TF-8: the row's new_value: %+v", r.New)
	}

	// One notification, to Mo, opening the folder.
	got := w.notes.to(s.mo)
	if len(got) != 1 {
		t.Fatalf("TF-8: Mo is told once: %+v", got)
	}
	n := got[0]
	if n.kind != "drive.handover" || n.org != w.org.ID ||
		n.title != "The Sales team's folder is now in your Drive, in the folder Sales (team folder)." {
		t.Errorf("TF-8: the notification: %+v", n)
	}
	if n.data["itemId"] != s.root.String() || n.data["itemKind"] != "folder" {
		t.Errorf("TF-8: it opens the folder: %+v", n.data)
	}
	if all := w.notes.all(); len(all) != 1 {
		t.Errorf("TF-8: nobody else is told: %+v", all)
	}

	// Mo can do with it what he does with his own: rename the folder, restore
	// the trashed file into it, and share it.
	expectCode(t, w.rename(s.mo, s.root, "Old Sales"), http.StatusOK, "TF-8: Mo renames the handed-over folder")
	w.share(s.mo, s.root, "none", toUser(w.bob, "viewer"))
	expectCode(t, w.get(w.bob, folderPath(s.root)), http.StatusOK, "TF-8: a grant gives Bob the folder back")
}

// A receiver who already has "Sales (team folder)" gets "Sales (team folder) (2)".
func TestTheHandoverFolderNameIsNumberedWhenTaken(t *testing.T) {
	w := newTeamWorld(t)
	s := w.salesFolder()
	taken := w.mkdir(s.mo, w.root(s.mo), "sales (TEAM folder)")

	expectCode(t, w.deleteTeam(w.org.OwnerID, s.team, ""), http.StatusOK, "DELETE /teams/:id")
	mine := w.open(s.mo, w.root(s.mo))
	if mine.child(t, "sales (TEAM folder)").ID != taken.ID {
		t.Error("Mo's own folder is untouched")
	}
	if got := mine.child(t, "Sales (team folder) (2)"); got.ID != s.root {
		t.Errorf("the handed-over folder is numbered at the end of its name: %+v", got)
	}
	if got := w.notes.to(s.mo); len(got) != 1 || got[0].title != "The Sales team's folder is now in your Drive, in the folder Sales (team folder) (2)." {
		t.Errorf("the notification names the folder as it is called: %+v", got)
	}
}

// TF-13: with folderTo = R the folder goes to R; folderTo naming a deactivated
// member, a member of another organization, or not a person at all is 400 and
// the team is not deleted.
func TestTF13FolderToChoosesTheReceiverAndMustBeAnActiveMember(t *testing.T) {
	w := newTeamWorld(t)
	s := w.salesFolder()
	gone := w.person("Gus Gone", "member")
	w.deactivate(gone)
	other := testsupport.SeedOrg(t, w.pool)
	w.forgetNotes()

	for _, bad := range []struct {
		what, to string
	}{
		{"a deactivated member", gone.String()},
		{"a member of another organization", other.OwnerID.String()},
		{"nobody", uuid.NewString()},
		{"not an id", "mo"},
	} {
		rec := w.deleteTeam(w.org.OwnerID, s.team, bad.to)
		expectCode(t, rec, http.StatusBadRequest, "TF-13: folderTo "+bad.what)
		if got, want := errorOf(t, rec), "Choose an active member of your organization to receive the team's folder."; got != want {
			t.Errorf("TF-13: folderTo %s: got %q, want %q", bad.what, got, want)
		}
		if w.teamDeleted(s.team) {
			t.Fatalf("TF-13: folderTo %s: the team is not deleted", bad.what)
		}
		if n := w.teamItems(s.team); n != 5 {
			t.Fatalf("TF-13: folderTo %s: the folder is still the team's: %d items", bad.what, n)
		}
	}
	if rows := w.audits(handoverAction); len(rows) != 0 {
		t.Errorf("TF-13: nothing is audited for a refusal: %+v", rows)
	}
	if got := w.notes.all(); len(got) != 0 {
		t.Errorf("TF-13: nobody is told of a refusal: %+v", got)
	}

	// Cy, who was never on the team, receives it.
	expectCode(t, w.deleteTeam(w.org.OwnerID, s.team, w.cy.String()), http.StatusOK, "TF-13: folderTo Cy")
	if got := w.handedFolder(w.cy, "Sales (team folder)"); got.ID != s.root {
		t.Errorf("TF-13: Cy has the folder: %+v", got)
	}
	expectCode(t, w.get(s.mo, folderPath(s.root)), http.StatusNotFound, "TF-13: Mo, its manager, does not")
	rows := w.audits(handoverAction)
	if len(rows) != 1 || rows[0].New["receiverId"] != w.cy.String() {
		t.Errorf("TF-13: the audit row names Cy: %+v", rows)
	}
	if got := w.notes.to(w.cy); len(got) != 1 || got[0].kind != "drive.handover" {
		t.Errorf("TF-13: Cy is told: %+v", got)
	}
	if got := w.notes.to(s.mo); len(got) != 0 {
		t.Errorf("TF-13: Mo is not: %+v", got)
	}
}

// TF-14: a team with no manager and no folderTo hands its folder to the person
// deleting it; a team whose folder holds no file makes no folder anywhere.
func TestTF14NoManagerGivesItToWhoDeletesAndAnEmptyFolderGoes(t *testing.T) {
	w := newTeamWorld(t)
	lone := w.team("Lone", w.ann)
	plan := w.upload(w.ann, w.teamRootOf(w.ann, lone), "plan.txt", bytesOf(10))

	expectCode(t, w.deleteTeam(w.org.OwnerID, lone, ""), http.StatusOK, "TF-14: delete a team with no manager")
	got := w.handedFolder(w.org.OwnerID, "Lone (team folder)")
	if names := w.names(w.org.OwnerID, got.ID); len(names) != 1 || names[0] != "plan.txt" {
		t.Errorf("TF-14: the person deleting it receives the folder: %v", names)
	}
	if rows := w.audits(handoverAction); len(rows) != 1 || rows[0].New["receiverId"] != w.org.OwnerID.String() {
		t.Errorf("TF-14: audited with the deleter as receiver: %+v", rows)
	}
	if w.used(w.ann) < 10 || !w.exists(plan.ID) {
		t.Error("TF-14: plan.txt is still Ann's")
	}

	// An empty folder, an empty folder holding only empty folders, and a
	// folder never made: none leaves anything behind.
	empty := w.team("Empty", w.bob)
	emptyRoot := w.teamRootOf(w.bob, empty)
	hollow := w.team("Hollow", w.bob)
	hollowRoot := w.teamRootOf(w.bob, hollow)
	w.mkdir(w.bob, w.mkdir(w.bob, hollowRoot, "Nothing").ID, "Still nothing")
	never := w.team("Never", w.bob)
	for _, c := range []struct {
		team uuid.UUID
		name string
	}{{empty, "Empty"}, {hollow, "Hollow"}, {never, "Never"}} {
		if got := w.handoverOf(w.org.OwnerID, c.team); got.FileCount != 0 || got.Bytes != 0 {
			t.Errorf("TF-14: %s holds no file: %+v", c.name, got)
		}
		expectCode(t, w.deleteTeam(w.org.OwnerID, c.team, w.cy.String()), http.StatusOK, "TF-14: delete "+c.name)
		if !w.teamDeleted(c.team) {
			t.Errorf("TF-14: %s is deleted", c.name)
		}
		if n := w.teamItems(c.team); n != 0 {
			t.Errorf("TF-14: nothing of %s is left in its space: %d", c.name, n)
		}
		if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE org_id = $1 AND lower(name) LIKE lower($2) || '%'`, w.org.ID, c.name+" (team folder)"); n != 0 {
			t.Errorf("TF-14: no folder is made for %s anywhere: %d", c.name, n)
		}
	}
	for _, root := range []uuid.UUID{emptyRoot, hollowRoot} {
		if w.exists(root) {
			t.Errorf("TF-14: an empty team folder's root is removed: %s", root)
		}
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE handed_over_from_team IN ($1, $2, $3)`, empty, hollow, never); n != 0 {
		t.Errorf("TF-14: nothing is marked as handed over from an empty folder: %d", n)
	}
	if rows := w.audits(handoverAction); len(rows) != 1 {
		t.Errorf("TF-14: an empty folder writes no audit row: %d rows", len(rows))
	}
	if got := w.notes.to(w.cy); len(got) != 0 {
		t.Errorf("TF-14: and tells nobody: %+v", got)
	}
}

// TF-15: a link to a file in the deleted team's folder that had link access
// "viewer" still opens for any member afterwards.
func TestTF15ALinkToAFileInADeletedTeamsFolderKeepsWorking(t *testing.T) {
	w := newTeamWorld(t)
	s := w.salesFolder()
	w.share(w.ann, s.a.ID, "viewer")
	w.share(w.bob, s.q1.ID, "viewer", toUser(w.cy, "viewer"))

	expectCode(t, w.deleteTeam(w.org.OwnerID, s.team, ""), http.StatusOK, "TF-15: DELETE /teams/:id")

	for _, who := range []uuid.UUID{w.hal, w.bob, w.cy} {
		rec := w.get(who, linkPath(s.a.ID))
		expectCode(t, rec, http.StatusOK, "TF-15: the link to a.txt")
		if code, body := w.fetch(decode[linkJSON](t, rec).URL); code != http.StatusOK || !bytes.Equal(body, bytesOf(100)) {
			t.Errorf("TF-15: a.txt downloads: %d, %d bytes", code, len(body))
		}
		item := decode[struct {
			Item itemJSON `json:"item"`
		}](t, w.get(who, itemPath(s.a.ID))).Item
		if item.Role != "viewer" || item.LinkAccess != "viewer" {
			t.Errorf("TF-15: a viewer through the link: %+v", item)
		}
	}
	// Link access on a folder keeps reaching what is in it.
	expectCode(t, w.get(w.hal, linkPath(s.b.ID)), http.StatusOK, "TF-15: b.txt, under Q1's link access")
	if got := w.sharing(s.mo, s.a.ID); got.LinkAccess != "viewer" {
		t.Errorf("TF-15: the file's link access stayed: %+v", got)
	}
}
