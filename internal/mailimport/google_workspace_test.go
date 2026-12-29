package mailimport

// Slice 10d: the organization's Google Workspace connection. From
// .scratch/mail/stage-10-test-contract.md, IE-18, against a fake token
// endpoint (googletest) and the fake Gmail (imaptest.Gmail) over XOAUTH2.

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailimport/googletest"
)

// IE-18: the token request's JWT is signed with the uploaded key and names
// the old address and gmail.imap_admin; the fake Gmail is given exactly the
// XOAUTH2 string for that address and token.
func TestGoogleWorkspaceToken(t *testing.T) {
	w, g, gt := googleWorld(t)
	gmailAdd(t, g, "Workspace one", 1, []string{`\Inbox`, "Projects/Acme"}, `\Seen`)
	gmailAdd(t, g, "Workspace two", 2, []string{`\Sent`})
	conn := w.addConnection(googleConnection(gt))
	im := w.startThrough(conn, w.asha, "asha@old-org.test")
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Found != 2 || got.Written != 2 || got.Source != SourceGoogleWorkspace {
		t.Fatalf("done with written 2: %+v", got)
	}
	claims := gt.Claims()
	if len(claims) == 0 {
		t.Fatal("no token was asked for")
	}
	for _, c := range claims {
		if c["sub"] != "asha@old-org.test" || c["scope"] != googletest.Scope || c["iss"] != googletest.ClientEmail {
			t.Errorf("the assertion names sub, scope and iss: %v", c)
		}
	}
	sasl := g.SASL()
	if len(sasl) != len(claims) {
		t.Fatalf("one XOAUTH2 sign-in per token: %d sign-ins, %d tokens", len(sasl), len(claims))
	}
	for i, s := range sasl {
		if want := fmt.Sprintf("user=asha@old-org.test\x01auth=Bearer ya29.test-token-%d\x01\x01", i+1); s != want {
			t.Errorf("sign-in %d sent %q, want %q", i+1, s, want)
		}
	}
	f := w.folders(w.asha)
	if e := w.bySubject(w.asha, "Workspace one"); len(e) != 1 || !e[0].MailboxIDs[f["inbox"]] ||
		!e[0].MailboxIDs[f["Imported from Gmail/Projects/Acme"]] || !e[0].Keywords["$seen"] {
		t.Errorf("labels become folders as for Gmail: %+v", e)
	}
}

// IE-18: a token Google refuses stops the start, and a run, with the
// sentence.
func TestGoogleWorkspaceRefused(t *testing.T) {
	w, g, gt := googleWorld(t)
	gmailAdd(t, g, "Refused", 1, []string{`\Inbox`})
	conn := w.addConnection(googleConnection(gt))
	gt.Refuse("ravi@old-org.test")
	rec := w.raw(w.mia, true, http.MethodPost, "/api/mail/imports", StartRequest{MailboxID: w.box(w.ravi),
		Source: SourceGoogleWorkspace, ConnectionID: &conn.ID, SourceAddress: "ravi@old-org.test"})
	want := SentenceGoogleConnectionRefused("ravi@old-org.test")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
		t.Errorf("the start says %q: %d %s", want, rec.Code, rec.Body)
	}
	im := w.startThrough(conn, w.asha, "asha@old-org.test")
	gt.Refuse("asha@old-org.test")
	w.drain()
	if got := w.row(im.ID); got.State != StateNeedsYou || got.Sentence != SentenceGoogleConnectionRefused("asha@old-org.test") {
		t.Errorf("a refused token needs somebody, with the sentence: %+v", got)
	}
}

// IE-18: a token expiring mid-import is renewed without a failure.
func TestGoogleWorkspaceTokenRenewed(t *testing.T) {
	w, g, gt := googleWorld(t)
	for i := range 4 {
		gmailAdd(t, g, fmt.Sprintf("Long copy %d", i), i, []string{`\Inbox`})
	}
	conn := w.addConnection(googleConnection(gt))
	im := w.startThrough(conn, w.asha, "asha@old-org.test")
	w.svc.SetAfterEngine(func(_ uuid.UUID, n int) error {
		if n == 2 {
			// An hour and a bit later the run's token has expired, and
			// Gmail drops a connection signed in with it.
			w.now = w.now.Add(65 * time.Minute)
			g.Revoke(fmt.Sprintf("ya29.test-token-%d", len(gt.Claims())))
		}
		return nil
	})
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 4 {
		t.Fatalf("done with written 4 across the renewal: %+v", got)
	}
	if n := w.count(`SELECT failures FROM mail_imports WHERE id = $1`, im.ID); n != 0 {
		t.Errorf("the renewal is not a failure: %d failures", n)
	}
	if n := len(w.engineEmails(w.asha)); n != 4 {
		t.Errorf("the engine has %d messages, want 4", n)
	}
}
