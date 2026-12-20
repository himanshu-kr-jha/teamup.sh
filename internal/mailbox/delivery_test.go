package mailbox

// MB-4, MB-13, MB-14: mail from outside arrives, the limits refuse what is
// over them, and spam goes to Junk and is purged.

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MB-4: mail sent to a person's address on the engine's port 25 arrives in
// their Inbox, read over IMAP with an app password and the address as user
// name.
func TestMailFromOutsideArrivesInInbox(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	_, secret := w.appPassword(asha, "Phone")
	address := w.address(asha)
	subject := "hello Asha " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: subject, Verdict: mailtest.Ham})
	if folder := w.waitFor(asha, subject); folder != "inbox" {
		t.Fatalf("it arrives in the Inbox, not %q", folder)
	}
	subjects, err := mailtest.IMAP(t, address, secret, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if !contains(subjects, subject) {
		t.Errorf("read over IMAP: %v", subjects)
	}
}

// MB-13: a message over the organization's largest size is refused at SMTP.
func TestTooLargeMessageIsRefused(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	address := w.address(asha)
	mailtest.WithServerSettings(t, w.engine, func() {
		// The organization allows 1 MB of attachments; the engine takes
		// messages a little over that, as LargestMessage says.
		if _, err := w.pool.Exec(w.ctx(), `UPDATE org_mail_settings SET max_attachment_bytes = 1048576 WHERE org_id = $1`, w.org.ID); err != nil {
			t.Fatal(err)
		}
		d, err := w.setup.Declaration(w.ctx())
		if err != nil {
			t.Fatal(err)
		}
		if d.MaxMessageBytes != mailsetup.LargestMessage(1<<20) {
			t.Fatalf("the declared largest message follows the organization's limit: %d", d.MaxMessageBytes)
		}
		// Only the limits: no webhook, and the host name stays the engine's.
		d.EventsURL, d.Hostname = "", ""
		if _, err := w.engine.Apply(w.ctx(), d); err != nil {
			t.Fatal(err)
		}
		err = mailtest.Send(t, mailtest.Msg{To: address, Subject: "too large", Verdict: mailtest.Ham, Size: 2 << 20})
		if err == nil {
			t.Fatal("a 2 MB message was taken")
		}
		if !strings.Contains(err.Error(), "552") && !strings.Contains(strings.ToLower(err.Error()), "size") {
			t.Errorf("refused for its size: %v", err)
		}
		small := "small enough " + mailtest.Name()
		mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: small, Verdict: mailtest.Ham, Size: 100 << 10})
		w.waitFor(asha, small)
	})
}

// MB-13: with a cap of 25, a 26th message in a day over submission is refused.
func TestDailyCapRefusesOverSubmission(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	_, secret := w.appPassword(asha, "Phone")
	address := w.address(asha)
	mailtest.WithServerSettings(t, w.engine, func() {
		if _, err := w.pool.Exec(w.ctx(), `UPDATE org_mail_settings SET daily_send_limit = 25 WHERE org_id = $1`, w.org.ID); err != nil {
			t.Fatal(err)
		}
		d, err := w.setup.Declaration(w.ctx())
		if err != nil {
			t.Fatal(err)
		}
		if d.DailySendLimit != 25 {
			t.Fatalf("the declared cap follows the organization's: %d", d.DailySendLimit)
		}
		// Only the limits: no webhook, and the host name stays the engine's.
		d.EventsURL, d.Hostname = "", ""
		if _, err := w.engine.Apply(w.ctx(), d); err != nil {
			t.Fatal(err)
		}
		// Each to its own recipient: the engine also limits one sender domain to
		// one recipient to 25 an hour, which must not be what refuses here.
		run := strings.TrimSuffix(mailtest.Name(), ".test")
		to := func(i int) string { return fmt.Sprintf("cap-%s-%d@example.org", run, i) }
		for i := range 25 {
			if err := mailtest.Submit(t, address, secret, address, to(i), "within the cap"); err != nil {
				t.Fatalf("message %d of 25 was refused: %v", i+1, err)
			}
		}
		err = mailtest.Submit(t, address, secret, address, to(26), "over the cap")
		if err == nil {
			t.Fatal("the 26th message in a day was taken")
		}
		if !strings.Contains(err.Error(), "452") && !strings.Contains(strings.ToLower(err.Error()), "rate") {
			t.Errorf("refused by the cap: %v", err)
		}
	})
}

// MB-14: a message the engine marks as spam lands in Junk.
func TestSpamLandsInJunk(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	_, secret := w.appPassword(asha, "Phone")
	address := w.address(asha)
	subject := "cheap pills " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: subject, Verdict: mailtest.Spam})
	if folder := w.waitFor(asha, subject); folder != "junk" {
		t.Fatalf("spam lands in Junk, not %q", folder)
	}
	// A mail app sees it there, not in the Inbox.
	inbox, err := mailtest.IMAP(t, address, secret, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if contains(inbox, subject) {
		t.Errorf("spam is not in the Inbox: %v", inbox)
	}
}

// MB-14: mail in Junk older than the retention period is gone after the
// engine's purge (the period shortened to seconds here, the purge forced
// through the management API).
func TestJunkIsPurged(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	address := w.address(asha)
	acc := w.account(asha)
	spam := "old spam " + mailtest.Name()
	ham := "kept " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: spam, Verdict: mailtest.Spam})
	mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: ham, Verdict: mailtest.Ham})
	w.waitFor(asha, spam)
	w.waitFor(asha, ham)
	mailtest.WithServerSettings(t, w.engine, func() {
		if err := w.engine.SetSingleton(w.ctx(), "x:DataRetention", map[string]any{"expungeTrashAfter": 2000}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		if err := w.engine.PurgeAccount(w.ctx(), acc.ID); err != nil {
			t.Fatal(err)
		}
		err := mailhost.WaitFor(context.Background(), 60*time.Second, func() (bool, error) {
			counts, err := w.engine.MailboxCounts(w.ctx(), acc.ID)
			return counts["junk"] == 0, err
		})
		if err != nil {
			t.Fatalf("Junk is emptied by the purge: %v", err)
		}
	})
	counts, err := w.engine.MailboxCounts(w.ctx(), acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if counts["inbox"] != 1 {
		t.Errorf("the Inbox is kept: %v", counts)
	}
	// And the engine is back to the declared 30 days.
	s, err := w.engine.Singleton(w.ctx(), "x:DataRetention")
	if err != nil || s["expungeTrashAfter"] != float64(30*24*60*60*1000) {
		t.Errorf("the period is put back: %v %v", s["expungeTrashAfter"], err)
	}
}
