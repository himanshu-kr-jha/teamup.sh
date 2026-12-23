package webmail

// MR-1, MR-11, MR-12: the mailboxes a person may open, the unread badge,
// and what the routes say while the engine cannot be reached.

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MR-1: GET /boxes lists the caller's own mailbox with its six folders and
// counts.
func TestBoxesListsOwnMailboxOnly(t *testing.T) {
	w := newWorld(t)
	w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	var out struct {
		Boxes []Box `json:"boxes"`
	}
	w.must(http.StatusOK, w.asha, http.MethodGet, "/api/mail/boxes", nil, &out)
	if len(out.Boxes) != 1 {
		t.Fatalf("one mailbox, her own: %+v", out.Boxes)
	}
	b := out.Boxes[0]
	if b.ID != w.box(w.asha) || b.Address != w.address(w.asha) || b.Kind != "personal" {
		t.Errorf("her own mailbox: %+v", b)
	}
	if b.ID == w.box(w.ravi) {
		t.Error("never Ravi's")
	}
	want := []string{"inbox", "sent", "drafts", "archive", "junk", "trash"}
	if len(b.Folders) != len(want) {
		t.Fatalf("six folders: %+v", b.Folders)
	}
	for i, role := range want {
		if b.Folders[i].Role != role || b.Folders[i].ID == "" {
			t.Errorf("folder %d is %s: %+v", i, role, b.Folders[i])
		}
	}
	if in := b.Folders[0]; in.Name != "Inbox" || in.Total != 1 || in.Unread != 1 {
		t.Errorf("the Inbox counts its one unread conversation: %+v", in)
	}
	if b.Folders[4].Name != "Spam" {
		t.Errorf("Junk is called Spam: %+v", b.Folders[4])
	}
}

// MR-1: another member's mailbox is never opened: every route answers 404.
func TestAnotherMailboxIs404(t *testing.T) {
	w := newWorld(t)
	e := w.deliver(w.ravi, "png-real.eml", mailtest.EML{})
	ravis := "/api/mail/boxes/" + w.box(w.ravi).String()
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, ravis + "/threads", nil},
		{http.MethodGet, ravis + "/threads/" + e.ThreadID, nil},
		{http.MethodPost, ravis + "/messages/flags", map[string]any{"ids": []string{e.ID}, "read": true}},
		{http.MethodPost, ravis + "/messages/move", map[string]any{"ids": []string{e.ID}, "to": "trash"}},
		{http.MethodPost, ravis + "/trash/empty", nil},
		{http.MethodGet, ravis + "/messages/" + e.ID + "/attachments/2", nil},
		{http.MethodGet, ravis + "/messages/" + e.ID + "/raw", nil},
		{http.MethodGet, "/api/mail/boxes/not-a-mailbox/threads", nil},
	} {
		if rec := w.raw(w.asha, c.method, c.path, c.body); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s answered %d for Asha, want 404: %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if got := w.keywords(w.ravi, e.ID); got["$seen"] {
		t.Error("and Ravi's message was not touched")
	}
	if f := w.folderOf(w.ravi, e.ID); f != "inbox" {
		t.Errorf("it stays in his Inbox, not %s", f)
	}
}

// MR-11: GET /unread counts unread conversations in the Inbox only, not in
// Spam.
func TestUnreadCountsInboxOnly(t *testing.T) {
	w := newWorld(t)
	first := w.deliver(w.asha, "thread-1.eml", mailtest.EML{})
	w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	spam := w.deliver(w.asha, "png-fake.eml", mailtest.EML{Verdict: mailtest.Spam})
	if f := w.folderOf(w.asha, spam.ID); f != "junk" {
		t.Fatalf("the spam lands in Junk, not %s", f)
	}
	var out Unread
	w.must(http.StatusOK, w.asha, http.MethodGet, "/api/mail/unread", nil, &out)
	if out.Total != 2 || len(out.Boxes) != 1 || out.Boxes[0].ID != w.box(w.asha) || out.Boxes[0].Unread != 2 {
		t.Fatalf("two unread conversations in the Inbox: %+v", out)
	}
	w.must(http.StatusOK, w.asha, http.MethodPost, "/api/mail/boxes/"+w.box(w.asha).String()+"/messages/flags",
		map[string]any{"ids": []string{first.ID}, "read": true}, nil)
	w.must(http.StatusOK, w.asha, http.MethodGet, "/api/mail/unread", nil, &out)
	if out.Total != 1 {
		t.Errorf("one once the first is read: %+v", out)
	}
	w.must(http.StatusOK, w.ravi, http.MethodGet, "/api/mail/unread", nil, &out)
	if out.Total != 0 {
		t.Errorf("Ravi has none: %+v", out)
	}
}

// MR-12: with the engine unreachable every mail route answers 503 with one
// sentence, and the rest of TeamUp works.
func TestEngineDownAnswers503(t *testing.T) {
	w := newWorld(t)
	down := w.service(downEngine())
	box := "/api/mail/boxes/" + w.box(w.asha).String()
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/mail/boxes", nil},
		{http.MethodGet, "/api/mail/unread", nil},
		{http.MethodGet, box + "/threads?folder=inbox", nil},
		{http.MethodGet, box + "/threads/abc", nil},
		{http.MethodPost, box + "/messages/move", map[string]any{"ids": []string{"abc"}, "to": "archive"}},
		{http.MethodPost, box + "/messages/flags", map[string]any{"ids": []string{"abc"}, "read": true}},
		{http.MethodGet, box + "/messages/abc/raw", nil},
	} {
		rec := w.rawWith(down, w.asha, c.method, c.path, c.body)
		var body struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != http.StatusServiceUnavailable || body.Error != SentenceUnreachable {
			t.Errorf("%s %s answered %d %q, want 503 %q", c.method, c.path, rec.Code, body.Error, SentenceUnreachable)
		}
	}
	// Her mail settings live in TeamUp, and still answer.
	if rec := w.rawWith(down, w.asha, http.MethodGet, "/api/mail/prefs", nil); rec.Code != http.StatusOK {
		t.Errorf("the rest of TeamUp works: prefs answered %d: %s", rec.Code, rec.Body)
	}
	if me, err := w.boxes.Me(w.ctx(), w.org.ID, w.asha); err != nil || !me.On {
		t.Errorf("and so does Settings, Mail: %+v %v", me, err)
	}
}
