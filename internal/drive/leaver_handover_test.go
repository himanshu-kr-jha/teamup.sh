package drive

// Drive stage 7: deactivating somebody hands their Drive files over. Written
// before the build, from .scratch/drive/spec.md section 7, criteria HO-1 to
// HO-15; the names the spec does not fix are in
// .scratch/drive/stage-7-test-contract.md. A hand-over forced to fail half
// way (HO-12) and the default receiver on a deeper org chart are in
// internal/org/leaver_handover_test.go, with a stand-in Drive.

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

const leaverAction = "storage.handover"

// GET /users/:id/handover says what deactivating somebody would hand over,
// to whom by default, and who could receive it with what they use, without
// making or moving anything.
func TestTheLeaverHandoverSaysWhatWouldMoveAndToWhom(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	w.setQuota(a.mo, 5000)
	gone := w.person("Gus Gone", "member")
	w.deactivate(gone)
	before := w.count(`SELECT COUNT(*) FROM drive_items`)

	got := w.userHandover(w.org.OwnerID, a.id)
	if got.DefaultReceiverID != a.mo {
		t.Errorf("Asha's manager by default: %s", got.DefaultReceiverID)
	}
	if got.FileCount != ashaFiles || got.Bytes != ashaBytes {
		t.Errorf("the files Asha owns anywhere, trash included, and not Bob's file in her folder: %d files, %d bytes", got.FileCount, got.Bytes)
	}
	if after := w.count(`SELECT COUNT(*) FROM drive_items`); after != before {
		t.Errorf("asking moves and makes nothing: %d items, then %d", before, after)
	}

	// Every active member but Asha may receive, by name, with what they use.
	var names []string
	seen := map[uuid.UUID]receiverJSON{}
	for _, r := range got.Receivers {
		names = append(names, r.Name)
		seen[r.ID] = r
	}
	want := []string{"Ann Archer", "Bob Baker", "Cy Cooper", "Hal Admin", "Mo Manager", "Olivia Owner"}
	if strings.Join(names, "|") != strings.Join(want, "|") {
		t.Errorf("the receivers, by name, without Asha and without Gus who left: %v", names)
	}
	if _, ok := seen[a.id]; ok {
		t.Error("Asha cannot receive her own files")
	}
	if mo := seen[a.mo]; mo.UsedBytes != 0 || mo.QuotaBytes == nil || *mo.QuotaBytes != 5000 {
		t.Errorf("Mo's usage and quota, for the dialog's warning: %+v", mo)
	}
	if bob := seen[w.bob]; bob.UsedBytes != bobTxtBytes+10 || bob.QuotaBytes == nil {
		t.Errorf("Bob's usage counts bob.txt and bobs.txt: %+v", bob)
	}

	// Somebody with no Drive files has nothing to hand over, and asking makes no root.
	nil0 := w.person("Nia Nothing", "member")
	if got := w.userHandover(w.org.OwnerID, nil0); got.FileCount != 0 || got.Bytes != 0 {
		t.Errorf("nothing to hand over: %+v", got)
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE space_user_id = $1`, nil0); n != 0 {
		t.Errorf("asking makes no My files root: %d", n)
	}

	// Somebody who does not exist, has left, or is in another organization is not found.
	other := testsupport.SeedOrg(t, w.pool)
	for _, who := range []uuid.UUID{uuid.New(), gone, other.OwnerID} {
		if rec := w.call(w.org.OwnerID, http.MethodGet, "/api/users/"+who.String()+"/handover", nil); rec.Code != http.StatusNotFound {
			t.Errorf("GET /users/%s/handover: want 404, got %d", who, rec.Code)
		}
	}
}

// HO-1: deactivating Asha, whose manager is Mo, without filesTo moves her My
// files tree into Mo's My files under a folder "Asha Patel", same structure,
// and every moved file she owned is owned by Mo.
func TestHO1DeactivatingHandsMyFilesToTheManager(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	keys := map[uuid.UUID]string{a.plan.ID: w.keyOf(a.plan.ID), a.q1.ID: w.keyOf(a.q1.ID), a.oldTxt.ID: w.keyOf(a.oldTxt.ID), a.bobTxt: w.keyOf(a.bobTxt)}

	rec := w.leave(w.org.OwnerID, a.id, "")
	expectCode(t, rec, http.StatusOK, "HO-1: DELETE /users/:id")
	if got := decode[struct {
		Message string `json:"message"`
	}](t, rec); got.Message != "deactivated" {
		t.Errorf("HO-1: the answer is as before: %+v", got)
	}
	if w.active(a.id) {
		t.Fatal("HO-1: Asha is deactivated")
	}

	handed := w.handOverFolder(a.mo, ashaName)
	if handed.Kind != "folder" || handed.Role != "owner" {
		t.Errorf("HO-1: Mo owns the folder %s: %+v", ashaName, handed)
	}
	if handed.HandedOverFrom == nil || handed.HandedOverFrom.ID != a.id || handed.HandedOverFrom.Name != ashaName {
		t.Errorf("HO-1: the folder says it came from Asha: %+v", handed.HandedOverFrom)
	}
	if handed.HandedOverFromTeam != nil {
		t.Errorf("HO-1: and from no team: %+v", handed.HandedOverFromTeam)
	}

	top := w.folder(a.mo, handed.ID)
	if names := strings.Join(top.names(), "|"); names != "Reports|bob.txt|plan.txt" {
		t.Errorf("HO-1: the top of her My files, out of the trash, folders first: %s", names)
	}
	if len(top.Path) != 2 || top.Path[0].Name != "My files" || top.Path[1].Name != ashaName {
		t.Errorf("HO-1: it sits in Mo's My files: %+v", top.Path)
	}
	if top.in(t, "Reports").ID != a.reports.ID || top.in(t, "plan.txt").ID != a.plan.ID {
		t.Error("HO-1: the items keep their ids, so links to them keep working")
	}
	reports := w.folder(a.mo, a.reports.ID)
	if names := strings.Join(reports.names(), "|"); names != "Old|q1.txt" {
		t.Errorf("HO-1: Reports holds what it held: %s", names)
	}
	if reports.Folder.Role != "owner" || reports.in(t, "q1.txt").Role != "owner" || reports.in(t, "Old").Role != "owner" {
		t.Errorf("HO-1: Mo owns what Asha owned: %+v", reports)
	}
	plan := top.in(t, "plan.txt")
	if plan.OwnerName != "Mo Manager" || plan.HandedOverFrom == nil || plan.HandedOverFrom.ID != a.id {
		t.Errorf("HO-1: plan.txt is Mo's now, from Asha: %+v", plan)
	}
	if got := w.item(a.mo, a.q1.ID); got.OwnerName != "Mo Manager" || got.HandedOverFrom == nil || got.HandedOverFrom.Name != ashaName {
		t.Errorf("HO-1: GET /drive/items/:id says so too: %+v", got)
	}

	// Every file she owned is Mo's; nothing is left in her My files.
	if n := w.ownedBy(a.id); n != 0 {
		t.Errorf("HO-1: Asha owns nothing any more: %d items", n)
	}
	if n := w.leftInMyFiles(a.id); n != 0 {
		t.Errorf("HO-1: nothing is left in Asha's My files: %d items", n)
	}
	for _, id := range []uuid.UUID{a.plan.ID, a.q1.ID, a.oldTxt.ID, a.reports.ID, a.old.ID} {
		if w.ownerOf(id) != a.mo {
			t.Errorf("HO-1: %s is Mo's", id)
		}
	}
	// Every item moved or re-owned says it came from Asha: the folder, the
	// six items of her tree, team.txt and Drafts.
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE handed_over_from = $1`, a.id); n != 9 {
		t.Errorf("HO-1: 9 items are marked as from Asha, found %d", n)
	}
	// Bytes stay where they were.
	for id, key := range keys {
		if w.keyOf(id) != key || !w.stored(key) {
			t.Errorf("HO-1: %s keeps its key and its bytes", id)
		}
	}
	// What was never handed over says nothing.
	if got := w.item(w.bob, a.bobs.ID); got.HandedOverFrom != nil || got.HandedOverFromTeam != nil {
		t.Errorf("HO-1: an ordinary item comes from nobody: %+v", got)
	}
}

// HO-2: with filesTo = Cy, the files go to Cy instead.
func TestHO2FilesToChoosesTheReceiver(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()

	expectCode(t, w.leave(w.org.OwnerID, a.id, w.cy.String()), http.StatusOK, "HO-2: DELETE /users/:id?filesTo=Cy")
	handed := w.handOverFolder(w.cy, ashaName)
	if names := strings.Join(w.folder(w.cy, handed.ID).names(), "|"); names != "Reports|bob.txt|plan.txt" {
		t.Errorf("HO-2: Cy has Asha's My files: %s", names)
	}
	if w.folder(a.mo, w.root(a.mo)).holds(ashaName) {
		t.Error("HO-2: Mo, her manager, does not")
	}
	for _, id := range []uuid.UUID{a.plan.ID, a.q1.ID, a.oldTxt.ID, a.teamTxt.ID} {
		if w.ownerOf(id) != w.cy {
			t.Errorf("HO-2: %s is Cy's", id)
		}
	}
	if got := w.used(w.cy); got != ashaBytes {
		t.Errorf("HO-2: Cy's usage is what Asha owned: %d", got)
	}
	if got := w.used(a.mo); got != 0 {
		t.Errorf("HO-2: Mo's is unchanged: %d", got)
	}
}

// HO-3: with Mo already having a folder of Asha's name, the new one is "Asha Patel (2)".
func TestHO3TheFolderNameIsNumberedWhenTaken(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	taken := w.mkdir(a.mo, w.root(a.mo), "asha PATEL")
	w.forgetNotes()

	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "HO-3: DELETE /users/:id")
	mine := w.folder(a.mo, w.root(a.mo))
	if mine.in(t, "asha PATEL").ID != taken.ID {
		t.Error("HO-3: Mo's own folder is untouched")
	}
	numbered := mine.in(t, ashaName+" (2)")
	if !w.folder(a.mo, numbered.ID).holds("plan.txt") {
		t.Errorf("HO-3: Asha's files are in %s (2)", ashaName)
	}
	if got := w.notes.to(a.mo); len(got) != 1 || got[0].title != "Asha Patel's files are now in your Drive, in the folder Asha Patel (2)." {
		t.Errorf("HO-3: the notification names the folder as it is called: %+v", got)
	}
}

// HO-4: Asha's file in a team folder stays in the team folder and is owned by
// Mo afterwards; so is the folder she made there.
func TestHO4AFileInATeamFolderStaysAndChangesOwner(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	annUsed := w.used(w.ann)

	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "HO-4: DELETE /users/:id")
	if w.parentOf(a.teamTxt.ID) != a.teamRoot || w.parentOf(a.drafts.ID) != a.teamRoot {
		t.Error("HO-4: team.txt and Drafts stay in the Sales team folder")
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE id IN ($1, $2) AND space_kind = 'team' AND space_team_id = $3`, a.teamTxt.ID, a.drafts.ID, a.sales); n != 2 {
		t.Errorf("HO-4: still in the team's space: %d of 2", n)
	}
	team := w.folder(w.ann, a.teamRoot)
	got := team.in(t, "team.txt")
	if got.OwnerName != "Mo Manager" || got.HandedOverFrom == nil || got.HandedOverFrom.ID != a.id {
		t.Errorf("HO-4: Ann sees team.txt as Mo's, from Asha: %+v", got)
	}
	if got.Role != "editor" {
		t.Errorf("HO-4: Ann is still an editor of it, as a member of Sales: %s", got.Role)
	}
	if w.ownerOf(a.drafts.ID) != a.mo {
		t.Error("HO-4: the folder Asha made in the team folder is Mo's")
	}
	if mine := w.item(a.mo, a.teamTxt.ID); mine.Role != "owner" {
		t.Errorf("HO-4: Mo owns team.txt: %s", mine.Role)
	}
	if w.used(w.ann) != annUsed {
		t.Errorf("HO-4: Ann's usage is unchanged: %d -> %d", annUsed, w.used(w.ann))
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE parent_id = $1 AND owner_id = $2 AND kind = 'folder'`, w.root(a.mo), a.mo); n != 1 {
		t.Errorf("HO-4: the team folder's files make no folder of their own in Mo's My files: %d folders", n)
	}
}

// HO-5: a file Asha shared with Cy, and a file with link access "viewer", both
// still open for Cy after the hand-over.
func TestHO5SharedLinksKeepWorking(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()

	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "HO-5: DELETE /users/:id")
	for _, c := range []struct {
		name string
		id   uuid.UUID
		size int
	}{{"plan.txt, shared with Cy", a.plan.ID, 100}, {"q1.txt, link access viewer", a.q1.ID, 200}} {
		rec := w.get(w.cy, linkPath(c.id))
		expectCode(t, rec, http.StatusOK, "HO-5: Cy's link to "+c.name)
		if code, body := w.fetch(decode[linkJSON](t, rec).URL); code != http.StatusOK || !bytes.Equal(body, bytesOf(c.size)) {
			t.Errorf("HO-5: %s downloads: %d, %d bytes", c.name, code, len(body))
		}
		if got := w.item(w.cy, c.id); got.Role != "viewer" {
			t.Errorf("HO-5: Cy is a viewer of %s: %s", c.name, got.Role)
		}
	}
	// Anybody in the organization still opens the link-access file.
	expectCode(t, w.get(w.hal, linkPath(a.q1.ID)), http.StatusOK, "HO-5: Hal's link to q1.txt")
	if got := w.sharing(a.mo, a.q1.ID); got.LinkAccess != "viewer" || got.Owner.ID != a.mo {
		t.Errorf("HO-5: q1.txt's link access stayed, and Mo owns it: %+v", got)
	}
	// Cy does not see the rest of what Asha had.
	expectCode(t, w.get(w.cy, folderPath(a.reports.ID)), http.StatusNotFound, "HO-5: Cy opens Reports")
}

// HO-6: grants to Asha are gone; grants Asha gave remain.
func TestHO6GrantsToTheLeaverGoAndGrantsTheyGaveStay(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	team := w.team("Readers", a.id)
	w.share(w.bob, a.bobs.ID, "none", toUser(a.id, "editor"), toTeam(team, "viewer"))

	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "HO-6: DELETE /users/:id")
	if n := w.count(`SELECT COUNT(*) FROM drive_grants WHERE user_id = $1`, a.id); n != 0 {
		t.Errorf("HO-6: no grant to Asha is left: %d", n)
	}
	got := w.sharing(w.bob, a.bobs.ID)
	if g := got.grantFor(a.id); g != nil {
		t.Errorf("HO-6: Bob's file no longer lists Asha: %+v", g)
	}
	if g := got.grantFor(team); g == nil || g.Role != "viewer" {
		t.Errorf("HO-6: a grant to a team Asha was on stays: %+v", got.Grants)
	}
	if g := w.sharing(a.mo, a.plan.ID).grantFor(w.cy); g == nil || g.Role != "viewer" || g.Inherited {
		t.Errorf("HO-6: the grant Asha gave Cy on plan.txt stays: %+v", g)
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_grants WHERE item_id = $1 AND user_id = $2 AND granted_by = $3`, a.plan.ID, w.cy, a.id); n != 1 {
		t.Errorf("HO-6: and still says Asha gave it: %d", n)
	}
	for _, n := range w.notes.to(a.id) {
		if n.kind == "drive.handover" {
			t.Errorf("HO-6: Asha, who left, is told nothing of the hand-over: %+v", n)
		}
	}
}

// HO-7: a file owned by Bob inside Asha's My files moves with the folder and
// still counts against Bob.
func TestHO7SomebodyElsesFileMovesAndKeepsItsOwner(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	bobUsed := w.used(w.bob)

	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "HO-7: DELETE /users/:id")
	handed := w.handOverFolder(a.mo, ashaName)
	got := w.folder(a.mo, handed.ID).in(t, "bob.txt")
	if got.ID != a.bobTxt || got.OwnerName != "Bob Baker" || got.Role != "editor" {
		t.Errorf("HO-7: bob.txt moved, still Bob's, and Mo edits it: %+v", got)
	}
	if w.ownerOf(a.bobTxt) != w.bob {
		t.Error("HO-7: bob.txt is still owned by Bob")
	}
	if got.HandedOverFrom == nil || got.HandedOverFrom.ID != a.id {
		t.Errorf("HO-7: it came with Asha's files: %+v", got.HandedOverFrom)
	}
	if w.used(w.bob) != bobUsed {
		t.Errorf("HO-7: Bob's usage is unchanged: %d -> %d", bobUsed, w.used(w.bob))
	}
	if w.used(a.mo) != ashaBytes {
		t.Errorf("HO-7: Mo's usage counts Asha's files and not Bob's: %d", w.used(a.mo))
	}
	expectCode(t, w.get(w.bob, itemPath(a.bobTxt)), http.StatusOK, "HO-7: Bob still opens his file")
}

// HO-8: Asha's trashed items move still trashed, with the same trashed_at, and
// Mo can restore them into the hand-over folder.
func TestHO8TrashedItemsMoveStillTrashed(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	when := w.trashedAt(a.oldTxt.ID)
	if when == nil {
		t.Fatal("old.txt is in the trash before the hand-over")
	}
	var deletesOn string
	for _, it := range w.trashList(a.id) {
		if it.ID == a.oldTxt.ID && it.DeletesOn != nil {
			deletesOn = it.DeletesOn.UTC().String()
		}
	}

	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "HO-8: DELETE /users/:id")
	after := w.trashedAt(a.oldTxt.ID)
	if after == nil || !after.Equal(*when) {
		t.Errorf("HO-8: old.txt is still in the trash, trashed when it was: %v, then %v", when, after)
	}
	handed := w.handOverFolder(a.mo, ashaName)
	if w.folder(a.mo, handed.ID).holds("old.txt") {
		t.Error("HO-8: old.txt is not listed in the folder while in the trash")
	}
	var found bool
	for _, it := range w.trashList(a.mo) {
		if it.ID == a.oldTxt.ID {
			found = true
			if it.DeletesOn == nil || it.DeletesOn.UTC().String() != deletesOn {
				t.Errorf("HO-8: with the same days left: %v, was %s", it.DeletesOn, deletesOn)
			}
		}
	}
	if !found {
		t.Fatal("HO-8: old.txt is in Mo's trash")
	}

	rec := w.restore(a.mo, a.oldTxt.ID)
	expectCode(t, rec, http.StatusOK, "HO-8: Mo restores old.txt")
	if w.parentOf(a.oldTxt.ID) != handed.ID {
		t.Errorf("HO-8: old.txt is restored into %s", ashaName)
	}
	if !w.folder(a.mo, handed.ID).holds("old.txt") {
		t.Error("HO-8: and is listed there")
	}
}

// HO-9: Mo's usage rises by Asha's Drive bytes, trash included, even past his
// quota; nothing is deleted; Mo is then full.
func TestHO9TheReceiverMayGoOverQuota(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	mine := w.upload(a.mo, w.root(a.mo), "mine.txt", bytesOf(100))
	w.setQuota(a.mo, 500)
	before := w.itemIDs()

	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "HO-9: DELETE /users/:id, though Mo has room for only 400 bytes")
	if got := w.used(a.mo); got != 100+ashaBytes {
		t.Errorf("HO-9: Mo's usage is his 100 bytes and Asha's 750: %d", got)
	}
	if got := w.me(a.mo).State; got != "full" {
		t.Errorf("HO-9: Mo is full: %s", got)
	}
	for _, id := range before {
		if !w.exists(id) {
			t.Errorf("HO-9: nothing is deleted, but %s is gone", id)
		}
	}
	if !w.exists(mine.ID) || !w.exists(a.oldTxt.ID) {
		t.Error("HO-9: Mo's own file and the trashed one are still there")
	}
	// Being full, Mo cannot upload more, as for anybody full.
	expectCode(t, w.ask(a.mo, w.root(a.mo), "more.txt", 1), http.StatusRequestEntityTooLarge, "HO-9: Mo uploads while full")
}

// HO-10: Asha's chat, task and meeting files stay in their conversations,
// count against nobody, and appear in formerMembersBytes.
func TestHO10ConversationFilesStayAndCountAsFormerMembers(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	sent := w.conversationFiles(a.id)
	rows := w.count(`SELECT COUNT(*) FROM attachments WHERE uploaded_by = $1 AND deleted_at IS NULL`, a.id) +
		w.count(`SELECT COUNT(*) FROM call_message_files WHERE uploaded_by_user = $1`, a.id)
	if got := w.formerMembersBytes(); got != 0 {
		t.Fatalf("nobody has left yet: %d", got)
	}

	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "HO-10: DELETE /users/:id")
	after := w.count(`SELECT COUNT(*) FROM attachments WHERE uploaded_by = $1 AND deleted_at IS NULL`, a.id) +
		w.count(`SELECT COUNT(*) FROM call_message_files WHERE uploaded_by_user = $1`, a.id)
	if after != rows || rows != 3 {
		t.Errorf("HO-10: her three conversation files stay where they were sent: %d, then %d", rows, after)
	}
	if got := w.formerMembersBytes(); got != sent {
		t.Errorf("HO-10: Former members is her conversation files, and none of her Drive files: %d, want %d", got, sent)
	}
	if w.listedOnStorage(a.id) {
		t.Error("HO-10: Asha is no longer a person on the Storage tab")
	}
	if got := w.used(a.mo); got != ashaBytes {
		t.Errorf("HO-10: Mo receives her Drive files only: %d", got)
	}
}

// HO-11: filesTo naming Asha, a deactivated member, a member of another
// organization, nobody, or not an id answers 400, and Asha is not deactivated.
func TestHO11FilesToMustBeAnotherActiveMember(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	gone := w.person("Gus Gone", "member")
	w.deactivate(gone)
	other := testsupport.SeedOrg(t, w.pool)
	w.forgetNotes()
	items := w.leftInMyFiles(a.id)

	for _, bad := range []struct{ what, to string }{
		{"Asha herself", a.id.String()},
		{"a deactivated member", gone.String()},
		{"a member of another organization", other.OwnerID.String()},
		{"nobody", uuid.NewString()},
		{"not an id", "mo"},
	} {
		rec := w.leave(w.org.OwnerID, a.id, bad.to)
		expectCode(t, rec, http.StatusBadRequest, "HO-11: filesTo "+bad.what)
		if got, want := errorOf(t, rec), "Choose an active member of your organization, other than the person leaving, to receive their Drive files."; got != want {
			t.Errorf("HO-11: filesTo %s: got %q, want %q", bad.what, got, want)
		}
		if !w.active(a.id) {
			t.Fatalf("HO-11: filesTo %s: Asha is not deactivated", bad.what)
		}
		if n := w.leftInMyFiles(a.id); n != items {
			t.Fatalf("HO-11: filesTo %s: her My files is as it was: %d items, then %d", bad.what, items, n)
		}
	}
	if n := w.ownedBy(a.id); n != 7 {
		t.Errorf("HO-11: Asha still owns her 7 items: %d", n)
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE handed_over_from IS NOT NULL AND org_id = $1`, w.org.ID); n != 0 {
		t.Errorf("HO-11: nothing is marked as handed over: %d", n)
	}
	if rows := w.audits(leaverAction); len(rows) != 0 {
		t.Errorf("HO-11: nothing is audited for a refusal: %+v", rows)
	}
	if got := w.notes.all(); len(got) != 0 {
		t.Errorf("HO-11: nobody is told of a refusal: %+v", got)
	}
}

// HO-13: Asha with no manager and no filesTo hands over to the administrator
// who deactivated her.
func TestHO13NoManagerGivesTheFilesToWhoDeactivates(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	w.exec(`UPDATE teams SET manager_id = NULL WHERE id = $1`, a.sales)

	if got := w.userHandover(w.org.OwnerID, a.id); got.DefaultReceiverID != w.org.OwnerID {
		t.Errorf("HO-13: no manager: the administrator asking: %s", got.DefaultReceiverID)
	}
	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "HO-13: DELETE /users/:id")
	handed := w.handOverFolder(w.org.OwnerID, ashaName)
	if !w.folder(w.org.OwnerID, handed.ID).holds("plan.txt") {
		t.Error("HO-13: the administrator has Asha's files")
	}
	if w.ownerOf(a.teamTxt.ID) != w.org.OwnerID {
		t.Error("HO-13: and owns her file in the team folder")
	}
	rows := w.audits(leaverAction)
	if len(rows) != 1 || rows[0].New["receiverId"] != w.org.OwnerID.String() {
		t.Errorf("HO-13: audited with the administrator as receiver: %+v", rows)
	}
}

// HO-14: one storage.handover audit row is written with the leaver, the
// receiver, the count and the bytes; Mo gets one notification.
func TestHO14TheHandoverIsAuditedAndTheReceiverTold(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	w.forgetNotes()

	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "HO-14: DELETE /users/:id")
	handed := w.handOverFolder(a.mo, ashaName)

	rows := w.audits(leaverAction)
	if len(rows) != 1 {
		t.Fatalf("HO-14: one %s row, found %d", leaverAction, len(rows))
	}
	r := rows[0]
	if r.ActorID == nil || *r.ActorID != w.org.OwnerID || r.ResourceType != "user" || r.ResourceID == nil || *r.ResourceID != a.id {
		t.Errorf("HO-14: the row names who deactivated Asha, and Asha: %+v", r)
	}
	if r.New["leaverId"] != a.id.String() || r.New["leaverName"] != ashaName || r.New["receiverId"] != a.mo.String() ||
		r.New["folderId"] != handed.ID.String() || r.New["fileCount"] != float64(ashaFiles) || r.New["bytes"] != float64(ashaBytes) {
		t.Errorf("HO-14: the row's new_value: %+v", r.New)
	}

	got := w.notes.to(a.mo)
	if len(got) != 1 {
		t.Fatalf("HO-14: Mo is told once: %+v", got)
	}
	n := got[0]
	if n.kind != "drive.handover" || n.org != w.org.ID || n.title != "Asha Patel's files are now in your Drive, in the folder Asha Patel." {
		t.Errorf("HO-14: the notification: %+v", n)
	}
	if n.data["itemId"] != handed.ID.String() || n.data["itemKind"] != "folder" {
		t.Errorf("HO-14: it opens the folder: %+v", n.data)
	}
	if all := w.notes.all(); len(all) != 1 {
		t.Errorf("HO-14: nobody else is told: %+v", all)
	}
}

// HO-15: without members.manage, GET /users/:id/handover and the
// deactivation answer 403, and nothing changes.
func TestHO15OnlyWhoeverManagesMembersHandsOver(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()

	for _, who := range []uuid.UUID{w.ann, a.mo} {
		if rec := w.call(who, http.MethodGet, "/api/users/"+a.id.String()+"/handover", nil); rec.Code != http.StatusForbidden {
			t.Errorf("HO-15: GET /users/:id/handover without members.manage: want 403, got %d", rec.Code)
		}
		if rec := w.leave(who, a.id, who.String()); rec.Code != http.StatusForbidden {
			t.Errorf("HO-15: DELETE /users/:id without members.manage: want 403, got %d", rec.Code)
		}
	}
	if !w.active(a.id) {
		t.Error("HO-15: Asha is still active")
	}
	if n := w.ownedBy(a.id); n != 7 {
		t.Errorf("HO-15: Asha still owns her 7 items: %d", n)
	}
	if rows := w.audits(leaverAction); len(rows) != 0 {
		t.Errorf("HO-15: nothing is audited: %+v", rows)
	}
}

// HO-18's server half: somebody with no Drive files is deactivated as before,
// and no folder, audit row or notification is made for them.
func TestALeaverWithNoDriveFilesHandsNothingOver(t *testing.T) {
	w := newLeaverWorld(t)
	mo := w.person("Mo Manager", "member")
	nia := w.person("Nia Nothing", "member")
	w.teamUnder("Support", ptr(mo), nil, nia)
	w.root(mo)
	w.forgetNotes()

	expectCode(t, w.leave(w.org.OwnerID, nia, ""), http.StatusOK, "DELETE /users/:id of somebody with no Drive files")
	if w.active(nia) {
		t.Error("Nia is deactivated")
	}
	if got := w.folder(mo, w.root(mo)); len(got.Items) != 0 {
		t.Errorf("no folder is made for Mo: %v", got.names())
	}
	if rows := w.audits(leaverAction); len(rows) != 0 {
		t.Errorf("no audit row: %+v", rows)
	}
	if got := w.notes.all(); len(got) != 0 {
		t.Errorf("nobody is told: %+v", got)
	}
}

// Deactivating a leaver hands over every file they own, whatever folder it is
// in: the receiver can open each one afterwards, even one in somebody else's
// folder that was shared with the leaver.
func TestAFileTheLeaverPutInSomebodyElsesFolderBecomesTheReceivers(t *testing.T) {
	w := newLeaverWorld(t)
	a := w.asha()
	shared := w.mkdir(w.bob, w.root(w.bob), "Shared work")
	w.share(w.bob, shared.ID, "none", toUser(a.id, "editor"))
	put := w.upload(a.id, shared.ID, "from asha.txt", bytesOf(60))

	expectCode(t, w.leave(w.org.OwnerID, a.id, ""), http.StatusOK, "DELETE /users/:id")
	if w.parentOf(put.ID) != shared.ID {
		t.Error("the file stays in Bob's folder")
	}
	if w.ownerOf(put.ID) != a.mo {
		t.Error("and is Mo's")
	}
	if got := w.item(a.mo, put.ID); got.Role != "owner" || got.HandedOverFrom == nil || got.HandedOverFrom.ID != a.id {
		t.Errorf("Mo opens it as its owner, and it says it came from Asha: %+v", got)
	}
	if got := w.used(a.mo); got != ashaBytes+60 {
		t.Errorf("and it counts against Mo: %d", got)
	}
}

// Migration 0073 adds drive_items.handed_over_from: nullable, naming a
// person, cleared if the person's row is ever really deleted.
func TestMigration0073HoldsTheRules(t *testing.T) {
	matches, err := filepath.Glob(filepath.Join("..", "..", "migrations", "0073_*.up.sql"))
	if err != nil || len(matches) != 1 || filepath.Base(matches[0]) != "0073_drive_leaver_handover.up.sql" {
		t.Fatalf("one migration 0073_drive_leaver_handover.up.sql, found %v (%v)", matches, err)
	}
	if _, err := os.Stat(strings.Replace(matches[0], ".up.sql", ".down.sql", 1)); err != nil {
		t.Errorf("and its down migration: %v", err)
	}

	w := newLeaverWorld(t)
	var dataType, nullable string
	if err := w.pool.QueryRow(w.ctx(), `
		SELECT data_type, is_nullable FROM information_schema.columns
		WHERE table_name = 'drive_items' AND column_name = 'handed_over_from'`).Scan(&dataType, &nullable); err != nil {
		t.Fatalf("drive_items.handed_over_from: %v", err)
	}
	if dataType != "uuid" || nullable != "YES" {
		t.Errorf("a nullable uuid: %s, nullable %s", dataType, nullable)
	}

	folder := w.mkdir(w.ann, w.root(w.ann), "From somebody")
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE id = $1 AND handed_over_from IS NULL`, folder.ID); n != 1 {
		t.Error("an item made in Drive comes from nobody")
	}
	// A person with no role and nothing else to their name, so their row can go.
	var leaver uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO users (org_id, name, email) VALUES ($1, 'Lee Left', $2) RETURNING id`,
		w.org.ID, "lee-"+uuid.NewString()[:6]+"@example.test").Scan(&leaver); err != nil {
		t.Fatalf("seed a person: %v", err)
	}
	w.exec(`UPDATE drive_items SET handed_over_from = $2 WHERE id = $1`, folder.ID, leaver)
	if _, err := w.pool.Exec(w.ctx(), `UPDATE drive_items SET handed_over_from = $2 WHERE id = $1`, folder.ID, uuid.New()); err == nil {
		t.Error("handed_over_from names a person who exists")
	}
	w.exec(`DELETE FROM users WHERE id = $1`, leaver)
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE id = $1 AND handed_over_from IS NULL`, folder.ID); n != 1 {
		t.Error("deleting the person's row keeps the item and clears handed_over_from (ON DELETE SET NULL)")
	}
}
