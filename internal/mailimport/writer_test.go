package mailimport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// IE-5: importing 20 unread messages writes no notification, sends no
// mail.changed event, and an imported invitation makes no calendar event.
func TestImportNotifiesNobody(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Quiet", 20)
	before := w.count(`SELECT count(*) FROM notifications WHERE user_id = $1`, w.asha)
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	if got := w.row(im.ID); got.State != StateDone || got.Written != 20 {
		t.Fatalf("the import is done with 20 written: %+v", got)
	}
	// The one notification is the import's own "done"; nothing per message.
	if n := w.count(`SELECT count(*) FROM notifications WHERE user_id = $1 AND type <> $2`, w.asha, SentenceNotifyKind) - before; n > 0 {
		t.Errorf("importing wrote %d notifications", n)
	}
	for _, s := range w.hub.types() {
		if strings.HasSuffix(s, " mail.changed") {
			t.Errorf("importing sent %q", s)
		}
	}
	unread := 0
	for _, e := range w.engineEmails(w.asha) {
		if !e.Seen() {
			unread++
		}
		if !e.Keywords[mailhost.KeywordImported] {
			t.Errorf("an imported message carries %s: %v", mailhost.KeywordImported, e.Keywords)
		}
	}
	if unread != 20 {
		t.Errorf("the 20 unread messages stay unread: %d", unread)
	}
}

func TestImportedInvitationNotOnCalendar(t *testing.T) {
	w := newWorld(t)
	ics := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Old//EN\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\n" +
		"UID:" + uuid.NewString() + "@elsewhere.test\r\nSEQUENCE:0\r\nDTSTAMP:20210607T080000Z\r\n" +
		"DTSTART:20210609T100000Z\r\nDTEND:20210609T110000Z\r\nSUMMARY:Old planning\r\n" +
		"ORGANIZER:mailto:organizer@elsewhere.test\r\nATTENDEE;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:" + w.address(w.asha) + "\r\n" +
		"STATUS:CONFIRMED\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	invite := mailtest.InviteMessage(mailtest.Invite{From: "organizer@elsewhere.test", To: w.address(w.asha), Subject: "Old planning",
		Method: "REQUEST", ICS: ics})
	w.imap.Add(w.t, "INBOX", invite, oldDay)
	before := w.count(`SELECT count(*) FROM mail_calendar_invites WHERE org_id = $1`, w.org.ID)
	w.startIMAP(w.asha, Options{})
	w.drain()
	if n := len(w.engineEmails(w.asha)); n != 1 {
		t.Fatalf("the invitation is imported: %d messages", n)
	}
	if n := w.count(`SELECT count(*) FROM mail_calendar_invites WHERE org_id = $1`, w.org.ID); n != before {
		t.Errorf("an imported invitation put %d events on the calendar", n-before)
	}
}

// IE-8: running again writes nothing; the same message in two folders is
// one message in both; mail already there is a duplicate; messages without
// a Message-ID are keyed by their bodies.
func TestRerunWritesNothing(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Twice", 6)
	w.startIMAP(w.asha, Options{})
	w.drain()
	again := w.startIMAP(w.asha, Options{})
	w.drain()
	got := w.row(again.ID)
	if got.State != StateDone || got.Written != 0 || got.Duplicates != 6 || got.Found != 6 {
		t.Errorf("the second import writes 0 and counts 6 duplicates: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 6 {
		t.Errorf("the engine has %d messages, want 6", n)
	}
}

func TestSameMessageTwoFoldersIsOne(t *testing.T) {
	w := newWorld(t)
	w.imap.Folder(t, "Clients")
	raw := oldMessage("Both places", 1)
	w.imap.Add(t, "INBOX", raw, oldDay)
	w.imap.Add(t, "Clients", raw, oldDay)
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	list := w.bySubject(w.asha, "Both places")
	if len(list) != 1 {
		t.Fatalf("one engine message, got %d", len(list))
	}
	f := w.folders(w.asha)
	clients := f["Imported from 127.0.0.1/Clients"]
	if !list[0].MailboxIDs[f["inbox"]] || clients == "" || !list[0].MailboxIDs[clients] {
		t.Errorf("the message is in Inbox and Clients: %v (folders %v)", list[0].MailboxIDs, f)
	}
	if got := w.row(im.ID); got.Written != 1 || got.Duplicates != 1 {
		t.Errorf("written 1, duplicates 1: %+v", got)
	}
}

func TestExistingMailIsDuplicate(t *testing.T) {
	w := newWorld(t)
	id := "<" + uuid.NewString() + "@outside.test>"
	mailtest.DeliverEML(t, "testdata/plain.eml", mailtest.EML{To: w.address(w.asha), MessageID: id, Verdict: mailtest.Ham})
	mailtest.Eventually(t, 30*time.Second, "the delivered message arrives", func() bool {
		return len(w.bySubject(w.asha, "Already here")) == 1
	})
	raw := []byte("From: Bob <bob@outside.test>\r\nTo: old@old.test\r\nSubject: Already here\r\n" +
		"Date: Tue, 01 Dec 2026 10:00:00 +0000\r\nMessage-ID: " + id + "\r\nContent-Type: text/plain\r\n\r\nThe same message.\r\n")
	w.imap.Add(t, "INBOX", raw, oldDay)
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	if got := w.row(im.ID); got.Written != 0 || got.Duplicates != 1 {
		t.Errorf("the message already there is a duplicate: %+v", got)
	}
	if n := len(w.bySubject(w.asha, "Already here")); n != 1 {
		t.Errorf("one copy, got %d", n)
	}
}

func TestNoMessageIDKeyedByBody(t *testing.T) {
	w := newWorld(t)
	plain := func(body string) []byte {
		return []byte("From: Nobody <nobody@elsewhere.test>\r\nTo: old@old.test\r\nSubject: No id\r\n" +
			"Date: Mon, 07 Jun 2021 08:00:00 +0000\r\nContent-Type: text/plain\r\n\r\n" + body + "\r\n")
	}
	w.imap.Folder(t, "Copies")
	w.imap.Add(t, "INBOX", plain("First body."), oldDay)
	w.imap.Add(t, "INBOX", plain("Second body."), oldDay.Add(time.Minute))
	w.imap.Add(t, "Copies", plain("First body."), oldDay)
	w.startIMAP(w.asha, Options{})
	w.drain()
	if n := len(w.bySubject(w.asha, "No id")); n != 2 {
		t.Errorf("two different bodies are two messages, the same body once: %d", n)
	}
	if n := w.count(`SELECT count(*) FROM mail_import_keys WHERE mailbox_id = $1 AND length(key) <> 32`, w.box(w.asha)); n != 0 {
		t.Errorf("%d keys are not 32 bytes", n)
	}
	var cols int
	if err := w.pool.QueryRow(w.ctx(), `SELECT count(*) FROM information_schema.columns
		WHERE table_name LIKE 'mail_import%' AND column_name ILIKE '%message%id%'`).Scan(&cols); err != nil {
		t.Fatal(err)
	}
	if cols != 0 {
		t.Errorf("%d columns hold a Message-ID", cols)
	}
}

// IE-9: an import stopped mid-way finishes with exact counts and no message
// twice.
func TestImportResumesAfterRestart(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Restart", 50)
	im := w.startIMAP(w.asha, Options{})
	ctx, cancel := context.WithCancel(w.ctx())
	w.svc.SetAfterEngine(func(_ uuid.UUID, n int) error {
		if n == 20 {
			cancel()
		}
		return nil
	})
	if _, err := w.svc.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	w.svc.SetAfterEngine(nil)
	if got := w.row(im.ID); got.State != StateRunning || got.Written < 19 || got.Written > 20 {
		t.Fatalf("stopped with its lease after about 20: %+v", got)
	}
	// The next start takes it up once the lease has run out.
	w.now = w.now.Add(2 * leaseFor)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 50 || got.Duplicates != 0 {
		t.Errorf("done with written 50: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 50 {
		t.Errorf("the engine has %d messages, want 50", n)
	}
}

func TestImportResumesAfterLostLease(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Lease", 50)
	im := w.startIMAP(w.asha, Options{})
	w.svc.SetAfterEngine(func(_ uuid.UUID, n int) error {
		if n == 20 {
			return errors.New("the server went away")
		}
		return nil
	})
	if _, err := w.svc.RunOnce(w.ctx()); err != nil {
		t.Fatal(err)
	}
	w.svc.SetAfterEngine(nil)
	// Within the lease nobody takes it.
	if did, err := w.svc.RunOnce(w.ctx()); err != nil || did {
		t.Fatalf("a held lease is not taken: %v %v", did, err)
	}
	w.now = w.now.Add(2 * leaseFor)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 50 {
		t.Errorf("done with written 50: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 50 {
		t.Errorf("the engine has %d messages, want 50", n)
	}
}

func TestCrashBetweenWriteAndRecord(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Crash", 50)
	im := w.startIMAP(w.asha, Options{})
	w.svc.SetAfterEngine(func(_ uuid.UUID, n int) error {
		if n == 7 {
			return errors.New("crash after the engine answered")
		}
		return nil
	})
	if _, err := w.svc.RunOnce(w.ctx()); err != nil {
		t.Fatal(err)
	}
	w.svc.SetAfterEngine(nil)
	if got := w.row(im.ID); got.Written != 6 {
		t.Fatalf("six recorded before the crash: %+v", got)
	}
	if n := w.count(`SELECT count(*) FROM mail_import_keys WHERE mailbox_id = $1 AND email_id IS NULL`, w.box(w.asha)); n != 1 {
		t.Fatalf("message 7 is pending: %d pending keys", n)
	}
	w.now = w.now.Add(2 * leaseFor)
	w.drain()
	got := w.row(im.ID)
	if got.State != StateDone || got.Written != 50 || got.Duplicates != 0 {
		t.Errorf("done with written 50, message 7 recorded without writing it again: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 50 {
		t.Errorf("the engine has %d messages, want 50", n)
	}
	if n := w.count(`SELECT count(*) FROM mail_import_keys WHERE mailbox_id = $1 AND email_id IS NULL`, w.box(w.asha)); n != 0 {
		t.Errorf("%d keys left pending", n)
	}
}

// IE-14: a message over the largest size, and one the engine refuses, are
// listed for the person and the rest is copied.
func TestTooLargeIsListed(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Small", 4)
	head := oldMessage("A very large message with a subject long enough to be cut at eighty characters for the list", 99)
	big := append(append([]byte{}, head...), bytes.Repeat([]byte("x"), MaxMessageBytes+1-len(head))...)
	at := oldDay.Add(30 * time.Hour)
	w.imap.Add(t, "INBOX", big, at)
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	if got.Written != 4 || got.TooLarge != 1 || got.State != StateDone || got.Sentence != "Done, 1 message not copied" {
		t.Fatalf("4 written, 1 too large: %+v", got)
	}
	var out struct {
		Problems []Problem `json:"problems"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/imports/"+im.ID.String()+"/problems", nil, &out)
	if len(out.Problems) != 1 {
		t.Fatalf("one problem: %+v", out.Problems)
	}
	p := out.Problems[0]
	wantSubject := []rune("A very large message with a subject long enough to be cut at eighty characters for the list")[:80]
	if p.Reason != ProblemTooLarge || p.Folder != "INBOX" || p.Size != int64(len(big)) || p.Subject != string(wantSubject) ||
		p.ReceivedAt == nil || !p.ReceivedAt.Equal(at) {
		t.Errorf("the problem has its folder, date, size and 80 characters of subject: %+v", p)
	}
}

func TestMalformedIsListed(t *testing.T) {
	w := newWorld(t)
	w.fill("INBOX", "Fine", 4)
	// Nothing but a header the engine cannot make a message of.
	// More header fields than the engine takes (5,000): it refuses it as too
	// large a header.
	w.imap.Add(t, "INBOX", []byte("Subject: broken\r\n"+strings.Repeat("X-A: b\r\n", 6000)+"\r\n"), oldDay.Add(5*time.Hour))
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	if got.Written != 4 || got.Unreadable != 1 {
		t.Fatalf("4 written, 1 unreadable: %+v", got)
	}
	var out struct {
		Problems []Problem `json:"problems"`
	}
	w.must(http.StatusOK, w.asha, false, http.MethodGet, "/api/mail/imports/"+im.ID.String()+"/problems", nil, &out)
	if len(out.Problems) != 1 || out.Problems[0].Reason != ProblemUnreadable || out.Problems[0].Subject != "broken" {
		t.Errorf("the refused message is listed: %+v", out.Problems)
	}
}

// IE-15: the estimate is answered before the start; a full mailbox pauses
// the import and Resume continues once there is room.
func TestEstimateBeforeStart(t *testing.T) {
	w := newWorld(t)
	w.imap.Folder(t, "Spam", imap.MailboxAttrJunk)
	w.imap.Folder(t, "Trash", imap.MailboxAttrTrash)
	w.fill("INBOX", "Counted", 3)
	w.fill("Spam", "Not counted", 2)
	w.fill("Trash", "Not counted either", 2)
	size := int64(0)
	for i := range 3 {
		size += int64(len(oldMessage(fmt.Sprintf("Counted %d", i), i)))
	}
	im := w.startIMAP(w.asha, Options{})
	if im.EstimateCount != 3 || im.EstimateBytes != size || im.State != StateQueued {
		t.Errorf("the estimate is the fake's Inbox, without Spam and Trash: %+v, want 3 and %d", im, size)
	}
}

func TestFullMailboxPauses(t *testing.T) {
	w := newWorld(t)
	// Ten messages of about 10 KB, so the engine's own overhead is small
	// beside them; about four fit.
	for i := range 10 {
		raw := append(oldMessage(fmt.Sprintf("Fits %d", i), i), bytes.Repeat([]byte("padding line of the old message\r\n"), 300)...)
		w.imap.Add(t, "INBOX", raw, oldDay.Add(time.Duration(i)*time.Hour))
	}
	small := int64(45_000)
	if err := w.engine.SetDiskQuota(w.ctx(), w.accountID(w.asha), &small); err != nil {
		t.Fatal(err)
	}
	im := w.startIMAP(w.asha, Options{})
	w.drain()
	got := w.row(im.ID)
	if got.State != StatePaused || got.Sentence != "Stopped: Asha Patel's storage is full" {
		t.Fatalf("paused as full: %+v", got)
	}
	written := got.Written
	if written == 0 || written >= 10 || len(w.engineEmails(w.asha)) != written {
		t.Fatalf("what fits is written: %d (engine %d)", written, len(w.engineEmails(w.asha)))
	}
	big := int64(1 << 30)
	if err := w.engine.SetDiskQuota(w.ctx(), w.accountID(w.asha), &big); err != nil {
		t.Fatal(err)
	}
	w.must(http.StatusOK, w.asha, false, http.MethodPost, "/api/mail/imports/"+im.ID.String()+"/resume", nil, nil)
	w.drain()
	got = w.row(im.ID)
	if got.State != StateDone || got.Written != 10 {
		t.Errorf("Resume writes the rest: %+v", got)
	}
	if n := len(w.engineEmails(w.asha)); n != 10 {
		t.Errorf("nothing already written is removed or doubled: %d", n)
	}
}
