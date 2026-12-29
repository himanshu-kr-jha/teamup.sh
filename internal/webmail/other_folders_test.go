package webmail

import (
	"bytes"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
)

// IE-31's server side (stage 10, owner decision 3): the mailbox's folders
// besides the six are listed as "Other folders" by path with their counts,
// open with their conversations, and a conversation moved to Archive leaves
// the folder it was looked at in.

// importInto writes an old message straight into a folder of the person's
// account, as stage 10's importer does.
func (w *world) importInto(user uuid.UUID, folderID, subject string) mailhost.Email {
	w.t.Helper()
	raw := []byte("From: Old Friend <friend@elsewhere.test>\r\nTo: " + w.address(user) + "\r\nSubject: " + subject +
		"\r\nDate: Mon, 07 Jun 2021 08:00:00 +0000\r\nMessage-ID: <" + uuid.NewString() + "@elsewhere.test>\r\n" +
		"Content-Type: text/plain\r\n\r\nFrom the old mailbox.\r\n")
	up, err := w.engine.Upload(w.ctx(), w.accountID(user), bytes.NewReader(raw), "message/rfc822")
	if err != nil {
		w.t.Fatal(err)
	}
	made, err := w.engine.ImportEmailAt(w.ctx(), w.accountID(user), up.BlobID, []string{folderID},
		[]string{mailhost.KeywordImported}, time.Date(2021, 6, 7, 8, 0, 0, 0, time.UTC))
	if err != nil {
		w.t.Fatal(err)
	}
	return mailhost.Email{ID: made.ID, Subject: subject}
}

func TestOtherFoldersListed(t *testing.T) {
	w := newWorld(t)
	acct := w.accountID(w.asha)
	top, err := w.engine.MakeFolderUnder(w.ctx(), acct, "Imported from Gmail", "")
	if err != nil {
		t.Fatal(err)
	}
	work, err := w.engine.MakeFolderUnder(w.ctx(), acct, "Work", top)
	if err != nil {
		t.Fatal(err)
	}
	w.importInto(w.asha, work, subject("in work"))
	var out struct {
		Boxes []Box `json:"boxes"`
	}
	w.must(http.StatusOK, w.asha, http.MethodGet, "/api/mail/boxes", nil, &out)
	if len(out.Boxes) != 1 {
		t.Fatalf("her own mailbox: %+v", out.Boxes)
	}
	b := out.Boxes[0]
	if len(b.Folders) != 6 {
		t.Errorf("the six folders stay the six: %+v", b.Folders)
	}
	var found *Folder
	for i, f := range b.OtherFolders {
		if f.ID == work {
			found = &b.OtherFolders[i]
		}
		if f.Role != "" {
			t.Errorf("an other folder has no role: %+v", f)
		}
	}
	if found == nil || found.Name != "Imported from Gmail/Work" || found.Total != 1 || found.Unread != 1 {
		t.Errorf("Other folders lists Imported from Gmail/Work with its counts: %+v", b.OtherFolders)
	}
}

func TestOtherFolderOpensAndMovesToArchive(t *testing.T) {
	w := newWorld(t)
	acct := w.accountID(w.asha)
	clients, err := w.engine.MakeFolderUnder(w.ctx(), acct, "Clients", "")
	if err != nil {
		t.Fatal(err)
	}
	s := subject("acme")
	e := w.importInto(w.asha, clients, s)
	page := w.threads(w.asha, "folder="+clients)
	r, ok := row(page, s)
	if !ok {
		t.Fatalf("the folder opens with its conversation: %+v", page.Threads)
	}
	w.must(http.StatusOK, w.asha, http.MethodPost, "/api/mail/boxes/"+w.box(w.asha).String()+"/messages/move",
		map[string]any{"threadIds": []string{r.ID}, "from": clients, "to": "archive"}, nil)
	heads, err := w.engine.EmailHeads(w.ctx(), acct, []string{e.ID})
	if err != nil || len(heads) != 1 {
		t.Fatalf("read the message again: %v %d", err, len(heads))
	}
	if heads[0].MailboxIDs[clients] || len(heads[0].MailboxIDs) != 1 || w.folderOf(w.asha, e.ID) != "archive" {
		t.Errorf("Move to Archive takes it out of the folder into Archive: %v", heads[0].MailboxIDs)
	}
	if _, ok := row(w.threads(w.asha, "folder="+clients), s); ok {
		t.Errorf("the conversation is gone from the folder")
	}
}
