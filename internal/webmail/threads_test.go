package webmail

// MR-2 to MR-4 and MR-8: the Inbox's list, opening a conversation and its
// read flag on both sides, conversations, and search.

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MR-2: a delivered message is first in the Inbox with its sender, subject,
// snippet and unread.
func TestDeliveredMessageIsFirstAndUnread(t *testing.T) {
	w := newWorld(t)
	w.deliver(w.asha, "thread-1.eml", mailtest.EML{})
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{From: "Lena Ortiz <lena@outside.test>"})
	page := w.threads(w.asha, "folder=inbox")
	if len(page.Threads) != 2 {
		t.Fatalf("two conversations: %+v", page.Threads)
	}
	r := page.Threads[0]
	if r.ID != e.ThreadID || r.Subject != e.Subject {
		t.Fatalf("the newest is first: %+v", r)
	}
	if len(r.From) != 1 || r.From[0].Address != "lena@outside.test" || r.From[0].Name != "Lena Ortiz" {
		t.Errorf("its sender: %+v", r.From)
	}
	if !strings.Contains(r.Snippet, "zanzibarquokka") || len([]rune(r.Snippet)) > maxSnippet {
		t.Errorf("its snippet: %q", r.Snippet)
	}
	if !r.Unread || r.Count != 1 || r.HasAttachments || r.ReceivedAt.IsZero() {
		t.Errorf("unread, one message, no file: %+v", r)
	}
	if len(r.MessageIDs) != 1 || r.MessageIDs[0] != e.ID {
		t.Errorf("the row names its message: %v", r.MessageIDs)
	}
	if page.Next != nil {
		t.Errorf("one page only: %v", *page.Next)
	}
}

// MR-2: opening the conversation marks it read in IMAP too.
func TestOpeningMarksReadInIMAP(t *testing.T) {
	w := newWorld(t)
	secret := w.appPassword(w.asha)
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	if mailtest.IMAPSeen(t, w.address(w.asha), secret, "INBOX", e.Subject, false) {
		t.Fatal("it arrives unread")
	}
	var c Conversation
	w.must(http.StatusOK, w.asha, http.MethodGet, "/api/mail/boxes/"+w.box(w.asha).String()+"/threads/"+e.ThreadID, nil, &c)
	if len(c.Messages) != 1 || !c.Messages[0].Unread || c.Messages[0].ID != e.ID {
		t.Fatalf("the conversation says the message was unread when opened: %+v", c.Messages)
	}
	if !strings.Contains(c.Messages[0].Text, "zanzibarquokka") {
		t.Errorf("with its text: %q", c.Messages[0].Text)
	}
	if !mailtest.IMAPSeen(t, w.address(w.asha), secret, "INBOX", e.Subject, false) {
		t.Error("a mail app sees it read")
	}
	if r, _ := row(w.threads(w.asha, "folder=inbox"), e.Subject); r.Unread {
		t.Error("and so does the list")
	}
}

// MR-2: ?peek=1 does not mark it read.
func TestPeekDoesNotMarkRead(t *testing.T) {
	w := newWorld(t)
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	w.must(http.StatusOK, w.asha, http.MethodGet, "/api/mail/boxes/"+w.box(w.asha).String()+"/threads/"+e.ThreadID+"?peek=1", nil, nil)
	if w.keywords(w.asha, e.ID)["$seen"] {
		t.Error("peeking leaves it unread")
	}
	if r, _ := row(w.threads(w.asha, "folder=inbox"), e.Subject); !r.Unread {
		t.Error("the list still shows it unread")
	}
}

// MR-3: a message marked read in a mail app shows read in TeamUp on the
// next list.
func TestIMAPReadShowsRead(t *testing.T) {
	w := newWorld(t)
	secret := w.appPassword(w.asha)
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	if r, _ := row(w.threads(w.asha, "folder=inbox"), e.Subject); !r.Unread {
		t.Fatal("it starts unread")
	}
	mailtest.IMAPSeen(t, w.address(w.asha), secret, "INBOX", e.Subject, true)
	r, ok := row(w.threads(w.asha, "folder=inbox"), e.Subject)
	if !ok || r.Unread {
		t.Errorf("read in a mail app, read in TeamUp: %+v", r)
	}
}

// MR-4: a conversation of three messages, one a reply from outside, is one
// thread in date order.
func TestConversationIsOneThread(t *testing.T) {
	w := newWorld(t)
	// The three keep the fixture's subjects, so the engine threads them by
	// their References and subjects; another test's copies live in another
	// account.
	one := w.deliver(w.asha, "thread-1.eml", mailtest.EML{Subject: "Quarterly plan"})
	time.Sleep(1100 * time.Millisecond)
	two := w.deliver(w.asha, "thread-2.eml", mailtest.EML{Subject: "Re: Quarterly plan"})
	time.Sleep(1100 * time.Millisecond)
	three := w.deliver(w.asha, "thread-3.eml", mailtest.EML{Subject: "Re: Quarterly plan"}, two.ID)
	if one.ThreadID != two.ThreadID || two.ThreadID != three.ThreadID {
		t.Fatalf("one thread in the engine: %s %s %s", one.ThreadID, two.ThreadID, three.ThreadID)
	}
	page := w.threads(w.asha, "folder=inbox")
	if len(page.Threads) != 1 || page.Threads[0].Count != 3 || page.Threads[0].ID != one.ThreadID {
		t.Fatalf("one row of three messages: %+v", page.Threads)
	}
	if ids := page.Threads[0].MessageIDs; len(ids) != 3 || ids[0] != one.ID || ids[2] != three.ID {
		t.Errorf("the row names its three messages, oldest first: %v", ids)
	}
	if len(page.Threads[0].From) != 2 {
		t.Errorf("each sender once, Bob and Carol: %+v", page.Threads[0].From)
	}
	var c Conversation
	w.must(http.StatusOK, w.asha, http.MethodGet, "/api/mail/boxes/"+w.box(w.asha).String()+"/threads/"+one.ThreadID, nil, &c)
	if len(c.Messages) != 3 {
		t.Fatalf("three messages: %+v", c.Messages)
	}
	for i, want := range []string{one.ID, two.ID, three.ID} {
		if c.Messages[i].ID != want {
			t.Errorf("message %d is %s, got %s", i, want, c.Messages[i].ID)
		}
	}
	if c.Subject != "Quarterly plan" {
		t.Errorf("the conversation is named by its first message: %q", c.Subject)
	}
	if c.Messages[1].From.Address != "carol@client.test" {
		t.Errorf("the reply from outside: %+v", c.Messages[1].From)
	}
}

// search waits for the engine's index to have the message, and answers the
// conversations q finds anywhere but Spam and Trash.
func search(w *world, q, subject string) ThreadPage {
	w.t.Helper()
	var page ThreadPage
	mailtest.Eventually(w.t, 30*time.Second, q+" finds "+subject, func() bool {
		page = w.threads(w.asha, "q="+url.QueryEscape(q))
		_, ok := row(page, subject)
		return ok
	})
	return page
}

// MR-8: search by a word in the body.
func TestSearchBody(t *testing.T) {
	w := newWorld(t)
	w.deliver(w.asha, "thread-1.eml", mailtest.EML{})
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	page := search(w, "zanzibarquokka", e.Subject)
	if len(page.Threads) != 1 {
		t.Errorf("only the message with the word: %+v", page.Threads)
	}
	if got := w.threads(w.asha, "folder=inbox&q=nosuchwordanywhere"); len(got.Threads) != 0 {
		t.Errorf("a word in no message finds nothing: %+v", got.Threads)
	}
}

// MR-8: search by from:.
func TestSearchFrom(t *testing.T) {
	w := newWorld(t)
	w.deliver(w.asha, "thread-1.eml", mailtest.EML{})
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{From: "Lena Ortiz <lena@elsewhere.test>"})
	page := search(w, "from:lena@elsewhere.test", e.Subject)
	if len(page.Threads) != 1 {
		t.Errorf("only Lena's: %+v", page.Threads)
	}
}

// MR-8: search by has:attachment.
func TestSearchHasAttachment(t *testing.T) {
	w := newWorld(t)
	w.deliver(w.asha, "body-word.eml", mailtest.EML{})
	e := w.deliver(w.asha, "with-attachment.eml", mailtest.EML{})
	page := search(w, "has:attachment", e.Subject)
	if len(page.Threads) != 1 || !page.Threads[0].HasAttachments {
		t.Errorf("only the one with a file: %+v", page.Threads)
	}
}
