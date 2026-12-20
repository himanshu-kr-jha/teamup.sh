package mailsetup

// MD-10: the daily recheck notifies mail.manage holders once when a record
// fails on two checks an hour apart, not after one, and not again until it
// has been OK.

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// recheckWorld is a proved domain with every record green, checked at 06:00
// on 21 December (UTC, the owner's time zone).
func recheckWorld(t *testing.T) (*world, uuid.UUID) {
	t.Helper()
	w := newWorld(t, false)
	tg := testTarget()
	id := w.domainRow("example.test", true, tg.DKIM)
	w.dns.SetTXT("_teamup-verify.example.test", "teamup-verify="+w.token(id.String()))
	w.dns.SetA(mailHostname, publicIP)
	w.dns.SetPTR(publicIP, mailHostname)
	w.dns.SetTXT("example.test", "v=spf1 ip4:"+publicIP+" ~all")
	goodDKIM(w.dns)
	w.dns.SetTXT("_dmarc.example.test", "v=DMARC1; p=reject")
	w.now = time.Date(2026, 12, 21, 6, 0, 0, 0, time.UTC)
	w.recheck()
	if n := w.notes.count(); n != 0 {
		t.Fatalf("a green domain notifies nobody, got %d", n)
	}
	return w, id
}

func (w *world) recheck() {
	w.t.Helper()
	if err := w.svc.Recheck(w.ctx()); err != nil {
		w.t.Fatal(err)
	}
}

// breakDKIM replaces the RSA key's record with a wrong one.
func (w *world) breakDKIM() {
	w.dns.Remove("v1-rsa-20261220._domainkey.example.test")
	w.dns.SetTXT("v1-rsa-20261220._domainkey.example.test", "v=DKIM1; k=rsa; p="+rsaKey[:100])
}

func (w *world) fixDKIM() {
	w.dns.Remove("v1-rsa-20261220._domainkey.example.test")
	w.dns.SetTXT("v1-rsa-20261220._domainkey.example.test", "v=DKIM1; k=rsa; p="+rsaKey)
}

const dkimMessage = "The DKIM record for example.test has stopped working, so mail from it may go to spam. Open Mail settings to see what changed."

func TestRecheckNotifiesAfterTwoFailures(t *testing.T) {
	w, _ := recheckWorld(t)
	// Another holder of mail.manage, through a custom role, is told too;
	// a plain member is not.
	postmaster := testsupport.SeedUser(t, w.pool, w.org, "post-"+uuid.NewString()[:6]+"@example.test", "member")
	role := uuid.New()
	if _, err := w.pool.Exec(w.ctx(), `INSERT INTO roles (id, org_id, name, permissions) VALUES ($1, $2, 'Postmaster', '["mail.manage"]')`, role, w.org.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(w.ctx(), `INSERT INTO user_roles (user_id, role_id) VALUES ($1, $2)`, postmaster, role); err != nil {
		t.Fatal(err)
	}

	w.breakDKIM()
	w.now = time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
	w.recheck()
	if n := w.notes.count(); n != 0 {
		t.Fatalf("MD-10: one failed check notifies nobody, got %d", n)
	}
	w.now = w.now.Add(30 * time.Minute)
	w.recheck()
	if n := w.notes.count(); n != 0 {
		t.Fatalf("MD-10: the second check comes an hour after the first, not sooner")
	}
	w.now = w.now.Add(30 * time.Minute)
	w.recheck()
	if n := w.notes.count(); n != 1 {
		t.Fatalf("MD-10: a second failure an hour later notifies once, got %d", n)
	}
	n := w.notes.sent[0]
	if n.title+" "+n.body != dkimMessage {
		t.Errorf("MD-10: the notification says\n %q\nwant\n %q", n.title+" "+n.body, dkimMessage)
	}
	for _, who := range []uuid.UUID{w.org.OwnerID, w.mia, postmaster} {
		if !slices.Contains(n.users, who) {
			t.Errorf("MD-10: every holder of mail.manage is told; %s is not", who)
		}
	}
	if slices.Contains(n.users, w.sam) {
		t.Errorf("MD-10: a member without mail.manage is not told")
	}
}

func TestRecheckDoesNotNotifyAfterOne(t *testing.T) {
	w, _ := recheckWorld(t)
	w.breakDKIM()
	w.now = time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
	w.recheck()
	// The DNS edit was in progress, and is finished before the follow-up.
	w.fixDKIM()
	w.now = w.now.Add(time.Hour)
	w.recheck()
	w.now = w.now.Add(time.Hour)
	w.recheck()
	if n := w.notes.count(); n != 0 {
		t.Errorf("MD-10: a record that failed once and came back notifies nobody, got %d", n)
	}
}

func TestRecheckNotifiesOncePerFailingRun(t *testing.T) {
	w, _ := recheckWorld(t)
	w.breakDKIM()
	day := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
	w.now = day
	w.recheck()
	w.now = day.Add(time.Hour)
	w.recheck()
	if n := w.notes.count(); n != 1 {
		t.Fatalf("notified once, got %d", n)
	}
	// Still broken: the next hours and the next days tell nobody again.
	for _, after := range []time.Duration{2 * time.Hour, 3 * time.Hour, 24 * time.Hour, 25 * time.Hour, 48 * time.Hour} {
		w.now = day.Add(after)
		w.recheck()
	}
	if n := w.notes.count(); n != 1 {
		t.Fatalf("MD-10: not again while it stays broken, got %d", n)
	}
	// Fixed, then broken again: a new failing run, told again after two checks.
	w.fixDKIM()
	day = time.Date(2026, 12, 25, 6, 0, 0, 0, time.UTC)
	w.now = day
	w.recheck()
	w.breakDKIM()
	w.now = day.Add(24 * time.Hour)
	w.recheck()
	w.now = w.now.Add(time.Hour)
	w.recheck()
	if n := w.notes.count(); n != 2 {
		t.Errorf("MD-10: told again after it was OK again and failed twice, got %d", n)
	}
}
