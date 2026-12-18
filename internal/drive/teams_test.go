package drive

// Drive stage 5: team folders and the organization folder, while the team
// lives. Written before the build, from .scratch/drive/spec.md section 5,
// criteria TF-1 to TF-7 and TF-9, the team folder half of FS-1, and migration
// 0072; the names the spec does not fix are in
// .scratch/drive/stage-5-test-contract.md.

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// TF-1: GET /spaces lists a folder for every team the member is directly on,
// named after the team, with its root made the first time; not for a team
// they are not on, nor a sub-team of their team, nor a deleted team.
func TestTF1SpacesListsTheTeamsYouAreDirectlyOn(t *testing.T) {
	w := newTeamWorld(t)
	sales := w.team("Sales", w.ann, w.bob)
	support := w.team("support", w.ann)
	finance := w.team("Finance", w.bob)
	east := w.teamUnder("Sales East", nil, ptr(sales), w.cy)
	gone := w.team("Gone", w.ann)
	w.exec(`UPDATE teams SET deleted_at = NOW() WHERE id = $1`, gone)

	first := w.spacesOf(w.ann)
	ids := teamIDs(first.Teams)
	if len(ids) != 2 || !hasID(ids, sales) || !hasID(ids, support) {
		t.Fatalf("TF-1: Ann's teams are Sales and support only: %+v", first.Teams)
	}
	if first.Teams[0].Name != "Sales" || first.Teams[1].Name != "support" {
		t.Errorf("TF-1: listed by name ignoring case, each named after its team: %+v", first.Teams)
	}
	for _, not := range []uuid.UUID{finance, east, gone} {
		if hasID(ids, not) {
			t.Errorf("TF-1: Ann is not given the folder of team %s: %+v", not, first.Teams)
		}
	}
	if first.Teams[0].RootID == first.Teams[1].RootID || first.Teams[0].RootID == uuid.Nil {
		t.Errorf("TF-1: each team has its own root: %+v", first.Teams)
	}
	// The roots are made once.
	again := w.spacesOf(w.ann)
	for i := range first.Teams {
		if again.Teams[i].RootID != first.Teams[i].RootID {
			t.Errorf("TF-1: the same root on the second call: %+v then %+v", first.Teams, again.Teams)
		}
	}
	// Bob, on Sales too, is given the same folder.
	if got := w.teamRootOf(w.bob, sales); got != w.teamRootOf(w.ann, sales) {
		t.Errorf("TF-1: one folder per team, whoever lists it: %s and %s", got, w.teamRootOf(w.ann, sales))
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE space_kind = 'team' AND space_team_id = $1 AND parent_id IS NULL`, sales); n != 1 {
		t.Errorf("TF-1: one root row for Sales, found %d", n)
	}

	// The root opens as a folder named after the team, at the top of its own path.
	root := first.Teams[0].RootID
	view := w.open(w.ann, root)
	if view.Folder.Name != "Sales" || view.Folder.ParentID != nil || view.Role != "editor" {
		t.Errorf("TF-1: the team's root, for a member: %+v role %s", view.Folder.itemJSON, view.Role)
	}
	if len(view.Path) != 1 || view.Path[0].ID != root || view.Path[0].Name != "Sales" {
		t.Errorf("TF-1: the path of a team root is the root itself: %+v", view.Path)
	}

	// Cy, on Sales East only, is given Sales East and not its parent.
	cy := teamIDs(w.spacesOf(w.cy).Teams)
	if len(cy) != 1 || cy[0] != east {
		t.Errorf("TF-1: a sub-team's member is given the sub-team's folder only: %v", cy)
	}
	// Somebody on no team is given none.
	if got := w.spacesOf(w.hal).Teams; len(got) != 0 {
		t.Errorf("TF-1: nobody's teams for Hal: %+v", got)
	}
	// Each member still has their own My files and the one organization folder.
	if first.MyFiles == uuid.Nil || first.Organization == uuid.Nil || first.Organization != w.spacesOf(w.bob).Organization {
		t.Errorf("TF-1: My files and the organization folder are still there: %+v", first)
	}
}

// TF-2: a team member uploads into the team folder and the file counts
// against them; another member can rename, move and trash it but not delete it
// forever, nor take it out of the team folder.
func TestTF2AMemberUploadsAndTheTeamEditsButOnlyTheOwnerDestroys(t *testing.T) {
	w := newTeamWorld(t)
	sales := w.team("Sales", w.ann, w.bob)
	root := w.teamRootOf(w.ann, sales)
	annBefore, bobBefore := w.used(w.ann), w.used(w.bob)

	plan := w.upload(w.ann, root, "plan.txt", bytesOf(1000))
	if plan.Role != "owner" || plan.OwnerName != "Ann Archer" {
		t.Errorf("TF-2: the uploader owns the file: %+v", plan)
	}
	if got := w.used(w.ann) - annBefore; got != 1000 {
		t.Errorf("TF-2: the file counts against Ann: +%d", got)
	}
	if got := w.used(w.bob) - bobBefore; got != 0 {
		t.Errorf("TF-2: and not against Bob: +%d", got)
	}
	if !strings.HasPrefix(w.keyOf(plan.ID), "org-"+w.org.ID.String()+"/drive/"+plan.ID.String()+"/") {
		t.Errorf("TF-2: its key is a Drive key like any other: %s", w.keyOf(plan.ID))
	}

	// Bob sees it as an editor, and changes it.
	view := w.open(w.bob, root)
	if got := view.child(t, "plan.txt"); got.Role != "editor" {
		t.Errorf("TF-2: Bob is an editor of Ann's file in the team folder: %+v", got)
	}
	expectCode(t, w.rename(w.bob, plan.ID, "plan v2.txt"), http.StatusOK, "TF-2: Bob renames Ann's file")
	q1 := w.mkdir(w.bob, root, "Q1")
	expectCode(t, w.move(w.bob, q1.ID, plan.ID), http.StatusOK, "TF-2: Bob moves Ann's file inside the team folder")
	if names := w.names(w.bob, q1.ID); len(names) != 1 || names[0] != "plan v2.txt" {
		t.Errorf("TF-2: the file is in Q1: %v", names)
	}
	if got := w.used(w.ann) - annBefore; got != 1000 {
		t.Errorf("TF-2: moving it inside the team folder leaves it counting against Ann: +%d", got)
	}

	// Bob may not take Ann's file into his own My files.
	out := w.move(w.bob, w.root(w.bob), plan.ID)
	expectCode(t, out, http.StatusForbidden, "TF-2: Bob moves Ann's file into his My files")
	if got, want := errorOf(t, out), "Only the owner of plan v2.txt can move it out of Sales."; got != want {
		t.Errorf("TF-2: the refusal names the team folder: got %q, want %q", got, want)
	}

	// Bob trashes it, and may not delete it forever.
	expectCode(t, w.trash(w.bob, plan.ID), http.StatusOK, "TF-2: Bob trashes Ann's file")
	expectCode(t, w.deleteForever(w.bob, plan.ID), http.StatusForbidden, "TF-2: Bob deletes Ann's file forever")
	if !w.exists(plan.ID) || !w.stored(w.keyOf(plan.ID)) {
		t.Fatal("TF-2: Ann's file and its bytes are still there")
	}
	// Ann, its owner, may.
	expectCode(t, w.deleteForever(w.ann, plan.ID), http.StatusOK, "TF-2: Ann deletes her file forever")
	if w.exists(plan.ID) {
		t.Error("TF-2: gone once its owner deletes it forever")
	}
	if got := w.used(w.ann) - annBefore; got != 0 {
		t.Errorf("TF-2: and no longer counts against Ann: +%d", got)
	}

	// The uploader may take their own file out of the team folder.
	mine := w.upload(w.ann, root, "mine.txt", bytesOf(10))
	expectCode(t, w.move(w.ann, w.root(w.ann), mine.ID), http.StatusOK, "TF-2: Ann moves her own file into her My files")
}

// TF-3: somebody not on the team gets 404 for the team folder and everything
// in it, unless a grant or link access gives them access.
func TestTF3ANonMemberGets404UnlessGivenAccess(t *testing.T) {
	w := newTeamWorld(t)
	sales := w.team("Sales", w.ann)
	root := w.teamRootOf(w.ann, sales)
	q1 := w.mkdir(w.ann, root, "Q1")
	inQ1 := w.upload(w.ann, q1.ID, "numbers.txt", bytesOf(30))
	loose := w.upload(w.ann, root, "loose.txt", bytesOf(20))

	if hasID(teamIDs(w.spacesOf(w.cy).Teams), sales) {
		t.Fatal("TF-3: Cy is not given the Sales folder")
	}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, folderPath(root), nil},
		{http.MethodGet, itemPath(root), nil},
		{http.MethodGet, folderPath(q1.ID), nil},
		{http.MethodGet, itemPath(inQ1.ID), nil},
		{http.MethodGet, linkPath(inQ1.ID), nil},
		{http.MethodGet, linkPath(loose.ID), nil},
		{http.MethodGet, itemPath(loose.ID) + "/sharing", nil},
		{http.MethodGet, itemPath(q1.ID) + "/zip", nil},
		{http.MethodPost, "/api/drive/folders", map[string]any{"parentId": root, "name": "Mine"}},
		{http.MethodPost, "/api/drive/uploads", map[string]any{"parentId": root, "filename": "x.txt", "size": 3, "contentType": "text/plain"}},
		{http.MethodPatch, itemPath(loose.ID), map[string]any{"name": "taken.txt"}},
		{http.MethodPost, "/api/drive/items/trash", map[string]any{"ids": []uuid.UUID{loose.ID}}},
	} {
		if rec := w.do(w.cy, c.method, c.path, c.body); rec.Code != http.StatusNotFound {
			t.Errorf("TF-3: Cy %s %s: want 404, got %d: %s", c.method, c.path, rec.Code, rec.Body.String())
		}
	}

	// A grant on Q1 lets Cy into Q1 and nothing else.
	w.share(w.ann, q1.ID, "none", toUser(w.cy, "viewer"))
	got := w.open(w.cy, q1.ID)
	if got.Role != "viewer" || !got.has("numbers.txt") {
		t.Errorf("TF-3: Cy views Q1 through the grant: role %s", got.Role)
	}
	if len(got.Path) != 1 || got.Path[0].ID != q1.ID {
		t.Errorf("TF-3: Cy's path starts at Q1, never at the team's root: %+v", got.Path)
	}
	expectCode(t, w.get(w.cy, folderPath(root)), http.StatusNotFound, "TF-3: the root stays hidden from Cy")
	expectCode(t, w.get(w.cy, linkPath(loose.ID)), http.StatusNotFound, "TF-3: so does a file beside Q1")

	// Link access on one file lets Cy open it.
	w.share(w.ann, loose.ID, "viewer")
	expectCode(t, w.get(w.cy, linkPath(loose.ID)), http.StatusOK, "TF-3: link access opens the file for Cy")

	// A grant to a team Cy is on, as editor, lets him add to Q1.
	finance := w.team("Finance", w.cy)
	w.share(w.ann, q1.ID, "none", toTeam(finance, "editor"))
	w.upload(w.cy, q1.ID, "from finance.txt", bytesOf(5))
	expectCode(t, w.ask(w.cy, root, "not here.txt", 3), http.StatusNotFound, "TF-3: but not to the root")
}

// TF-4: the team's manager is an editor of its folder even when not a member,
// and is given it in GET /spaces; the manager of a parent team is not given a
// sub-team's folder.
func TestTF4TheTeamsManagerIsAnEditor(t *testing.T) {
	w := newTeamWorld(t)
	mo := w.person("Mo Manager", "member")
	dee := w.person("Dee Dent", "member")
	sales := w.teamUnder("Sales", ptr(mo), nil, w.ann)
	east := w.teamUnder("Sales East", ptr(dee), ptr(sales), w.bob)

	ids := teamIDs(w.spacesOf(mo).Teams)
	if len(ids) != 1 || ids[0] != sales {
		t.Fatalf("TF-4: Mo is given the folder of the team he runs, and not its sub-team's: %v", ids)
	}
	root := w.teamRootOf(mo, sales)
	if view := w.open(mo, root); view.Role != "editor" {
		t.Errorf("TF-4: Mo is an editor of Sales's folder: %s", view.Role)
	}
	annsFile := w.upload(w.ann, root, "ann.txt", bytesOf(10))
	mine := w.upload(mo, root, "mo.txt", bytesOf(10))
	if mine.Role != "owner" {
		t.Errorf("TF-4: Mo owns what he uploads: %+v", mine)
	}
	expectCode(t, w.rename(mo, annsFile.ID, "ann v2.txt"), http.StatusOK, "TF-4: Mo renames a member's file")

	// Sales East: Dee runs it, Bob is on it; Mo and Ann are neither.
	eastRoot := w.teamRootOf(w.bob, east)
	if view := w.open(dee, eastRoot); view.Role != "editor" {
		t.Errorf("TF-4: Dee is an editor of the team she runs: %s", view.Role)
	}
	expectCode(t, w.get(mo, folderPath(eastRoot)), http.StatusNotFound, "TF-4: the parent team's manager does not see a sub-team's folder")
	expectCode(t, w.get(w.ann, folderPath(eastRoot)), http.StatusNotFound, "TF-4: nor does the parent team's member")

	// Somebody who stops running the team stops being its editor.
	w.exec(`UPDATE teams SET manager_id = NULL WHERE id = $1`, sales)
	expectCode(t, w.get(mo, folderPath(root)), http.StatusNotFound, "TF-4: Mo, no longer its manager, gets 404")
	if hasID(teamIDs(w.spacesOf(mo).Teams), sales) {
		t.Error("TF-4: and is no longer given it")
	}
	expectCode(t, w.get(mo, itemPath(mine.ID)), http.StatusOK, "TF-4: he still owns what he uploaded")
}

// TF-5: every active member can list and download from the organization
// folder and is refused (403) changing it, unless granted editor; its editors
// (holders of storage.manage) share parts of it with people or teams.
func TestTF5EveryMemberReadsTheOrganizationFolder(t *testing.T) {
	w := newTeamWorld(t)
	orgRoot := w.spacesOf(w.ann).Organization
	if view := w.open(w.hal, orgRoot); view.Role != "editor" || view.Folder.Name != "Test Org" {
		t.Fatalf("TF-5: Hal, holding storage.manage, is an editor of the organization folder, named after it: %s %q", view.Role, view.Folder.Name)
	}
	policy := w.upload(w.hal, orgRoot, "policy.txt", []byte("be kind"))
	policies := w.mkdir(w.hal, orgRoot, "Policies")
	handbook := w.mkdir(w.hal, orgRoot, "Handbook")

	view := w.open(w.ann, orgRoot)
	if view.Role != "viewer" || !view.has("policy.txt") || !view.has("Policies") {
		t.Fatalf("TF-5: Ann lists the organization folder as a viewer: %s", view.Role)
	}
	if got := view.child(t, "policy.txt"); got.Role != "viewer" {
		t.Errorf("TF-5: and its files: %+v", got)
	}
	rec := w.get(w.ann, linkPath(policy.ID))
	expectCode(t, rec, http.StatusOK, "TF-5: Ann's link to a file in the organization folder")
	if code, body := w.fetch(decode[linkJSON](t, rec).URL); code != http.StatusOK || !bytes.Equal(body, []byte("be kind")) {
		t.Errorf("TF-5: Ann downloads it: %d %q", code, body)
	}

	for _, c := range []struct {
		what string
		rec  func() int
	}{
		{"upload into it", func() int { return w.ask(w.ann, orgRoot, "mine.txt", 3).Code }},
		{"make a folder in it", func() int {
			return w.do(w.ann, http.MethodPost, "/api/drive/folders", map[string]any{"parentId": orgRoot, "name": "Mine"}).Code
		}},
		{"rename a file in it", func() int { return w.rename(w.ann, policy.ID, "mine.txt").Code }},
		{"trash a file in it", func() int { return w.trash(w.ann, policy.ID).Code }},
		{"upload into a folder in it", func() int { return w.ask(w.ann, policies.ID, "mine.txt", 3).Code }},
		{"share a folder in it", func() int { return w.putSharing(w.ann, policies.ID, "none", toUser(w.bob, "viewer")).Code }},
	} {
		if code := c.rec(); code != http.StatusForbidden {
			t.Errorf("TF-5: Ann may not %s: want 403, got %d", c.what, code)
		}
	}

	// Hal gives Ann editor on Policies, and a team editor on Handbook.
	w.share(w.hal, policies.ID, "none", toUser(w.ann, "editor"))
	w.upload(w.ann, policies.ID, "leave.txt", bytesOf(10))
	expectCode(t, w.ask(w.ann, orgRoot, "mine.txt", 3), http.StatusForbidden, "TF-5: Ann is still a viewer of the rest")
	hr := w.team("HR", w.bob)
	w.share(w.hal, handbook.ID, "none", toTeam(hr, "editor"))
	w.upload(w.bob, handbook.ID, "chapter 1.txt", bytesOf(10))
	expectCode(t, w.ask(w.cy, handbook.ID, "mine.txt", 3), http.StatusForbidden, "TF-5: Cy, not on HR, is a viewer of Handbook")
	expectCode(t, w.get(w.cy, folderPath(handbook.ID)), http.StatusOK, "TF-5: whom Cy still reads")

	// The organization folder's root has no link access to give.
	expectCode(t, w.putSharing(w.hal, orgRoot, "viewer"), http.StatusBadRequest, "TF-5: link access on the organization root")

	// The organization's owner is an editor too.
	if view := w.open(w.org.OwnerID, orgRoot); view.Role != "editor" {
		t.Errorf("TF-5: the organization's owner is an editor of its folder: %s", view.Role)
	}
}

// TF-6: a holder of storage.manage who is not on a team and does not run it
// gets 404 for that team folder and every item in it, sees its size in
// GET /storage/teams, is an editor of the organization folder, and gets 404 on
// anybody's My files.
func TestTF6AnAdministratorSeesATeamFoldersSizeButNotItsContents(t *testing.T) {
	w := newTeamWorld(t)
	sales := w.team("Sales", w.ann, w.bob)
	east := w.teamUnder("Sales East", nil, ptr(sales), w.ann)
	root := w.teamRootOf(w.ann, sales)
	q1 := w.mkdir(w.ann, root, "Q1")
	a := w.upload(w.ann, root, "a.txt", bytesOf(100))
	b := w.upload(w.bob, q1.ID, "b.txt", bytesOf(200))
	binned := w.upload(w.bob, root, "binned.txt", bytesOf(50))
	expectCode(t, w.trash(w.bob, binned.ID), http.StatusOK, "trash a file in the team folder")
	w.upload(w.ann, w.teamRootOf(w.ann, east), "east.txt", bytesOf(7))
	annsOwn := w.upload(w.ann, w.root(w.ann), "private.txt", bytesOf(1000))

	if got := w.spacesOf(w.hal).Teams; len(got) != 0 {
		t.Errorf("TF-6: Hal is given no team folder: %+v", got)
	}
	for _, path := range []string{
		folderPath(root), itemPath(root), folderPath(q1.ID), itemPath(a.ID), linkPath(a.ID), linkPath(b.ID),
		itemPath(binned.ID), itemPath(q1.ID) + "/zip", itemPath(a.ID) + "/sharing",
		folderPath(w.root(w.ann)), itemPath(annsOwn.ID), linkPath(annsOwn.ID),
	} {
		expectCode(t, w.get(w.hal, path), http.StatusNotFound, "TF-6: Hal GET "+path)
	}
	expectCode(t, w.ask(w.hal, root, "x.txt", 3), http.StatusNotFound, "TF-6: Hal uploads into the team folder")
	if got := w.search(w.hal, "txt"); len(got) != 0 {
		t.Errorf("TF-6: Hal finds nothing in the team folder or Ann's My files: %v", foundNames(got))
	}

	// The size, trash included, and nothing from the sub-team or anybody's My files.
	teams := w.storageTeams(w.hal)
	if got, ok := folderBytesOf(teams, sales); !ok || got != 350 {
		t.Errorf("TF-6: Sales's folder holds 350 bytes, its trash included: %d (listed %v)", got, ok)
	}
	if got, ok := folderBytesOf(teams, east); !ok || got != 7 {
		t.Errorf("TF-6: Sales East's folder holds its own 7 bytes: %d (listed %v)", got, ok)
	}
	expectCode(t, w.call(w.ann, http.MethodGet, "/api/storage/teams", nil), http.StatusForbidden, "TF-6: a member without storage.manage")

	// Hal is an editor of the organization folder.
	orgRoot := w.spacesOf(w.hal).Organization
	put := w.upload(w.hal, orgRoot, "policy.txt", bytesOf(10))
	if put.Role != "owner" {
		t.Errorf("TF-6: Hal owns what he puts in the organization folder: %+v", put)
	}

	// Once Hal is on the team he sees it, like anybody else.
	w.joinTeam(sales, w.hal)
	expectCode(t, w.get(w.hal, folderPath(root)), http.StatusOK, "TF-6: Hal on the team opens its folder")
	w.leaveTeam(sales, w.hal)
	expectCode(t, w.get(w.hal, folderPath(root)), http.StatusNotFound, "TF-6: and off it, no longer")
}

// TF-7: renaming a team renames its folder's root; the folder's items are
// unchanged.
func TestTF7RenamingATeamRenamesItsFolder(t *testing.T) {
	w := newTeamWorld(t)
	sales := w.team("Sales", w.ann)
	root := w.teamRootOf(w.ann, sales)
	q1 := w.mkdir(w.ann, root, "Q1")
	file := w.upload(w.ann, q1.ID, "numbers.txt", bytesOf(30))
	before := w.open(w.ann, root)

	rec := w.call(w.org.OwnerID, http.MethodPatch, "/api/teams/"+sales.String(), map[string]any{"name": "Revenue"})
	expectCode(t, rec, http.StatusOK, "PATCH /teams/:id")

	got := w.spacesOf(w.ann).Teams
	if len(got) != 1 || got[0].Name != "Revenue" || got[0].RootID != root {
		t.Errorf("TF-7: the space is called Revenue, with the same root: %+v", got)
	}
	after := w.open(w.ann, root)
	if after.Folder.Name != "Revenue" || after.Path[0].Name != "Revenue" {
		t.Errorf("TF-7: the root is called Revenue: %q, path %+v", after.Folder.Name, after.Path)
	}
	if len(after.Items) != len(before.Items) || after.child(t, "Q1").ID != q1.ID {
		t.Errorf("TF-7: what is in the folder is unchanged: %+v", after.Items)
	}
	inside := w.open(w.ann, q1.ID)
	if inside.Path[0].Name != "Revenue" || inside.child(t, "numbers.txt").ID != file.ID {
		t.Errorf("TF-7: below it, the path starts at Revenue and the file is where it was: %+v", inside.Path)
	}
	if w.keyOf(file.ID) == "" || !w.stored(w.keyOf(file.ID)) {
		t.Error("TF-7: no bytes moved")
	}
	if got := w.search(w.ann, "numbers"); len(got) != 1 || got[0].Path[0].Name != "Revenue" {
		t.Errorf("TF-7: search shows the new name in the path: %+v", got)
	}
}

// TF-9: a team folder's root cannot be renamed through Drive, moved or
// trashed, and has no link access; nor can the organization folder's root.
func TestTF9ATeamFoldersRootCannotBeRenamedMovedTrashedOrLinked(t *testing.T) {
	w := newTeamWorld(t)
	mo := w.person("Mo Manager", "member")
	sales := w.teamUnder("Sales", ptr(mo), nil, w.ann)
	root := w.teamRootOf(w.ann, sales)
	inside := w.mkdir(w.ann, root, "Inside")

	for _, who := range []uuid.UUID{w.ann, mo} {
		expectCode(t, w.rename(who, root, "Ours"), http.StatusBadRequest, "TF-9: rename the team root")
		expectCode(t, w.move(who, inside.ID, root), http.StatusBadRequest, "TF-9: move the team root into its own folder")
		expectCode(t, w.move(who, w.root(who), root), http.StatusBadRequest, "TF-9: move the team root into My files")
		expectCode(t, w.trash(who, root), http.StatusBadRequest, "TF-9: trash the team root")
		expectCode(t, w.putSharing(who, root, "viewer"), http.StatusBadRequest, "TF-9: link access on the team root")
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE id = $1 AND parent_id IS NULL AND trashed_at IS NULL AND name = 'Sales' AND link_access = 'none'`, root); n != 1 {
		t.Error("TF-9: the team root is untouched")
	}

	orgRoot := w.spacesOf(w.hal).Organization
	expectCode(t, w.rename(w.hal, orgRoot, "Ours"), http.StatusBadRequest, "TF-9: rename the organization root")
	expectCode(t, w.trash(w.hal, orgRoot), http.StatusBadRequest, "TF-9: trash the organization root")
	expectCode(t, w.move(w.hal, w.root(w.hal), orgRoot), http.StatusBadRequest, "TF-9: move the organization root")
}

// FS-1, team folder half: "budg" finds Budget 2026.xlsx in a team folder the
// caller is directly on, or runs, with its path from the team's root and their
// role; not in the folder of a team they are not on, nor of a sub-team.
func TestFS1SearchFindsItInATeamFolderYouAreOn(t *testing.T) {
	w := newTeamWorld(t)
	mo := w.person("Mo Manager", "member")
	sales := w.teamUnder("Sales", ptr(mo), nil, w.ann, w.bob)
	east := w.teamUnder("Sales East", nil, ptr(sales), w.cy)
	root := w.teamRootOf(w.ann, sales)
	plans := w.mkdir(w.ann, root, "Plans")
	budget := w.upload(w.ann, plans.ID, "Budget 2026.xlsx", bytesOf(40))
	binned := w.upload(w.ann, root, "Budget draft.xlsx", bytesOf(10))
	expectCode(t, w.trash(w.ann, binned.ID), http.StatusOK, "trash a file")
	eastFile := w.upload(w.cy, w.teamRootOf(w.cy, east), "Budget east.xlsx", bytesOf(10))

	for _, who := range []uuid.UUID{w.ann, w.bob, mo} {
		got := w.search(who, "budg")
		if len(got) != 1 || got[0].ID != budget.ID {
			t.Errorf("FS-1: %s finds the one live budget in Sales's folder: %v", who, foundNames(got))
			continue
		}
		var path []string
		for _, c := range got[0].Path {
			path = append(path, c.Name)
		}
		if strings.Join(path, "/") != "Sales/Plans" || got[0].Path[0].ID != root {
			t.Errorf("FS-1: its path runs from the team's root: %v", got[0].Path)
		}
		wantRole := "editor"
		if who == w.ann {
			wantRole = "owner"
		}
		if got[0].Role != wantRole {
			t.Errorf("FS-1: role %q, want %q", got[0].Role, wantRole)
		}
	}
	if got := w.search(w.cy, "budg"); len(got) != 1 || got[0].ID != eastFile.ID {
		t.Errorf("FS-1: Cy, on Sales East only, finds Sales East's budget and not Sales's: %v", foundNames(got))
	}
	if got := w.search(w.hal, "budg"); len(got) != 0 {
		t.Errorf("FS-1: Hal, on no team, finds nothing: %v", foundNames(got))
	}
	// Off the team, Bob no longer finds it.
	w.leaveTeam(sales, w.bob)
	if got := w.search(w.bob, "budg"); len(got) != 0 {
		t.Errorf("FS-1: off the team Bob finds nothing: %v", foundNames(got))
	}
}

// Migration 0072 adds drive_items.handed_over_from_team: nullable, naming a
// team, and cleared when that team's row is deleted.
func TestMigration0072HoldsTheRules(t *testing.T) {
	matches, err := filepath.Glob(filepath.Join("..", "..", "migrations", "0072_*.up.sql"))
	if err != nil || len(matches) != 1 || filepath.Base(matches[0]) != "0072_drive_team_handover.up.sql" {
		t.Fatalf("one migration 0072_drive_team_handover.up.sql, found %v (%v)", matches, err)
	}
	if _, err := os.Stat(strings.Replace(matches[0], ".up.sql", ".down.sql", 1)); err != nil {
		t.Errorf("and its down migration: %v", err)
	}

	w := newTeamWorld(t)
	var dataType, nullable string
	if err := w.pool.QueryRow(w.ctx(), `
		SELECT data_type, is_nullable FROM information_schema.columns
		WHERE table_name = 'drive_items' AND column_name = 'handed_over_from_team'`).Scan(&dataType, &nullable); err != nil {
		t.Fatalf("drive_items.handed_over_from_team: %v", err)
	}
	if dataType != "uuid" || nullable != "YES" {
		t.Errorf("a nullable uuid: %s, nullable %s", dataType, nullable)
	}

	root := w.root(w.ann)
	sales := w.team("Sales")
	folder := w.mkdir(w.ann, root, "From Sales")
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE id = $1 AND handed_over_from_team IS NULL`, folder.ID); n != 1 {
		t.Error("an item made in Drive comes from no team")
	}
	w.exec(`UPDATE drive_items SET handed_over_from_team = $2 WHERE id = $1`, folder.ID, sales)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE drive_items SET handed_over_from_team = $2 WHERE id = $1`, folder.ID, uuid.New()); err == nil {
		t.Error("handed_over_from_team names a team that exists")
	}
	w.exec(`DELETE FROM team_members WHERE team_id = $1`, sales)
	w.exec(`DELETE FROM teams WHERE id = $1`, sales)
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE id = $1 AND handed_over_from_team IS NULL`, folder.ID); n != 1 {
		t.Error("deleting the team's row keeps the item and clears handed_over_from_team (ON DELETE SET NULL)")
	}
}
