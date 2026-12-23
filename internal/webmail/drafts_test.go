package webmail

// Drafts against the real engine: MW-7 (.scratch/mail/spec.md section 4,
// .scratch/mail/stage-4-test-contract.md).

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MW-7: a draft saved and changed is one draft, in Drafts, with what was
// written last.
func TestDraftSavedOnce(t *testing.T) {
	w := newWorld(t)
	first := subject("Half written")
	d := w.draft(w.asha, DraftBody{To: []string{"Ravi <" + w.address(w.ravi) + ">"}, Subject: first, HTML: "<p>Dear Ravi,</p>"})
	if d.ID == "" || d.Subject != first || len(d.To) != 1 {
		t.Fatalf("the saved draft: %+v", d)
	}
	second := subject("Fully written")
	var again Draft
	w.must(http.StatusOK, w.asha, http.MethodPut, w.boxPath(w.asha)+"/drafts/"+d.ID,
		DraftBody{To: []string{w.address(w.ravi)}, Cc: []string{"sam@example"}, Subject: second, HTML: "<p>Dear Ravi, <i>done</i>.</p>"}, &again)
	if again.ID == d.ID {
		t.Errorf("a saved draft gets a new id")
	}

	drafts := w.inFolder(w.asha, "drafts")
	if len(withSubject(drafts, first)) != 0 || len(withSubject(drafts, second)) != 1 {
		t.Fatalf("one draft, with the last subject: %d first, %d second", len(withSubject(drafts, first)), len(withSubject(drafts, second)))
	}

	var opened Draft
	w.must(http.StatusOK, w.asha, http.MethodGet, w.boxPath(w.asha)+"/drafts/"+again.ID, nil, &opened)
	if opened.Subject != second || !strings.Contains(opened.HTML, "<i>done</i>") || len(opened.Cc) != 1 || opened.Cc[0].Address != "sam@example" {
		t.Errorf("opening the draft continues it, an incomplete address kept: %+v", opened)
	}
	if w.raw(w.asha, http.MethodGet, w.boxPath(w.asha)+"/drafts/"+d.ID, nil).Code != http.StatusNotFound {
		t.Errorf("the replaced draft is gone")
	}

	// Discard deletes it.
	w.must(http.StatusNoContent, w.asha, http.MethodDelete, w.boxPath(w.asha)+"/drafts/"+again.ID, nil, nil)
	if len(withSubject(w.inFolder(w.asha, "drafts"), second)) != 0 {
		t.Errorf("a discarded draft is gone from Drafts")
	}
}

// MW-7: a mail app sees the draft over IMAP.
func TestDraftVisibleInIMAP(t *testing.T) {
	w := newWorld(t)
	subj := subject("Draft for the app")
	w.draft(w.asha, DraftBody{To: []string{outside("jo")}, Subject: subj})
	got, err := mailtest.IMAP(t, w.address(w.asha), w.appPassword(w.asha), "Drafts")
	if err != nil {
		t.Fatalf("sign in over IMAP: %v", err)
	}
	if !slices.Contains(got, subj) {
		t.Errorf("Drafts over IMAP holds %v, want %q", got, subj)
	}
}

// MW-7: sending removes the draft from Drafts.
func TestSendingRemovesDraft(t *testing.T) {
	w := newWorld(t)
	subj := subject("Off it goes")
	d := w.draft(w.asha, DraftBody{To: []string{w.address(w.ravi)}, Subject: subj, HTML: "<p>Hello</p>"})
	sent := w.send(w.asha, d.ID)
	if len(withSubject(w.inFolder(w.asha, "drafts"), subj)) != 0 {
		t.Errorf("the draft left Drafts")
	}
	if got := withSubject(w.inFolder(w.asha, "sent"), subj); len(got) != 1 || got[0].ID != sent.ID {
		t.Errorf("Sent holds the message once: %+v", got)
	}
	if w.raw(w.asha, http.MethodPost, w.boxPath(w.asha)+"/drafts/"+d.ID+"/send", nil).Code != http.StatusNotFound {
		t.Errorf("a draft cannot be sent twice")
	}
	w.arrived(w.ravi, subj)
}
