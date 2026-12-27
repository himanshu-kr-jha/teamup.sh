package mailhost_test

// MD-16: Apply is idempotent and puts back a setting changed by hand.

import (
	"slices"
	"testing"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

func declaration() mailhost.Declaration {
	d := mailhost.DefaultDeclaration()
	d.EventsURL = "http://teamup.invalid:8080/internal/mail/events"
	d.EventsSecret = "apply-test-secret"
	return d
}

func TestApplyTwiceChangesNothing(t *testing.T) {
	c := mailtest.Engine(t)
	mailtest.WithServerSettings(t, c, func() {
		if _, err := c.Apply(ctx(t), declaration()); err != nil {
			t.Fatalf("first Apply: %v", err)
		}
		again, err := c.Apply(ctx(t), declaration())
		if err != nil {
			t.Fatalf("second Apply: %v", err)
		}
		if len(again.Changed) != 0 || again.RestartNeeded {
			t.Errorf("MD-16: the second run changes nothing: %+v", again)
		}
		email, err := c.Singleton(ctx(t), "x:Email")
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := email["maxMessageSize"].(float64); int64(got) != 36<<20 {
			t.Errorf("the largest message is 36 MB: %v", email["maxMessageSize"])
		}
		auth, _ := c.Singleton(ctx(t), "x:Authentication")
		if got, _ := auth["maxAppPasswords"].(float64); got != 10 {
			t.Errorf("ten app passwords per account: %v", auth["maxAppPasswords"])
		}

		// A new key for the events changes only the webhook.
		d := declaration()
		d.EventsSecret = "another-secret"
		res, err := c.Apply(ctx(t), d)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Changed) != 1 || res.Changed[0] != "x:WebHook" {
			t.Errorf("a new events key changes the webhook alone: %+v", res.Changed)
		}
	})
}

func TestApplyPutsBackAHandChange(t *testing.T) {
	c := mailtest.Engine(t)
	mailtest.WithServerSettings(t, c, func() {
		if _, err := c.Apply(ctx(t), declaration()); err != nil {
			t.Fatal(err)
		}
		// Somebody changes the largest message and the app password limit by hand.
		if err := c.SetSingleton(ctx(t), "x:Email", map[string]any{"maxMessageSize": 1 << 20}); err != nil {
			t.Fatal(err)
		}
		if err := c.SetSingleton(ctx(t), "x:Authentication", map[string]any{"maxAppPasswords": 3}); err != nil {
			t.Fatal(err)
		}
		res, err := c.Apply(ctx(t), declaration())
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]bool{"x:Email.maxMessageSize": true, "x:Authentication.maxAppPasswords": true}
		if len(res.Changed) != len(want) {
			t.Errorf("MD-16: exactly the hand changes are put back: %+v", res.Changed)
		}
		for _, ch := range res.Changed {
			if !want[ch] {
				t.Errorf("MD-16: %s was not changed by hand", ch)
			}
		}
		email, _ := c.Singleton(ctx(t), "x:Email")
		if got, _ := email["maxMessageSize"].(float64); int64(got) != 36<<20 {
			t.Errorf("MD-16: the largest message is back at 36 MB: %v", email["maxMessageSize"])
		}
		auth, _ := c.Singleton(ctx(t), "x:Authentication")
		if got, _ := auth["maxAppPasswords"].(float64); got != 10 {
			t.Errorf("MD-16: ten app passwords again: %v", auth["maxAppPasswords"])
		}
	})
}

// Found on the first real install (27 December 2026): a Google Calendar
// invitation to test.aadyagreentech.com went to Junk because the engine's
// URL checks counted the recipient's own, newly registered domain as fresh
// (the engine looks at the registrable domain of each link), and the guest's
// address in the subject scored 3. Apply trusts the registrable domain of
// every domain of the server, and scores the address in the subject as a
// hint only.
func TestTrustedDomainIsTheRegistrableOne(t *testing.T) {
	for in, want := range map[string]string{
		"test.aadyagreentech.com": "aadyagreentech.com",
		"Cognecto.com.":           "cognecto.com",
		"mail.example.co.in":      "example.co.in",
		"example.co.in":           "example.co.in",
		"a.b.t1234abcd.test":      "t1234abcd.test",
	} {
		if got := mailhost.TrustedDomain(in); got != want {
			t.Errorf("TrustedDomain(%q) = %q, want %q", in, got, want)
		}
	}
	if got := mailhost.TrustedDomain("co.in"); got != "" {
		t.Errorf("a public suffix alone is trusted as nothing, not %q", got)
	}
}

func TestApplyTrustsOwnDomainsAndScoresTheSubjectAddressLow(t *testing.T) {
	c := mailtest.Engine(t)
	mailtest.WithServerSettings(t, c, func() {
		own := mailtest.Name()
		other := mailtest.Name()
		d := declaration()
		d.LocalDomains = []string{"mail." + own, other}
		if _, err := c.Apply(ctx(t), d); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		trusted, err := c.TrustedDomains(ctx(t))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{own, other} {
			if _, ok := trusted[want]; !ok {
				t.Errorf("the spam filter trusts %s, the registrable domain of a domain of the server", want)
			}
		}
		if _, ok := trusted["mail."+own]; ok {
			t.Error("only the registrable domain is listed: the engine looks links up by it")
		}
		score, ok, err := c.SpamScore(ctx(t), "RCPT_IN_SUBJECT")
		if err != nil || !ok {
			t.Fatalf("the engine has a score for RCPT_IN_SUBJECT: %v %v", ok, err)
		}
		if score != mailhost.DefaultSpamScores["RCPT_IN_SUBJECT"] || score > 1 {
			t.Errorf("the recipient's address in the subject scores %v, a hint only", score)
		}
		again, err := c.Apply(ctx(t), d)
		if err != nil {
			t.Fatal(err)
		}
		if len(again.Changed) != 0 {
			t.Errorf("MD-16: a second run changes nothing: %+v", again.Changed)
		}
		// A score changed by hand is put back.
		if err := c.SetSpamScore(ctx(t), "RCPT_IN_SUBJECT", 3); err != nil {
			t.Fatal(err)
		}
		res, err := c.Apply(ctx(t), d)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Changed) != 1 || res.Changed[0] != "x:SpamTag.RCPT_IN_SUBJECT" {
			t.Errorf("MD-16: the hand change alone is put back: %+v", res.Changed)
		}
		if score, _, _ := c.SpamScore(ctx(t), "RCPT_IN_SUBJECT"); score != mailhost.DefaultSpamScores["RCPT_IN_SUBJECT"] {
			t.Errorf("the score is back: %v", score)
		}
	})
}

// Found on the first real install: the engine asked DNS blocklists through
// a public resolver, which they refuse (DBL_BLOCKED_OPENRESOLVER,
// DNSWL_BLOCKED), so they did nothing. A declared resolver, the server's own
// (docs/DEPLOYMENT.md, "Installing TeamUp Mail"), is what the engine asks;
// none declared leaves the engine's own.
func TestApplyPointsTheEngineAtTheDeclaredResolver(t *testing.T) {
	c := mailtest.Engine(t)
	mailtest.WithServerSettings(t, c, func() {
		before, err := c.Singleton(ctx(t), "x:DnsResolver")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Apply(ctx(t), declaration()); err != nil {
			t.Fatal(err)
		}
		if have, _ := c.Singleton(ctx(t), "x:DnsResolver"); have["@type"] != before["@type"] {
			t.Errorf("no resolver declared leaves the engine's own: %v, was %v", have, before)
		}
		// Docker's own resolver inside the test engine's container, so the
		// engine still finds Mailpit while the test runs.
		d := declaration()
		d.DNSResolver = "127.0.0.11"
		res, err := c.Apply(ctx(t), d)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(res.Changed, "x:DnsResolver") {
			t.Errorf("the resolver is a change: %+v", res.Changed)
		}
		have, err := c.Singleton(ctx(t), "x:DnsResolver")
		if err != nil {
			t.Fatal(err)
		}
		servers, _ := have["servers"].(map[string]any)
		udp, _ := servers["0"].(map[string]any)
		tcp, _ := servers["1"].(map[string]any)
		if have["@type"] != "Custom" || len(servers) != 2 || udp["address"] != "127.0.0.11" || udp["protocol"] != "udp" || udp["port"] != float64(53) ||
			tcp["address"] != "127.0.0.11" || tcp["protocol"] != "tcp" {
			t.Errorf("the engine asks the declared resolver alone, over UDP and TCP (for DNSSEC): %v", have)
		}
		if again, err := c.Apply(ctx(t), d); err != nil || slices.Contains(again.Changed, "x:DnsResolver") {
			t.Errorf("MD-16: a second run leaves it: %+v %v", again.Changed, err)
		}
		d.DNSResolver = "127.0.0.11:53"
		if again, err := c.Apply(ctx(t), d); err != nil || slices.Contains(again.Changed, "x:DnsResolver") {
			t.Errorf("an address with port 53 is the same resolver: %+v %v", again.Changed, err)
		}
	})
}
