package mailimport

// Slice 10d: the organization's Microsoft 365 connection. From
// .scratch/mail/stage-10-test-contract.md, IE-19, against a fake identity
// platform and Graph (graphtest).

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailimport/graphtest"
)

func msMessage(subject string, n int, read, flagged bool) graphtest.Message {
	return graphtest.Message{Raw: oldMessage(subject, n), Received: oldDay.Add(time.Duration(n) * time.Hour),
		IsRead: read, Flagged: flagged, Subject: subject}
}

// IE-19: the client credentials request, folders by well-known name, Junk
// never read, Deleted Items only when ticked, custom folders under
// "Imported from Microsoft", isRead and flag as keywords, $value as bytes.
func TestMicrosoftFolders(t *testing.T) {
	w, gr := graphWorld(t)
	gr.Add("inbox", msMessage("Ms inbox read", 1, true, false))
	gr.Add("inbox", msMessage("Ms inbox flagged", 2, false, true))
	gr.Add("sentitems", msMessage("Ms sent", 3, true, false))
	gr.Add("drafts", msMessage("Ms draft", 4, true, false))
	gr.Add("archive", msMessage("Ms archived", 5, true, false))
	gr.Add("deleteditems", msMessage("Ms deleted", 6, true, false))
	gr.Add("junkemail", msMessage("Ms junk", 7, false, false))
	clients := gr.AddFolder("", "Clients")
	acme := gr.AddFolder(clients, "Acme")
	gr.Add(acme, msMessage("Ms acme", 8, true, false))
	conn := w.addConnection(microsoftConnection())
	im := w.startThrough(conn, w.asha, graphtest.User)
	if im.EstimateCount != 6 {
		t.Errorf("the estimate counts the folders read: %d, want 6", im.EstimateCount)
	}
	gr.ResetRequests()
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Found != 6 || got.Written != 6 {
		t.Fatalf("done with found 6, written 6: %+v", got)
	}
	asks := gr.TokenAsks()
	if len(asks) == 0 {
		t.Fatal("no token was asked for")
	}
	for _, a := range asks {
		if a.Get("client_id") != graphtest.ClientID || a.Get("client_secret") != graphtest.Secret ||
			a.Get("scope") != graphtest.Scope || a.Get("grant_type") != "client_credentials" {
			t.Errorf("the client credentials request: %v", a)
		}
	}
	for _, r := range gr.Requests() {
		if strings.Contains(r, "folder-junkemail/messages") || strings.Contains(r, "folder-deleteditems/messages") {
			t.Errorf("Junk and Deleted Items are never read for messages: %s", r)
		}
	}
	f := w.folders(w.asha)
	for subject, want := range map[string]struct {
		folder string
		n      int
	}{"Ms inbox read": {"inbox", 1}, "Ms inbox flagged": {"inbox", 2}, "Ms sent": {"sent", 3}, "Ms draft": {"drafts", 4},
		"Ms archived": {"archive", 5}, "Ms acme": {"Imported from Microsoft/Clients/Acme", 8}} {
		e := w.bySubject(w.asha, subject)
		if len(e) != 1 || f[want.folder] == "" || !e[0].MailboxIDs[f[want.folder]] {
			t.Errorf("%q is in %s: %+v", subject, want.folder, e)
			continue
		}
		if at := oldDay.Add(time.Duration(want.n) * time.Hour); !e[0].ReceivedAt.Equal(at) {
			t.Errorf("%q keeps its receivedDateTime %v: %v", subject, at, e[0].ReceivedAt)
		}
	}
	if e := w.bySubject(w.asha, "Ms inbox read"); len(e) == 1 && (!e[0].Keywords["$seen"] || e[0].Keywords["$flagged"]) {
		t.Errorf("isRead gives $seen: %v", e[0].Keywords)
	}
	if e := w.bySubject(w.asha, "Ms inbox flagged"); len(e) == 1 && (e[0].Keywords["$seen"] || !e[0].Keywords["$flagged"]) {
		t.Errorf("a flagged flag gives $flagged: %v", e[0].Keywords)
	}
	if e := w.bySubject(w.asha, "Ms acme"); len(e) == 1 && e[0].Size != int64(len(oldMessage("Ms acme", 8))) {
		t.Errorf("the bytes are the $value: %d, want %d", e[0].Size, len(oldMessage("Ms acme", 8)))
	}
	if len(w.bySubject(w.asha, "Ms junk")) != 0 || len(w.bySubject(w.asha, "Ms deleted")) != 0 {
		t.Error("Junk never comes, and Deleted Items only when ticked")
	}
	// With Trash ticked, Deleted Items comes to Trash.
	var im2 Import
	w.must(http.StatusCreated, w.mia, true, http.MethodPost, "/api/mail/imports", StartRequest{MailboxID: w.box(w.ravi),
		Source: SourceMicrosoft365, ConnectionID: &conn.ID, SourceAddress: graphtest.User, Options: Options{Trash: true}}, &im2)
	w.drain()
	if e := w.bySubject(w.ravi, "Ms deleted"); len(e) != 1 || !e[0].MailboxIDs[w.folders(w.ravi)["trash"]] {
		t.Errorf("Deleted Items goes to Trash when ticked: %+v", e)
	}
}

// IE-19: stopped mid-way, the next run starts from the stored delta link;
// Catch up reads only what is new from the delta link at the end.
func TestMicrosoftDeltaResumes(t *testing.T) {
	w, gr := graphWorld(t)
	for i := range 5 {
		gr.Add("inbox", msMessage(fmt.Sprintf("Delta %d", i), i, true, false))
	}
	conn := w.addConnection(microsoftConnection())
	im := w.startThrough(conn, w.asha, graphtest.User)
	w.svc.SetAfterEngine(func(_ uuid.UUID, n int) error {
		if n == 3 {
			return errors.New("crash in the middle of the second page")
		}
		return nil
	})
	if _, err := w.svc.RunOnce(w.ctx()); err != nil {
		t.Fatal(err)
	}
	w.svc.SetAfterEngine(nil)
	var link string
	if err := w.pool.QueryRow(w.ctx(), `SELECT COALESCE(delta_link, '') FROM mail_import_folders WHERE import_id = $1 AND source_name = 'Inbox'`,
		im.ID).Scan(&link); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(link, "skiptoken=2") {
		t.Fatalf("the stored link is the second page's: %q", link)
	}
	w.now = w.now.Add(2 * leaseFor)
	gr.ResetRequests()
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 5 || got.Duplicates != 0 {
		t.Fatalf("done with written 5, none twice: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 5 {
		t.Errorf("the engine has %d messages, want 5", n)
	}
	for _, r := range gr.Requests() {
		if strings.Contains(r, "folder-inbox/messages/delta") && !strings.Contains(r, "token=") {
			t.Errorf("the second run read the Inbox from the start: %s", r)
		}
	}
	gr.Add("inbox", msMessage("Delta new", 9, false, false))
	gr.ResetRequests()
	w.must(http.StatusOK, w.mia, true, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/catch-up", nil, nil)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 6 {
		t.Errorf("Catch up writes only what is new: %+v", got)
	}
	read := false
	for _, r := range gr.Requests() {
		if strings.Contains(r, "folder-inbox/messages/delta") {
			read = true
			if !strings.Contains(r, "deltatoken=5") {
				t.Errorf("Catch up reads from the delta link: %s", r)
			}
		}
	}
	if !read {
		t.Error("Catch up did not read the Inbox")
	}
}

// IE-19: a 429 waits out its Retry-After, and no more than 4 requests are
// ever in flight to one mailbox.
func TestMicrosoftThrottle(t *testing.T) {
	w, gr := graphWorld(t)
	for i := range 6 {
		gr.Add("inbox", msMessage(fmt.Sprintf("Throttled %d", i), i, true, false))
	}
	conn := w.addConnection(microsoftConnection())
	im := w.startThrough(conn, w.asha, graphtest.User)
	before := w.now
	gr.Throttle(1, "2")
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 6 {
		t.Fatalf("done with written 6 after the 429: %+v", got)
	}
	if moved := w.now.Sub(before); moved != 2*time.Second {
		t.Errorf("the clock moved %v waiting, want the 2 seconds of Retry-After", moved)
	}
	if n := gr.MaxInFlight(); n > 4 || n < 1 {
		t.Errorf("%d requests were in flight at once, at most 4", n)
	}
}

// Ten throttled answers in a row pause the import for an hour.
func TestMicrosoftThrottlePauses(t *testing.T) {
	w, gr := graphWorld(t)
	gr.Add("inbox", msMessage("Never yet", 1, true, false))
	conn := w.addConnection(microsoftConnection())
	im := w.startThrough(conn, w.asha, graphtest.User)
	gr.Throttle(1000, "1")
	if _, err := w.svc.RunOnce(w.ctx()); err != nil {
		t.Fatal(err)
	}
	got := w.row(im.ID)
	if got.State != StatePaused || got.ResumeAt == nil || got.Sentence != SentenceMicrosoftLimit(*got.ResumeAt) {
		t.Fatalf("paused by Microsoft's limits, with the sentence: %+v", got)
	}
	if d := got.ResumeAt.Sub(w.now); d < 59*time.Minute || d > time.Hour {
		t.Errorf("it continues an hour later: %v", d)
	}
	gr.Throttle(0, "")
	w.now = got.ResumeAt.Add(time.Second)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 1 {
		t.Errorf("it carries on by itself after the hour: %+v", got)
	}
}

// A secret Microsoft refuses stops the start, and a run, with the sentence;
// an old address Graph does not know needs somebody too.
func TestMicrosoftRefused(t *testing.T) {
	w, gr := graphWorld(t)
	gr.Add("inbox", msMessage("Refused ms", 1, true, false))
	conn := w.addConnection(microsoftConnection())
	rec := w.raw(w.mia, true, http.MethodPost, "/api/mail/imports", StartRequest{MailboxID: w.box(w.ravi),
		Source: SourceMicrosoft365, ConnectionID: &conn.ID, SourceAddress: "nobody@old-org.test"})
	if want := SentenceMicrosoftNoMailbox("nobody@old-org.test"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("an unknown old address says %q: %d %s", want, rec.Code, rec.Body)
	}
	im := w.startThrough(conn, w.asha, graphtest.User)
	gr.SetSecret("a new secret")
	w.drain()
	if got := w.row(im.ID); got.State != StateNeedsYou || got.Sentence != SentenceMicrosoftRefused(graphtest.User) {
		t.Errorf("a refused secret needs somebody, with the sentence: %+v", got)
	}
	rec = w.raw(w.mia, true, http.MethodPost, "/api/mail/imports", StartRequest{MailboxID: w.box(w.ravi),
		Source: SourceMicrosoft365, ConnectionID: &conn.ID, SourceAddress: graphtest.User})
	if want := SentenceMicrosoftRefused(graphtest.User); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("the start says %q: %d %s", want, rec.Code, rec.Body)
	}
}
