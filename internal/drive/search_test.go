package drive

// Drive stage 3, finding: GET /drive/search across every space the caller may
// see. Written before the build, from .scratch/drive/spec.md section 3,
// criteria FS-1 and FS-2; the names the spec does not fix are in
// .scratch/drive/stage-3-test-contract.md.
//
// Stage 3 has only My files. The team folder half of FS-1 waits for stage 5
// and the shared folder half for stage 4 (drive_grants does not exist yet);
// those tests skip with the stage that enables them.

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// searchItemJSON is an Item with the folders it sits in.
type searchItemJSON struct {
	itemJSON
	Path []crumb `json:"path"`
}

func (w *world) searchRec(who uuid.UUID, q string) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.do(who, http.MethodGet, "/api/drive/search?q="+url.QueryEscape(q), nil)
}

func (w *world) search(who uuid.UUID, q string) []searchItemJSON {
	w.t.Helper()
	rec := w.searchRec(who, q)
	expectCode(w.t, rec, http.StatusOK, "GET /drive/search?q="+q)
	return decode[struct {
		Items []searchItemJSON `json:"items"`
	}](w.t, rec).Items
}

func foundNames(items []searchItemJSON) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Name)
	}
	return out
}

func found(items []searchItemJSON, id uuid.UUID) bool {
	for _, it := range items {
		if it.ID == id {
			return true
		}
	}
	return false
}

// seedFolder makes a folder row straight in the database, inside parent and in
// parent's space, for tests that need many of them quickly.
func (w *world) seedFolder(parent, owner uuid.UUID, name string) uuid.UUID {
	w.t.Helper()
	id := uuid.New()
	w.exec(`
		INSERT INTO drive_items (id, org_id, space_kind, space_user_id, space_team_id, parent_id, kind, name, owner_id, created_by, updated_by)
		SELECT $1, org_id, space_kind, space_user_id, space_team_id, $2, 'folder', $3, $4, $4, $4
		FROM drive_items WHERE id = $2`, id, parent, name, owner)
	return id
}

// FS-1, My files half: "budg" finds the caller's own "Budget 2026.xlsx",
// wherever it sits in their My files, and not one in somebody else's My files,
// nor one in the trash, nor one inside a folder in the trash.
func TestFS1SearchFindsYourOwnAndNotOthersOrTheTrash(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	plans := w.mkdir(w.ann, root, "Plans")
	mine := w.upload(w.ann, plans.ID, "Budget 2026.xlsx", bytesOf(40))
	looseMine := w.upload(w.ann, root, "old BUDGET notes.txt", bytesOf(10))
	unrelated := w.upload(w.ann, root, "holiday.png", bytesOf(10))

	bobs := w.upload(w.bob, w.root(w.bob), "Budget 2026.xlsx", bytesOf(40))

	binned := w.upload(w.ann, root, "Budget draft.xlsx", bytesOf(10))
	expectCode(t, w.trash(w.ann, binned.ID), http.StatusOK, "trash a file")
	gone := w.mkdir(w.ann, root, "Gone")
	inGone := w.upload(w.ann, gone.ID, "budget inside gone.xlsx", bytesOf(10))
	expectCode(t, w.trash(w.ann, gone.ID), http.StatusOK, "trash a folder")

	got := w.search(w.ann, "budg")
	if !found(got, mine.ID) {
		t.Errorf("FS-1: Ann's Budget 2026.xlsx in My files is found: %v", foundNames(got))
	}
	if !found(got, looseMine.ID) {
		t.Errorf("FS-1: matching ignores case: %v", foundNames(got))
	}
	for _, not := range []struct {
		id   uuid.UUID
		what string
	}{
		{bobs.ID, "a file in Bob's My files, not shared with Ann"},
		{binned.ID, "a file in the trash"},
		{inGone.ID, "a file inside a folder in the trash"},
		{gone.ID, "a folder in the trash"},
		{unrelated.ID, "a file whose name does not match"},
	} {
		if found(got, not.id) {
			t.Errorf("FS-1: search must not find %s: %v", not.what, foundNames(got))
		}
	}
	if len(got) != 2 {
		t.Errorf("FS-1: exactly Ann's two live matches, got %v", foundNames(got))
	}

	// Bob, searching the same word, finds only his own.
	if got := w.search(w.bob, "budg"); len(got) != 1 || got[0].ID != bobs.ID {
		t.Errorf("FS-1: Bob finds only his own: %v", foundNames(got))
	}
	// A holder of storage.manage never sees into anybody's My files, search included.
	if got := w.search(w.hal, "budg"); len(got) != 0 {
		t.Errorf("FS-1: an administrator finds nothing of Ann's or Bob's: %v", foundNames(got))
	}
	// Neither does the organization's owner.
	if got := w.search(w.org.OwnerID, "budg"); len(got) != 0 {
		t.Errorf("FS-1: the organization's owner finds nothing of Ann's or Bob's: %v", foundNames(got))
	}
}

// FS-1: a member of another organization finds nothing of this one.
func TestFS1SearchStaysInsideTheOrganization(t *testing.T) {
	w := newWorld(t)
	w.upload(w.ann, w.root(w.ann), "Budget 2026.xlsx", bytesOf(40))

	other := testsupport.SeedOrg(t, w.pool)
	stranger := session{org: other.ID, user: other.OwnerID, role: "owner", perms: []string{"*"}}
	r := router(w.files, w.svc, &stranger)
	expectCode(t, send(t, r, http.MethodGet, "/api/drive/spaces", nil), http.StatusOK, "the stranger's own spaces")
	rec := send(t, r, http.MethodGet, "/api/drive/search?q=budg", nil)
	expectCode(t, rec, http.StatusOK, "the stranger searches")
	if got := decode[struct {
		Items []searchItemJSON `json:"items"`
	}](t, rec).Items; len(got) != 0 {
		t.Errorf("FS-1: another organization's member finds nothing here: %v", foundNames(got))
	}
}

// FS-1, team folder half: stage 5 makes team folders.
func TestFS1SearchFindsItInATeamFolderYouAreOn(t *testing.T) {
	t.Skip("enabled by Drive stage 5 (team folders): searching \"budg\" finds Budget 2026.xlsx in a team folder the caller is directly on, and not in one of a team they are not on")
}

// FS-1, shared folder half: stage 4 makes grants (migration 0071_drive_grants).
func TestFS1SearchFindsItInAFolderSharedWithYou(t *testing.T) {
	t.Skip("enabled by Drive stage 4 (sharing): searching \"budg\" finds Budget 2026.xlsx inside a folder of Ann's shared with Bob, by a grant to Bob or to a team he is on, or by link access; and not once the grant is removed")
}

// Search looks for every word, in any order, each anywhere in the name.
func TestSearchMatchesEveryWord(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	both := w.upload(w.ann, root, "Budget 2026.xlsx", bytesOf(4))
	w.upload(w.ann, root, "Budget 2025.xlsx", bytesOf(4))
	w.upload(w.ann, root, "2026 holidays.txt", bytesOf(4))

	got := w.search(w.ann, "  2026   budg ")
	if len(got) != 1 || got[0].ID != both.ID {
		t.Errorf("only the name holding both words: %v", foundNames(got))
	}
}

// The words are text, never a pattern: % and _ match themselves only.
func TestSearchTakesWildcardsLiterally(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	pct := w.upload(w.ann, root, "100% done.txt", bytesOf(4))
	w.upload(w.ann, root, "1000 things.txt", bytesOf(4))
	under := w.upload(w.ann, root, "a_b.txt", bytesOf(4))
	w.upload(w.ann, root, "axb.txt", bytesOf(4))

	if got := w.search(w.ann, "100%"); len(got) != 1 || got[0].ID != pct.ID {
		t.Errorf("%% is a percent sign: %v", foundNames(got))
	}
	if got := w.search(w.ann, "a_b"); len(got) != 1 || got[0].ID != under.ID {
		t.Errorf("_ is an underscore: %v", foundNames(got))
	}
	if got := w.search(w.ann, "%"); len(got) != 1 || got[0].ID != pct.ID {
		t.Errorf("a lone %% finds only names with one: %v", foundNames(got))
	}
}

// Folders are found as well as files; a space's root never is; an empty
// search finds nothing.
func TestSearchFindsFoldersButNotRootsAndNothingForNoWords(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Budgets")
	got := w.search(w.ann, "budg")
	if len(got) != 1 || got[0].ID != folder.ID || got[0].Kind != "folder" {
		t.Errorf("a folder is found: %+v", got)
	}
	if got := w.search(w.ann, "my files"); len(got) != 0 {
		t.Errorf("the My files root is not a result: %v", foundNames(got))
	}
	for _, q := range []string{"", "   "} {
		if got := w.search(w.ann, q); len(got) != 0 {
			t.Errorf("q=%q finds nothing: %v", q, foundNames(got))
		}
	}
}

// Best match first: the name itself (with or without its extension), then a
// name starting with the words, then one with a word starting with them, then
// anything else holding them; within each, shorter names first.
func TestSearchPutsTheBestMatchFirst(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	for _, name := range []string{"mybudget.txt", "Old budget.txt", "Budgetary.pdf", "Budget.xlsx"} {
		w.upload(w.ann, root, name, bytesOf(4))
	}
	got := foundNames(w.search(w.ann, "budget"))
	want := []string{"Budget.xlsx", "Budgetary.pdf", "Old budget.txt", "mybudget.txt"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("best match first: got %v, want %v", got, want)
	}
}

// FS-2: each result carries its folder path, from the space's root to the
// folder holding it; at most 50 come back.
func TestFS2ResultsCarryTheirPathAndAtMostFifty(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	plans := w.mkdir(w.ann, root, "Plans")
	finance := w.mkdir(w.ann, plans.ID, "Finance")
	deep := w.upload(w.ann, finance.ID, "Budget 2026.xlsx", bytesOf(40))
	top := w.upload(w.ann, root, "budget top.txt", bytesOf(4))

	got := w.search(w.ann, "budg")
	if len(got) != 2 {
		t.Fatalf("FS-2: two results: %v", foundNames(got))
	}
	for _, it := range got {
		var want []crumb
		switch it.ID {
		case deep.ID:
			want = []crumb{{root, "My files"}, {plans.ID, "Plans"}, {finance.ID, "Finance"}}
		case top.ID:
			want = []crumb{{root, "My files"}}
		default:
			t.Fatalf("unexpected result %+v", it)
		}
		if fmt.Sprint(it.Path) != fmt.Sprint(want) {
			t.Errorf("FS-2: the path of %s: got %+v, want %+v", it.Name, it.Path, want)
		}
		if it.ParentID == nil || *it.ParentID != want[len(want)-1].ID {
			t.Errorf("FS-2: %s's parentId is the last folder of its path: %+v", it.Name, it.ParentID)
		}
	}
	// A result is an Item like any listing's.
	for _, it := range got {
		if it.ID == deep.ID && (it.Kind != "file" || it.SizeBytes != 40 || it.OwnerName != "Ann Archer" || it.Role != "owner" || it.ContentType == "") {
			t.Errorf("FS-2: a result carries the item's fields: %+v", it)
		}
	}

	// Sixty matching folders: fifty come back.
	for i := 0; i < 60; i++ {
		w.seedFolder(root, w.ann, fmt.Sprintf("match %02d", i))
	}
	many := w.search(w.ann, "match")
	if len(many) != MaxSearchResults || MaxSearchResults != 50 {
		t.Errorf("FS-2: at most 50 results, got %d (MaxSearchResults = %d)", len(many), MaxSearchResults)
	}
	seen := map[uuid.UUID]bool{}
	for _, it := range many {
		if seen[it.ID] {
			t.Errorf("FS-2: %s is listed twice", it.Name)
		}
		seen[it.ID] = true
	}
}

// Without a session the search is 401, as every Drive route is.
func TestSearchWithoutASessionIs401(t *testing.T) {
	w := newWorld(t)
	r := router(w.files, w.svc, nil)
	if rec := send(t, r, http.MethodGet, "/api/drive/search?q=budg", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: want 401, got %d", rec.Code)
	}
}
