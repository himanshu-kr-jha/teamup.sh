package mailhost_test

// AV-6: Apply puts clamav-milter in front of the engine when
// TEAMUP_CLAMAV_MILTER is set, and takes it away when it is empty
// (.scratch/mail/spec.md, section 11, "Which path is scanned where";
// .scratch/mail/stage-11-test-contract.md).
//
// The milter Apply writes scans everything (enable true), so for the moment
// it is there it also scans other packages' mail; it is the real milter, which
// passes clean mail, and the test removes it at once.

import (
	"net"
	"slices"
	"strconv"
	"testing"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/testsupport/mailtest"
	"github.com/teamup/teamup/internal/testsupport/virusscantest"
)

// milters is every x:MtaMilter the engine has, read back whole.
func milters(t *testing.T, c *mailhost.Client) []map[string]any {
	t.Helper()
	ids, err := c.ObjectIDs(ctx(t), "x:MtaMilter")
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, id := range ids {
		m, err := c.Object(ctx(t), "x:MtaMilter", id)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// webhookEvents is the events the webhook posting to url listens for.
func webhookEvents(t *testing.T, c *mailhost.Client, url string) map[string]bool {
	t.Helper()
	ids, err := c.ObjectIDs(ctx(t), "x:WebHook")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		h, err := c.Object(ctx(t), "x:WebHook", id)
		if err != nil {
			t.Fatal(err)
		}
		if h["url"] != url {
			continue
		}
		out := map[string]bool{}
		if events, ok := h["events"].(map[string]any); ok {
			for e, on := range events {
				if on == true {
					out[e] = true
				}
			}
		}
		return out
	}
	return nil
}

func TestApplyWritesMilter(t *testing.T) {
	c := mailtest.Engine(t)
	addr := virusscantest.Milter(t)
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(p)
	mailtest.WithServerSettings(t, c, func() {
		d := declaration()
		d.Milter = addr
		res, err := c.Apply(ctx(t), d)
		// Taken away before anything is checked, so other packages' mail
		// meets it for as short a time as can be.
		after := milters(t, c)
		listening := webhookEvents(t, c, d.EventsURL)
		off := declaration()
		if _, rerr := c.Apply(ctx(t), off); rerr != nil {
			t.Fatalf("take the milter away again: %v", rerr)
		}
		if err != nil {
			t.Fatalf("Apply with the milter: %v", err)
		}
		if !slices.Contains(res.Changed, "x:MtaMilter") {
			t.Errorf("the milter is reported as changed: %v", res.Changed)
		}
		if len(after) != 1 {
			t.Fatalf("one milter, got %d: %v", len(after), after)
		}
		m := after[0]
		want := map[string]any{
			"host":            host,
			"port":            float64(port),
			"enable":          map[string]any{"match": map[string]any{}, "else": "true"},
			"stages":          map[string]any{"data": true},
			"tempFailOnError": true,
			"connectTimeout":  float64(10000),
			"commandTimeout":  float64(30000),
			"dataTimeout":     float64(180000),
		}
		for k, v := range want {
			if !mailhost.Same(m[k], v) {
				t.Errorf("the milter's %s is %v, want %v", k, m[k], v)
			}
		}

		// With the milter, the engine also tells TeamUp of each refusal and
		// of the addresses of every session, which is how a refusal is
		// counted for its organization (spec, "Data model", stage 11d).
		for _, e := range mailhost.MilterEvents {
			if !listening[e] {
				t.Errorf("with the milter, the webhook listens for %s: %v", e, listening)
			}
		}
		if without := webhookEvents(t, c, d.EventsURL); len(without) == 0 {
			t.Errorf("the webhook is still there without the milter")
		} else {
			for _, e := range mailhost.MilterEvents {
				if without[e] {
					t.Errorf("without the milter, the webhook does not listen for %s", e)
				}
			}
		}

		// Applying the same twice changes nothing the second time.
		if _, err := c.Apply(ctx(t), d); err != nil {
			t.Fatal(err)
		}
		again, err := c.Apply(ctx(t), d)
		if _, rerr := c.Apply(ctx(t), off); rerr != nil {
			t.Fatalf("take the milter away again: %v", rerr)
		}
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(again.Changed, "x:MtaMilter") {
			t.Errorf("a second Apply leaves the milter as it is: %v", again.Changed)
		}
	})
}

func TestApplyRemovesMilter(t *testing.T) {
	c := mailtest.Engine(t)
	addr := virusscantest.Milter(t)
	mailtest.WithServerSettings(t, c, func() {
		// A milter as an earlier Apply left it, and one changed by hand.
		host, p, _ := net.SplitHostPort(addr)
		port, _ := strconv.Atoi(p)
		for range 2 {
			if _, err := c.CreateObject(ctx(t), "x:MtaMilter", map[string]any{
				"host": host, "port": port, "stages": map[string]bool{"data": true},
				// Scoped to a domain nobody sends from, so no other test's
				// mail meets it.
				"enable": map[string]any{"match": map[string]any{}, "else": "sender_domain == 'nobody.invalid'"},
			}); err != nil {
				t.Fatal(err)
			}
		}
		res, err := c.Apply(ctx(t), declaration())
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(res.Changed, "x:MtaMilter") {
			t.Errorf("removing the milters is reported as a change: %v", res.Changed)
		}
		if left := milters(t, c); len(left) != 0 {
			t.Errorf("with TEAMUP_CLAMAV_MILTER empty, no milter is left: %v", left)
		}
		again, err := c.Apply(ctx(t), declaration())
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(again.Changed, "x:MtaMilter") {
			t.Errorf("with no milter, Apply changes nothing: %v", again.Changed)
		}
	})
}
