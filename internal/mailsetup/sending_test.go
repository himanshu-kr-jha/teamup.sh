package mailsetup

// MD-11 to MD-13: the port-25 test, the relay, and the noreply@ switch.

import (
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/testsupport/mailtest"
)

// MD-11.
func TestPort25Open(t *testing.T) {
	w := newWorld(t, false)
	w.svc.cfg.Port25Probe = greeter(t)
	got := w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/port25-test", nil)
	if got["state"] != "open" || got["checkedAt"] == nil {
		t.Errorf("MD-11: a listener that greets with 220 is open: %v", got)
	}
	s := w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/settings", nil)
	if p := s["port25"].(map[string]any); p["state"] != "open" {
		t.Errorf("the settings remember it: %v", p)
	}
}

// MD-11.
func TestPort25Blocked(t *testing.T) {
	w := newWorld(t, false)

	// A closed port.
	w.svc.cfg.Port25Probe = closedPort(t)
	start := time.Now()
	got := w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/port25-test", nil)
	if got["state"] != "blocked" {
		t.Errorf("MD-11: a closed port is blocked: %v", got)
	}

	// A port that takes the connection and never greets, as a filtered one can.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	w.svc.cfg.Port25Probe = ln.Addr().String()
	got = w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/port25-test", nil)
	if got["state"] != "blocked" {
		t.Errorf("MD-11: no greeting is blocked: %v", got)
	}
	if took := time.Since(start); took > 12*time.Second {
		t.Errorf("MD-11: within 10 seconds, took %s", took)
	}
	s := w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/settings", nil)
	if p := s["port25"].(map[string]any); p["state"] != "blocked" {
		t.Errorf("the settings remember it: %v", p)
	}
}

// MD-12.
func TestRelaySecretIsNeverReturned(t *testing.T) {
	w := newWorld(t, true)
	relay := mailtest.RelayAddress(t)
	const secret = "relay-secret-do-not-show"
	mailtest.WithServerSettings(t, w.engine, func() {
		got := w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/relay", map[string]any{
			"kind": "other", "host": relay.Host, "port": relay.Port, "username": "relay-user", "secret": secret,
		})
		r := got["relay"].(map[string]any)
		if r["kind"] != "other" || r["host"] != relay.Host || r["username"] != "relay-user" || r["hasSecret"] != true {
			t.Errorf("MD-12: the relay as saved: %v", r)
		}
		for _, path := range []string{"/settings", "/domains"} {
			code, out := w.call(w.as(w.mia), http.MethodGet, path, nil)
			if code != http.StatusOK {
				t.Fatalf("%s: %d", path, code)
			}
			if strings.Contains(stringOf(out), secret) {
				t.Errorf("MD-12: %s never returns the secret", path)
			}
		}
		var sealed []byte
		if err := w.pool.QueryRow(w.ctx(), `SELECT relay_secret FROM org_mail_settings WHERE org_id = $1`, w.org.ID).Scan(&sealed); err != nil {
			t.Fatal(err)
		}
		if len(sealed) == 0 || strings.Contains(string(sealed), secret) {
			t.Errorf("MD-12: the secret is stored encrypted")
		}
		var opened string
		if err := w.svc.box.Open(sealed, &opened); err != nil || opened != secret {
			t.Errorf("and opens to what was typed: %q %v", opened, err)
		}

		route, err := w.engine.RelayRoute(w.ctx())
		if err != nil {
			t.Fatalf("MD-12: the relay route is in the engine: %v", err)
		}
		if route.Host != relay.Host || route.Port != relay.Port || route.AuthType != "Basic" || route.Username != "relay-user" {
			t.Errorf("MD-12: the engine's route: %+v", route)
		}

		// Saving again without a secret keeps the stored one.
		got = w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/relay", map[string]any{
			"kind": "other", "host": relay.Host, "port": relay.Port, "username": "relay-user",
		})
		if got["relay"].(map[string]any)["hasSecret"] != true {
			t.Errorf("a secret left out is kept: %v", got["relay"])
		}

		// None takes it away, here and in the engine.
		got = w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/relay", map[string]any{"kind": "none"})
		if r := got["relay"].(map[string]any); r["kind"] != "none" || r["hasSecret"] != false {
			t.Errorf("none removes the relay: %v", r)
		}
		if _, err := w.engine.RelayRoute(w.ctx()); err == nil {
			t.Errorf("and the engine's route")
		}
	})
}

func stringOf(v any) string {
	var b strings.Builder
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, y := range x {
				b.WriteString(k + " ")
				walk(y)
			}
		case []any:
			for _, y := range x {
				walk(y)
			}
		case string:
			b.WriteString(x + " ")
		}
	}
	walk(v)
	return b.String()
}

// MD-12.
func TestRelayTestMessageReachesTheRelay(t *testing.T) {
	w := newWorld(t, true)
	relay := mailtest.RelayAddress(t)
	box := mailtest.Mailpit(t)
	mailtest.WithServerSettings(t, w.engine, func() {
		id, name := w.addDomain()
		w.prove(id, name)
		w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/relay", map[string]any{
			"kind": "other", "host": relay.Host, "port": relay.Port, "username": "relay-user", "secret": "relay-secret",
		})
		got := w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/relay/test", nil)
		if got["sent"] != true || got["to"] != w.miaMail {
			t.Errorf("the test goes to the administrator's own address: %v", got)
		}
		msg := box.To(w.miaMail, "TeamUp can send mail through your relay")
		if msg.From.Address != "noreply@"+name {
			t.Errorf("MD-12: the relay test comes from noreply@%s: %+v", name, msg)
		}
	})
}

// MD-13.
func TestNoreplyNeedsGreenChecks(t *testing.T) {
	w := newWorld(t, true)
	id, name := w.addDomain()
	w.prove(id, name)

	needs := func() []string {
		s := w.must(http.StatusOK, w.as(w.mia), http.MethodGet, "/settings", nil)
		var out []string
		for _, n := range s["noreplyNeeds"].([]any) {
			out = append(out, n.(string))
		}
		return out
	}
	code, out := w.call(w.as(w.mia), http.MethodPut, "/noreply", map[string]any{"on": true})
	msg, _ := out["error"].(string)
	if code != http.StatusBadRequest || !strings.HasPrefix(msg, "Needs: ") {
		t.Fatalf("MD-13: refused while the checks are red: %d %v", code, out)
	}
	for _, want := range []string{"SPF", "DKIM", "sending"} {
		if !strings.Contains(msg, want) {
			t.Errorf("MD-13: the refusal names %s: %q", want, msg)
		}
	}
	if got := strings.Join(needs(), ", "); !strings.Contains(got, "SPF") || !strings.Contains(got, "DKIM") {
		t.Errorf("the settings list what is missing: %q", got)
	}

	// Every record green, but port 25 blocked and no relay: still refused.
	w.publishAll(id, name)
	w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/port25-test", nil)
	code, out = w.call(w.as(w.mia), http.MethodPut, "/noreply", map[string]any{"on": true})
	msg, _ = out["error"].(string)
	if code != http.StatusBadRequest || !strings.Contains(msg, "sending") || strings.Contains(msg, "SPF") || strings.Contains(msg, "DKIM") {
		t.Errorf("MD-13: only sending is missing now: %d %v", code, out)
	}

	// Port 25 open: it switches on, and makes the noreply@ account.
	w.svc.cfg.Port25Probe = greeter(t)
	w.must(http.StatusOK, w.as(w.mia), http.MethodPost, "/port25-test", nil)
	got := w.must(http.StatusOK, w.as(w.mia), http.MethodPut, "/noreply", map[string]any{"on": true})
	if got["noreplyOn"] != true || got["noreplyAddress"] != "noreply@"+name || len(got["noreplyNeeds"].([]any)) != 0 {
		t.Errorf("MD-13: on, from noreply@%s: %v", name, got)
	}
	sender, ok := w.svc.Noreply(w.ctx(), w.org.ID)
	if !ok || sender.Username != "noreply@"+name || !strings.HasPrefix(sender.Password, "app_") {
		t.Errorf("TeamUp's own messages now go through the engine as noreply@: %+v %v", sender, ok)
	}
}
