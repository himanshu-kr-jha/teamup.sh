package scripts

// What scripts/deploy.sh tells a feed, and when (.scratch/feeds/design.md,
// sections 7.2 and 8.3): the part that runs on the server is cut out of the
// script and run here with a fake sudo, and the laptop's part runs with a fake
// ssh, in a temporary git repository. The feed is an httptest server.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// remoteScript is the text deploy.sh sends to the server, between its
// <<'REMOTE_SCRIPT' line and the closing REMOTE_SCRIPT.
func remoteScript(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("deploy.sh")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	var out []string
	in := false
	for _, l := range lines {
		switch {
		case !in && strings.Contains(l, "<<'REMOTE_SCRIPT'"):
			in = true
		case in && l == "REMOTE_SCRIPT":
			return strings.Join(out, "\n") + "\n"
		case in:
			out = append(out, l)
		}
	}
	t.Fatal("deploy.sh has no REMOTE_SCRIPT heredoc")
	return ""
}

func need(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
}

func realTool(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not installed", name)
	}
	return p
}

func writeExec(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// ---- the server side -------------------------------------------------------

// A fake sudo that answers deploy.sh's docker commands from FAKE_* variables
// and does nothing for anything else (rsync, sed -i, rm, certbot).
const fakeSudo = `#!/bin/bash
# sudo env NAME=value ... docker: the settings are kept, as sudo env does.
if [ "$1" = env ]; then
  shift
  while [ "${1#*=}" != "$1" ]; do export "$1"; shift; done
fi
[ "$1" = docker ] || exit 0
shift
state="$FAKE_STATE"
case "$1" in
  pull) [ "${FAKE_PULL:-ok}" = ok ]; exit $? ;;
  compose)
    shift
    echo "compose $* [profiles=${COMPOSE_PROFILES:-}]" >> "$state/compose.log"
    if [ "$1" = ps ] && [ "$2" = -aq ]; then
      [ -n "$FAKE_MONITOR_RUNNING" ] && echo 0123abcd
      exit 0
    fi
    case "$1" in
      exec)
        if [ "$3" = postgres ]; then
          n=$(cat "$state/in_calls" 2>/dev/null || echo 0)
          echo $((n + 1)) > "$state/in_calls"
          set -- $FAKE_CALLS
          idx=$((n + 1)); [ "$idx" -le "$#" ] || idx=$#
          eval "echo \${$idx}"
        fi
        exit 0 ;;
      ps)
        if [ "$2" = teamup ]; then
          if [ "${FAKE_HEALTHY:-yes}" = yes ]; then echo "Up 2 minutes (healthy)"; else echo "Up 2 minutes (health: starting)"; fi
        else
          printf 'teamup\tteamup:x\tUp\n'
        fi
        exit 0 ;;
    esac
    exit 0 ;;
esac
exit 0
`

// A fake curl for the server side's own site check: it answers with
// FAKE_SITE_CODE (default 200) and logs the address it was asked for.
const fakeServerCurl = `#!/bin/bash
case " $* " in *" -K "*) exec "$REAL_CURL" "$@" ;; esac
printf '%s\n' "$*" >> "$FAKE_STATE/curl.log"
case " $* " in
  *"%{http_code}"*) printf '%s' "${FAKE_SITE_CODE:-200}" ;;
esac
exit 0
`

// A date that moves FAKE_TICK seconds on every "date +%s", so the wait for
// calls reaches its deadline without really waiting; everything else is real.
const fakeDate = `#!/bin/bash
if [ -n "$FAKE_TICK" ] && [ "$1" = +%s ]; then
  cur=$(cat "$FAKE_STATE/clock" 2>/dev/null || $REAL_DATE +%s)
  cur=$((cur + FAKE_TICK))
  echo "$cur" > "$FAKE_STATE/clock"
  echo "$cur"
else
  exec "$REAL_DATE" "$@"
fi
`

type serverRun struct {
	feed  *fakeFeed
	tmpd  string
	home  string
	state string
}

type serverOpts struct {
	feed           *fakeFeed
	noNotify       bool // nothing set up on the server
	calls          string
	healthy        string
	tick           string
	wait           string
	rollback       string
	previous       string
	missingDir     bool
	feedURL        string
	booked         bool   // run by the server's timer: no laptop to check the site
	siteCode       string // what the site answers to the server's own check
	domain         string // TEAMUP_DOMAIN in the server's .env
	symlink        bool   // the report command is a symlink to the real one
	badDir         bool   // the report command's directory is a symlink
	envExtra       string // more lines for the server's .env
	monitorRunning bool   // a collector is left running from before
}

// runRemote runs the server side of a deploy and returns its exit code.
func runRemote(t *testing.T, o serverOpts) (int, serverRun) {
	t.Helper()
	need(t, "bash", "seq", "hostname")
	root, _ := filepath.Abs(".")
	work := t.TempDir()
	bin := filepath.Join(work, "bin")
	state := filepath.Join(work, "state")
	tmpd := filepath.Join(work, "tmp")
	home := filepath.Join(work, "home")
	dir := filepath.Join(work, "teamup")
	src := filepath.Join(work, "src")
	for _, d := range []string{bin, state, tmpd, home, dir, src} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExec(t, filepath.Join(bin, "sudo"), fakeSudo)
	writeExec(t, filepath.Join(bin, "sleep"), "#!/bin/sh\nexit 0\n")
	writeExec(t, filepath.Join(bin, "date"), fakeDate)
	writeExec(t, filepath.Join(bin, "curl"), fakeServerCurl)
	envText := "TEAMUP_IMAGE=teamup:old\n" + o.envExtra
	if o.domain != "" {
		envText += "TEAMUP_DOMAIN=" + o.domain + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(envText), 0o600); err != nil {
		t.Fatal(err)
	}
	notifyDir := filepath.Join(home, ".teamup-deploy-notify.d")
	notifyBin := filepath.Join(notifyDir, "teamup-notify")
	script := filepath.Join(work, "deploy-remote.sh")
	if err := os.WriteFile(script, []byte(remoteScript(t)), 0o755); err != nil {
		t.Fatal(err)
	}
	if !o.noNotify {
		nb, _ := os.ReadFile(filepath.Join(root, "teamup-notify"))
		switch {
		case o.badDir:
			real := filepath.Join(work, "elsewhere")
			if err := os.MkdirAll(real, 0o700); err != nil {
				t.Fatal(err)
			}
			writeExec(t, filepath.Join(real, "teamup-notify"), string(nb))
			if err := os.Symlink(real, notifyDir); err != nil {
				t.Fatal(err)
			}
		case o.symlink:
			if err := os.MkdirAll(notifyDir, 0o700); err != nil {
				t.Fatal(err)
			}
			writeExec(t, filepath.Join(work, "planted"), string(nb))
			if err := os.Symlink(filepath.Join(work, "planted"), notifyBin); err != nil {
				t.Fatal(err)
			}
		default:
			if err := os.MkdirAll(notifyDir, 0o700); err != nil {
				t.Fatal(err)
			}
			writeExec(t, notifyBin, string(nb))
			if err := os.Chmod(notifyBin, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		url := o.feedURL
		if url == "" {
			url = o.feed.URL + "/api/hooks/tok_deploy"
		}
		cfg := "TEAMUP_NOTIFY_URL=" + url + "\nTEAMUP_NOTIFY_PROJECT=teamup\nTEAMUP_NOTIFY_ENVIRONMENT=production\n"
		if err := os.WriteFile(filepath.Join(home, ".teamup-deploy-notify.env"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if o.calls == "" {
		o.calls = "0"
	}
	if o.wait == "" {
		o.wait = "30"
	}
	if o.rollback == "" {
		o.rollback = "0"
	}
	if o.previous == "" {
		o.previous = "1.4.1"
	}
	deployDir := dir
	if o.missingDir {
		deployDir = filepath.Join(work, "does-not-exist")
	}
	booked := "0"
	if o.booked {
		booked = "1"
	}
	args := []string{script, "abc1234", deployDir, "0", "", "", src, "0123456789abcdef0123456789abcdef01234567",
		"ghcr.io/example/teamup", o.wait, "0", o.rollback, o.previous, "Add the thing", booked}
	cmd := exec.Command("bash", args...)
	cmd.Env = []string{
		"PATH=" + bin + ":" + os.Getenv("PATH"),
		"HOME=" + home,
		"FAKE_STATE=" + state,
		"FAKE_CALLS=" + o.calls,
		"FAKE_HEALTHY=" + o.healthy,
		"FAKE_TICK=" + o.tick,
		"REAL_DATE=" + realTool(t, "date"),
		"TEAMUP_DEPLOY_TMPDIR=" + tmpd,
		"TEAMUP_DEPLOY_NOTIFY_BIN=" + notifyBin,
		"FAKE_SITE_CODE=" + o.siteCode,
		"FAKE_MONITOR_RUNNING=" + map[bool]string{true: "1"}[o.monitorRunning],
		"REAL_CURL=" + realTool(t, "curl"),
		"TMPDIR=" + work,
	}
	cmd.Dir = work
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run: %v", err)
	}
	t.Logf("remote script (exit %d):\n%s", code, out)
	return code, serverRun{feed: o.feed, tmpd: tmpd, home: home, state: state}
}

func doneMarker(t *testing.T, r serverRun) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.tmpd, "teamup-deploy.done"))
	if err != nil {
		t.Fatalf("no finished marker: %v", err)
	}
	return strings.TrimSpace(string(b))
}

func inCallsChecks(t *testing.T, r serverRun) int {
	b, _ := os.ReadFile(filepath.Join(r.state, "in_calls"))
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func TestRemoteReportsDeployDone(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, r := runRemote(t, serverOpts{feed: feed})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if got := doneMarker(t, r); got != "0" {
		t.Errorf("finished marker %q", got)
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("one report expected, got %d", len(hits))
	}
	if hits[0].Path != "/api/hooks/tok_deploy" {
		t.Errorf("path %q", hits[0].Path)
	}
	m := hits[0].JSON(t)
	for k, want := range map[string]any{
		"event": "deploy.done", "project": "teamup", "environment": "production", "version": "abc1234",
		"previous": "1.4.1", "commit": "0123456789abcdef0123456789abcdef01234567", "text": "Add the thing",
	} {
		if m[k] != want {
			t.Errorf("%s = %v, want %v", k, m[k], want)
		}
	}
	if host, _ := os.Hostname(); m["server"] == "" || m["server"] == nil {
		t.Errorf("server should be the hostname (%s): %v", host, m["server"])
	}
	if d, ok := m["durationSeconds"].(float64); !ok || d < 0 {
		t.Errorf("durationSeconds: %v", m["durationSeconds"])
	}
	id, _ := m["deliveryId"].(string)
	if !strings.HasPrefix(id, "teamup-deploy-abc1234-deploy.done-") {
		t.Errorf("delivery id %q", id)
	}
}

func TestRemoteReportsRollbackDone(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, _ := runRemote(t, serverOpts{feed: feed, rollback: "1", previous: "2.0.0"})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("one report expected, got %d", len(hits))
	}
	m := hits[0].JSON(t)
	if m["event"] != "rollback.done" || m["previous"] != "2.0.0" || m["version"] != "abc1234" {
		t.Errorf("report: %v", m)
	}
}

func TestRemoteSaysNothingWhileWaitingForCalls(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, r := runRemote(t, serverOpts{feed: feed, calls: "2 1 1 0"})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if n := inCallsChecks(t, r); n != 4 {
		t.Errorf("it should have looked 4 times, looked %d", n)
	}
	hits := feed.Hits()
	if len(hits) != 1 || hits[0].JSON(t)["event"] != "deploy.done" {
		t.Errorf("only the end is reported, not the waiting: %d reports", len(hits))
	}
}

func TestRemoteReportsGivingUpOnCalls(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, r := runRemote(t, serverOpts{feed: feed, calls: "3", wait: "1", tick: "30"})
	if code != 4 {
		t.Fatalf("exit %d, want 4", code)
	}
	if got := doneMarker(t, r); got != "4" {
		t.Errorf("finished marker %q", got)
	}
	if n := inCallsChecks(t, r); n < 2 {
		t.Errorf("it should have waited and looked again, looked %d", n)
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("exactly one report (the end), got %d", len(hits))
	}
	m := hits[0].JSON(t)
	text, _ := m["text"].(string)
	if m["event"] != "deploy.failed" || !strings.Contains(text, "people were still in calls after 1 minutes") {
		t.Errorf("report: %v", m)
	}
	if d, _ := m["durationSeconds"].(float64); d < 1 {
		t.Errorf("duration %v", m["durationSeconds"])
	}
}

func TestRemoteReportsNotKnowingWhetherAnybodyIsInACall(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, _ := runRemote(t, serverOpts{feed: feed, calls: "oops"})
	if code != 3 {
		t.Fatalf("exit %d, want 3", code)
	}
	m := feed.Hits()[0].JSON(t)
	if m["event"] != "deploy.failed" || !strings.Contains(m["text"].(string), "could not tell whether anybody is in a call") {
		t.Errorf("report: %v", m)
	}
}

// Owner decision of 25 December 2026: a version that is not reported healthy
// in time ends with 5, says so, and does not post deploy.failed by itself.
func TestRemoteNotHealthyIsExit5AndPostsNothingItself(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, r := runRemote(t, serverOpts{feed: feed, healthy: "no"})
	if code != 5 {
		t.Fatalf("exit %d, want 5: a deploy whose new version never became healthy has not succeeded", code)
	}
	if got := doneMarker(t, r); got != "5" {
		t.Errorf("finished marker %q", got)
	}
	if n := len(feed.Hits()); n != 0 {
		t.Errorf("the laptop checks the site and decides; the server posted %d reports", n)
	}
}

func TestRemoteBookedSlowButSiteUpReportsDone(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, r := runRemote(t, serverOpts{feed: feed, healthy: "no", booked: true, domain: "teamup.example.test", siteCode: "200"})
	if code != 5 {
		t.Fatalf("exit %d, it still says 5", code)
	}
	if got := doneMarker(t, r); got != "5" {
		t.Errorf("finished marker %q", got)
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("reports: %d", len(hits))
	}
	m := hits[0].JSON(t)
	text, _ := m["text"].(string)
	if m["event"] != "deploy.done" || !strings.Contains(text, "slow to start") || !strings.Contains(text, "Add the thing") {
		t.Errorf("report: %v", m)
	}
	log, _ := os.ReadFile(filepath.Join(r.state, "curl.log"))
	if !strings.Contains(string(log), "teamup.example.test/healthz") {
		t.Errorf("the server should check the site's /healthz itself:\n%s", log)
	}
}

func TestRemoteBookedSlowRollbackSiteUpReportsRollbackDone(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, _ := runRemote(t, serverOpts{feed: feed, healthy: "no", booked: true, rollback: "1", domain: "teamup.example.test"})
	if code != 5 {
		t.Fatalf("exit %d", code)
	}
	m := feed.Hits()[0].JSON(t)
	if m["event"] != "rollback.done" || !strings.Contains(m["text"].(string), "slow to start") {
		t.Errorf("report: %v", m)
	}
}

func TestRemoteBookedSlowAndSiteDownReportsFailed(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, _ := runRemote(t, serverOpts{feed: feed, healthy: "no", booked: true, domain: "teamup.example.test", siteCode: "502"})
	if code != 5 {
		t.Fatalf("exit %d", code)
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("reports: %d", len(hits))
	}
	m := hits[0].JSON(t)
	text, _ := m["text"].(string)
	if m["event"] != "deploy.failed" || !strings.Contains(text, "did not become healthy") || !strings.Contains(text, "did not answer") {
		t.Errorf("report: %v", m)
	}
}

func TestRemoteBookedWithoutADomainChecksLocalhost(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	_, r := runRemote(t, serverOpts{feed: feed, healthy: "no", booked: true})
	log, _ := os.ReadFile(filepath.Join(r.state, "curl.log"))
	if !strings.Contains(string(log), "localhost/healthz") && !strings.Contains(string(log), "127.0.0.1/healthz") {
		t.Errorf("no domain: the server checks itself:\n%s", log)
	}
	if hits := feed.Hits(); len(hits) != 1 || hits[0].JSON(t)["event"] != "deploy.done" {
		t.Errorf("reports: %v", hits)
	}
}

func TestRemoteHealthyDoesNotCheckTheSiteItself(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	_, r := runRemote(t, serverOpts{feed: feed, booked: true, domain: "teamup.example.test"})
	if _, err := os.Stat(filepath.Join(r.state, "curl.log")); err == nil {
		t.Error("a healthy deploy needs no extra site check")
	}
}

// The report command is run as the deploy user, who has sudo: it must not be
// something another local user can plant or swap.
func TestRemoteRefusesAReportCommandThatIsASymlink(t *testing.T) {
	t.Parallel()
	for name, o := range map[string]serverOpts{
		"command":   {symlink: true},
		"directory": {badDir: true},
	} {
		t.Run(name, func(t *testing.T) {
			o.feed = newFakeFeed(t)
			code, r := runRemote(t, o)
			if code != 0 {
				t.Fatalf("exit %d: the deploy itself is unaffected", code)
			}
			if got := doneMarker(t, r); got != "0" {
				t.Errorf("finished marker %q", got)
			}
			if n := len(o.feed.Hits()); n != 0 {
				t.Errorf("a symlinked report command must not run, but %d reports were sent", n)
			}
		})
	}
}

func TestRemoteReportCommandDefaultsToTheDeployUsersHomeNotTmp(t *testing.T) {
	t.Parallel()
	script := remoteScript(t)
	if strings.Contains(script, "/tmp/teamup-notify") {
		t.Error("the report command must not live at a fixed path in /tmp")
	}
	if !strings.Contains(script, `NOTIFY_BIN="${TEAMUP_DEPLOY_NOTIFY_BIN:-$HOME/`) {
		t.Error("the report command should default to a path under the deploy user's home")
	}
}

func TestRemoteAnyOtherFailureIsReported(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, _ := runRemote(t, serverOpts{feed: feed, missingDir: true})
	if code == 0 {
		t.Fatal("a deploy into a missing directory cannot succeed")
	}
	m := feed.Hits()[0].JSON(t)
	if m["event"] != "deploy.failed" || !strings.Contains(m["text"].(string), "exit code") {
		t.Errorf("report: %v", m)
	}
}

func TestRemoteFailedRollbackSaysSo(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, _ := runRemote(t, serverOpts{feed: feed, healthy: "no", rollback: "1", booked: true, domain: "teamup.example.test", siteCode: "502"})
	if code != 5 {
		t.Fatalf("exit %d", code)
	}
	m := feed.Hits()[0].JSON(t)
	if m["event"] != "deploy.failed" || !strings.HasPrefix(m["text"].(string), "Rolling back to abc1234 failed") {
		t.Errorf("report: %v", m)
	}
}

// A feed that is broken, or not there at all, never changes how a deploy ends.
func TestRemoteReportingNeverChangesTheExitCode(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		opts serverOpts
		want int
	}{
		"500 on success":    {serverOpts{feed: newFakeFeed(t, 500)}, 0},
		"500 on failure":    {serverOpts{feed: newFakeFeed(t, 500), healthy: "no", booked: true, siteCode: "502"}, 5},
		"404 on success":    {serverOpts{feed: newFakeFeed(t, 404)}, 0},
		"no answer":         {serverOpts{feedURL: "http://127.0.0.1:1/api/hooks/x"}, 0},
		"no answer failing": {serverOpts{feedURL: "http://127.0.0.1:1/api/hooks/x", calls: "x"}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			code, r := runRemote(t, tc.opts)
			if code != tc.want {
				t.Errorf("exit %d, want %d", code, tc.want)
			}
			if got := doneMarker(t, r); got != strconv.Itoa(tc.want) {
				t.Errorf("finished marker %q, want %d", got, tc.want)
			}
		})
	}
}

func TestRemoteWithoutReportingSetUpSaysNothing(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	code, _ := runRemote(t, serverOpts{feed: feed, noNotify: true})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if n := len(feed.Hits()); n != 0 {
		t.Errorf("nothing is reported when the laptop set nothing up, got %d", n)
	}
}

// ---- the laptop side -------------------------------------------------------

const fakeSSH = `#!/bin/bash
cmd="${@: -1}"
printf '%s\n' "$cmd" >> "$FAKE_STATE/ssh.log"
case "$cmd" in
  *"docker compose version --short"*) echo 2.30.0 ;;
  *"grep -E '^TEAMUP_(IMAGE|DOMAIN|VERSION)='"*)
    printf 'TEAMUP_IMAGE=teamup:old5678\nTEAMUP_VERSION=old5678\n'
    [ -z "$FAKE_DOMAIN" ] || printf 'TEAMUP_DOMAIN=%s\n' "$FAKE_DOMAIN" ;;
  *"cat /tmp/teamup-deploy.done"*) echo "${FAKE_DONE_RC:-0}" ;;
  *"cat /tmp/teamup-deploy.log"*) echo "log line" ;;
  *'cat > "$d/teamup-notify"'*) cat > "$FAKE_STATE/notify-copy" ;;
  *'cat > $HOME/.teamup-deploy-notify.env'*) cat > "$FAKE_STATE/notify-env" ;;
  *) [ -t 0 ] || cat > /dev/null ;;
esac
exit 0
`

// Site checks go to the fake status; teamup-notify (which uses -K) is real.
const fakeCurl = `#!/bin/bash
case " $* " in
  *" -K "*) exec "$REAL_CURL" "$@" ;;
  *"%{http_code}"*) printf '%s' "${FAKE_SITE_CODE:-200}" ;;
  *) echo '{"overall":"ok"}' ;;
esac
`

type laptop struct {
	dir   string
	state string
	bin   string
	feed  *fakeFeed
	// commits, oldest first
	commits []string
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newLaptop makes a repository with deploy.sh and teamup-notify committed, two
// commits on main pushed to an origin of its own, and fake ssh and curl.
func newLaptop(t *testing.T, feed *fakeFeed) *laptop {
	t.Helper()
	need(t, "git", "bash", "tar")
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	dir := filepath.Join(root, "work")
	gitIn(t, root, "init", "-q", "--bare", "-b", "main", origin)
	gitIn(t, root, "init", "-q", "-b", "main", dir)
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"deploy.sh", "teamup-notify"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		writeExec(t, filepath.Join(dir, "scripts", f), string(b))
	}
	gitIn(t, dir, "remote", "add", "origin", origin)
	l := &laptop{dir: dir, feed: feed}
	for i, subject := range []string{"First change", "Second change"} {
		if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte(strconv.Itoa(i)), 0o644); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "add", ".")
		gitIn(t, dir, "commit", "-q", "-m", subject)
		l.commits = append(l.commits, gitIn(t, dir, "rev-parse", "HEAD"))
	}
	gitIn(t, dir, "push", "-q", "origin", "main")
	l.state = filepath.Join(root, "state")
	l.bin = filepath.Join(root, "bin")
	for _, d := range []string{l.state, l.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExec(t, filepath.Join(l.bin, "ssh"), fakeSSH)
	writeExec(t, filepath.Join(l.bin, "scp"), "#!/bin/sh\nexit 0\n")
	writeExec(t, filepath.Join(l.bin, "sleep"), "#!/bin/sh\nexit 0\n")
	writeExec(t, filepath.Join(l.bin, "curl"), fakeCurl)
	return l
}

func (l *laptop) short(i int) string { return l.commits[i][:7] }

type laptopOpts struct {
	notifyURL string
	secret    string
	siteCode  string
	domain    string
	doneRC    string
	window    string // "" means outside the window, so booked; "open" means inside
}

// outsideWindow is a 30-minute window that opened 12 hours from now, in UTC.
func outsideWindow() string {
	h := (time.Now().UTC().Hour() + 12) % 24
	return fmt.Sprintf("%02d:00-%02d:30", h, h)
}

// run runs deploy.sh with args and returns its exit code and output.
func (l *laptop) run(t *testing.T, o laptopOpts, args ...string) (int, string) {
	t.Helper()
	env := "TEAMUP_DEPLOY_HOST=deploy@server.example.com\nTEAMUP_DEPLOY_DIR=/opt/teamup\n"
	if o.notifyURL != "" {
		env += "TEAMUP_DEPLOY_NOTIFY_URL=" + o.notifyURL + "\n"
	}
	if o.secret != "" {
		env += "TEAMUP_DEPLOY_NOTIFY_SECRET=" + o.secret + "\n"
	}
	if err := os.WriteFile(filepath.Join(l.dir, ".deploy.env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	window := o.window
	if window == "" {
		window = outsideWindow()
	}
	cmd := exec.Command("bash", append([]string{"scripts/deploy.sh"}, args...)...)
	cmd.Dir = l.dir
	cmd.Env = []string{
		"PATH=" + l.bin + ":" + os.Getenv("PATH"),
		"HOME=" + t.TempDir(),
		"TMPDIR=" + t.TempDir(),
		"FAKE_STATE=" + l.state,
		"FAKE_DOMAIN=" + o.domain,
		"FAKE_SITE_CODE=" + o.siteCode,
		"FAKE_DONE_RC=" + o.doneRC,
		"REAL_CURL=" + realTool(t, "curl"),
		"TEAMUP_DEPLOY_TZ=UTC",
		"TEAMUP_DEPLOY_WINDOW=" + window,
		"TEAMUP_DEPLOY_WAIT=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	}
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run: %v", err)
	}
	t.Logf("deploy.sh %v (exit %d):\n%s", args, code, out)
	return code, string(out)
}

func (l *laptop) sshLog(t *testing.T) string {
	b, _ := os.ReadFile(filepath.Join(l.state, "ssh.log"))
	return string(b)
}

func (l *laptop) stateFile(name string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(l.state, name))
	return string(b), err == nil
}

const laptopFeedPath = "/api/hooks/tok_laptop_secret"

func TestLaptopReportsABookedDeploy(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, out := l.run(t, laptopOpts{notifyURL: feed.URL + laptopFeedPath, secret: "signing-key-xyz"})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "Booked "+l.short(1)) {
		t.Errorf("it should say it booked: %s", out)
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("deploy.booked is reported once, got %d reports", len(hits))
	}
	if hits[0].Path != laptopFeedPath {
		t.Errorf("path %q", hits[0].Path)
	}
	if hits[0].Header.Get("X-TeamUp-Signature") == "" {
		t.Errorf("the key in .deploy.env signs the report: %v", hits[0].Header)
	}
	m := hits[0].JSON(t)
	text, _ := m["text"].(string)
	if m["event"] != "deploy.booked" || !strings.HasPrefix(text, "Booked for ") || !strings.Contains(text, "UTC") {
		t.Errorf("report: %v", m)
	}
	if strings.Contains(text, "rollback") {
		t.Errorf("not a rollback: %q", text)
	}
	if m["version"] != l.short(1) || m["previous"] != "old5678" || m["project"] != "teamup" || m["environment"] != "production" {
		t.Errorf("report: %v", m)
	}
	if m["server"] != "server.example.com" {
		t.Errorf("server: %v", m["server"])
	}
	if m["commit"] != l.commits[1] {
		t.Errorf("commit: %v", m["commit"])
	}

	// The server was given this laptop's command and the feed's address, in
	// files, and neither the address nor the key is in any ssh command line.
	copied, ok := l.stateFile("notify-copy")
	want, _ := os.ReadFile("teamup-notify")
	if !ok || copied != string(want) {
		t.Error("the server should get this laptop's teamup-notify")
	}
	envFile, ok := l.stateFile("notify-env")
	if !ok {
		t.Fatal("no notify settings were written on the server")
	}
	for _, line := range []string{
		"TEAMUP_NOTIFY_URL=" + feed.URL + laptopFeedPath,
		"TEAMUP_NOTIFY_SECRET=signing-key-xyz",
		"TEAMUP_NOTIFY_PROJECT=teamup",
		"TEAMUP_NOTIFY_ENVIRONMENT=production",
	} {
		if !strings.Contains(envFile, line+"\n") {
			t.Errorf("notify settings lack %q:\n%s", line, envFile)
		}
	}
	log := l.sshLog(t)
	for _, secret := range []string{"tok_laptop_secret", "signing-key-xyz", feed.URL} {
		if strings.Contains(log, secret) {
			t.Errorf("%q is in an ssh command line:\n%s", secret, log)
		}
	}
	if !strings.Contains(log, "umask 077") || !strings.Contains(log, "chmod 600") || !strings.Contains(log, `chmod 700 "$d/teamup-notify"`) || !strings.Contains(log, "mkdir -p -m 700") {
		t.Errorf("the files should be private:\n%s", log)
	}
	if strings.Contains(log, "/tmp/teamup-notify") {
		t.Errorf("the report command must not be at a fixed path in /tmp:\n%s", log)
	}
	if !strings.Contains(log, `-L "$d"`) {
		t.Errorf("a symlinked directory must be refused:\n%s", log)
	}
	// The server-side script gets whether it is a rollback and what ran before.
	if !strings.Contains(log, "'0' 'old5678' 'Second change'") {
		t.Errorf("the booked script should be given ROLLBACK, PREVIOUS and the subject:\n%s", log)
	}
}

func TestLaptopBookedRollbackSaysSo(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, _ := l.run(t, laptopOpts{notifyURL: feed.URL + laptopFeedPath}, "--ref", l.commits[0])
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("reports: %d", len(hits))
	}
	m := hits[0].JSON(t)
	if m["event"] != "deploy.booked" || !strings.Contains(m["text"].(string), "a rollback to "+l.short(0)) || m["version"] != l.short(0) {
		t.Errorf("report: %v", m)
	}
	if !strings.Contains(l.sshLog(t), "'1' 'old5678'") {
		t.Errorf("the server-side script should be told it is a rollback:\n%s", l.sshLog(t))
	}
}

func TestLaptopCheckReportsNothing(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, _ := l.run(t, laptopOpts{notifyURL: feed.URL + laptopFeedPath}, "--check")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if n := len(feed.Hits()); n != 0 {
		t.Errorf("--check reports nothing, got %d", n)
	}
	if _, ok := l.stateFile("notify-copy"); ok {
		t.Error("--check changes nothing on the server")
	}
	if _, ok := l.stateFile("notify-env"); ok {
		t.Error("--check changes nothing on the server")
	}
}

func TestLaptopWithoutAFeedReportsNothingAndRemovesTheOldOne(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, _ := l.run(t, laptopOpts{})
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if n := len(feed.Hits()); n != 0 {
		t.Errorf("no feed set, got %d reports", n)
	}
	if _, ok := l.stateFile("notify-env"); ok {
		t.Error("nothing is written on the server")
	}
	if !strings.Contains(l.sshLog(t), "rm -rf $HOME/.teamup-deploy-notify.d $HOME/.teamup-deploy-notify.env") {
		t.Errorf("an address left by an earlier deploy must be removed:\n%s", l.sshLog(t))
	}
}

func TestLaptopNowDeployLeavesTheReportToTheServer(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, out := l.run(t, laptopOpts{notifyURL: feed.URL + laptopFeedPath}, "--now")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(out, "Deployed "+l.short(1)) {
		t.Errorf("output: %s", out)
	}
	if n := len(feed.Hits()); n != 0 {
		t.Errorf("a deploy done now is reported by the server, not the laptop; the laptop sent %d", n)
	}
	if !strings.Contains(l.sshLog(t), "nohup bash /tmp/teamup-deploy.sh '"+l.short(1)+"'") {
		t.Errorf("the deploy should start:\n%s", l.sshLog(t))
	}
}

func TestLaptopReportsASiteThatDoesNotAnswer(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, _ := l.run(t, laptopOpts{notifyURL: feed.URL + laptopFeedPath, domain: "teamup.example.test", siteCode: "502"}, "--now")
	if code == 0 {
		t.Fatal("a site that does not answer fails the deploy")
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("reports: %d", len(hits))
	}
	m := hits[0].JSON(t)
	if m["event"] != "deploy.failed" || !strings.Contains(m["text"].(string), "did not answer") || m["version"] != l.short(1) {
		t.Errorf("report: %v", m)
	}
}

func TestLaptopSaysNothingWhenTheServerSideFailed(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, out := l.run(t, laptopOpts{notifyURL: feed.URL + laptopFeedPath, doneRC: "4", domain: "teamup.example.test"}, "--now")
	if code == 0 || !strings.Contains(out, "ended with 4") || strings.Contains(out, "Checking https") {
		t.Errorf("exit %d: %s", code, out)
	}
	if n := len(feed.Hits()); n != 0 {
		t.Errorf("the server reports its own failure; the laptop sent %d", n)
	}
}

// Owner decision of 25 December 2026: exit 5 (not reported healthy in time)
// does not end the laptop's run; the site check decides.
func TestLaptopSlowButSiteUpReportsDoneAndExitsZero(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, out := l.run(t, laptopOpts{notifyURL: feed.URL + laptopFeedPath, doneRC: "5", domain: "teamup.example.test"}, "--now")
	if code != 0 {
		t.Fatalf("exit %d: the site answers, so the deploy is done: %s", code, out)
	}
	if !strings.Contains(out, "Deployed "+l.short(1)) {
		t.Errorf("output: %s", out)
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("reports: %d", len(hits))
	}
	m := hits[0].JSON(t)
	text, _ := m["text"].(string)
	if m["event"] != "deploy.done" || !strings.Contains(text, "slow to start") || !strings.Contains(text, "Second change") || m["version"] != l.short(1) {
		t.Errorf("report: %v", m)
	}
}

func TestLaptopSlowRollbackSiteUpReportsRollbackDone(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, _ := l.run(t, laptopOpts{notifyURL: feed.URL + laptopFeedPath, doneRC: "5", domain: "teamup.example.test"}, "--now", "--ref", l.commits[0])
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("reports: %d", len(hits))
	}
	if m := hits[0].JSON(t); m["event"] != "rollback.done" || !strings.Contains(m["text"].(string), "slow to start") {
		t.Errorf("report: %v", m)
	}
}

func TestLaptopSlowAndSiteDownReportsFailed(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, _ := l.run(t, laptopOpts{notifyURL: feed.URL + laptopFeedPath, doneRC: "5", domain: "teamup.example.test", siteCode: "502"}, "--now")
	if code == 0 {
		t.Fatal("slow and not answering is a failed deploy")
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("reports: %d", len(hits))
	}
	m := hits[0].JSON(t)
	text, _ := m["text"].(string)
	if m["event"] != "deploy.failed" || !strings.Contains(text, "did not become healthy") || !strings.Contains(text, "did not answer") {
		t.Errorf("report: %v", m)
	}
}

func TestLaptopSlowWithNoSiteToCheckReportsFailed(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	l := newLaptop(t, feed)
	code, _ := l.run(t, laptopOpts{notifyURL: feed.URL + laptopFeedPath, doneRC: "5"}, "--now")
	if code == 0 {
		t.Fatal("nothing to check the site with: not healthy stays a failure")
	}
	hits := feed.Hits()
	if len(hits) != 1 || hits[0].JSON(t)["event"] != "deploy.failed" {
		t.Errorf("reports: %v", hits)
	}
}

func TestLaptopDeployNeverFailsBecauseNotifyDid(t *testing.T) {
	t.Parallel()
	for name, url := range map[string]string{
		"500":       newFakeFeed(t, 500).URL + laptopFeedPath,
		"no answer": "http://127.0.0.1:1" + laptopFeedPath,
	} {
		t.Run(name, func(t *testing.T) {
			l := newLaptop(t, newFakeFeed(t))
			code, out := l.run(t, laptopOpts{notifyURL: url})
			if code != 0 || !strings.Contains(out, "Booked "+l.short(1)) {
				t.Errorf("exit %d: %s", code, out)
			}
		})
	}
}

func TestDeployScriptsHaveNoEmDash(t *testing.T) {
	t.Parallel()
	for _, f := range []string{"deploy.sh", "teamup-notify"} {
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), "\u2014") {
			t.Errorf("%s has an em dash", f)
		}
	}
}
