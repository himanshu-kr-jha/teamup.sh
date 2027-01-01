package mailbox

// MB-11, MB-12: mail in the person's one quota, shared with Drive.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// driveFile gives a person a Drive file of size bytes.
func (w *world) driveFile(owner uuid.UUID, size int64) {
	w.t.Helper()
	var root uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `
		INSERT INTO drive_items (org_id, space_kind, space_user_id, parent_id, kind, name, owner_id)
		VALUES ($1, 'personal', $2, NULL, 'folder', 'My files', $2) RETURNING id`, w.org.ID, owner).Scan(&root); err != nil {
		w.t.Fatal(err)
	}
	id := uuid.New()
	if _, err := w.pool.Exec(w.ctx(), `
		INSERT INTO drive_items (id, org_id, space_kind, space_user_id, parent_id, kind, name, owner_id, object_key, size_bytes)
		VALUES ($1, $2, 'personal', $3, $4, 'file', $5, $3, $6, $7)`,
		id, w.org.ID, owner, root, "file-"+id.String()[:8]+".bin", "drive/"+id.String(), size); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) setQuota(user uuid.UUID, bytes int64) {
	w.t.Helper()
	if err := w.quota.SetPersonQuota(w.ctx(), w.org.ID, w.org.OwnerID, user, quota.ModeCustom, &bytes); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) mailBytes(user uuid.UUID) int64 {
	w.t.Helper()
	me, err := w.quota.Me(w.ctx(), w.org.ID, user)
	if err != nil {
		w.t.Fatal(err)
	}
	return me.Breakdown.Mail
}

// MB-11: mail usage appears in the person's usage and breakdown after a
// delivery event.
func TestMailCountsInUsage(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	address := w.address(asha)
	if got := w.mailBytes(asha); got != 0 {
		t.Fatalf("an empty mailbox counts nothing: %d", got)
	}
	const secret = "mailbox-usage-events"
	mailtest.WithServerSettings(t, w.engine, func() {
		// The engine's events reach this test's server, which hands them to
		// mail setup as /internal/mail/events does.
		hook := mailtest.ListenForEvents(t, secret, w.setup.HandleEvents)
		d := mailhost.DefaultDeclaration()
		d.EventsURL, d.EventsSecret = hook.URL, secret
		if _, err := w.engine.Apply(w.ctx(), d); err != nil {
			t.Fatal(err)
		}
		subject := "counted " + mailtest.Name()
		mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: subject, Verdict: mailtest.Ham, Size: 200 << 10})
		mailtest.Eventually(t, time.Minute, "the delivery event measures the mailbox again", func() bool {
			return w.mailBytes(asha) >= 200<<10
		})
	})
	me, err := w.quota.Me(w.ctx(), w.org.ID, asha)
	if err != nil {
		t.Fatal(err)
	}
	acc := w.account(asha)
	if me.Breakdown.Mail != acc.UsedBytes || me.UsedBytes != acc.UsedBytes {
		t.Errorf("the person's usage is the engine's measure: %+v, engine %d", me, acc.UsedBytes)
	}
	people, err := w.quota.People(w.ctx(), w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range people.People {
		if p.UserID == asha && p.UsedBytes != acc.UsedBytes {
			t.Errorf("the administrator's list counts it too: %+v", p)
		}
	}
	mail := w.must(200, asha, "GET", "/api/mail/me", nil)
	if mb, _ := mail["mailbox"].(map[string]any); mb["usedBytes"] != float64(acc.UsedBytes) {
		t.Errorf("Settings, Mail shows it: %v", mail)
	}
}

// MB-12: with files using all but 1 MB of a person's quota, a 2 MB message
// from outside is refused by the engine as "mailbox full", and nothing of
// theirs is deleted. The engine refuses it at delivery: it answers its own
// queue "451 Mailbox over quota" and keeps the message there, out of the
// mailbox, until its queue gives up and tells the sender (found against
// v1.3.1; see the spec's facts).
func TestFullMailboxRefusesMail(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	address := w.address(asha)
	kept := "kept " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: kept, Verdict: mailtest.Ham})
	w.waitFor(asha, kept)

	const quotaBytes = 50 << 20
	w.setQuota(asha, quotaBytes)
	w.driveFile(asha, quotaBytes-(1<<20))
	if err := w.svc.SyncQuota(w.ctx(), asha); err != nil {
		t.Fatal(err)
	}
	limit, err := w.engine.AccountQuota(w.ctx(), w.account(asha).ID)
	if err != nil || limit == nil || *limit != 1<<20 {
		t.Fatalf("the account may hold what files leave of the quota: %v %v", limit, err)
	}

	big := "too big for the room " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: big, Verdict: mailtest.Ham, Size: 2 << 20})
	var queued []mailhost.Queued
	mailtest.Eventually(t, time.Minute, "the engine refuses the message for the full mailbox", func() bool {
		var err error
		queued, err = w.engine.QueuedFor(w.ctx(), address)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range queued {
			if q.Reason != "" {
				return true
			}
		}
		return false
	})
	t.Cleanup(func() {
		ids := []string{}
		for _, q := range queued {
			ids = append(ids, q.MessageID)
		}
		_ = w.engine.DropQueued(context.Background(), ids)
	})
	if q := queued[0]; q.Code != 451 || q.Reason != "Mailbox over quota." {
		t.Errorf("refused as over quota: %+v", q)
	}
	list, err := w.engine.Emails(w.ctx(), w.account(asha).ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	foundKept := false
	for _, e := range list {
		if e.Subject == big {
			t.Errorf("the message over the quota is not in the mailbox")
		}
		foundKept = foundKept || e.Subject == kept
	}
	if !foundKept {
		t.Errorf("nothing of theirs is deleted: %+v", list)
	}

	// With no limit, the account has none either.
	if err := w.quota.SetPersonQuota(w.ctx(), w.org.ID, w.org.OwnerID, asha, quota.ModeUnlimited, nil); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.SyncQuota(w.ctx(), asha); err != nil {
		t.Fatal(err)
	}
	if limit, err := w.engine.AccountQuota(w.ctx(), w.account(asha).ID); err != nil || limit != nil {
		t.Errorf("no limit: %v %v", limit, err)
	}
}

// MB-11: a Drive upload is refused when files plus mail fill the quota.
func TestDriveUploadRefusedWhenFilesPlusMailFill(t *testing.T) {
	w := newWorld(t)
	asha := w.person("Asha Patel")
	w.domain()
	w.turnOn()
	address := w.address(asha)
	subject := "fills it " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: subject, Verdict: mailtest.Ham, Size: 300 << 10})
	w.waitFor(asha, subject)
	var mailboxID uuid.UUID
	if err := w.pool.QueryRow(w.ctx(), `SELECT id FROM mailboxes WHERE user_id = $1`, asha).Scan(&mailboxID); err != nil {
		t.Fatal(err)
	}
	if err := w.svc.RefreshUsage(w.ctx(), []uuid.UUID{mailboxID}); err != nil {
		t.Fatal(err)
	}
	mail := w.mailBytes(asha)
	if mail < 300<<10 {
		t.Fatalf("the mail is measured: %d", mail)
	}
	w.setQuota(asha, 1<<20)
	w.driveFile(asha, (1<<20)-mail-1000)
	// What every Drive upload path asks before any bytes move.
	if err := w.quota.Check(w.ctx(), w.org.ID, asha, "photo.jpg", 500); err != nil {
		t.Fatalf("500 bytes still fit: %v", err)
	}
	err := w.quota.Check(w.ctx(), w.org.ID, asha, "report.pdf", 2000)
	var app *apperrors.AppError
	if !errors.As(err, &app) || app.Code != apperrors.CodeQuotaExceeded {
		t.Fatalf("files plus mail fill the quota: %v", err)
	}
	// Without the mail, the same upload would fit: mail is what fills it.
	if _, err := w.pool.Exec(w.ctx(), `UPDATE mail_usage SET bytes = 0 WHERE mailbox_id = $1`, mailboxID); err != nil {
		t.Fatal(err)
	}
	if err := w.quota.Check(w.ctx(), w.org.ID, asha, "report.pdf", 2000); err != nil {
		t.Errorf("without mail it fits: %v", err)
	}
}
