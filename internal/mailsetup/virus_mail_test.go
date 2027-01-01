package mailsetup_test

// Stage 11d: mail the milter refused is counted for its organization
// (.scratch/mail/spec.md, section 11, "Data model"). The engine's event for
// a refusal, milter.action-reply-code, names neither the message nor anybody
// (V-28), so its span's smtp.mail-from and smtp.rcpt-to, which the engine
// posts for every session, say whose it was: a sender on an organization's
// domain makes it that organization's mail_out, otherwise each organization
// with a recipient counts one mail_in. The first test hands the events to
// the service as the engine posts them; the second has the real engine
// refuse a message from outside and one sent over 465, and post its events.

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	"github.com/teamup/teamup/internal/testsupport"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

// ownDomain gives org a proved mail domain, as TeamUp keeps it.
func ownDomain(t *testing.T, pool *pgxpool.Pool, org uuid.UUID, name string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO mail_domains (org_id, name, verify_token, verified_at) VALUES ($1, $2, $3, NOW())`,
		org, name, uuid.NewString()[:16]); err != nil {
		t.Fatal(err)
	}
}

// blocks is how many of org's virus_blocks have source.
func blocks(t *testing.T, pool *pgxpool.Pool, org uuid.UUID, source string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM virus_blocks WHERE org_id = $1 AND source = $2`, org, source).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// event is one of the engine's events as it posts it: a span id past
// float64's precision, as the engine's are.
func event(typ string, span uint64, fields map[string]string) mailhost.Event {
	data := fmt.Sprintf(`{"spanId": %d`, span)
	for k, v := range fields {
		b, _ := json.Marshal(v)
		data += fmt.Sprintf(`, %q: %s`, k, b)
	}
	return mailhost.Event{ID: uuid.NewString(), CreatedAt: time.Now().UTC(), Type: typ, Data: json.RawMessage(data + "}")}
}

func TestMilterRefusalsCountedBySpan(t *testing.T) {
	pool := testsupport.DB(t)
	one, two := testsupport.SeedOrg(t, pool), testsupport.SeedOrg(t, pool)
	d1 := fmt.Sprintf("one-%08x.example.test", rand.Uint32())
	d2 := fmt.Sprintf("two-%08x.example.test", rand.Uint32())
	ownDomain(t, pool, one.ID, d1)
	ownDomain(t, pool, two.ID, d2)
	// A domain an organization only added, not proved, is not its own yet.
	unproved := fmt.Sprintf("nope-%08x.example.test", rand.Uint32())
	if _, err := pool.Exec(context.Background(), `INSERT INTO mail_domains (org_id, name, verify_token) VALUES ($1, $2, 'x')`, two.ID, unproved); err != nil {
		t.Fatal(err)
	}
	setup, err := mailsetup.NewService(pool, nil, mailsetup.Config{Milter: "clamav:7357", ScannerOn: true}, scanSecret)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	setup.Now = func() time.Time { return clock }
	ctx := context.Background()
	refused := func(span uint64) mailhost.Event {
		return event("milter.action-reply-code", span, map[string]string{"name": "MtaMilter with id b", "queueId": "1"})
	}
	base := uint64(18446744073709000000) + uint64(rand.Uint32())

	// From outside to two people of one and one of two, refused: one mail_in each.
	setup.HandleEvents(ctx, []mailhost.Event{
		event("smtp.mail-from", base+1, map[string]string{"from": "bob@outside.test"}),
		event("smtp.rcpt-to", base+1, map[string]string{"to": "ann@" + d1}),
		event("smtp.rcpt-to", base+1, map[string]string{"to": "Ben@" + strings.ToUpper(d1)}),
		event("smtp.rcpt-to", base+1, map[string]string{"to": "cat@" + d2}),
		refused(base + 1),
	})
	if in1, in2 := blocks(t, pool, one.ID, "mail_in"), blocks(t, pool, two.ID, "mail_in"); in1 != 1 || in2 != 1 {
		t.Errorf("a refusal from outside is one mail_in for each organization with a recipient: %d %d", in1, in2)
	}

	// Sent by somebody of one, over 465 or from TeamUp's screens: mail_out,
	// though the recipient is of two.
	setup.HandleEvents(ctx, []mailhost.Event{
		event("smtp.mail-from", base+2, map[string]string{"from": "<ann@" + d1 + ">"}),
		event("smtp.rcpt-to", base+2, map[string]string{"to": "far@outside.test"}),
		event("smtp.rcpt-to", base+2, map[string]string{"to": "cat@" + d2}),
	})
	setup.HandleEvents(ctx, []mailhost.Event{refused(base + 2)})
	if out1 := blocks(t, pool, one.ID, "mail_out"); out1 != 1 {
		t.Errorf("a refused send is one mail_out of the sender's organization, got %d", out1)
	}
	if in2 := blocks(t, pool, two.ID, "mail_in"); in2 != 1 {
		t.Errorf("a refused send is not also mail_in of its recipients, got %d", in2)
	}

	// Nobody's: from outside to outside, or to a domain only added.
	setup.HandleEvents(ctx, []mailhost.Event{
		event("smtp.mail-from", base+3, map[string]string{"from": ""}),
		event("smtp.rcpt-to", base+3, map[string]string{"to": "x@elsewhere.test"}),
		event("smtp.rcpt-to", base+3, map[string]string{"to": "y@" + unproved}),
		refused(base + 3),
	})

	// The refusal's post before its addresses': counted when they come.
	setup.HandleEvents(ctx, []mailhost.Event{refused(base + 4)})
	setup.HandleEvents(ctx, []mailhost.Event{
		event("smtp.mail-from", base+4, map[string]string{"from": "eve@outside.test"}),
		event("smtp.rcpt-to", base+4, map[string]string{"to": "dan@" + d2}),
	})
	if in2 := blocks(t, pool, two.ID, "mail_in"); in2 != 2 {
		t.Errorf("a refusal posted before its addresses is counted once they come: %d, want 2", in2)
	}

	// Two messages in one session: a clean one to one, then a refused one
	// to two; only the second counts, once, however often its refusal is posted.
	setup.HandleEvents(ctx, []mailhost.Event{
		event("smtp.mail-from", base+5, map[string]string{"from": "fay@outside.test"}),
		event("smtp.rcpt-to", base+5, map[string]string{"to": "ann@" + d1}),
		event("smtp.mail-from", base+5, map[string]string{"from": "fay@outside.test"}),
		event("smtp.rcpt-to", base+5, map[string]string{"to": "dan@" + d2}),
		refused(base + 5),
		refused(base + 5),
	})
	if in1, in2 := blocks(t, pool, one.ID, "mail_in"), blocks(t, pool, two.ID, "mail_in"); in1 != 1 || in2 != 3 {
		t.Errorf("only the refused message of a session counts, once: %d %d, want 1 3", in1, in2)
	}
	// A refusal whose session named only its sender waits for a recipient,
	// and is counted by its sender alone a minute later.
	setup.HandleEvents(ctx, []mailhost.Event{refused(base + 7)})
	setup.HandleEvents(ctx, []mailhost.Event{event("smtp.mail-from", base+7, map[string]string{"from": "ann@" + d1})})
	if out1 := blocks(t, pool, one.ID, "mail_out"); out1 != 1 {
		t.Errorf("a refusal with its sender alone waits for a recipient, got %d mail_out", out1)
	}
	clock = clock.Add(2 * time.Minute)
	setup.HandleEvents(ctx, nil)
	if out1 := blocks(t, pool, one.ID, "mail_out"); out1 != 2 {
		t.Errorf("a minute later it is counted by its sender: %d mail_out, want 2", out1)
	}

	var signed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM virus_blocks WHERE signature IS NOT NULL AND org_id IN ($1, $2)`, one.ID, two.ID).Scan(&signed); err != nil {
		t.Fatal(err)
	}
	if signed != 0 {
		t.Errorf("the milter's refusal names no virus, so its count has no signature: %d", signed)
	}

	// A server without the milter counts nothing from the engine's events.
	plain, err := mailsetup.NewService(pool, nil, mailsetup.Config{ScannerOn: true}, scanSecret)
	if err != nil {
		t.Fatal(err)
	}
	plain.HandleEvents(ctx, []mailhost.Event{
		event("smtp.mail-from", base+6, map[string]string{"from": "bob@outside.test"}),
		event("smtp.rcpt-to", base+6, map[string]string{"to": "ann@" + d1}),
		refused(base + 6),
	})
	if in1 := blocks(t, pool, one.ID, "mail_in"); in1 != 1 {
		t.Errorf("without the milter nothing is counted, got %d", in1)
	}
}

// The real engine, with the test services' milter in front of it for this
// test's own senders, refuses a message from outside to one organization and
// one sent over 465 by another; its events, posted to the service as the
// webhook Apply declares them, count mail_in for the first and mail_out for
// the second, and nothing else.
func TestMilterRefusalsCounted(t *testing.T) {
	c := mailtest.Engine(t)
	milter := virusscantest.Milter(t)
	pool := testsupport.DB(t)
	org, sender := testsupport.SeedOrg(t, pool), testsupport.SeedOrg(t, pool)
	setup, err := mailsetup.NewService(pool, nil, mailsetup.Config{Milter: milter, ScannerOn: true}, scanSecret)
	if err != nil {
		t.Fatal(err)
	}
	const secret = "mailsetup-virus-events-secret"
	ctx := context.Background()
	mailtest.WithServerSettings(t, c, func() {
		h := mailtest.ListenForEvents(t, secret, setup.HandleEvents)
		if _, err := c.AddWebhook(ctx, h.URL, secret, mailhost.MilterEvents); err != nil {
			t.Fatalf("make a webhook for the milter's events: %v", err)
		}
		account := func(d *mailhost.Domain, local string) (*mailhost.Account, string) {
			a, err := c.CreateAccount(ctx, mailhost.Account{Name: local + "-" + uuid.NewString()[:8], DomainID: d.ID, Aliases: []mailhost.Alias{{Name: local, DomainID: d.ID}}})
			if err != nil {
				t.Fatal(err)
			}
			return a, local + "@" + d.Name
		}
		d := mailtest.Domain(t, c)
		ownDomain(t, pool, org.ID, d.Name)
		_, me := account(d, "avcount")
		sd := mailtest.Domain(t, c)
		ownDomain(t, pool, sender.ID, sd.Name)
		sa, them := account(sd, "avsend")
		pw, err := c.CreateAppPassword(ctx, sa.ID, "virus counts")
		if err != nil {
			t.Fatal(err)
		}
		outside := fmt.Sprintf("v%08x.outside.test", rand.Uint32())
		if _, err := c.AddMilter(ctx, milter, "sender_domain == '"+outside+"' || sender_domain == '"+sd.Name+"'"); err != nil {
			t.Fatal(err)
		}
		virus := func(from, to string) mailtest.Msg {
			return mailtest.Msg{From: from, To: to, Subject: "virus " + mailtest.Name(), Verdict: mailtest.Ham,
				Attach: []mailtest.Attachment{{Name: "eicar.zip", Data: virusscantest.EICARZip()}}}
		}
		// The webhook is live only some seconds after it is made, so the
		// message is sent again every ten seconds until one is counted.
		counted := func(whose uuid.UUID, source string, send func() error) {
			t.Helper()
			deadline := time.Now().Add(2 * time.Minute)
			for {
				if err := send(); err == nil {
					t.Fatalf("the milter refuses the message for %s", source)
				}
				wait := time.Now().Add(10 * time.Second)
				for time.Now().Before(wait) {
					if blocks(t, pool, whose, source) > 0 {
						return
					}
					time.Sleep(300 * time.Millisecond)
				}
				if time.Now().After(deadline) {
					t.Fatalf("no %s counted within two minutes; %d events reached the service", source, len(h.Events()))
				}
			}
		}
		counted(org.ID, "mail_in", func() error { return mailtest.Send(t, virus("bob@"+outside, me)) })
		counted(sender.ID, "mail_out", func() error {
			return mailtest.SubmitMsg(t, them, pw.Secret, virus(them, "far@"+outside))
		})
		// Each organization has its one source, and nothing else.
		var other int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM virus_blocks
			WHERE (org_id = $1 AND source <> 'mail_in') OR (org_id = $2 AND source <> 'mail_out')`, org.ID, sender.ID).Scan(&other); err != nil {
			t.Fatal(err)
		}
		if other != 0 {
			t.Errorf("mail from outside is only mail_in and mail sent only mail_out: %d other counts", other)
		}
	})
}
