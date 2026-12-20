package mailhost_test

// MD-18: every fact about Stalwart the spec had not confirmed has a test
// against the real engine, named for the fact (.scratch/mail/spec.md, "Stalwart
// facts this spec relies on"). What each one found is written into the spec's
// facts table, so later stages lean on what was proved here.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// S-10: the engine account, acting for another account by naming its
// accountId, reads that account's mail and sends as it, over JMAP.
func TestFactImpersonationReadsAnotherAccountsMail(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	a, err := c.CreateAccount(ctx(t), mailhost.Account{Name: accountName(), DomainID: d.ID, Aliases: []mailhost.Alias{{Name: "amy", DomainID: d.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	subject := "for amy " + mailtest.Name()
	mailtest.Deliver(t, "amy@"+d.Name, subject)

	var found []mailhost.EmailSummary
	deadline := time.Now().Add(30 * time.Second)
	for {
		found, err = c.Emails(ctx(t), a.ID, 20)
		if err != nil {
			t.Fatalf("the engine account reads another account's mail: %v", err)
		}
		if slices.ContainsFunc(found, func(e mailhost.EmailSummary) bool { return e.Subject == subject }) || time.Now().After(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !slices.ContainsFunc(found, func(e mailhost.EmailSummary) bool { return e.Subject == subject && e.From == "bob@example.org" }) {
		t.Fatalf("the delivered message is read as amy's: %+v", found)
	}

	// And sends as her, from her own address.
	sent := "from amy " + mailtest.Name()
	to := "carol-" + strings.TrimSuffix(mailtest.Name(), ".test") + "@example.org"
	if err := c.Send(ctx(t), a.ID, "amy@"+d.Name, to, sent, "Hello from Amy."); err != nil {
		t.Fatalf("the engine account sends as another account: %v", err)
	}
	msg := mailtest.Mailpit(t).To(to, sent)
	if msg.From.Address != "amy@"+d.Name {
		t.Errorf("sent from amy's address: %+v", msg)
	}
	if err := c.Send(ctx(t), a.ID, "somebody.else@"+d.Name, to, sent, "x"); err == nil {
		t.Errorf("an address the account does not own cannot be sent from")
	}
}

// A person signs in to IMAP and SMTP with their address (an alias on the
// account), not with the account's name.
func TestFactLoginByAddress(t *testing.T) {
	c := mailtest.Engine(t)
	d := mailtest.Domain(t, c)
	name := accountName()
	a, err := c.CreateAccount(ctx(t), mailhost.Account{Name: name, DomainID: d.ID, Aliases: []mailhost.Alias{{Name: "lee", DomainID: d.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.CreateAppPassword(ctx(t), a.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := mailtest.IMAPLogin(t, "lee@"+d.Name, p.Secret); err != nil {
		t.Errorf("IMAP by the person's address: %v", err)
	}
	if err := mailtest.SubmissionLogin(t, "lee@"+d.Name, p.Secret); err != nil {
		t.Errorf("SMTP submission by the person's address: %v", err)
	}
	if err := mailtest.IMAPLogin(t, name+"@"+d.Name, p.Secret); err != nil {
		t.Errorf("IMAP by the account's own address: %v", err)
	}
	// Found on 20 December 2026 against v1.3.1: the bare account name is not
	// a sign-in name. TeamUp shows people their address to sign in with.
	if err := mailtest.IMAPLogin(t, name, p.Secret); err == nil {
		t.Errorf("the bare account name signs in; the spec says people sign in by address only")
	}
}

// hook listens where the engine's webhook can reach this test, and collects
// what it posts.
type hook struct {
	mu     sync.Mutex
	events []mailhost.Event
	url    string
}

func listenForEvents(t *testing.T, secret string) *hook {
	t.Helper()
	e := mailtest.Environment(t)
	if e.HookPort == 0 {
		t.Skipf("set %s to receive the engine's events", mailtest.EnvHookPort)
	}
	h := &hook{url: fmt.Sprintf("http://%s:%d/events", e.HookHost, e.HookPort)}
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", e.HookPort))
	if err != nil {
		t.Fatalf("listen for the engine's events on %d: %v", e.HookPort, err)
	}
	srv := &http.Server{Handler: mailhost.EventHandler(secret, func(_ context.Context, events []mailhost.Event) {
		h.mu.Lock()
		h.events = append(h.events, events...)
		h.mu.Unlock()
	}), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return h
}

// waitFor answers the first event that matches, waiting up to a minute.
func (h *hook) waitFor(t *testing.T, match func(mailhost.Event) bool) mailhost.Event {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		for _, e := range h.events {
			if match(e) {
				h.mu.Unlock()
				return e
			}
		}
		h.mu.Unlock()
		time.Sleep(300 * time.Millisecond)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	t.Fatalf("no matching event within a minute; got %d: %+v", len(h.events), h.events)
	return mailhost.Event{}
}

// S-11: a message-ingest event names the account that received the message.
// Found on 20 December 2026 against v1.3.1: it carries the account as the
// engine's internal number (accountId) and the addresses it was delivered to
// (to); TeamUp matches on the address.
func TestFactIngestEventNamesTheAccount(t *testing.T) {
	c := mailtest.Engine(t)
	const secret = "facts-ingest-secret"
	h := listenForEvents(t, secret)
	mailtest.WithServerSettings(t, c, func() {
		decl := mailhost.DefaultDeclaration()
		decl.EventsURL, decl.EventsSecret = h.url, secret
		if _, err := c.Apply(ctx(t), decl); err != nil {
			t.Fatal(err)
		}
		d := mailtest.Domain(t, c)
		if _, err := c.CreateAccount(ctx(t), mailhost.Account{Name: accountName(), DomainID: d.ID, Aliases: []mailhost.Alias{{Name: "ina", DomainID: d.ID}}}); err != nil {
			t.Fatal(err)
		}
		to := "ina@" + d.Name
		id := mailtest.Deliver(t, to, "ingest "+d.Name)
		e := h.waitFor(t, func(e mailhost.Event) bool {
			return strings.HasPrefix(e.Type, "message-ingest.") && slices.Contains(e.Fields().Recipients(), to)
		})
		f := e.Fields()
		if f.AccountID == nil {
			t.Errorf("the event names the receiving account by the engine's number: %s", e.Data)
		}
		if "<"+f.MessageID+">" != id {
			t.Errorf("and the message: %q, sent %q", f.MessageID, id)
		}
	})
}

// The relay route signs in to the smarthost with a user name and a secret
// ("Basic" authentication with username and secret), and mail goes out
// through it.
func TestFactRelayRouteAuthentication(t *testing.T) {
	c := mailtest.Engine(t)
	e := mailtest.Environment(t)
	relay := mailtest.RelayAddress(t)
	mailtest.WithServerSettings(t, c, func() {
		if err := c.SetRelay(ctx(t), &mailhost.Relay{Host: relay.Host, Port: relay.Port, Username: "relay-user", Secret: "relay-secret"}, e.Route); err != nil {
			t.Fatalf("set a relay route: %v", err)
		}
		r, err := c.RelayRoute(ctx(t))
		if err != nil {
			t.Fatal(err)
		}
		if r.Host != relay.Host || r.Port != relay.Port || r.AuthType != "Basic" || r.Username != "relay-user" {
			t.Errorf("the route as the engine reports it: %+v", r)
		}
		if route, _ := c.OutboundRoute(ctx(t)); route != mailhost.RelayRouteName {
			t.Errorf("outbound mail goes by the relay route, not %q", route)
		}
		d := mailtest.Domain(t, c)
		a, err := c.CreateAccount(ctx(t), mailhost.Account{Name: accountName(), DomainID: d.ID, Aliases: []mailhost.Alias{{Name: "rex", DomainID: d.ID}}})
		if err != nil {
			t.Fatal(err)
		}
		to := "dora-" + strings.TrimSuffix(mailtest.Name(), ".test") + "@example.org"
		if err := c.Send(ctx(t), a.ID, "rex@"+d.Name, to, "through the relay", "x"); err != nil {
			t.Fatal(err)
		}
		mailtest.Mailpit(t).To(to, "through the relay")

		if err := c.SetRelay(ctx(t), nil, e.Route); err != nil {
			t.Fatalf("remove the relay: %v", err)
		}
		if route, _ := c.OutboundRoute(ctx(t)); route != e.Route {
			t.Errorf("without a relay, mail goes by the default route again, not %q", route)
		}
	})
}
