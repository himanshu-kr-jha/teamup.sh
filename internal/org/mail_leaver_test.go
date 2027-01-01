package org_test

// MB-10: deactivating somebody with a mailbox, with the real mailbox service
// wired into deactivation as cmd/teamup wires it, against the real mail
// engine (.scratch/mail/spec.md section 2, "Leavers until stage 8").

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/mailsetup/dnstest"
	"github.com/teamup/teamup/internal/org"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MB-10: deactivating a person revokes their app passwords (IMAP refuses
// them), keeps their mailbox receiving, and reserves their address.
func TestDeactivatingRevokesAppPasswordsAndKeepsReceiving(t *testing.T) {
	ctx := context.Background()
	pool := testsupport.DB(t)
	dns := dnstest.Start(t)
	engine := mailtest.Engine(t)
	env := mailtest.Environment(t)
	const mailHost, ip = "mail.example.test", "192.0.2.10"
	setup, err := mailsetup.NewService(pool, engine, mailsetup.Config{
		OwnHost: "teamup.example.test", MailHostname: mailHost, PublicIP: ip,
		DNSServers: []string{dns.Addr()}, DefaultRoute: env.Route, Submission: env.Submission,
	}, "org-mail-leaver-tests-secret-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	mailboxes := mailbox.NewService(pool, setup, quota.NewService(pool))
	orgs := org.NewService(pool)
	orgs.SetMemberMail(mailboxes)

	o := testsupport.SeedOrg(t, pool)
	asha := testsupport.SeedUser(t, pool, o, "asha-"+uuid.NewString()[:6]+"@example.test", "member")
	if _, err := pool.Exec(ctx, `UPDATE users SET name = 'Asha Patel' WHERE id = $1`, asha); err != nil {
		t.Fatal(err)
	}

	// A proved primary domain, every check green.
	name := mailtest.Name()
	mailtest.CleanupDomain(t, engine, name)
	d, err := setup.AddDomain(ctx, o.ID, o.OwnerID, name)
	if err != nil {
		t.Fatal(err)
	}
	dns.SetTXT(mailsetup.VerifyName(name), d.VerifyValue)
	if d, err = setup.Verify(ctx, o.ID, o.OwnerID, d.ID); err != nil || !d.Verified {
		t.Fatalf("prove the domain: %v", err)
	}
	dns.SetA(mailHost, ip)
	dns.SetPTR(ip, mailHost)
	dns.SetTXT(name, "v=spf1 ip4:"+ip+" ~all")
	dns.SetTXT(mailsetup.DMARCName(name), "v=DMARC1; p=quarantine")
	var raw []byte
	if err := pool.QueryRow(ctx, `SELECT dkim_keys FROM mail_domains WHERE id = $1`, d.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var keys []mailsetup.DKIMKey
	if err := json.Unmarshal(raw, &keys); err != nil || len(keys) == 0 {
		t.Fatalf("DKIM keys: %s", raw)
	}
	for _, k := range keys {
		kind := "rsa"
		if strings.Contains(strings.ToLower(k.Algorithm), "ed25519") {
			kind = "ed25519"
		}
		dns.SetTXT(mailsetup.DKIMName(k.Selector, name), "v=DKIM1; k="+kind+"; p="+k.PublicKey)
	}
	if _, err := mailboxes.TurnOn(ctx, o.ID, o.OwnerID, nil); err != nil {
		t.Fatalf("turn mailboxes on: %v", err)
	}
	runJobs := func() {
		for range 20 {
			if n, err := setup.RunJobs(ctx); err != nil {
				t.Fatalf("apply the outbox: %v", err)
			} else if n == 0 {
				return
			}
		}
	}
	runJobs()

	address := "asha.patel@" + name
	phone, err := mailboxes.MakeAppPassword(ctx, o.ID, asha, "Phone")
	if err != nil {
		t.Fatal(err)
	}
	laptop, err := mailboxes.MakeAppPassword(ctx, o.ID, asha, "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	if err := mailtest.IMAPLogin(t, address, phone.Secret); err != nil {
		t.Fatalf("before leaving: %v", err)
	}

	if err := orgs.DeactivateUser(ctx, o.ID, asha); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	var revoked int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM mail_app_passwords WHERE user_id = $1 AND revoked_at IS NOT NULL`, asha).Scan(&revoked); err != nil || revoked != 2 {
		t.Errorf("both passwords are revoked in the deactivation's transaction: %d %v", revoked, err)
	}
	mailtest.Eventually(t, 30*time.Second, "IMAP refuses the leaver's app passwords", func() bool {
		runJobs()
		return mailtest.IMAPLogin(t, address, phone.Secret) != nil && mailtest.IMAPLogin(t, address, laptop.Secret) != nil
	})

	var state string
	var engineID string
	if err := pool.QueryRow(ctx, `SELECT state, engine_id FROM mailboxes WHERE user_id = $1`, asha).Scan(&state, &engineID); err != nil || state != "leaver" {
		t.Fatalf("the mailbox is a leaver's: %q %v", state, err)
	}
	subject := "after leaving " + mailtest.Name()
	mailtest.DeliverMsg(t, mailtest.Msg{To: address, Subject: subject, Verdict: mailtest.Ham})
	mailtest.Eventually(t, 30*time.Second, "the leaver's mailbox keeps receiving", func() bool {
		list, err := engine.Emails(ctx, engineID, 20)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			if e.Subject == subject {
				return true
			}
		}
		return false
	})

	// The address stays reserved: nobody gets it without the administrator agreeing.
	var reserved bool
	if err := pool.QueryRow(ctx, `SELECT reserved AND released_at IS NULL FROM mail_addresses WHERE address = $1`, address).Scan(&reserved); err != nil || !reserved {
		t.Errorf("the address is reserved: %v %v", reserved, err)
	}
	ravi := testsupport.SeedUser(t, pool, o, "ravi-"+uuid.NewString()[:6]+"@example.test", "member")
	if _, err := pool.Exec(ctx, `UPDATE users SET name = 'Asha Patel' WHERE id = $1`, ravi); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mailboxes.ProvisionTx(ctx, tx, o.ID, ravi); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := pool.QueryRow(ctx, `SELECT a.address FROM mail_addresses a JOIN mailboxes mb ON mb.id = a.mailbox_id WHERE mb.user_id = $1 AND a.kind = 'main'`, ravi).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "asha.patel2@"+name {
		t.Errorf("a newcomer with the same name is numbered past the reserved address: %s", got)
	}
	// Nobody can open it: the person has no mailbox of their own any more.
	if me, err := mailboxes.Me(ctx, o.ID, asha); err != nil || me.On {
		t.Errorf("the leaver has no mailbox to open: %+v %v", me, err)
	}
}
