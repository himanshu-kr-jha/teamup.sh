package mailimport

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailimport/imaptest"
	"github.com/teamup/teamup/internal/safedial"
)

// IE-6: every folder copied with roles mapped, flags as keywords and dates as
// receivedAt, the rest under "Imported from <host>".
func TestImapImportCopiesFolders(t *testing.T) {
	w := newWorld(t)
	w.imap.Folder(t, "Sent Items")
	w.imap.Folder(t, "Drafts", imap.MailboxAttrDrafts)
	w.imap.Folder(t, "Archive")
	w.imap.Folder(t, "Trash")
	w.imap.Folder(t, "Junk")
	w.imap.Folder(t, "Clients")
	w.imap.Folder(t, "Clients/Acme")
	at := func(h int) time.Time { return oldDay.Add(time.Duration(h) * time.Hour) }
	w.imap.Add(t, "INBOX", oldMessage("Inbox read", 1), at(1), imap.FlagSeen)
	w.imap.Add(t, "INBOX", oldMessage("Inbox flagged", 2), at(2), imap.FlagFlagged)
	w.imap.Add(t, "INBOX", oldMessage("Inbox answered", 3), at(3), imap.FlagSeen, imap.FlagAnswered)
	w.imap.Add(t, "Sent Items", oldMessage("Sent one", 4), at(4), imap.FlagSeen)
	w.imap.Add(t, "Sent Items", oldMessage("Sent two", 5), at(5), imap.FlagSeen)
	w.imap.Add(t, "Drafts", oldMessage("A draft", 6), at(6), imap.FlagDraft)
	w.imap.Add(t, "Archive", oldMessage("Archived", 7), at(7), imap.FlagSeen)
	w.imap.Add(t, "Clients/Acme", oldMessage("Acme contract", 8), at(8))
	w.imap.Add(t, "Clients/Acme", oldMessage("Acme invoice", 9), at(9), imap.FlagSeen)
	w.imap.Add(t, "Trash", oldMessage("Thrown away", 10), at(10))
	w.imap.Add(t, "Junk", oldMessage("Spammy", 11), at(11))
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Found != 9 || got.Written != 9 {
		t.Fatalf("found 9, written 9: %+v", got)
	}
	f := w.folders(w.asha)
	acme := f["Imported from 127.0.0.1/Clients/Acme"]
	if acme == "" {
		t.Fatalf("Imported from 127.0.0.1/Clients/Acme was made: %v", f)
	}
	want := map[string]struct {
		folder   string
		keywords []string
		at       time.Time
	}{
		"Inbox read":     {f["inbox"], []string{"$seen"}, at(1)},
		"Inbox flagged":  {f["inbox"], []string{"$flagged"}, at(2)},
		"Inbox answered": {f["inbox"], []string{"$seen", "$answered"}, at(3)},
		"Sent one":       {f["sent"], []string{"$seen"}, at(4)},
		"Sent two":       {f["sent"], []string{"$seen"}, at(5)},
		"A draft":        {f["drafts"], []string{"$draft"}, at(6)},
		"Archived":       {f["archive"], []string{"$seen"}, at(7)},
		"Acme contract":  {acme, nil, at(8)},
		"Acme invoice":   {acme, []string{"$seen"}, at(9)},
	}
	list := w.engineEmails(w.asha)
	if len(list) != 9 {
		t.Fatalf("the engine has %d messages, want 9 (no Trash, no Junk)", len(list))
	}
	for _, e := range list {
		x, ok := want[e.Subject]
		if !ok {
			t.Errorf("an unexpected message came: %q", e.Subject)
			continue
		}
		if x.folder == "" || !e.MailboxIDs[x.folder] || len(e.MailboxIDs) != 1 {
			t.Errorf("%q is in %v, want only %s", e.Subject, e.MailboxIDs, x.folder)
		}
		for _, k := range x.keywords {
			if !e.Keywords[k] {
				t.Errorf("%q lacks %s: %v", e.Subject, k, e.Keywords)
			}
		}
		if len(x.keywords) == 0 && e.Keywords["$seen"] {
			t.Errorf("%q came read", e.Subject)
		}
		if !e.ReceivedAt.Equal(x.at) {
			t.Errorf("%q was received at %s, want the source's INTERNALDATE %s", e.Subject, e.ReceivedAt, x.at)
		}
	}
}

// IE-10: a changed UIDVALIDITY reads the folder again without duplicates.
func TestUIDValidityChangeRereads(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Valid", 5)
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	w.imap.RenewValidity(t, "INBOX")
	w.imap.Add(t, "INBOX", oldMessage("After renewal 1", 101), oldDay.Add(100*time.Hour))
	w.imap.Add(t, "INBOX", oldMessage("After renewal 2", 102), oldDay.Add(101*time.Hour))
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/catch-up", nil, nil)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 7 || got.Duplicates != 5 {
		t.Errorf("catch up writes the 2 new and counts the 5 again as duplicates: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 7 {
		t.Errorf("the engine has %d messages, want 7", n)
	}
}

// IE-11: Catch up writes only what is new, and is refused after 30 days,
// when the stored password is gone.
func TestCatchUpWritesOnlyNew(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Before", 4)
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	for i := range 3 {
		w.imap.Add(t, "INBOX", oldMessage("Arrived since", 200+i), oldDay.Add(time.Duration(200+i)*time.Hour))
	}
	logins := w.imap.Logins()
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/catch-up", nil, nil)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 7 || got.Duplicates != 0 || got.Found != 7 {
		t.Errorf("catch up writes the 3 new only: %+v", got)
	}
	if w.imap.Logins() != logins+1 {
		t.Errorf("catch up signs in again with the stored password")
	}
	if n := len(w.bySubject(w.asha, "Arrived since")); n != 3 {
		t.Errorf("the 3 new are in the mailbox: %d", n)
	}
}

func TestCatchUpWindowCloses(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Window", 2)
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	w.now = w.now.Add(31 * 24 * time.Hour)
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/catch-up", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), SentenceCatchUpClosed) {
		t.Errorf("catch up after 31 days answers 409 with the sentence: %d %s", rec.Code, rec.Body)
	}
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	if n := w.count(`SELECT count(*) FROM mail_imports WHERE id = $1 AND secret IS NULL`, im.ID); n != 1 {
		t.Errorf("the stored password is deleted by the daily sweep")
	}
}

// IE-13: a refused password stops the import with the sentence and keeps
// its cursor; Resume with a working one writes only the rest.
func TestRefusedPasswordNeedsYou(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Refused", 3)
	im := w.startIMAP(w.asha, Options{})
	w.imap.SetPassword("changed-on-the-old-side")
	w.drain()
	got := w.row(im.ID)
	if got.State != StateNeedsYou || got.Sentence != SentencePasswordRefused {
		t.Errorf("needs you with the sentence: %+v", got)
	}
	// Starting with a wrong password is refused at once, in the same words.
	req := w.imapRequest(w.box(w.asha), Options{})
	req.Password = "wrong"
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), SentencePasswordRefused) {
		t.Errorf("a wrong password at the start answers 400 with the sentence: %d %s", rec.Code, rec.Body)
	}
}

func TestResumeWithNewPassword(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Resumed", 10)
	im := w.startIMAP(w.asha, Options{})
	// After 4 the server restarts, and the old side's password has changed.
	ctx, cancel := context.WithCancel(w.ctx())
	w.svc.SetAfterEngine(func(_ uuid.UUID, n int) error {
		if n == 4 {
			w.imap.SetPassword("new-password")
			cancel()
		}
		return nil
	})
	if _, err := w.svc.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	w.svc.SetAfterEngine(nil)
	w.now = w.now.Add(2 * leaseFor)
	w.drain()
	if got := w.row(im.ID); got.State != StateNeedsYou || got.Written != 4 || got.Sentence != SentencePasswordRefused {
		t.Fatalf("needs you after 4, keeping the cursor: %+v", got)
	}
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/resume", map[string]string{"password": "new-password"}, nil)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 10 || got.Duplicates != 0 {
		t.Errorf("Resume with the new password writes only the rest: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 10 {
		t.Errorf("the engine has %d messages, want 10", n)
	}
}

// IE-16: Cancel stops at the next message, keeps what was written and
// deletes the password.
func TestCancelKeepsWhatWasWritten(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Cancelled", 50)
	im := w.startIMAP(w.asha, Options{})
	w.svc.SetAfterEngine(func(_ uuid.UUID, n int) error {
		if n == 10 {
			w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/cancel", nil, nil)
		}
		return nil
	})
	w.drain()
	w.svc.SetAfterEngine(nil)
	w.now = w.now.Add(2 * leaseFor)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateCancelled || got.Written != 10 || got.Sentence != "Cancelled, 10 messages copied" {
		t.Errorf("cancelled after 10: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 10 {
		t.Errorf("the 10 written stay and nothing more comes: %d", n)
	}
	if n := w.count(`SELECT count(*) FROM mail_imports WHERE id = $1 AND secret IS NULL`, im.ID); n != 1 {
		t.Errorf("the password is deleted at Cancel")
	}
}

// IE-21: a private address, a server without TLS and a certificate for
// another name are refused.
func TestPrivateHostRefused(t *testing.T) {
	w := newWorld(t)
	t.Setenv(safedial.EnvAllow, "")
	logins := w.imap.Logins()
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", w.imapRequest(w.box(w.asha), Options{}))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), SentenceBlocked("127.0.0.1")) {
		t.Errorf("a private address is refused before connecting: %d %s", rec.Code, rec.Body)
	}
	if w.imap.Logins() != logins {
		t.Errorf("the fake was signed in to")
	}
}

func TestPlainIMAPRefused(t *testing.T) {
	w := newWorld(t)
	plain := imaptest.StartWith(t, imaptest.Options{Plain: true})
	for _, port := range []int{plain.Port} {
		req := w.imapRequest(w.box(w.asha), Options{})
		req.Port = port
		rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), SentenceNotTLS) {
			t.Errorf("a server without TLS is refused: %d %s", rec.Code, rec.Body)
		}
	}
	// The STARTTLS port, on a server that does not offer STARTTLS.
	w.svc.Endpoints.StartTLSPort = plain.Port
	req := w.imapRequest(w.box(w.asha), Options{})
	req.Port = plain.Port
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), SentenceNotTLS) {
		t.Errorf("port 143 without STARTTLS is refused: %d %s", rec.Code, rec.Body)
	}
	if plain.Logins() != 0 {
		t.Errorf("a password was sent in the clear")
	}
}

func TestBadCertificateRefused(t *testing.T) {
	w := newWorld(t)
	other := imaptest.StartWith(t, imaptest.Options{CertHosts: []string{"imap.other.test"}})
	w.svc.Endpoints.RootCAs = other.RootCAs
	req := w.imapRequest(w.box(w.asha), Options{})
	req.Port = other.Port
	rec := w.raw(w.asha, false, http.MethodPost, "/api/mail/imports", req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), SentenceBadCertificate("127.0.0.1")) {
		t.Errorf("a certificate for another name is refused: %d %s", rec.Code, rec.Body)
	}
	if other.Logins() != 0 {
		t.Errorf("the password was sent to a server with a bad certificate")
	}
}

// A server that stops answering in the middle of a copy ends the run with
// a retryable error once the idle deadline passes, and the backoff takes
// over instead of the lease being renewed for ever.
func TestHungServerBacksOff(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Hung", 3)
	w.svc.Endpoints.IdleTimeout = 300 * time.Millisecond
	im := w.startIMAP(w.asha, Options{})
	w.imap.HangFetch()
	done := make(chan struct{})
	go func() { defer close(done); w.drain() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the run never ended: nothing timed out the hung server")
	}
	got := w.row(im.ID)
	if got.State != StatePaused || !strings.Contains(got.Sentence, "Could not reach the old mail server") {
		t.Errorf("paused to try again later: %+v", got)
	}
	if n := w.count(`SELECT failures FROM mail_imports WHERE id = $1`, im.ID); n != 1 {
		t.Errorf("one failure counted for the backoff, got %d", n)
	}
}

// Owner decision of 30 December 2026: the saved password of an import that
// needs the person is deleted 30 days after the import last changed, and
// Resume with a new one still carries it on.
func TestSweepDeletesNeedsYouPasswordAfter30Days(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Waiting for a password", 3)
	im := w.startIMAP(w.asha, Options{})
	w.imap.SetPassword("changed-on-the-old-side")
	w.drain()
	if got := w.row(im.ID); got.State != StateNeedsYou {
		t.Fatalf("the refused password needs the person: %+v", got)
	}
	saved := func() int {
		return w.count(`SELECT count(*) FROM mail_imports WHERE id = $1 AND secret IS NOT NULL`, im.ID)
	}
	w.now = w.now.Add(29 * 24 * time.Hour)
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	if saved() != 1 {
		t.Errorf("29 days after it last changed, the password is still kept")
	}
	w.now = w.now.Add(2 * 24 * time.Hour)
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	if saved() != 0 {
		t.Errorf("31 days after it last changed, the password is deleted")
	}
	if got := w.row(im.ID); got.State != StateNeedsYou {
		t.Errorf("the import still waits for the person: %+v", got)
	}
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/resume",
		map[string]string{"password": "changed-on-the-old-side"}, nil)
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 3 {
		t.Errorf("Resume with a new password finishes it: %+v", got)
	}
}

// The same for an import that failed: 30 days after it failed its saved
// password goes, and a failure that came later keeps it for its own 30 days.
func TestSweepDeletesFailedPasswordAfter30Days(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Failed later", 2)
	early := w.startIMAP(w.asha, Options{})
	t.Setenv(safedial.EnvAllow, "")
	w.drain()
	if got := w.row(early.ID); got.State != StateFailed {
		t.Fatalf("a host refused at the run fails the import: %+v", got)
	}
	// Twenty days on, a second import into Ravi's mailbox fails too.
	w.now = w.now.Add(20 * 24 * time.Hour)
	t.Setenv(safedial.EnvAllow, "127.0.0.1")
	late := w.startIMAP(w.ravi, Options{})
	t.Setenv(safedial.EnvAllow, "")
	w.drain()
	if got := w.row(late.ID); got.State != StateFailed {
		t.Fatalf("the second import failed: %+v", got)
	}
	saved := func(id uuid.UUID) bool {
		return w.count(`SELECT count(*) FROM mail_imports WHERE id = $1 AND secret IS NOT NULL`, id) == 1
	}
	// Day 31 of the first, day 11 of the second.
	w.now = w.now.Add(11 * 24 * time.Hour)
	if err := w.svc.Sweep(w.ctx()); err != nil {
		t.Fatal(err)
	}
	if saved(early.ID) {
		t.Errorf("31 days after the import failed, its password is deleted")
	}
	if !saved(late.ID) {
		t.Errorf("11 days after the second failed, its password is still kept")
	}
}
