package mailhost_test

// The second test on the real server (27 December 2026): with the trusted
// domain listed, a new invitation still scored SEM_URIBL_FRESH15, because
// the engine reads its lookup lists only when they are reloaded on their
// own (ReloadSettings leaves them), and once blocklists answered, Google's
// own sending address scored RBL_SENDERSCORE_REPUT_* +3.5 to +4.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// comName is a made-up domain under .com, nobody's.
func comName() string {
	return "teamup-" + strings.TrimSuffix(mailtest.Name(), ".test") + ".com"
}

// linkTo is a message from outside with one link, to https://www.<domain>/.
func linkTo(domain string) mailhost.SpamCheck {
	msg := "From: Priya <priya@outside.test>\r\nTo: asha@" + domain + "\r\nSubject: A link\r\n" +
		"Message-ID: <" + strings.TrimSuffix(mailtest.Name(), ".test") + "@outside.test>\r\nDate: Sun, 27 Dec 2026 10:00:00 +0000\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" +
		"<html><body><p>Join <a href=\"https://www." + domain + "/meet/x\">here</a>.</p></body></html>\r\n"
	return mailhost.SpamCheck{Message: []byte(msg), RemoteIP: "192.0.2.25", EHLO: "mail.outside.test", MailFrom: "priya@outside.test",
		To: []string{"asha@" + domain}}
}

// redirects says whether the engine treats links to domain as a link
// shortener's: what it does for a domain in its url-redirectors list, and
// never for a domain it trusts, whose links it skips altogether. No DNS
// answer decides it, so it shows what the engine's lists hold right now.
func redirects(t *testing.T, c *mailhost.Client, domain string) bool {
	t.Helper()
	cctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_, tags, err := c.ClassifySpam(cctx, linkTo(domain))
	if err != nil {
		t.Fatalf("classify a message linking to %s: %v", domain, err)
	}
	_, ok := tags["REDIRECTOR_URL"]
	return ok
}

func TestTrustedDomainsTakeEffectWithoutARestart(t *testing.T) {
	c := mailtest.Engine(t)
	mailtest.WithServerSettings(t, c, func() {
		// Names under a real top-level domain: the engine skips the links of
		// a domain it cannot place in the public suffix list, such as .test.
		old, fresh := comName(), comName()
		for _, d := range []string{old, fresh} {
			id, err := c.AddLookupKey(ctx(t), "url-redirectors", d)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = c.Destroy(context.Background(), "x:MemoryLookupKey", []string{id}) }()
		}
		if err := c.ReloadLookups(ctx(t)); err != nil {
			t.Fatal(err)
		}
		if !redirects(t, c, old) || !redirects(t, c, fresh) {
			t.Fatal("a domain in url-redirectors is a redirector's, so the check below means something")
		}
		// What the first version of Apply left: the domain listed as trusted
		// but the engine never told, so it still checks its links.
		if _, err := c.AddLookupKey(ctx(t), "trusted-domains", old); err != nil {
			t.Fatal(err)
		}
		if !redirects(t, c, old) {
			// Only a note: another package's test may reload the lists meanwhile.
			t.Log("the engine read the list without being told to")
		}

		// A server starting again: a new client, and the domain already listed.
		restarted := mailtest.Engine(t)
		d := declaration()
		d.LocalDomains = []string{"mail." + old}
		if _, err := restarted.Apply(ctx(t), d); err != nil {
			t.Fatal(err)
		}
		if redirects(t, c, old) {
			t.Error("after Apply, links to the server's own registrable domain are skipped, with no restart")
		}
		// And a domain added while running.
		d.LocalDomains = append(d.LocalDomains, fresh)
		res, err := restarted.Apply(ctx(t), d)
		if err != nil {
			t.Fatal(err)
		}
		if res.RestartNeeded {
			t.Errorf("trusting a domain needs no restart: %+v", res)
		}
		if redirects(t, c, fresh) {
			t.Error("a domain added later is trusted at once")
		}
	})
}

// SenderScore answers a reputation from 0 to 100, which the engine turns
// into up to 4 points for a low one, and Google's own sending addresses
// answer low: a DMARC-aligned message from gmail.com was pushed to the edge
// of Junk by it alone. Apply switches that list off; the blocklists stay.
func TestApplySwitchesSenderScoreReputationOff(t *testing.T) {
	c := mailtest.Engine(t)
	mailtest.WithServerSettings(t, c, func() {
		for _, name := range mailhost.DefaultSpamListsOff {
			if _, err := c.SetSpamList(ctx(t), name, true); err != nil {
				t.Fatal(err)
			}
		}
		res, err := c.Apply(ctx(t), declaration())
		if err != nil {
			t.Fatal(err)
		}
		if len(mailhost.DefaultSpamListsOff) == 0 || mailhost.DefaultSpamListsOff[0] != "STWT_RBL_SENDERSCORE_REPUT_IP" {
			t.Fatalf("SenderScore's reputation list is declared off: %v", mailhost.DefaultSpamListsOff)
		}
		for _, name := range mailhost.DefaultSpamListsOff {
			on, found, err := c.SpamList(ctx(t), name)
			if err != nil || !found {
				t.Fatalf("the engine has the list %s: %v %v", name, found, err)
			}
			if on {
				t.Errorf("%s is off after Apply", name)
			}
			want := "x:SpamDnsblServer." + name
			if !strings.Contains(strings.Join(res.Changed, " "), want) {
				t.Errorf("switching it off is a change: %+v", res.Changed)
			}
		}
		for _, name := range []string{"STWT_RBL_SPAMHAUS_IP", "STWT_DBL_SPAMHAUS_DOMAIN"} {
			if on, found, err := c.SpamList(ctx(t), name); err != nil || !found || !on {
				t.Errorf("the blocklist %s stays on: %v %v %v", name, on, found, err)
			}
		}
		again, err := c.Apply(ctx(t), declaration())
		if err != nil || len(again.Changed) != 0 {
			t.Errorf("MD-16: a second run changes nothing: %+v %v", again.Changed, err)
		}
	})
}
