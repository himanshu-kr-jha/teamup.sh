package webmail

// MR-7: Report spam and Not spam move the mail and set the keywords that
// train the engine's spam filter for the account.

import (
	"net/http"
	"testing"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

func (w *world) move(ids []string, to string) {
	w.t.Helper()
	var out struct {
		Moved int `json:"moved"`
	}
	w.must(http.StatusOK, w.asha, http.MethodPost, "/api/mail/boxes/"+w.box(w.asha).String()+"/messages/move",
		map[string]any{"ids": ids, "to": to}, &out)
	if out.Moved != len(ids) {
		w.t.Errorf("moved %d of %d", out.Moved, len(ids))
	}
}

func TestReportSpamMovesAndFlags(t *testing.T) {
	w := newWorld(t)
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	w.move([]string{e.ID}, ToJunk)
	if f := w.folderOf(w.asha, e.ID); f != "junk" {
		t.Errorf("it moves to Junk, not %s", f)
	}
	if k := w.keywords(w.asha, e.ID); !k["$junk"] || k["$notjunk"] {
		t.Errorf("and carries $junk: %v", k)
	}
	if _, ok := row(w.threads(w.asha, "folder=inbox"), e.Subject); ok {
		t.Error("it is gone from the Inbox")
	}
	if _, ok := row(w.threads(w.asha, "folder=junk"), e.Subject); !ok {
		t.Error("and listed in Spam")
	}
	// Archive and Trash move without training anything.
	other := w.deliver(w.asha, "thread-1.eml", mailtest.EML{})
	w.move([]string{other.ID}, ToArchive)
	if f := w.folderOf(w.asha, other.ID); f != "archive" {
		t.Errorf("archived, not %s", f)
	}
	w.move([]string{other.ID}, ToTrash)
	if f := w.folderOf(w.asha, other.ID); f != "trash" {
		t.Errorf("trashed, not %s", f)
	}
	if k := w.keywords(w.asha, other.ID); k["$junk"] || k["$notjunk"] {
		t.Errorf("no spam keyword on it: %v", k)
	}
	if rec := w.raw(w.asha, http.MethodPost, "/api/mail/boxes/"+w.box(w.asha).String()+"/messages/move",
		map[string]any{"ids": []string{e.ID}, "to": "drafts"}); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown target answers 400, not %d", rec.Code)
	}
}

func TestNotSpamMovesAndFlags(t *testing.T) {
	w := newWorld(t)
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{Verdict: mailtest.Spam})
	if f := w.folderOf(w.asha, e.ID); f != "junk" {
		t.Fatalf("it arrives in Junk, not %s", f)
	}
	w.move([]string{e.ID}, ToNotJunk)
	if f := w.folderOf(w.asha, e.ID); f != "inbox" {
		t.Errorf("it moves to the Inbox, not %s", f)
	}
	if k := w.keywords(w.asha, e.ID); !k["$notjunk"] || k["$junk"] {
		t.Errorf("and carries $notjunk: %v", k)
	}
	if _, ok := row(w.threads(w.asha, "folder=inbox"), e.Subject); !ok {
		t.Error("it is listed in the Inbox")
	}
}
