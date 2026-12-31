package mailhost_test

// AV-1 to AV-4: what stage 11 relies on the engine and ClamAV doing, proved
// against the pinned engine and the pinned ClamAV of the test services before
// anything depending on it is built (.scratch/mail/spec.md, section 11,
// "Facts this section relies on"; .scratch/mail/stage-11-test-contract.md).
// If any of these fails, the spec changes before anything else is built.
//
// Each test that puts a milter in front of the engine does it inside
// WithServerSettings, and, but for AV-3, with the milter's enable expression
// scoped to the test's own sender domains: other packages' tests hand the
// engine mail at the same time, and must never meet a milter pointed at a
// closed port.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

// refusedText is what clamav-milter answers for the test signature, from
// RejectMsg in scripts/clamav/clamav-milter.conf. clamd names a signature
// from a database that is not ClamAV's own with ".UNOFFICIAL" after it.
const refusedText = "5.7.1 Message refused: it carries a virus (" + virusscantest.Signature + ")."

// outsideDomain is a sender domain of the test's own, so a scoped milter
// scans only this test's mail.
func outsideDomain() string {
	return fmt.Sprintf("v%08x.outside.test", rand.Uint32())
}

// scopedMilter puts the milter at addr (host:port as the engine reaches it)
// in front of the engine for mail from the given sender domains, or for all
// mail when none is given, as production configures it (spec, "Which path
// is scanned where"). Only inside WithServerSettings, which removes it.
func scopedMilter(t *testing.T, c *mailhost.Client, addr string, senderDomains ...string) string {
	t.Helper()
	dropLeftoverMilters(t, c)
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("the milter's address %q: %v", addr, err)
	}
	port, _ := strconv.Atoi(p)
	enable := "true"
	if len(senderDomains) > 0 {
		var each []string
		for _, d := range senderDomains {
			each = append(each, "sender_domain == '"+d+"'")
		}
		enable = strings.Join(each, " || ")
	}
	id, err := c.CreateObject(ctx(t), "x:MtaMilter", map[string]any{
		"host":            host,
		"port":            port,
		"enable":          map[string]any{"match": map[string]any{}, "else": enable},
		"stages":          map[string]bool{"data": true},
		"tempFailOnError": true,
		"connectTimeout":  10000,
		"commandTimeout":  30000,
		"dataTimeout":     180000,
	})
	if err != nil {
		t.Fatalf("make the engine's milter: %v", err)
	}
	if err := c.Reload(ctx(t)); err != nil {
		t.Fatal(err)
	}
	return id
}

// dropLeftoverMilters removes, once a test holds the settings lock, any
// milter a test that died before its cleanup left on the engine: no test
// engine has a milter of its own.
func dropLeftoverMilters(t *testing.T, c *mailhost.Client) {
	t.Helper()
	ids, err := c.ObjectIDs(ctx(t), "x:MtaMilter")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) == 0 {
		return
	}
	t.Logf("removing %d milters a test left behind", len(ids))
	if err := c.Destroy(ctx(t), "x:MtaMilter", ids); err != nil {
		t.Fatal(err)
	}
}

func dropMilter(t *testing.T, c *mailhost.Client, id string) {
	t.Helper()
	if err := c.Destroy(ctx(t), "x:MtaMilter", []string{id}); err != nil {
		t.Fatal(err)
	}
	if err := c.Reload(ctx(t)); err != nil {
		t.Fatal(err)
	}
}

// virusMsg is a message carrying eicar.zip as a base64 attachment.
func virusMsg(from, to, subject string) mailtest.Msg {
	return mailtest.Msg{From: from, To: to, Subject: subject, Verdict: mailtest.Ham,
		Attach: []mailtest.Attachment{{Name: "eicar.zip", Data: virusscantest.EICARZip()}}}
}

func domainOf(address string) string {
	return address[strings.LastIndex(address, "@")+1:]
}

// expectRefused says err is the engine's answer code with text in it.
func expectRefused(t *testing.T, err error, code int, text string) {
	t.Helper()
	var te *textproto.Error
	if !errors.As(err, &te) {
		t.Fatalf("the engine answers %d %q, got %v", code, text, err)
	}
	if te.Code != code || !strings.Contains(te.Msg, text) {
		t.Errorf("the engine answers %d %q, got %d %q", code, text, te.Code, te.Msg)
	}
}

// messageWith is the account's message whose subject is subject, or nil.
func messageWith(t *testing.T, c *mailhost.Client, accountID, subject string) *mailhost.Email {
	t.Helper()
	ids, err := c.EmailIDs(ctx(t), accountID, map[string]any{}, 100)
	if err != nil {
		t.Fatal(err)
	}
	heads, err := c.EmailHeads(ctx(t), accountID, ids)
	if err != nil {
		t.Fatal(err)
	}
	for i := range heads {
		if heads[i].Subject == subject {
			return &heads[i]
		}
	}
	return nil
}

func rawOf(t *testing.T, c *mailhost.Client, accountID, blobID string) []byte {
	t.Helper()
	b, err := c.Download(ctx(t), accountID, blobID, "message.eml", "message/rfc822")
	if err != nil {
		t.Fatalf("download the message: %v", err)
	}
	defer func() { _ = b.Body.Close() }()
	raw, err := io.ReadAll(b.Body)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// headerOf is the first value of the header name in raw, or "".
func headerOf(raw []byte, name string) string {
	head, _, _ := bytes.Cut(raw, []byte("\r\n\r\n"))
	for _, line := range strings.Split(string(head), "\r\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(k, name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// deliveredWith waits for a message with subject in the account, and answers
// it read back whole.
func deliveredWith(t *testing.T, c *mailhost.Client, accountID, subject string) []byte {
	t.Helper()
	var got *mailhost.Email
	mailtest.Eventually(t, 30*time.Second, "the message "+subject+" is delivered", func() bool {
		got = messageWith(t, c, accountID, subject)
		return got != nil
	})
	return rawOf(t, c, accountID, got.BlobID)
}

// AV-1: mail from outside carrying EICAR is refused at DATA with 550 naming
// the signature, and nothing reaches the mailbox.
func TestFactMilterRefusesVirusFromOutside(t *testing.T) {
	c := mailtest.Engine(t)
	milter := virusscantest.Milter(t)
	mailtest.WithServerSettings(t, c, func() {
		d := mailtest.Domain(t, c)
		a, _ := factAccount(t, c, d, "avin")
		to, from := "avin@"+d.Name, "bob@"+outsideDomain()
		scopedMilter(t, c, milter, domainOf(from))
		virus := "virus " + mailtest.Name()
		expectRefused(t, mailtest.Send(t, virusMsg(from, to, virus)), 550, refusedText)

		// Once a clean message sent after it is in, the refused one would be.
		clean := "clean " + mailtest.Name()
		mailtest.DeliverMsg(t, mailtest.Msg{From: from, To: to, Subject: clean, Verdict: mailtest.Ham})
		deliveredWith(t, c, a.ID, clean)
		if messageWith(t, c, a.ID, virus) != nil {
			t.Errorf("the refused message is in the recipient's account")
		}
	})
}

// AV-1: a clean message passes, with clamav-milter's header.
func TestFactMilterPassesCleanMail(t *testing.T) {
	c := mailtest.Engine(t)
	milter := virusscantest.Milter(t)
	mailtest.WithServerSettings(t, c, func() {
		d := mailtest.Domain(t, c)
		a, _ := factAccount(t, c, d, "avclean")
		from := "bob@" + outsideDomain()
		scopedMilter(t, c, milter, domainOf(from))
		subject := "clean " + mailtest.Name()
		mailtest.DeliverMsg(t, mailtest.Msg{From: from, To: "avclean@" + d.Name, Subject: subject, Verdict: mailtest.Ham})
		raw := deliveredWith(t, c, a.ID, subject)
		if got := headerOf(raw, "X-Virus-Scanned"); !strings.HasPrefix(got, "clamav-milter 1.4.7") {
			t.Errorf("X-Virus-Scanned names clamav-milter 1.4.7, got %q", got)
		}
	})
}

// AV-1: what the engine's webhook says of a milter's refusal. It posts
// milter.action-reply-code naming the milter object, in the same span as the
// session's smtp.rcpt-to (which names the recipient), but without the
// milter's reply: the virus's name never reaches the webhook.
func TestFactMilterRejectEvent(t *testing.T) {
	c := mailtest.Engine(t)
	milter := virusscantest.Milter(t)
	const secret = "facts-virus-secret"
	mailtest.WithServerSettings(t, c, func() {
		h := mailtest.ListenForEvents(t, secret, nil)
		// Every event, so whatever the engine says of the refusal is seen.
		if _, err := c.CreateObject(ctx(t), "x:WebHook", map[string]any{
			"url": h.URL, "enable": true, "events": map[string]bool{}, "eventsPolicy": "exclude",
			"lossy": false, "discardAfter": 5 * 60 * 1000, "throttle": 1000,
			"httpAuth": map[string]any{"@type": "Unauthenticated"}, "allowInvalidCerts": false,
			"signatureKey": map[string]any{"@type": "Value", "secret": secret},
		}); err != nil {
			t.Fatalf("make a webhook for every event: %v", err)
		}
		d := mailtest.Domain(t, c)
		factAccount(t, c, d, "avevent")
		to, from := "avevent@"+d.Name, "bob@"+outsideDomain()
		id := scopedMilter(t, c, milter, domainOf(from))
		send := func() {
			expectRefused(t, mailtest.Send(t, virusMsg(from, to, "virus "+mailtest.Name())), 550, refusedText)
		}
		send()

		// The spans of this test's sessions, from the events naming its recipient.
		ours := func() map[string]bool {
			spans := map[string]bool{}
			for _, e := range h.Events() {
				f := fieldsOf(t, e)
				if e.Type == "smtp.rcpt-to" && f["to"] == to {
					spans[f["spanId"]] = true
				}
			}
			return spans
		}
		e := h.Await(t, 2*time.Minute, func(e mailhost.Event) bool {
			return strings.HasPrefix(e.Type, "milter.") && ours()[fieldsOf(t, e)["spanId"]]
		}, send)
		t.Logf("the engine's event for the refusal: %s %s", e.Type, e.Data)
		if e.Type != "milter.action-reply-code" {
			t.Errorf("the refusal is milter.action-reply-code, got %s", e.Type)
		}
		if f := fieldsOf(t, e); !strings.Contains(f["name"], id) {
			t.Errorf("the event names the milter %s: %s", id, e.Data)
		}
		if strings.Contains(string(e.Data), "TeamUp.Test") || strings.Contains(string(e.Data), "5.7.1") {
			t.Errorf("the event now carries the milter's reply, which the spec says it does not: %s", e.Data)
		}
	})
}

// fieldsOf is an event's top-level data as strings, numbers kept exact (a
// span id is past float64's precision).
func fieldsOf(t *testing.T, e mailhost.Event) map[string]string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(e.Data))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range m {
		switch v := v.(type) {
		case string:
			out[k] = v
		case json.Number:
			out[k] = v.String()
		}
	}
	return out
}

// AV-2: a mail app's submission over 465 carrying EICAR is refused with the
// same 550, and nothing leaves the engine.
func TestFactMilterRefusesSubmission(t *testing.T) {
	c := mailtest.Engine(t)
	pit := mailtest.Mailpit(t)
	milter := virusscantest.Milter(t)
	mailtest.WithServerSettings(t, c, func() {
		d := mailtest.Domain(t, c)
		a, _ := factAccount(t, c, d, "avapp")
		me := "avapp@" + d.Name
		pw, err := c.CreateAppPassword(ctx(t), a.ID, "virus facts")
		if err != nil {
			t.Fatal(err)
		}
		scopedMilter(t, c, milter, d.Name)
		to := outsider("far")
		virus := "virus out " + mailtest.Name()
		expectRefused(t, mailtest.SubmitMsg(t, me, pw.Secret, virusMsg(me, to, virus)), 550, refusedText)

		clean := "clean out " + mailtest.Name()
		if err := mailtest.SubmitMsg(t, me, pw.Secret, mailtest.Msg{From: me, To: to, Subject: clean}); err != nil {
			t.Fatalf("a clean submission is taken: %v", err)
		}
		pit.To(to, clean)
		if n := pit.Count(to, virus); n != 0 {
			t.Errorf("the refused message reached Mailpit (%d)", n)
		}
	})
}

// AV-2: TeamUp's own sending, EmailSubmission/set of a draft carrying EICAR,
// passes the same milter and is refused: notCreated, type forbiddenToSend,
// the description the milter's whole SMTP reply. The draft stays.
func TestFactMilterRefusesJMAPSubmission(t *testing.T) {
	c := mailtest.Engine(t)
	pit := mailtest.Mailpit(t)
	milter := virusscantest.Milter(t)
	mailtest.WithServerSettings(t, c, func() {
		d := mailtest.Domain(t, c)
		a, boxes := factAccount(t, c, d, "avjmap")
		me := "avjmap@" + d.Name
		if boxes["drafts"] == "" {
			t.Fatalf("the account has Drafts: %v", boxes)
		}
		scopedMilter(t, c, milter, d.Name)
		to := outsider("far")
		virus := "virus draft " + mailtest.Name()
		up, err := c.Upload(ctx(t), a.ID, bytes.NewReader(virusMsg(me, to, virus).Raw()), "message/rfc822")
		if err != nil {
			t.Fatal(err)
		}
		draft, err := c.ImportEmail(ctx(t), a.ID, up.BlobID, []string{boxes["drafts"]}, []string{"$draft"})
		if err != nil {
			t.Fatal(err)
		}
		id, err := c.IdentityFor(ctx(t), a.ID, me)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Submit(ctx(t), a.ID, id.ID, draft.ID, nil)
		t.Logf("EmailSubmission/set of an infected draft: %v", err)
		var me2 *mailhost.MethodError
		if !errors.As(err, &me2) {
			t.Fatalf("EmailSubmission/set refuses it, got %v", err)
		}
		if me2.Type != "forbiddenToSend" || me2.Description != "Server rejected DATA: 550 "+refusedText {
			t.Errorf("refused as forbiddenToSend, %q, got %s %q", "Server rejected DATA: 550 "+refusedText, me2.Type, me2.Description)
		}
		if messageWith(t, c, a.ID, virus) == nil {
			t.Errorf("the draft is still there")
		}

		clean := "clean draft " + mailtest.Name()
		mailtest.SubmitAs(t, c, a.ID, me, mailtest.Msg{From: me, To: to, Subject: clean}.Raw())
		pit.To(to, clean)
		if n := pit.Count(to, virus); n != 0 {
			t.Errorf("the refused message reached Mailpit (%d)", n)
		}
	})
}

// AV-3: Email/import passes no milter, even one that scans the very sender
// of the message: the message carrying EICAR is in the account, unchanged,
// with no X-Virus-Scanned. So TeamUp scans imports itself. (Run on 31
// December 2026 with the milter on for everything too: the same.)
func TestFactImportPassesNoMilter(t *testing.T) {
	c := mailtest.Engine(t)
	milter := virusscantest.Milter(t)
	mailtest.WithServerSettings(t, c, func() {
		d := mailtest.Domain(t, c)
		a, boxes := factAccount(t, c, d, "avimport")
		to := "avimport@" + d.Name
		// One sender domain for the control and the imported message alike:
		// were Email/import to pass milters, this one would scan it.
		from := "bob@" + outsideDomain()
		id := scopedMilter(t, c, milter, domainOf(from))
		defer dropMilter(t, c, id)

		// Control: the milter is live for this sender while the import runs.
		clean := "clean " + mailtest.Name()
		mailtest.DeliverMsg(t, mailtest.Msg{From: from, To: to, Subject: clean, Verdict: mailtest.Ham})
		if got := headerOf(deliveredWith(t, c, a.ID, clean), "X-Virus-Scanned"); got == "" {
			t.Fatalf("the milter is live: a delivered message has no X-Virus-Scanned")
		}

		raw := virusMsg(from, to, "imported virus "+mailtest.Name()).Raw()
		made := importOld(t, c, a.ID, raw, []string{boxes["inbox"]}, nil)
		heads, err := c.EmailHeads(ctx(t), a.ID, []string{made.ID})
		if err != nil || len(heads) != 1 {
			t.Fatalf("the imported message reads back: %v %+v", err, heads)
		}
		got := rawOf(t, c, a.ID, heads[0].BlobID)
		if !bytes.Equal(got, raw) {
			t.Errorf("the message is kept unchanged: %d bytes imported, %d read back", len(raw), len(got))
		}
		if h := headerOf(got, "X-Virus-Scanned"); h != "" {
			t.Errorf("the import passed the milter: X-Virus-Scanned %q", h)
		}
	})
}

// AV-4: with the milter unreachable the engine answers 451 4.3.5, so the
// sender's server tries again; with it back, the same mail is delivered.
func TestFactMilterUnreachableTempFails(t *testing.T) {
	c := mailtest.Engine(t)
	milter := virusscantest.Milter(t)
	host, p, err := net.SplitHostPort(milter)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(p)
	closed := net.JoinHostPort(host, strconv.Itoa(port+1))
	mailtest.WithServerSettings(t, c, func() {
		d := mailtest.Domain(t, c)
		a, _ := factAccount(t, c, d, "avdown")
		to, from := "avdown@"+d.Name, "bob@"+outsideDomain()
		id := scopedMilter(t, c, closed, domainOf(from))
		m := mailtest.Msg{From: from, To: to, Subject: "while down " + mailtest.Name(), Verdict: mailtest.Ham}
		expectRefused(t, mailtest.Send(t, m), 451, "4.3.5")

		dropMilter(t, c, id)
		scopedMilter(t, c, milter, domainOf(from))
		mailtest.DeliverMsg(t, m)
		raw := deliveredWith(t, c, a.ID, m.Subject)
		if headerOf(raw, "X-Virus-Scanned") == "" {
			t.Errorf("delivered once the milter answers, and scanned")
		}
	})
}

// AV-4: an upload no message refers to is gone once its uploadTtl passes:
// downloading it answers not found and Email/import answers blobNotFound.
// The engine's TTL is an hour (x:Jmap uploadTtl), fixed when the blob is
// uploaded; an account purge does not drop it sooner. So a refused
// attachment's bytes leave nothing behind within the hour.
func TestFactRefusedBlobIsDropped(t *testing.T) {
	c := mailtest.Engine(t)
	mailtest.WithServerSettings(t, c, func() {
		jm, err := c.Singleton(ctx(t), "x:Jmap")
		if err != nil {
			t.Fatal(err)
		}
		ttl, ok := jm["uploadTtl"].(float64)
		if !ok {
			t.Fatalf("the engine's upload TTL: %v", jm["uploadTtl"])
		}
		if ttl != 3600000 {
			t.Errorf("an upload lasts an hour (uploadTtl 3600000 ms), got %v", jm["uploadTtl"])
		}
		d := mailtest.Domain(t, c)
		a, boxes := factAccount(t, c, d, "avblob")
		raw := virusMsg(outsider("bob"), "avblob@"+d.Name, "refused "+mailtest.Name()).Raw()
		upload := func() string {
			up, err := c.Upload(ctx(t), a.ID, bytes.NewReader(raw), "message/rfc822")
			if err != nil {
				t.Fatal(err)
			}
			return up.BlobID
		}
		hour := upload()

		// A short TTL only for the next upload: it is fixed then. Put back
		// at once, and whatever happens, since every upload on the engine
		// meanwhile gets it too.
		restored := false
		restore := func() {
			if restored {
				return
			}
			restored = true
			if err := c.SetSingleton(context.Background(), "x:Jmap", map[string]any{"uploadTtl": ttl}); err != nil {
				t.Errorf("put the engine's upload TTL back: %v", err)
			}
		}
		defer restore()
		if err := c.SetSingleton(ctx(t), "x:Jmap", map[string]any{"uploadTtl": 10000}); err != nil {
			t.Fatal(err)
		}
		short := upload()
		restore()
		if err := c.PurgeAccount(ctx(t), a.ID); err != nil {
			t.Fatal(err)
		}
		exists := func(blob string) bool {
			b, err := c.Download(ctx(t), a.ID, blob, "", "")
			if errors.Is(err, mailhost.ErrNotFound) {
				return false
			}
			if err != nil {
				t.Fatal(err)
			}
			_ = b.Body.Close()
			return true
		}
		start := time.Now()
		mailtest.Eventually(t, 90*time.Second, "the unreferenced upload is dropped", func() bool { return !exists(short) })
		t.Logf("an upload with a 10 s TTL was gone after %s", time.Since(start).Round(time.Second))
		_, err = c.ImportEmailAt(ctx(t), a.ID, short, []string{boxes["inbox"]}, nil, oldDate)
		var me *mailhost.MethodError
		if !errors.As(err, &me) || me.Type != "blobNotFound" {
			t.Errorf("Email/import of it answers blobNotFound, got %v", err)
		}
		if !exists(hour) {
			t.Errorf("an upload with the usual hour is still there after the purge")
		}
	})
}

// AV-4: clamd from the pinned image, started with only the test database,
// answers PONG; VERSION names the engine alone, since no official database
// is loaded (with one it adds the database's version and date); and it finds
// EICAR in a plain file, a .zip and a message's base64 attachment.
func TestFactTestDatabase(t *testing.T) {
	c := virusscantest.Clamd(t)
	cx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := c.Ping(cx); err != nil {
		t.Fatalf("clamd answers PONG: %v", err)
	}
	v, err := c.Version(cx)
	if err != nil {
		t.Fatalf("VERSION: %v", err)
	}
	t.Logf("clamd's VERSION: %+v", v)
	if v.Engine != "1.4.7" || v.Database != "" || !v.Published.IsZero() {
		t.Errorf("the engine 1.4.7 and no database version or date, got %+v", v)
	}
	msg := virusMsg("bob@outside.test", "x@inside.test", "virus").Raw()
	for name, data := range map[string][]byte{"eicar.txt": virusscantest.EICAR(), "eicar.zip": virusscantest.EICARZip(), "message": msg} {
		got, err := c.Scan(cx, bytes.NewReader(data), int64(len(data)))
		if err != nil || got.Signature != virusscantest.Signature {
			t.Errorf("%s is found as %s: %+v %v", name, virusscantest.Signature, got, err)
		}
	}
}
