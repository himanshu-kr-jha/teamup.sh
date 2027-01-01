package scripts

// The monitoring kit in a deploy (docs/MONITORING.md): its compose profile is
// on only when the server's .env names an OpenObserve, and a server without
// that runs exactly the compose command it ran before.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func composeCalls(t *testing.T, r serverRun) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.state, "compose.log"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func upCalls(calls []string) []string {
	var out []string
	for _, c := range calls {
		if strings.HasPrefix(c, "compose up -d") {
			out = append(out, c)
		}
	}
	return out
}

func TestADeployWithoutMonitorSettingsStartsNoCollector(t *testing.T) {
	t.Parallel()
	code, r := runRemote(t, serverOpts{feed: newFakeFeed(t)})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	calls := composeCalls(t, r)
	up := upCalls(calls)
	if len(up) != 1 || up[0] != "compose up -d [profiles=]" {
		t.Errorf("want one plain up, got %q", up)
	}
	for _, c := range calls {
		if strings.Contains(c, "monitor") && !strings.HasPrefix(c, "compose ps -aq") {
			t.Errorf("a deploy without monitoring touched it: %q", c)
		}
	}
}

func TestADeployWithMonitorSettingsAddsTheProfile(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ env, want string }{
		{"TEAMUP_MONITOR_URL=https://monitor.example.com\n", "compose up -d [profiles=monitoring]"},
		{"COMPOSE_PROFILES=recording\nTEAMUP_MONITOR_URL=https://monitor.example.com\n", "compose up -d [profiles=recording,monitoring]"},
	} {
		code, r := runRemote(t, serverOpts{feed: newFakeFeed(t), envExtra: tc.env})
		if code != 0 {
			t.Fatalf("exit %d", code)
		}
		if up := upCalls(composeCalls(t, r)); len(up) != 1 || up[0] != tc.want {
			t.Errorf("with %q: want %q, got %q", tc.env, tc.want, up)
		}
	}
}

func TestAnEmptyMonitorURLIsOff(t *testing.T) {
	t.Parallel()
	code, r := runRemote(t, serverOpts{feed: newFakeFeed(t), envExtra: "TEAMUP_MONITOR_URL=\n"})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if up := upCalls(composeCalls(t, r)); len(up) != 1 || up[0] != "compose up -d [profiles=]" {
		t.Errorf("an empty TEAMUP_MONITOR_URL should leave monitoring off, got %q", up)
	}
}

func TestTurningMonitoringOffRemovesTheCollector(t *testing.T) {
	t.Parallel()
	code, r := runRemote(t, serverOpts{feed: newFakeFeed(t), monitorRunning: true})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	found := false
	for _, c := range composeCalls(t, r) {
		if c == "compose rm -sf monitor monitor-docker-proxy [profiles=monitoring]" {
			found = true
		}
	}
	if !found {
		t.Errorf("the collector left from before was not removed: %q", composeCalls(t, r))
	}
}
