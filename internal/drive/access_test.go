package drive

// Drive stage 2: who may reach an item, and links to its bytes.
// Written before the build, from .scratch/drive/spec.md section 2, criteria
// MF-11 to MF-13, MF-23 and MF-25, and the rule that an item the caller may
// not see answers 404 whatever the reason; the names the spec does not fix are
// in .scratch/drive/stage-2-test-contract.md.

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// annsThings is a folder in Ann's My files with a file in it, and a second
// file in her root, plus Bob's own root to move things into.
type annsThings struct {
	root, folder, file, loose, bobRoot uuid.UUID
}

func (w *world) annsThings() annsThings {
	w.t.Helper()
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Private")
	file := w.upload(w.ann, folder.ID, "salary.pdf", bytesOf(100))
	loose := w.upload(w.ann, root, "loose.txt", bytesOf(10))
	return annsThings{root: root, folder: folder.ID, file: file.ID, loose: loose.ID, bobRoot: w.root(w.bob)}
}

// everyRoute asks for each Drive route on an item as who, and says which did
// not answer 404.
func (w *world) everyRoute(who uuid.UUID, a annsThings, ownRoot uuid.UUID) []string {
	w.t.Helper()
	type req struct {
		method, path string
		body         any
	}
	reqs := []req{
		{http.MethodGet, "/api/drive/folders/" + a.folder.String(), nil},
		{http.MethodGet, "/api/drive/folders/" + a.root.String(), nil},
		{http.MethodGet, "/api/drive/items/" + a.file.String(), nil},
		{http.MethodGet, "/api/drive/items/" + a.file.String() + "/link", nil},
		{http.MethodGet, "/api/drive/items/" + a.file.String() + "/link?inline=1", nil},
		{http.MethodPatch, "/api/drive/items/" + a.file.String(), map[string]any{"name": "mine.pdf"}},
		{http.MethodPatch, "/api/drive/items/" + a.folder.String(), map[string]any{"name": "Mine"}},
		{http.MethodPost, "/api/drive/items/move", map[string]any{"ids": []uuid.UUID{a.file}, "parentId": ownRoot}},
		{http.MethodPost, "/api/drive/items/move", map[string]any{"ids": []uuid.UUID{a.loose}, "parentId": a.folder}},
		{http.MethodPost, "/api/drive/items/trash", map[string]any{"ids": []uuid.UUID{a.file}}},
		{http.MethodPost, "/api/drive/items/trash", map[string]any{"ids": []uuid.UUID{a.folder}}},
		{http.MethodPost, "/api/drive/items/delete-forever", map[string]any{"ids": []uuid.UUID{a.loose}}},
		{http.MethodPost, "/api/drive/folders", map[string]any{"parentId": a.folder, "name": "Sneaky"}},
		{http.MethodPost, "/api/drive/uploads", map[string]any{"parentId": a.folder, "filename": "sneaky.txt", "size": 5, "contentType": "text/plain"}},
	}
	var wrong []string
	for _, r := range reqs {
		rec := w.do(who, r.method, r.path, r.body)
		if rec.Code != http.StatusNotFound {
			wrong = append(wrong, r.method+" "+r.path+" answered "+http.StatusText(rec.Code)+": "+rec.Body.String())
		}
	}
	return wrong
}

// nothingChanged checks Ann's things are as she left them.
func (w *world) nothingChanged(a annsThings) {
	w.t.Helper()
	if got := w.names(w.ann, a.folder); strings.Join(got, "|") != "salary.pdf" {
		w.t.Errorf("Ann's folder changed: %v", got)
	}
	if got := w.names(w.ann, a.root); strings.Join(got, "|") != "Private|loose.txt" {
		w.t.Errorf("Ann's My files changed: %v", got)
	}
	if n := w.count(`SELECT COUNT(*) FROM drive_items WHERE space_user_id = $1 AND trashed_at IS NOT NULL`, w.ann); n != 0 {
		w.t.Errorf("nothing of Ann's is in the trash, found %d", n)
	}
}

// MF-11: another member, including a holder of storage.manage, gets 404 for
// every route on somebody's My files item.
func TestMF11AnotherMemberGets404ForEverythingInSomebodysMyFiles(t *testing.T) {
	w := newWorld(t)
	a := w.annsThings()
	for _, who := range []struct {
		name string
		id   uuid.UUID
	}{{"Bob, a member", w.bob}, {"Hal, who holds storage.manage", w.hal}, {"Olivia, the owner", w.org.OwnerID}} {
		if wrong := w.everyRoute(who.id, a, w.root(who.id)); len(wrong) > 0 {
			t.Errorf("MF-11: %s:\n  %s", who.name, strings.Join(wrong, "\n  "))
		}
	}
	// Restore of something Ann trashed, by anybody else.
	expectCode(t, w.trash(w.ann, a.loose), http.StatusOK, "Ann trashes a file")
	for _, who := range []uuid.UUID{w.bob, w.hal} {
		expectCode(t, w.restore(who, a.loose), http.StatusNotFound, "MF-11: restore by somebody else")
		expectCode(t, w.deleteForever(who, a.loose), http.StatusNotFound, "delete forever by somebody else")
	}
	if n := len(w.trashList(w.bob)); n != 0 {
		t.Errorf("Bob's trash shows nothing of Ann's, has %d", n)
	}
	expectCode(t, w.restore(w.ann, a.loose), http.StatusOK, "Ann restores it")
	w.nothingChanged(a)
}

// MF-12: a member of another organization gets 404 for every Drive route on
// the item, owner of theirs included.
func TestMF12AnotherOrganizationGets404(t *testing.T) {
	w := newWorld(t)
	a := w.annsThings()
	other := testsupport.SeedOrg(t, w.pool)
	stranger := session{org: other.ID, user: other.OwnerID, role: "owner", perms: []string{"*"}}
	r := router(w.files, w.svc, &stranger)
	rec := send(t, r, http.MethodGet, "/api/drive/spaces", nil)
	expectCode(t, rec, http.StatusOK, "the stranger's own spaces")
	strangerRoot := decode[spacesJSON](t, rec).MyFiles

	paths := []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/drive/folders/" + a.folder.String(), nil},
		{http.MethodGet, "/api/drive/items/" + a.file.String(), nil},
		{http.MethodGet, "/api/drive/items/" + a.file.String() + "/link", nil},
		{http.MethodPatch, "/api/drive/items/" + a.file.String(), map[string]any{"name": "x.pdf"}},
		{http.MethodPost, "/api/drive/items/move", map[string]any{"ids": []uuid.UUID{a.file}, "parentId": strangerRoot}},
		{http.MethodPost, "/api/drive/items/trash", map[string]any{"ids": []uuid.UUID{a.file}}},
		{http.MethodPost, "/api/drive/items/restore", map[string]any{"ids": []uuid.UUID{a.file}}},
		{http.MethodPost, "/api/drive/items/delete-forever", map[string]any{"ids": []uuid.UUID{a.file}}},
		{http.MethodPost, "/api/drive/folders", map[string]any{"parentId": a.folder, "name": "In"}},
		{http.MethodPost, "/api/drive/uploads", map[string]any{"parentId": a.folder, "filename": "in.txt", "size": 5, "contentType": "text/plain"}},
	}
	for _, p := range paths {
		if rec := send(t, r, p.method, p.path, p.body); rec.Code != http.StatusNotFound {
			t.Errorf("MF-12: %s %s: want 404, got %d: %s", p.method, p.path, rec.Code, rec.Body.String())
		}
	}
	// Moving the stranger's own file into Ann's folder is 404 too.
	own := decode[itemJSON](t, send(t, r, http.MethodPost, "/api/drive/folders", map[string]any{"parentId": strangerRoot, "name": "Theirs"}))
	if rec := send(t, r, http.MethodPost, "/api/drive/items/move", map[string]any{"ids": []uuid.UUID{own.ID}, "parentId": a.folder}); rec.Code != http.StatusNotFound {
		t.Errorf("MF-12: moving into another organization's folder: want 404, got %d", rec.Code)
	}
	w.nothingChanged(a)
}

// MF-13 (server half): a request without a session is 401 on every Drive
// route. The guest's token is tried against the running server in
// web/e2e/meetings.y-drive-myfiles.spec.ts.
func TestMF13WithoutASessionEveryRouteIs401(t *testing.T) {
	w := newWorld(t)
	a := w.annsThings()
	r := router(w.files, w.svc, nil)
	id := a.file.String()
	routes := []struct{ method, path string }{
		{http.MethodGet, "/api/drive/spaces"},
		{http.MethodGet, "/api/drive/folders/" + a.folder.String()},
		{http.MethodGet, "/api/drive/items/" + id},
		{http.MethodPost, "/api/drive/folders"},
		{http.MethodPatch, "/api/drive/items/" + id},
		{http.MethodPost, "/api/drive/items/move"},
		{http.MethodPost, "/api/drive/uploads"},
		{http.MethodPost, "/api/drive/uploads/" + id + "/complete"},
		{http.MethodDelete, "/api/drive/uploads/" + id},
		{http.MethodGet, "/api/drive/items/" + id + "/link"},
		{http.MethodPost, "/api/drive/items/trash"},
		{http.MethodGet, "/api/drive/trash"},
		{http.MethodPost, "/api/drive/items/restore"},
		{http.MethodPost, "/api/drive/items/delete-forever"},
		{http.MethodPost, "/api/drive/trash/empty"},
	}
	for _, rt := range routes {
		if rec := send(t, r, rt.method, rt.path, map[string]any{}); rec.Code != http.StatusUnauthorized {
			t.Errorf("MF-13: %s %s without a session: want 401, got %d", rt.method, rt.path, rec.Code)
		}
	}
	w.nothingChanged(a)
}

// A deactivated member's Drive is refused by the service too, should a
// session outlive the deactivation (MF-14's server half; the 401 itself comes
// from the session middleware and is tried in the e2e spec).
func TestMF14ADeactivatedMemberReachesNothing(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.bob)
	file := w.upload(w.bob, root, "mine.txt", bytesOf(9))
	w.exec(`UPDATE users SET is_active = false, deleted_at = NOW() WHERE id = $1`, w.bob)
	for _, rec := range []struct {
		name string
		code int
	}{
		{"spaces", w.do(w.bob, http.MethodGet, "/api/drive/spaces", nil).Code},
		{"folder", w.do(w.bob, http.MethodGet, "/api/drive/folders/"+root.String(), nil).Code},
		{"link", w.do(w.bob, http.MethodGet, "/api/drive/items/"+file.ID.String()+"/link", nil).Code},
		{"upload", w.ask(w.bob, root, "more.txt", 4).Code},
	} {
		if rec.code != http.StatusUnauthorized && rec.code != http.StatusNotFound && rec.code != http.StatusForbidden {
			t.Errorf("MF-14: a deactivated member's %s: want 401, 403 or 404, got %d", rec.name, rec.code)
		}
	}
}

// Links: a viewer gets a presigned link that works for an hour, shown in
// place only when asked and only for kinds that cannot run script, and
// otherwise a download under the file's own name.
func TestALinkWorksForAnHourAndServesTheFileSafely(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	// A PDF has to really start like one; upload makes the start genuine in
	// place, so pdfBody is what ends up stored.
	pdfBody := []byte("%PDF-1.4 not really")
	pdf := w.upload(w.ann, root, "Q4 plan.pdf", pdfBody)
	page := w.upload(w.ann, root, "page.html", []byte("<script>alert(1)</script>"))

	rec := w.do(w.ann, http.MethodGet, "/api/drive/items/"+pdf.ID.String()+"/link?inline=1", nil)
	expectCode(t, rec, http.StatusOK, "inline link")
	link := decode[linkJSON](t, rec)
	if d := time.Until(link.ExpiresAt); d < 59*time.Minute || d > 61*time.Minute {
		t.Errorf("a link works for one hour: expires in %v", d)
	}
	u, err := url.Parse(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("X-Amz-Expires"); got != "3600" {
		t.Errorf("the presigned link itself lasts 3600 seconds: %q", got)
	}
	if got := u.Query().Get("response-content-disposition"); !strings.HasPrefix(got, "inline") || !strings.Contains(got, "Q4 plan.pdf") {
		t.Errorf("a PDF asked for inline is shown in place under its name: %q", got)
	}
	resp, err := http.Get(link.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, pdfBody) {
		t.Errorf("the link serves the bytes: %d %q", resp.StatusCode, body)
	}

	rec = w.do(w.ann, http.MethodGet, "/api/drive/items/"+page.ID.String()+"/link?inline=1", nil)
	expectCode(t, rec, http.StatusOK, "html link")
	u, _ = url.Parse(decode[linkJSON](t, rec).URL)
	if got := u.Query().Get("response-content-disposition"); !strings.HasPrefix(got, "attachment") {
		t.Errorf("a page is never shown in place, even asked: %q", got)
	}
	if got := u.Query().Get("response-content-type"); got != "application/octet-stream" {
		t.Errorf("a page is served as bytes: %q", got)
	}

	// Without inline, even a PDF downloads; renamed, it downloads under its new name.
	expectCode(t, w.rename(w.ann, pdf.ID, "Q4 final.pdf"), http.StatusOK, "rename")
	rec = w.do(w.ann, http.MethodGet, "/api/drive/items/"+pdf.ID.String()+"/link", nil)
	expectCode(t, rec, http.StatusOK, "download link")
	u, _ = url.Parse(decode[linkJSON](t, rec).URL)
	if got := u.Query().Get("response-content-disposition"); !strings.HasPrefix(got, "attachment") || !strings.Contains(got, "Q4 final.pdf") {
		t.Errorf("a download carries the current name: %q", got)
	}
	// A folder has no link.
	folder := w.mkdir(w.ann, root, "F")
	if rec := w.do(w.ann, http.MethodGet, "/api/drive/items/"+folder.ID.String()+"/link", nil); rec.Code == http.StatusOK {
		t.Errorf("a folder has no presigned link: %s", rec.Body.String())
	}
}

// GET /items/:id answers the item with its path, for the page a link opens.
func TestAnItemAnswersWithItsPath(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Plans")
	file := w.upload(w.ann, folder.ID, "a.txt", bytesOf(3))
	rec := w.do(w.ann, http.MethodGet, "/api/drive/items/"+file.ID.String(), nil)
	expectCode(t, rec, http.StatusOK, "GET item")
	got := decode[struct {
		Item itemJSON `json:"item"`
		Path []crumb  `json:"path"`
	}](t, rec)
	if got.Item.ID != file.ID || got.Item.Name != "a.txt" || got.Item.TrashedAt != nil {
		t.Errorf("the item: %+v", got.Item)
	}
	if len(got.Path) != 2 || got.Path[0].Name != "My files" || got.Path[1].ID != folder.ID {
		t.Errorf("the path is its folders, root first: %+v", got.Path)
	}
}

// MF-23: a trashed file is hidden from everybody else, and its owner's page
// says it is in the trash.
func TestMF23ATrashedFileIsHiddenFromOthersAndMarkedForItsOwner(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	file := w.upload(w.ann, root, "old.pdf", bytesOf(20))
	expectCode(t, w.trash(w.ann, file.ID), http.StatusOK, "trash")

	for _, path := range []string{"/api/drive/items/" + file.ID.String(), "/api/drive/items/" + file.ID.String() + "/link"} {
		if rec := w.do(w.bob, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
			t.Errorf("MF-23: %s for somebody else: want 404, got %d", path, rec.Code)
		}
	}
	rec := w.do(w.ann, http.MethodGet, "/api/drive/items/"+file.ID.String(), nil)
	expectCode(t, rec, http.StatusOK, "the owner opens a trashed file's page")
	got := decode[struct {
		Item itemJSON `json:"item"`
	}](t, rec).Item
	if got.TrashedAt == nil || got.DeletesOn == nil {
		t.Errorf("MF-23: the owner's page knows it is in the trash: %+v", got)
	}
	if containsItem(w.list(w.ann, root).Items, file.ID) {
		t.Error("a trashed file is not in its folder")
	}
}

// MF-25: an upload asked for into a folder the caller has since lost editor on
// is refused when its parts are signed and when it is completed. In stage 2
// the way to lose it is for the folder to go to the trash or be deleted
// forever; stage 4 and 5 add grants and teams to the same check.
func TestMF25AnUploadIntoAFolderSinceLostIsRefused(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Going")

	// One small file in a single PUT, one large in parts, both asked for now.
	rec := w.ask(w.ann, folder.ID, "small.txt", 10)
	expectCode(t, rec, http.StatusCreated, "ask small")
	small := decode[uploadJSON](t, rec)
	if code := w.put(small.UploadURL, small.Headers, bytesOf(10)); code != http.StatusOK {
		t.Fatalf("PUT small: %d", code)
	}
	rec = w.ask(w.ann, folder.ID, "large.bin", 2<<20)
	expectCode(t, rec, http.StatusCreated, "ask large")
	large := decode[uploadJSON](t, rec)
	if large.Multipart == nil {
		t.Fatalf("a 2 MiB file goes up in parts here: %s", rec.Body.String())
	}
	partsPath := "/api/files/multipart/" + large.Multipart.ID.String() + "/parts"
	expectCode(t, w.do(w.ann, http.MethodPost, partsPath, map[string]any{"partNumbers": []int{1}}), http.StatusOK, "signing while still an editor")

	expectCode(t, w.trash(w.ann, folder.ID), http.StatusOK, "the folder goes to the trash")

	signed := w.do(w.ann, http.MethodPost, partsPath, map[string]any{"partNumbers": []int{1}})
	if signed.Code != http.StatusNotFound && signed.Code != http.StatusForbidden {
		t.Errorf("MF-25: signing parts into a trashed folder: want 404 or 403, got %d: %s", signed.Code, signed.Body.String())
	}
	if strings.Contains(signed.Body.String(), "X-Amz-Signature") {
		t.Error("MF-25: no part URL is handed out")
	}
	for name, up := range map[string]uploadJSON{"small": small, "large": large} {
		if rec := w.complete(w.ann, up.UploadID); rec.Code != http.StatusNotFound {
			t.Errorf("MF-25: completing the %s upload into a trashed folder: want 404, got %d: %s", name, rec.Code, rec.Body.String())
		}
		if w.exists(up.UploadID) {
			t.Errorf("MF-25: the %s upload made no item", name)
		}
	}
	// Asking anew into the trashed folder is refused as well.
	if rec := w.ask(w.ann, folder.ID, "late.txt", 5); rec.Code != http.StatusNotFound {
		t.Errorf("asking to upload into a trashed folder: want 404, got %d", rec.Code)
	}

	// Deleted forever, the same.
	other := w.mkdir(w.ann, root, "Gone")
	rec = w.ask(w.ann, other.ID, "y.txt", 4)
	expectCode(t, rec, http.StatusCreated, "ask into Gone")
	gone := decode[uploadJSON](t, rec)
	if code := w.put(gone.UploadURL, gone.Headers, bytesOf(4)); code != http.StatusOK {
		t.Fatalf("PUT: %d", code)
	}
	expectCode(t, w.trash(w.ann, other.ID), http.StatusOK, "trash Gone")
	expectCode(t, w.deleteForever(w.ann, other.ID), http.StatusOK, "delete Gone forever")
	if rec := w.complete(w.ann, gone.UploadID); rec.Code != http.StatusNotFound {
		t.Errorf("MF-25: completing into a folder deleted forever: want 404, got %d", rec.Code)
	}
}

// Somebody else cannot sign the parts of Ann's upload, even into her own folder.
func TestOnlyTheUploaderSignsItsParts(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	rec := w.ask(w.ann, root, "big.bin", 2<<20)
	expectCode(t, rec, http.StatusCreated, "ask large")
	up := decode[uploadJSON](t, rec)
	signed := w.do(w.bob, http.MethodPost, "/api/files/multipart/"+up.Multipart.ID.String()+"/parts", map[string]any{"partNumbers": []int{1}})
	if signed.Code != http.StatusNotFound && signed.Code != http.StatusForbidden {
		t.Errorf("Bob signing Ann's parts: want 404 or 403, got %d", signed.Code)
	}
	if rec := w.complete(w.bob, up.UploadID); rec.Code != http.StatusNotFound {
		t.Errorf("Bob completing Ann's upload: want 404, got %d", rec.Code)
	}
	// The generic completion route does not record a Drive upload.
	if rec := w.do(w.ann, http.MethodPost, "/api/files/multipart/"+up.Multipart.ID.String()+"/complete", nil); rec.Code >= 200 && rec.Code < 300 {
		t.Errorf("POST /files/multipart/:id/complete is not how a Drive upload finishes: %d %s", rec.Code, rec.Body.String())
	}
}
