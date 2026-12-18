package drive

// Drive stage 4: teams, link access, other organizations, who may be given
// access, notifications and Shared with me.
// Written before the build, from .scratch/drive/spec.md section 4, criteria
// SH-7, SH-9 to SH-11, SH-13 and SH-15; the names the spec does not fix are in
// .scratch/drive/stage-4-test-contract.md.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// SH-7: a grant to a team follows the team: a member opens the item, somebody
// taken off the team loses it on their next request, and somebody added gets
// it on their next request.
func TestSH7ATeamGrantFollowsTheTeamsMembers(t *testing.T) {
	w := newShareWorld(t)
	a := w.annsShare()
	sales := w.team("Sales", w.cy)
	// A sub-team's members are not the team's direct members.
	testsupport.SeedTeam(t, w.pool, w.org, "Sales North", nil, &sales, w.hal)
	w.share(w.ann, a.shared, "none", toTeam(sales, "viewer"))

	if got := w.list(w.cy, a.shared).Role; got != "viewer" {
		t.Errorf("SH-7: Cy, on Sales, is a viewer, got %q", got)
	}
	expectCode(t, w.get(w.cy, linkPath(a.plan.ID)), http.StatusOK, "SH-7: Cy opens a file in it")
	expectCode(t, w.get(w.bob, folderPath(a.shared)), http.StatusNotFound, "SH-7: Bob, not on Sales, cannot")
	expectCode(t, w.get(w.hal, folderPath(a.shared)), http.StatusNotFound, "SH-7: Hal, on a sub-team of Sales only, cannot")

	w.leaveTeam(sales, w.cy)
	expectCode(t, w.get(w.cy, folderPath(a.shared)), http.StatusNotFound, "SH-7: Cy, taken off Sales, loses it at once")
	expectCode(t, w.get(w.cy, linkPath(a.plan.ID)), http.StatusNotFound, "SH-7: and its files")

	w.joinTeam(sales, w.bob)
	expectCode(t, w.get(w.bob, folderPath(a.shared)), http.StatusOK, "SH-7: Bob, added to Sales, has it at once")
	expectCode(t, w.get(w.bob, linkPath(a.notes.ID)), http.StatusOK, "SH-7: and what is under it")

	s := w.sharing(w.ann, a.shared)
	if g := s.grantFor(sales); g == nil || g.Team == nil || g.Team.Name != "Sales" || g.User != nil || g.Role != "viewer" || g.Inherited {
		t.Errorf("SH-7: the folder lists Sales as a viewer: %+v", s.Grants)
	}

	// A team grant as editor lets its members change things, and a person
	// holding both a person grant and a team grant has the higher of the two.
	w.share(w.ann, a.shared, "none", toTeam(sales, "editor"), toUser(w.bob, "viewer"))
	if got := w.list(w.bob, a.shared).Role; got != "editor" {
		t.Errorf("SH-7: Bob, a viewer himself and on Sales as editor, is an editor, got %q", got)
	}
}

// SH-9: with link access "viewer" any member opens the item and what is under
// it as a viewer, cannot change it, does not find it in Shared with me, and
// loses it when link access is "none" again.
func TestSH9LinkAccessLetsEveryMemberViewAndNoMore(t *testing.T) {
	w := newShareWorld(t)
	a := w.annsShare()
	expectCode(t, w.get(w.cy, folderPath(a.shared)), http.StatusNotFound, "SH-9: before, Cy cannot open the folder")

	s := w.share(w.ann, a.shared, "viewer")
	if s.LinkAccess != "viewer" {
		t.Errorf("SH-9: the answer carries the new link access: %q", s.LinkAccess)
	}
	for _, it := range w.list(w.ann, a.root).Items {
		if it.ID == a.shared && (it.LinkAccess != "viewer" || !it.Shared) {
			t.Errorf("SH-9: Ann's list shows the folder link-shared: %+v", it)
		}
	}

	view := w.list(w.cy, a.shared)
	if view.Role != "viewer" {
		t.Errorf("SH-9: Cy's role is %q, want viewer", view.Role)
	}
	if got := w.list(w.cy, a.inner).Role; got != "viewer" {
		t.Errorf("SH-9: and on the folder inside, %q", got)
	}
	expectCode(t, w.get(w.cy, linkPath(a.notes.ID)), http.StatusOK, "SH-9: Cy opens a file deep inside")
	expectCode(t, w.get(w.cy, itemPath(a.shared)+"/sharing"), http.StatusOK, "SH-9: Cy may read who has access, as any viewer")

	expectCode(t, w.rename(w.cy, a.plan.ID, "cy.pdf"), http.StatusForbidden, "SH-9: Cy renames")
	expectCode(t, w.ask(w.cy, a.shared, "cy.txt", 3), http.StatusForbidden, "SH-9: Cy uploads")
	expectCode(t, w.trash(w.cy, a.plan.ID), http.StatusForbidden, "SH-9: Cy trashes")
	expectCode(t, w.putSharing(w.cy, a.shared, "none"), http.StatusForbidden, "SH-9: Cy turns the link off")

	if got := sharedNames(w.sharedWith(w.cy)); len(got) != 0 {
		t.Errorf("SH-9: link access does not list the folder in Cy's Shared with me: %v", got)
	}

	// A grant still counts for more than the link.
	w.share(w.ann, a.shared, "viewer", toUser(w.bob, "editor"))
	if got := w.list(w.bob, a.shared).Role; got != "editor" {
		t.Errorf("SH-9: Bob's editor grant beats the link: %q", got)
	}

	w.share(w.ann, a.shared, "none", toUser(w.bob, "editor"))
	expectCode(t, w.get(w.cy, folderPath(a.shared)), http.StatusNotFound, "SH-9: with link access none, Cy gets 404")
	expectCode(t, w.get(w.cy, linkPath(a.notes.ID)), http.StatusNotFound, "SH-9: for what is inside too")
	expectCode(t, w.get(w.cy, itemPath(a.shared)+"/sharing"), http.StatusNotFound, "SH-9: and for its sharing")
}

// SH-10: a member of another organization gets 404 for a link-shared item,
// and a request with no session gets 401.
func TestSH10LinksNeverWorkOutsideTheOrganization(t *testing.T) {
	w := newShareWorld(t)
	a := w.annsShare()
	w.share(w.ann, a.shared, "viewer", toUser(w.bob, "viewer"))

	other := testsupport.SeedOrg(t, w.pool)
	stranger := session{org: other.ID, user: other.OwnerID, role: "owner", perms: []string{"*"}}
	r := router(w.files, w.svc, &stranger)
	for _, path := range []string{
		folderPath(a.shared), folderPath(a.inner), itemPath(a.plan.ID), linkPath(a.plan.ID), linkPath(a.plan.ID) + "?inline=1",
		itemPath(a.shared) + "/sharing", itemPath(a.plan.ID) + "/sharing",
	} {
		expectCode(t, send(t, r, http.MethodGet, path, nil), http.StatusNotFound, "SH-10: another organization's owner, GET "+path)
	}
	put := map[string]any{"grants": []any{}, "linkAccess": "none"}
	expectCode(t, send(t, r, http.MethodPut, itemPath(a.shared)+"/sharing", put), http.StatusNotFound, "SH-10: another organization's owner changes sharing")
	if got := send(t, r, http.MethodGet, "/api/drive/shared", nil); got.Code != http.StatusOK || strings.Contains(got.Body.String(), a.shared.String()) {
		t.Errorf("SH-10: the stranger's Shared with me holds nothing of Ann's: %d %s", got.Code, got.Body.String())
	}

	anon := router(w.files, w.svc, nil)
	for _, req := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, itemPath(a.shared) + "/sharing", nil},
		{http.MethodPut, itemPath(a.shared) + "/sharing", put},
		{http.MethodGet, "/api/drive/shared", nil},
		{http.MethodGet, folderPath(a.shared), nil},
		{http.MethodGet, linkPath(a.plan.ID), nil},
	} {
		expectCode(t, send(t, anon, req.method, req.path, req.body), http.StatusUnauthorized, "SH-10: no session, "+req.method+" "+req.path)
	}
	if s := w.sharing(w.ann, a.shared); s.LinkAccess != "viewer" || len(s.Grants) != 1 {
		t.Errorf("SH-10: Ann's sharing is as she left it: %+v", s)
	}
}

// SH-11: a grant to a person or team of another organization, or to a
// deactivated member, answers 400 and saves nothing.
func TestSH11GrantsOnlyToActiveMembersAndTeamsOfTheOrganization(t *testing.T) {
	w := newShareWorld(t)
	a := w.annsShare()
	w.share(w.ann, a.shared, "none", toUser(w.bob, "viewer"))

	other := testsupport.SeedOrg(t, w.pool)
	outsider := testsupport.SeedUser(t, w.pool, other, "outsider-"+uuid.NewString()[:6]+"@example.test", "member")
	theirTeam := testsupport.SeedTeam(t, w.pool, other, "Their team", nil, nil, outsider)
	gone := w.person("Gus Gone", "member")
	w.exec(`UPDATE users SET is_active = false, deleted_at = NOW() WHERE id = $1`, gone)
	deletedTeam := w.team("Old team", w.cy)
	w.exec(`UPDATE teams SET deleted_at = NOW() WHERE id = $1`, deletedTeam)
	// Sharing with Bob above told Bob; only what the refused requests send counts here.
	notesBefore := len(w.notes.all())

	for _, c := range []struct {
		what  string
		grant to
	}{
		{"a member of another organization", toUser(outsider, "viewer")},
		{"the owner of another organization", toUser(other.OwnerID, "editor")},
		{"a team of another organization", toTeam(theirTeam, "viewer")},
		{"a deactivated member", toUser(gone, "viewer")},
		{"a deleted team", toTeam(deletedTeam, "viewer")},
	} {
		// Sent beside a good grant, so "saves nothing" covers that one too.
		rec := w.putSharing(w.ann, a.shared, "viewer", toUser(w.bob, "editor"), toUser(w.cy, "viewer"), c.grant)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("SH-11: a grant to %s: want 400, got %d: %s", c.what, rec.Code, rec.Body.String())
		}
	}
	s := w.sharing(w.ann, a.shared)
	if len(s.Grants) != 1 || s.grantFor(w.bob) == nil || s.grantFor(w.bob).Role != "viewer" || s.LinkAccess != "none" {
		t.Errorf("SH-11: the folder's sharing did not change at all: %+v", s)
	}
	if n := w.grantRows(a.shared); n != 1 {
		t.Errorf("SH-11: one grant row still, found %d", n)
	}
	expectCode(t, w.get(w.cy, folderPath(a.shared)), http.StatusNotFound, "SH-11: Cy, in the refused request, was given nothing")
	if got := w.notes.all(); len(got) != notesBefore {
		t.Errorf("SH-11: a refused request notifies nobody: %+v", got[notesBefore:])
	}
}

// SH-13: sharing with a person sends them one notification, which opens the
// item; sharing with a team sends none.
func TestSH13SharingWithAPersonNotifiesThemOnceAndATeamNobody(t *testing.T) {
	w := newShareWorld(t)
	a := w.annsShare()

	w.share(w.ann, a.shared, "none", toUser(w.bob, "viewer"))
	got := w.notes.to(w.bob)
	if len(got) != 1 {
		t.Fatalf("SH-13: Bob is sent one notification, got %d: %+v", len(got), w.notes.all())
	}
	n := got[0]
	if n.org != w.org.ID || n.kind != "drive.shared" || n.title != "Ann Archer shared Shared with you" {
		t.Errorf("SH-13: the notification: %+v", n)
	}
	if n.data["itemId"] != a.shared.String() || n.data["itemKind"] != "folder" {
		t.Errorf("SH-13: it names the item, to open it: %v", n.data)
	}
	if len(w.notes.all()) != 1 {
		t.Errorf("SH-13: nobody else is told: %+v", w.notes.all())
	}

	// Saving again, or changing Bob's role, tells him nothing new.
	w.share(w.ann, a.shared, "none", toUser(w.bob, "viewer"))
	w.share(w.ann, a.shared, "viewer", toUser(w.bob, "editor"))
	if got := len(w.notes.to(w.bob)); got != 1 {
		t.Errorf("SH-13: still one notification for Bob, got %d", got)
	}

	// A team, however many it has, is told nothing.
	sales := w.team("Sales", w.cy, w.hal, w.org.OwnerID)
	w.share(w.ann, a.shared, "viewer", toUser(w.bob, "editor"), toTeam(sales, "editor"))
	for _, who := range []uuid.UUID{w.cy, w.hal, w.org.OwnerID} {
		if got := w.notes.to(who); len(got) != 0 {
			t.Errorf("SH-13: a team grant notifies nobody on the team: %+v", got)
		}
	}

	// A file shared by an editor names the editor, and gives the file's kind.
	w.share(w.ann, a.shared, "none", toUser(w.bob, "editor"))
	w.share(w.bob, a.plan.ID, "none", toUser(w.cy, "viewer"))
	cy := w.notes.to(w.cy)
	if len(cy) != 1 || cy[0].title != "Bob Baker shared plan.pdf with you" || cy[0].data["itemId"] != a.plan.ID.String() || cy[0].data["itemKind"] != "file" {
		t.Errorf("SH-13: Cy is told Bob shared the file: %+v", cy)
	}

	// A grant to the owner is ignored: no row, no notification.
	before := len(w.notes.all())
	s := w.share(w.ann, a.kept, "none", toUser(w.ann, "viewer"))
	if len(s.Grants) != 0 || w.grantRows(a.kept) != 0 {
		t.Errorf("SH-13: a grant to the owner is ignored: %+v", s.Grants)
	}
	if len(w.notes.all()) != before {
		t.Errorf("SH-13: and tells nobody: %+v", w.notes.all()[before:])
	}
}

// SH-15: GET /shared lists items granted directly to the caller or a team
// they are on, newest grant first, leaving out what is in the trash, what the
// caller owns, and what is only under a shared folder.
func TestSH15SharedWithMeListsDirectGrantsNewestFirst(t *testing.T) {
	w := newShareWorld(t)
	a := w.annsShare()
	sales := w.team("Sales", w.bob, w.cy)

	gone := w.upload(w.ann, a.kept, "gone.txt", bytesOf(5))
	cyFolder := w.mkdir(w.cy, w.root(w.cy), "Cy's plans")
	w.share(w.ann, a.plan.ID, "none", toUser(w.bob, "editor"))
	w.share(w.cy, cyFolder.ID, "none", toTeam(sales, "viewer"))
	w.share(w.ann, a.shared, "none", toUser(w.bob, "viewer"), toTeam(sales, "viewer"))
	w.share(w.ann, gone.ID, "none", toUser(w.bob, "viewer"))
	expectCode(t, w.trash(w.ann, gone.ID), http.StatusOK, "SH-15: Ann trashes a file she shared with Bob")

	// When each was shared, oldest first: the file, Cy's folder, Ann's folder.
	w.exec(`UPDATE drive_grants SET created_at = NOW() - INTERVAL '3 hours' WHERE item_id = $1`, a.plan.ID)
	w.exec(`UPDATE drive_grants SET created_at = NOW() - INTERVAL '2 hours' WHERE item_id = $1`, cyFolder.ID)
	w.exec(`UPDATE drive_grants SET created_at = NOW() - INTERVAL '1 hour' WHERE item_id = $1`, a.shared)

	list := w.sharedWith(w.bob)
	if got := strings.Join(sharedNames(list), "|"); got != "Shared|Cy's plans|plan.pdf" {
		t.Errorf("SH-15: Bob's Shared with me, newest first, each once, nothing trashed or merely inside: %s", got)
	}
	want := map[string]struct{ by, role string }{
		"Shared":     {"Ann Archer", "viewer"},
		"Cy's plans": {"Cy Cooper", "viewer"},
		"plan.pdf":   {"Ann Archer", "editor"},
	}
	for _, it := range list {
		if wnt, ok := want[it.Name]; ok {
			if it.SharedByName != wnt.by || it.Role != wnt.role || it.SharedAt.IsZero() {
				t.Errorf("SH-15: %s: shared by %q as %q at %v, want %q as %q", it.Name, it.SharedByName, it.Role, it.SharedAt, wnt.by, wnt.role)
			}
		}
		if it.TrashedAt != nil {
			t.Errorf("SH-15: %s is in the trash", it.Name)
		}
	}
	if len(list) == 3 && (!list[0].SharedAt.After(list[1].SharedAt) || !list[1].SharedAt.After(list[2].SharedAt)) {
		t.Errorf("SH-15: newest grant first: %v, %v, %v", list[0].SharedAt, list[1].SharedAt, list[2].SharedAt)
	}

	// Cy is on Sales too, but owns her folder: it is not "shared with" her.
	if got := strings.Join(sharedNames(w.sharedWith(w.cy)), "|"); got != "Shared" {
		t.Errorf("SH-15: Cy's Shared with me holds Ann's folder only: %s", got)
	}
	// Ann shared things but nothing was shared with her.
	if got := sharedNames(w.sharedWith(w.ann)); len(got) != 0 {
		t.Errorf("SH-15: Ann's Shared with me is empty: %v", got)
	}
	// Restored from the trash, the file is back in the list.
	expectCode(t, w.restore(w.ann, gone.ID), http.StatusOK, "SH-15: Ann restores the file")
	if got := sharedNames(w.sharedWith(w.bob)); !contains(got, "gone.txt") {
		t.Errorf("SH-15: a restored file is listed again: %v", got)
	}
}
