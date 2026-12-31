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
