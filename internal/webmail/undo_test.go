package webmail

// What moving a conversation may and may not touch, Undo putting things back
// exactly, a mail app's own Archive folder, and a move of messages some of
// which are already gone.

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// moveAll moves a selection through the route and answers what it did.
func (w *world) moveAll(user uuid.UUID, sel map[string]any) MoveResult {
	w.t.Helper()
	var out MoveResult
	w.must(http.StatusOK, user, http.MethodPost, "/api/mail/boxes/"+w.box(user).String()+"/messages/move", sel, &out)
	return out
}

// restore puts back what a move answered.
func (w *world) restore(user uuid.UUID, items []Previous) {
	w.t.Helper()
	var out struct {
		Restored int `json:"restored"`
	}
	w.must(http.StatusOK, user, http.MethodPost, "/api/mail/boxes/"+w.box(user).String()+"/messages/restore",
		map[string]any{"items": items}, &out)
	if out.Restored != len(items) {
		w.t.Errorf("restored %d of %d", out.Restored, len(items))
	}
}

// ownReply is Asha's reply to an outside message, saved into her Sent by her
// mail app after sending it, as mail apps do: it joins the conversation.
func (w *world) ownReply(to mailhost.Email) mailhost.Email {
	w.t.Helper()
	subject := "Re: " + to.Subject
	ref := "<" + to.MessageID[0] + ">"
	raw := fmt.Sprintf("From: Asha Patel <%s>\r\nTo: Bob Okafor <bob@outside.test>\r\nSubject: %s\r\nDate: %s\r\n"+
		"Message-ID: <reply-%d@%s>\r\nIn-Reply-To: %s\r\nReferences: %s\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: text/plain; charset=utf-8\r\n\r\nThanks Bob, I will read it today.\r\n",
		w.address(w.asha), subject, time.Now().UTC().Format(time.RFC1123Z), time.Now().UnixNano(), w.domainName, ref, ref)
	mailtest.IMAPAppend(w.t, w.address(w.asha), w.appPassword(w.asha), "Sent Items", []byte(raw))
	reply := w.arrived(w.asha, subject)
	if reply.ThreadID != to.ThreadID {
		w.t.Fatalf("the reply joins the conversation: %s, not %s", reply.ThreadID, to.ThreadID)
	}
	if f := w.folderOf(w.asha, reply.ID); f != "sent" {
		w.t.Fatalf("the reply is in Sent, not %s", f)
	}
	return reply
}

// A conversation archived, trashed or reported as spam leaves the person's
// own reply in Sent, untouched, whether it is named by the conversation or by
// every message id.
func TestConversationMoveLeavesOwnReplyInSent(t *testing.T) {
	w := newWorld(t)
	outside := w.deliver(w.asha, "thread-1.eml", mailtest.EML{})
	reply := w.ownReply(outside)
	for _, to := range []string{ToArchive, ToTrash, ToJunk} {
		for _, sel := range []map[string]any{
			{"threadIds": []string{outside.ThreadID}, "from": "inbox", "to": to},
			{"ids": []string{outside.ID, reply.ID}, "to": to},
		} {
			got := w.moveAll(w.asha, sel)
			if got.Moved != 1 || len(got.Restore) != 1 || got.Restore[0].ID != outside.ID {
				t.Fatalf("%v moves the outside message only: %+v", sel, got)
			}
			if f := w.folderOf(w.asha, outside.ID); f != to {
				t.Errorf("%v: the outside message is in %s", sel, f)
			}
			if f := w.folderOf(w.asha, reply.ID); f != "sent" {
				t.Errorf("%v: the reply stays in Sent, not %s", sel, f)
			}
			if k := w.keywords(w.asha, reply.ID); k["$junk"] || k["$notjunk"] {
				t.Errorf("%v: no spam keyword on the reply: %v", sel, k)
			}
			w.restore(w.asha, got.Restore)
			if f := w.folderOf(w.asha, outside.ID); f != "inbox" {
				t.Fatalf("Undo puts it back in the Inbox, not %s", f)
			}
			if k := w.keywords(w.asha, outside.ID); k["$junk"] || k["$notjunk"] {
				t.Errorf("and takes off what the move set: %v", k)
			}
		}
	}
}

// A move takes a message out of the folder it leaves only: one a mail app
// also filed in a folder of its own keeps it.
func TestMoveKeepsOtherFolders(t *testing.T) {
	w := newWorld(t)
	secret := w.appPassword(w.asha)
	mailtest.IMAPCreate(t, w.address(w.asha), secret, "Projects")
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	folders, err := w.engine.Folders(w.ctx(), w.accountID(w.asha))
	if err != nil {
		t.Fatal(err)
	}
	projects := ""
	for _, f := range folders {
		if f.Name == "Projects" {
			projects = f.ID
		}
	}
	if err := w.engine.UpdateEmails(w.ctx(), w.accountID(w.asha), []string{e.ID}, map[string]any{"mailboxIds/" + projects: true}); err != nil {
		t.Fatal(err)
	}
	w.moveAll(w.asha, map[string]any{"ids": []string{e.ID}, "to": ToArchive})
	heads, err := w.engine.EmailHeads(w.ctx(), w.accountID(w.asha), []string{e.ID})
	if err != nil || len(heads) != 1 {
		t.Fatal(err)
	}
	if !heads[0].MailboxIDs[projects] || len(heads[0].MailboxIDs) != 2 {
		t.Errorf("archived and still in Projects, no longer in the Inbox: %v", heads[0].MailboxIDs)
	}
}

// Undo puts every message back exactly where it was, whichever folder the
// move started from, and takes off the spam keyword the move set.
func TestUndoRestoresExactly(t *testing.T) {
	w := newWorld(t)
	// Trash from Archive, undone, is back in Archive.
	a := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	w.moveAll(w.asha, map[string]any{"ids": []string{a.ID}, "to": ToArchive})
	got := w.moveAll(w.asha, map[string]any{"threadIds": []string{a.ThreadID}, "from": "archive", "to": ToTrash})
	w.restore(w.asha, got.Restore)
	if f := w.folderOf(w.asha, a.ID); f != "archive" {
		t.Errorf("Trash from Archive, undone, is in Archive, not %s", f)
	}
	// Not spam, undone, is back in Spam with the keywords it had.
	s := w.deliver(w.asha, "thread-1.eml", mailtest.EML{Verdict: mailtest.Spam})
	if f := w.folderOf(w.asha, s.ID); f != "junk" {
		t.Fatalf("it arrives in Junk, not %s", f)
	}
	had := w.keywords(w.asha, s.ID)
	got = w.moveAll(w.asha, map[string]any{"threadIds": []string{s.ThreadID}, "from": "junk", "to": ToNotJunk})
	if !w.keywords(w.asha, s.ID)["$notjunk"] {
		t.Fatal("Not spam sets $notjunk")
	}
	w.restore(w.asha, got.Restore)
	if f := w.folderOf(w.asha, s.ID); f != "junk" {
		t.Errorf("Not spam, undone, is in Spam, not %s", f)
	}
	k := w.keywords(w.asha, s.ID)
	if k["$notjunk"] || k["$junk"] != had["$junk"] {
		t.Errorf("with the keywords it had (%v): %v", had, k)
	}
}

// A top-level folder named Archive that a mail app made, with no role, is
// taken as the Archive, and every route keeps working.
func TestMailAppArchiveIsAdopted(t *testing.T) {
	w := newWorld(t)
	mailtest.IMAPCreate(t, w.address(w.asha), w.appPassword(w.asha), "Archive")
	var out struct {
		Boxes []Box `json:"boxes"`
	}
	w.must(http.StatusOK, w.asha, http.MethodGet, "/api/mail/boxes", nil, &out)
	folders, err := w.engine.Folders(w.ctx(), w.accountID(w.asha))
	if err != nil {
		t.Fatal(err)
	}
	var archives []mailhost.Folder
	for _, f := range folders {
		if f.Name == "Archive" {
			archives = append(archives, f)
		}
	}
	if len(archives) != 1 || archives[0].Role != "archive" {
		t.Fatalf("the mail app's Archive is the Archive, and no second one is made: %+v", archives)
	}
	if len(out.Boxes) != 1 || len(out.Boxes[0].Folders) != 6 || out.Boxes[0].Folders[3].ID != archives[0].ID {
		t.Errorf("it is listed as the Archive: %+v", out.Boxes)
	}
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	w.moveAll(w.asha, map[string]any{"ids": []string{e.ID}, "to": ToArchive})
	if f := w.folderOf(w.asha, e.ID); f != "archive" {
		t.Errorf("archiving files into it, not %s", f)
	}
}

// A move of messages some of which are gone moves the rest and says how
// many; a flag change likewise.
func TestMovePartlyGoneCountsWhatMoved(t *testing.T) {
	w := newWorld(t)
	a := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	b := w.deliver(w.asha, "thread-1.eml", mailtest.EML{})
	if err := w.engine.DestroyEmails(w.ctx(), w.accountID(w.asha), []string{b.ID}); err != nil {
		t.Fatal(err)
	}
	got := w.moveAll(w.asha, map[string]any{"ids": []string{a.ID, b.ID}, "to": ToArchive})
	if got.Moved != 1 || len(got.Restore) != 1 || got.Restore[0].ID != a.ID || !slices.Contains(got.Restore[0].MailboxIDs, w.inboxID()) {
		t.Errorf("one moved, from the Inbox: %+v", got)
	}
	var flags struct {
		Changed int `json:"changed"`
	}
	w.must(http.StatusOK, w.asha, http.MethodPost, "/api/mail/boxes/"+w.box(w.asha).String()+"/messages/flags",
		map[string]any{"ids": []string{a.ID, b.ID}, "read": true}, &flags)
	if flags.Changed != 1 {
		t.Errorf("one marked read: %+v", flags)
	}
}

// inboxID is Asha's Inbox in the engine.
func (w *world) inboxID() string {
	w.t.Helper()
	folders, err := w.engine.Folders(w.ctx(), w.accountID(w.asha))
	if err != nil {
		w.t.Fatal(err)
	}
	for _, f := range folders {
		if f.Role == "inbox" {
			return f.ID
		}
	}
	w.t.Fatal("no Inbox")
	return ""
}
