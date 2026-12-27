package webmail

// Guards: another person's ids under one's own mailbox, paging a folder that
// changes between pages, a forged sender from inside, a burst of arrivals,
// and the trusted-sender list's limit.

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// Ravi's message, conversation and attachment ids, asked for under Asha's own
// mailbox, which holds nothing, find nothing.
func TestAnotherAccountsIDsAre404(t *testing.T) {
	w := newWorld(t)
	e := w.deliver(w.ravi, "png-real.eml", mailtest.EML{})
	own := "/api/mail/boxes/" + w.box(w.asha).String()
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, own + "/threads/" + e.ThreadID, nil},
		{http.MethodGet, own + "/messages/" + e.ID + "/attachments/2", nil},
		{http.MethodGet, own + "/messages/" + e.ID + "/raw", nil},
		{http.MethodPost, own + "/messages/move", map[string]any{"ids": []string{e.ID}, "to": "trash"}},
		{http.MethodPost, own + "/messages/move", map[string]any{"threadIds": []string{e.ThreadID}, "to": "trash"}},
		{http.MethodPost, own + "/messages/flags", map[string]any{"ids": []string{e.ID}, "read": true}},
	} {
		rec := w.raw(w.asha, c.method, c.path, c.body)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s answered %d, want 404: %s", c.method, c.path, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "photo") || strings.Contains(rec.Body.String(), e.Subject) {
			t.Errorf("%s %s gave away Ravi's mail: %s", c.method, c.path, rec.Body)
		}
	}
	if w.keywords(w.ravi, e.ID)["$seen"] || w.folderOf(w.ravi, e.ID) != "inbox" {
		t.Error("Ravi's message is untouched")
	}
}

// A folder of more than a page reads page after page with nothing twice and
// nothing missed, even when a conversation of the first page is archived
// before the second is asked for.
func TestPagesFollowEachOtherAfterAMove(t *testing.T) {
	w := newWorld(t)
	const n = PageSize + 5
	want := map[string]bool{}
	for i := range n {
		s := fmt.Sprintf("Page test %02d %s", i, strings.TrimSuffix(mailtest.Name(), ".test"))
		// Each from a domain of its own: the engine lets one sender's domain
		// send one person 25 messages an hour.
		mailtest.DeliverEML(t, "testdata/body-word.eml", mailtest.EML{
			To: w.address(w.asha), From: fmt.Sprintf("Bob <bob@p%d.outside.test>", i), Subject: s, Verdict: mailtest.Ham,
			MessageID: fmt.Sprintf("<page-%d-%s>", i, s[len(s)-9:]+"@outside.test"),
		})
		want[s] = true
	}
	mailtest.Eventually(t, 60e9, "every message arrives", func() bool {
		ids, err := w.engine.EmailIDs(w.ctx(), w.accountID(w.asha), map[string]any{"inMailbox": w.inboxID()}, 200)
		return err == nil && len(ids) == n
	})
	first := w.threads(w.asha, "folder=inbox")
	if len(first.Threads) != PageSize || first.Next == nil {
		t.Fatalf("a full first page and a next: %d %v", len(first.Threads), first.Next)
	}
	// The last row of the first page moves away before the second page.
	last := first.Threads[len(first.Threads)-1]
	w.moveAll(w.asha, map[string]any{"threadIds": []string{last.ID}, "from": "inbox", "to": ToArchive})
	second := w.threads(w.asha, "folder=inbox&before="+url.QueryEscape(*first.Next))
	seen := map[string]int{}
	for _, r := range append(first.Threads, second.Threads...) {
		seen[r.Subject]++
	}
	for s := range want {
		if seen[s] != 1 {
			t.Errorf("%q is listed %d times", s, seen[s])
		}
	}
	if second.Next != nil {
		t.Errorf("the second page is the last: %v", *second.Next)
	}
	// A search whose page anchor has gone asks the screen to start again.
	rec := w.raw(w.asha, http.MethodGet, "/api/mail/boxes/"+w.box(w.asha).String()+"/threads?q=zanzibarquokka&before=a:nosuchmessage", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), SentenceListChanged) {
		t.Errorf("a search page after a message that is gone answers 409: %d %s", rec.Code, rec.Body)
	}
}

// Mail from outside whose From header names somebody inside does not count
// as inside: the engine does not vouch for it.
func TestForgedInsideSenderDoesNotNotify(t *testing.T) {
	w := newWorld(t)
	e := w.deliver(w.asha, "body-word.eml", mailtest.EML{From: "Ravi Kumar <" + w.address(w.ravi) + ">"})
	if len(e.From) == 0 || e.From[0].Email != w.address(w.ravi) {
		t.Fatalf("the From header says Ravi: %+v", e.From)
	}
	w.event(e, w.address(w.asha), false)
	if got := w.pushesTo(w.asha); len(got) != 0 {
		t.Errorf("a forged inside sender does not notify at level inside: %+v", got)
	}
	// And the engine's own verdict on it is on the message.
	heads, err := w.engine.EmailHeadsAuth(w.ctx(), w.accountID(w.asha), []string{e.ID})
	if err != nil || len(heads) != 1 || len(heads[0].AuthResults) == 0 || senderVerified(&heads[0], mailHostname) {
		t.Errorf("the engine's Authentication-Results do not vouch for it: %+v %v", heads, err)
	}
}

// A burst of arrivals in one batch of events reaches the screens for each,
// and notifies for each conversation.
func TestBurstOfArrivalsAllReachTheScreens(t *testing.T) {
	w := newWorld(t)
	w.level(w.asha, LevelAll)
	const n = 30
	var arrived []mailhost.Email
	for i := range n {
		// Each from a domain of its own: the engine lets one sender's domain
		// send one person 25 messages an hour.
		arrived = append(arrived, w.deliver(w.asha, "body-word.eml", mailtest.EML{From: fmt.Sprintf("Bob <bob@b%d.outside.test>", i)}))
	}
	var events []mailhost.Event
	for _, e := range arrived {
		events = append(events, ingest(e, w.address(w.asha), false))
	}
	w.events(events)
	if got := len(w.hub.frames()); got != n {
		t.Errorf("a mail.changed for each of the %d: %d", n, got)
	}
	if got := len(w.pushesTo(w.asha)); got != n {
		t.Errorf("a notification for each of the %d conversations: %d", n, got)
	}
}

// One more trusted sender than the limit is refused, however it is added.
func TestTrustedSendersAreCapped(t *testing.T) {
	w := newWorld(t)
	if _, err := w.pool.Exec(w.ctx(), `
		INSERT INTO mail_trusted_senders (user_id, address)
		SELECT $1, 'sender' || g || '@outside.test' FROM generate_series(1, $2) g`, w.asha, maxTrusted); err != nil {
		t.Fatal(err)
	}
	rec := w.raw(w.asha, http.MethodPut, "/api/mail/prefs", map[string]any{"trustSender": "one.more@outside.test"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), SentenceTooManyTrusted) {
		t.Errorf("the 1001st is refused: %d %s", rec.Code, rec.Body)
	}
	// One already trusted is not a new one.
	w.must(http.StatusOK, w.asha, http.MethodPut, "/api/mail/prefs", map[string]any{"trustSender": "sender1@outside.test"}, nil)
}
