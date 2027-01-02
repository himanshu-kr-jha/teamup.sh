package drive

// The boards' Drive places and details: Recent (what I opened or changed
// lately), Starred (my own stars, private), a file's activity, and how many
// files a folder holds.

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

type placeItemJSON struct {
	itemJSON
	Starred   bool    `json:"starred"`
	FileCount *int    `json:"fileCount"`
	Path      []crumb `json:"path"`
}

type eventJSON struct {
	Action    string    `json:"action"`
	ActorName string    `json:"actorName"`
	Detail    string    `json:"detail"`
	At        time.Time `json:"at"`
}

func (w *world) place(who uuid.UUID, which string) []placeItemJSON {
	w.t.Helper()
	rec := w.do(who, http.MethodGet, "/api/drive/"+which, nil)
	expectCode(w.t, rec, http.StatusOK, "GET /drive/"+which)
	return decode[struct {
		Items []placeItemJSON `json:"items"`
	}](w.t, rec).Items
}

func namesOf(items []placeItemJSON) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.Name)
	}
	return out
}

func (w *world) open(who, id uuid.UUID) {
	w.t.Helper()
	expectCode(w.t, w.do(who, http.MethodGet, "/api/drive/items/"+id.String()+"/link", nil), http.StatusOK, "open")
}

// stranger is somebody of another organization, with their own session.
func (w *world) stranger() session {
	other := testsupport.SeedOrg(w.t, w.pool)
	return session{org: other.ID, user: other.OwnerID, role: "owner", perms: []string{"*"}}
}

func (w *world) doAs(s session, method, path string, body any) int {
	w.t.Helper()
	return send(w.t, router(w.files, w.svc, &s), method, path, body).Code
}

func TestRecentIsWhatIOpenedOrChangedNewestFirst(t *testing.T) {
	w := newShareWorld(t)
	root := w.root(w.ann)
	first := w.upload(w.ann, root, "first.txt", bytesOf(10))
	second := w.upload(w.ann, root, "second.txt", bytesOf(10))
	w.share(w.ann, first.ID, "none", toUser(w.bob, "viewer"))

	// Opening the first makes it the newest.
	w.exec(`UPDATE drive_activity SET created_at = created_at - interval '1 minute' WHERE item_id = ANY($1)`,
		[]uuid.UUID{first.ID, second.ID})
	w.open(w.ann, first.ID)
	got := namesOf(w.place(w.ann, "recent"))
	if len(got) != 2 || got[0] != "first.txt" || got[1] != "second.txt" {
		t.Errorf("Ann's recent: %v, want first.txt then second.txt", got)
	}

	// Recent is per person: Bob has opened nothing yet.
	if got := w.place(w.bob, "recent"); len(got) != 0 {
		t.Errorf("Bob's recent before opening anything: %v", namesOf(got))
	}
	w.open(w.bob, first.ID)
	if got := namesOf(w.place(w.bob, "recent")); len(got) != 1 || got[0] != "first.txt" {
		t.Errorf("Bob's recent after opening the shared file: %v", got)
	}
	// Taken away from Bob, it leaves his recent.
	w.share(w.ann, first.ID, "none")
	if got := w.place(w.bob, "recent"); len(got) != 0 {
		t.Errorf("a file no longer shared stays in Bob's recent: %v", namesOf(got))
	}
	// In the trash, it leaves Ann's too.
	expectCode(t, w.trash(w.ann, second.ID), http.StatusOK, "trash")
	if got := namesOf(w.place(w.ann, "recent")); len(got) != 1 || got[0] != "first.txt" {
		t.Errorf("Ann's recent after trashing second.txt: %v", got)
	}
	if code := w.doAs(w.stranger(), http.MethodGet, "/api/drive/recent", nil); code != http.StatusOK {
		t.Errorf("another organization's recent: %d", code)
	}
}

func TestStarsArePrivateAndOnlyForWhatICanSee(t *testing.T) {
	w := newShareWorld(t)
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Designs")
	file := w.upload(w.ann, root, "logo.png", bytesOf(50))
	hidden := w.upload(w.ann, root, "secret.txt", bytesOf(5))
	w.share(w.ann, file.ID, "none", toUser(w.bob, "viewer"))

	for _, id := range []uuid.UUID{folder.ID, file.ID} {
		expectCode(t, w.do(w.ann, http.MethodPut, "/api/drive/items/"+id.String()+"/star", nil), http.StatusNoContent, "star")
	}
	got := w.place(w.ann, "starred")
	if len(got) != 2 {
		t.Fatalf("Ann's starred: %v", namesOf(got))
	}
	for _, it := range got {
		if !it.Starred {
			t.Errorf("%s in Starred is not marked starred", it.Name)
		}
	}
	// Ann's stars are hers: Bob sees the shared file unstarred, and no stars.
	if got := w.place(w.bob, "starred"); len(got) != 0 {
		t.Errorf("Bob sees Ann's stars: %v", namesOf(got))
	}
	rec := w.do(w.ann, http.MethodGet, "/api/drive/folders/"+root.String(), nil)
	list := decode[struct {
		Items []placeItemJSON `json:"items"`
	}](t, rec).Items
	for _, it := range list {
		want := it.ID == file.ID || it.ID == folder.ID
		if it.Starred != want {
			t.Errorf("%s in Ann's folder: starred %v, want %v", it.Name, it.Starred, want)
		}
	}

	// Bob may star what is shared with him, not what is not.
	expectCode(t, w.do(w.bob, http.MethodPut, "/api/drive/items/"+file.ID.String()+"/star", nil), http.StatusNoContent, "Bob stars the shared file")
	expectCode(t, w.do(w.bob, http.MethodPut, "/api/drive/items/"+hidden.ID.String()+"/star", nil), http.StatusNotFound, "Bob stars a file he cannot see")
	if code := w.doAs(w.stranger(), http.MethodPut, "/api/drive/items/"+file.ID.String()+"/star", nil); code != http.StatusNotFound {
		t.Errorf("another organization starred Ann's file: %d", code)
	}

	// Unstarring takes it out.
	expectCode(t, w.do(w.ann, http.MethodDelete, "/api/drive/items/"+folder.ID.String()+"/star", nil), http.StatusNoContent, "unstar")
	if got := namesOf(w.place(w.ann, "starred")); len(got) != 1 || got[0] != "logo.png" {
		t.Errorf("Ann's starred after unstarring the folder: %v", got)
	}
}

func TestAFilesActivitySaysWhoDidWhat(t *testing.T) {
	w := newShareWorld(t)
	root := w.root(w.ann)
	dest := w.mkdir(w.ann, root, "Release")
	file := w.upload(w.ann, root, "notes.pdf", bytesOf(100))
	expectCode(t, w.rename(w.ann, file.ID, "Release notes.pdf"), http.StatusOK, "rename")
	expectCode(t, w.move(w.ann, dest.ID, file.ID), http.StatusOK, "move")
	w.share(w.ann, file.ID, "none", toUser(w.bob, "viewer"))
	w.open(w.bob, file.ID)
	w.open(w.bob, file.ID) // opened twice in a row, said once

	rec := w.do(w.ann, http.MethodGet, "/api/drive/items/"+file.ID.String()+"/activity", nil)
	expectCode(t, rec, http.StatusOK, "activity")
	events := decode[struct {
		Events []eventJSON `json:"events"`
	}](t, rec).Events
	var actions []string
	for _, e := range events {
		actions = append(actions, e.Action+":"+e.ActorName)
	}
	want := []string{"opened:Bob Baker", "shared:Ann Archer", "moved:Ann Archer", "renamed:Ann Archer", "uploaded:Ann Archer"}
	if len(actions) != len(want) {
		t.Fatalf("activity: %v, want %v", actions, want)
	}
	for i := range want {
		if actions[i] != want[i] {
			t.Errorf("activity[%d] = %s, want %s (all: %v)", i, actions[i], want[i], actions)
		}
	}
	if events[3].Detail != "notes.pdf" || events[2].Detail != "Release" {
		t.Errorf("details: renamed from %q, moved to %q", events[3].Detail, events[2].Detail)
	}

	// Somebody who cannot see the file cannot see its activity.
	expectCode(t, w.do(w.cy, http.MethodGet, "/api/drive/items/"+file.ID.String()+"/activity", nil), http.StatusNotFound, "Cy")
	if code := w.doAs(w.stranger(), http.MethodGet, "/api/drive/items/"+file.ID.String()+"/activity", nil); code != http.StatusNotFound {
		t.Errorf("another organization read the activity: %d", code)
	}
}

func TestAFolderSaysHowManyFilesItHolds(t *testing.T) {
	w := newWorld(t)
	root := w.root(w.ann)
	folder := w.mkdir(w.ann, root, "Screens")
	w.mkdir(w.ann, folder.ID, "Old")
	w.upload(w.ann, folder.ID, "a.png", bytesOf(10))
	w.upload(w.ann, folder.ID, "b.png", bytesOf(10))
	gone := w.upload(w.ann, folder.ID, "c.png", bytesOf(10))
	expectCode(t, w.trash(w.ann, gone.ID), http.StatusOK, "trash")

	rec := w.do(w.ann, http.MethodGet, "/api/drive/folders/"+root.String(), nil)
	list := decode[struct {
		Items []placeItemJSON `json:"items"`
	}](t, rec).Items
	for _, it := range list {
		if it.ID != folder.ID {
			continue
		}
		if it.FileCount == nil || *it.FileCount != 2 {
			t.Errorf("Screens holds 2 files, said %v", it.FileCount)
		}
		return
	}
	t.Fatal("Screens is not in the list")
}

// Where a file was sent is named only when anybody who can see the file may
// know the conversation: a public channel by its name, a private channel or
// a direct message only in general words.
func TestASentFileNamesOnlyAPublicChannel(t *testing.T) {
	w := newConvWorld(t)
	public := w.channel("release", w.ann, w.bob)
	w.exec(`UPDATE channels SET type = 'public', is_private = false WHERE id = $1`, public)
	private := w.channel("hiring", w.ann, w.bob)
	dm := w.directMessage(w.ann, w.bob)
	file, _ := w.annsFile("offer.pdf", 20)

	for _, ch := range []uuid.UUID{public, private, dm} {
		expectCode(t, w.sendToChannels(w.ann, file.ID, "", ch), http.StatusCreated, "send")
	}
	rec := w.do(w.ann, http.MethodGet, "/api/drive/items/"+file.ID.String()+"/activity", nil)
	expectCode(t, rec, http.StatusOK, "activity")
	var sent []string
	for _, e := range decode[struct {
		Events []eventJSON `json:"events"`
	}](t, rec).Events {
		if e.Action == "sent" {
			sent = append(sent, e.Detail)
		}
	}
	want := []string{"a conversation", "a private channel", "# release"}
	if len(sent) != len(want) {
		t.Fatalf("sent lines: %q, want %q", sent, want)
	}
	for i := range want {
		if sent[i] != want[i] {
			t.Errorf("sent[%d] = %q, want %q (all %q)", i, sent[i], want[i], sent)
		}
	}
}
