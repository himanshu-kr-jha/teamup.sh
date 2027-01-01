// Package scripts holds the repository's shell scripts; this tests the ones
// other tooling depends on.
package scripts

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// lockRun runs with-test-lock.sh with a lock of its own, so the test never
// waits on a real test run.
func lockRun(ctx context.Context, lock string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "./with-test-lock.sh", args...)
	env := []string{}
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TEAMUP_TESTS_LOCK") {
			env = append(env, e)
		}
	}
	cmd.Env = append(env, "TEAMUP_TESTS_LOCK="+lock)
	return cmd
}

func needFlock(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("flock"); err != nil {
		t.Skip("flock is not installed")
	}
}

// Two runs at once dropped each other's test database: the second waits for
// the first.
func TestTwoRunsUsingTheTestServicesTakeTurns(t *testing.T) {
	needFlock(t)
	lock := filepath.Join(t.TempDir(), "tests.lock")
	log := filepath.Join(t.TempDir(), "log")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, name := range []string{"a", "b"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			script := "echo start-" + name + " >> " + log + "; sleep 0.4; echo end-" + name + " >> " + log
			if out, err := lockRun(ctx, lock, "sh", "-c", script).CombinedOutput(); err != nil {
				t.Errorf("%s: %v %s", name, err, out)
			}
		}(name)
	}
	wg.Wait()
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(raw))
	if len(lines) != 4 || strings.TrimPrefix(lines[0], "start-") != strings.TrimPrefix(lines[1], "end-") {
		t.Errorf("the runs overlapped: %v", lines)
	}
}

// make check holds the lock and runs make test-go, which asks for it again:
// that must go straight on, not wait for itself.
func TestTheLockIsTakenAgainFromInsideWithoutWaiting(t *testing.T) {
	needFlock(t)
	lock := filepath.Join(t.TempDir(), "tests.lock")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := lockRun(ctx, lock, "./with-test-lock.sh", "./with-test-lock.sh", "sh", "-c", "echo inside").CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "inside" {
		t.Fatalf("nested: %v %q", err, out)
	}
}

// inCallsQuery is the SQL deploy.sh's in_calls runs, read out of the script:
// the one psql -c "..." in the function, with the shell's '"'"' quoting undone.
func inCallsQuery(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("deploy.sh")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "in_calls() {")
	if start < 0 {
		t.Fatal("deploy.sh has no in_calls function")
	}
	body := text[start:]
	body = body[:strings.Index(body, "\n}")]
	body = strings.ReplaceAll(body, `'"'"'`, `'`)
	q := strings.Index(body, `-c "`)
	if q < 0 {
		t.Fatalf("in_calls runs one psql -c \"...\": %s", body)
	}
	query := body[q+4:]
	return query[:strings.Index(query, `"`)]
}

// F6 (call recording, .scratch/call-recording-live/spec.md): a running
// recording holds a deploy as a person in a call does, even when nobody is left
// in the room (a recording stops by itself only after two minutes).
func TestAnActiveRecordingHoldsTheDeploy(t *testing.T) {
	query := inCallsQuery(t)
	pool := testsupport.DB(t)
	ctx := context.Background()
	org := testsupport.SeedOrg(t, pool)
	count := func() string {
		var n any
		if err := pool.QueryRow(ctx, query).Scan(&n); err != nil {
			t.Fatalf("in_calls query %q: %v", query, err)
		}
		return strings.TrimSpace(fmt.Sprint(n))
	}
	if got := count(); got != "0" {
		t.Fatalf("an empty test database has nobody in a call: %s", got)
	}

	callID := uuid.New()
	if _, err := pool.Exec(ctx, `
		INSERT INTO calls (id, org_id, room_name, call_type, status, created_by, started_at)
		VALUES ($1, $2, $3, 'video', 'active', $4, NOW())`, callID, org.ID, "room-"+callID.String(), org.OwnerID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO call_recordings (org_id, call_id, egress_id, object_key, status, started_by, started_at)
		VALUES ($1, $2, 'EG_deploy', $3, 'recording', $4, NOW())`,
		org.ID, callID, "org-"+org.ID.String()+"/recordings/"+callID.String()+"/x.mp4", org.OwnerID); err != nil {
		t.Fatalf("a call_recordings row (migration 0067): %v", err)
	}
	if got := count(); got == "0" || got == "" {
		t.Errorf("a running recording holds the deploy, as a person in a call does: in_calls says %q", got)
	}
}

// ── TeamUp Mail, stage 1 (.scratch/mail/spec.md section 1; MD-17) ─────────

// MD-17: nginx refuses /internal/ from outside, where the mail engine posts
// its events to the app over the compose network.
func TestNginxRefusesInternal(t *testing.T) {
	raw, err := os.ReadFile("../nginx.conf")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)location \^~ /internal/ \{\s*return 404;\s*\}`)
	if !block.Match(raw) {
		t.Errorf("nginx.conf answers 404 to everything under /internal/")
	}
	// In the HTTPS server, the one that proxies to the app.
	https := strings.Index(string(raw), "listen 443")
	if i := block.FindIndex(raw); i == nil || i[0] < https {
		t.Errorf("the /internal/ refusal is in the server that proxies to the app")
	}
}

// The engine publishes exactly the four mail ports, sits behind the "mail"
// profile, and has a memory limit; its API port stays on the compose network.
func TestStalwartPublishesOnlyMailPortsBehindTheMailProfile(t *testing.T) {
	c, raw := readCompose(t, "../docker-compose.prod.yml")
	svc, ok := c.Services["stalwart"]
	if !ok {
		t.Fatalf("docker-compose.prod.yml has a stalwart service")
	}
	ports := strs(svc["ports"])
	want := []string{"25:25", "465:465", "587:587", "993:993"}
	if strings.Join(ports, ",") != strings.Join(want, ",") {
		t.Errorf("stalwart publishes exactly %v, got %v", want, ports)
	}
	for _, p := range ports {
		if strings.Contains(p, "8080") {
			t.Errorf("the engine's API port is never published: %s", p)
		}
	}
	for _, name := range []string{"stalwart", "stalwart-db"} {
		if !has(strs(c.Services[name]["profiles"]), "mail") {
			t.Errorf("%s is in the mail profile", name)
		}
	}
	if mem := yamlString(dig(svc, "deploy", "resources", "limits", "memory")); !strings.Contains(mem, "768M") {
		t.Errorf("stalwart has a 768 MB memory limit, got %s", mem)
	}
	image, _ := svc["image"].(string)
	if !regexp.MustCompile(`^stalwartlabs/stalwart:v\d+\.\d+\.\d+@sha256:[0-9a-f]{64}$`).MatchString(image) {
		t.Errorf("the engine is pinned by tag and digest: %q", image)
	}
	if !strings.Contains(serviceText(raw, "stalwart"), "STALWART_RECOVERY_ADMIN: teamup-engine:") {
		t.Errorf("the app's engine account is the recovery administrator")
	}
	// A plain deploy neither starts the engine nor needs a new setting.
	for name, s := range c.Services {
		if name == "stalwart" || name == "stalwart-db" {
			continue
		}
		if m, ok := dig(s, "depends_on").(map[string]any); ok {
			if _, on := m["stalwart"]; on {
				t.Errorf("%s depends on the engine, so a plain up would need it", name)
			}
		}
	}
	if regexp.MustCompile(`\$\{(STALWART|MAIL|TEAMUP_MAIL|TEAMUP_PUBLIC)[A-Z_]*:\?`).MatchString(raw) {
		t.Errorf("no mail setting is required: a server without mail deploys with its .env as it is")
	}
	if env(c.Services["teamup"])["TEAMUP_MAIL_ENGINE_URL"] != "${TEAMUP_MAIL_ENGINE_URL:-}" {
		t.Errorf("the app's engine address is empty unless .env sets it")
	}
	deploy, err := os.ReadFile("deploy.sh")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(deploy), "--profile mail") || strings.Contains(string(deploy), "COMPOSE_PROFILES=mail") {
		t.Errorf("deploy.sh never turns the engine on; the server's .env does")
	}
}

// Without flock the lock is not taken, but it must still be marked as held:
// test-services.sh up asks for it again from inside, and when it was not
// marked the two scripts ran each other for ever.
func TestWithoutFlockAnInnerAskGoesStraightOn(t *testing.T) {
	bin := t.TempDir()
	for _, tool := range []string{"bash", "env", "git", "dirname", "true"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("no %s here", tool)
		}
		if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "./with-test-lock.sh", "./with-test-lock.sh", "true")
	cmd.Env = []string{"PATH=" + bin, "TEAMUP_TESTS_LOCK=" + filepath.Join(t.TempDir(), "lock")}
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("the inner ask never returned; it ran itself again and again:\n%.400s", out)
	}
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if n := strings.Count(string(out), "flock is not installed"); n != 1 {
		t.Fatalf("the note came %d times, want once: the inner ask should go straight on", n)
	}
}

// fakeDocker is a docker that fails to start a container while a host port it
// publishes is taken, for the first `taken` tries, as Docker does on a runner
// where a passing connection holds that port for a moment. Its log is every
// command it was given.
func fakeDocker(t *testing.T, taken int, why string) (bin, log string) {
	t.Helper()
	bin, state := t.TempDir(), t.TempDir()
	log = filepath.Join(state, "log")
	script := `#!/usr/bin/env bash
echo "$*" >> '` + log + `'
state='` + state + `'
fails() {
  n=$(cat "$state/tries" 2>/dev/null || echo 0); n=$((n + 1)); echo "$n" > "$state/tries"
  if [ "$n" -le ` + fmt.Sprint(taken) + ` ]; then
    echo "Error response from daemon: ` + why + `" >&2
    return 0
  fi
  return 1
}
case "$1" in
  inspect)
    if [ "$2" = -f ]; then [ -f "$state/running" ] && echo true || echo false; exit 0; fi
    [ -f "$state/exists" ] ;;
  run)
    touch "$state/exists"
    if fails; then exit 125; fi
    touch "$state/running"; echo id ;;
  start)
    if fails; then exit 1; fi
    touch "$state/running"; echo "$2" ;;
  *) exit 0 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// Waiting between tries is not what is tested.
	if err := os.WriteFile(filepath.Join(bin, "sleep"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

// ensureLivekit runs test-services.sh's ensure for one container, with the
// fake docker first on PATH.
func ensureLivekit(t *testing.T, bin string) (string, error) {
	t.Helper()
	cmd := exec.Command("bash", "-c", `. ./test-services.sh && ensure teamup-cal-test-livekit -p 127.0.0.1:55464:7880 livekit`)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// On a CI runner a container failed to start because a host port it publishes
// was held for a moment ("failed to bind 127.0.0.1:55464"), and the whole run
// failed before a test. A port taken for a moment is waited out.
func TestTestServicesWaitOutAPortTakenForAMoment(t *testing.T) {
	bin, log := fakeDocker(t, 2, "driver failed programming external connectivity on endpoint teamup-cal-test-livekit: failed to bind host port for 127.0.0.1:55464:172.18.0.3:7880/tcp: address already in use")
	out, err := ensureLivekit(t, bin)
	if err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if !strings.Contains(out, "teamup-cal-test-livekit started") {
		t.Errorf("output:\n%s", out)
	}
	raw, _ := os.ReadFile(log)
	if n := strings.Count(string(raw), "start teamup-cal-test-livekit"); n != 2 {
		t.Errorf("the container it made is started again, not made twice: %d starts in\n%s", n, raw)
	}
}

// A port that stays taken, or any other failure, ends the run and says why.
func TestTestServicesGiveUpOnAPortThatStaysTaken(t *testing.T) {
	bin, _ := fakeDocker(t, 100, "Bind for 127.0.0.1:55464 failed: port is already allocated")
	out, err := ensureLivekit(t, bin)
	if err == nil {
		t.Fatalf("went on with a container that never started:\n%s", out)
	}
	if !strings.Contains(out, "port is already allocated") || !strings.Contains(out, "teamup-cal-test-livekit") {
		t.Errorf("does not say why:\n%s", out)
	}

	bin, log := fakeDocker(t, 1, "no such image: livekit")
	out, err = ensureLivekit(t, bin)
	if err == nil || !strings.Contains(out, "no such image") {
		t.Errorf("another failure: %v\n%s", err, out)
	}
	raw, _ := os.ReadFile(log)
	if strings.Contains(string(raw), "start") {
		t.Errorf("another failure is not tried again:\n%s", raw)
	}
}

// fakePgDocker stands in for docker: it logs every call, says the test Postgres
// is up, reports FAKE_FSYNC for SHOW fsync, and fails on anything about Redis,
// which stops test-services.sh up right after the Postgres step.
func fakePgDocker(t *testing.T) (bin, log string) {
	t.Helper()
	bin = t.TempDir()
	log = filepath.Join(t.TempDir(), "docker.log")
	script := `#!/usr/bin/env bash
echo "$*" >> "$FAKE_DOCKER_LOG"
case "$*" in
  *redis*) exit 1 ;;
  "inspect -f {{.State.Running}}"*) [ -n "$FAKE_EXISTS" ] && echo true || echo false; [ -n "$FAKE_EXISTS" ]; exit $? ;;
  inspect*) [ -n "$FAKE_EXISTS" ]; exit $? ;;
  *"SHOW max_connections"*) echo 400 ;;
  *"SHOW fsync"*) echo "$FAKE_FSYNC" ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

func runTestServicesUp(t *testing.T, env ...string) string {
	t.Helper()
	bin, log := fakePgDocker(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "./test-services.sh", "up")
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_DOCKER_LOG="+log, "TEAMUP_TESTS_LOCK_HELD=1")
	cmd.Env = append(cmd.Env, env...)
	_, _ = cmd.CombinedOutput() // it stops at the Redis step on purpose
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The test Postgres never waits for the disk: on Linux its fsync is real, and
// every DROP DATABASE waited on a checkpoint.
func TestANewTestPostgresStartsWithoutFsync(t *testing.T) {
	got := runTestServicesUp(t, "FAKE_FSYNC=off")
	for _, want := range []string{"fsync=off", "synchronous_commit=off", "full_page_writes=off"} {
		if !strings.Contains(got, "run -d --name") || !strings.Contains(got, want) {
			t.Errorf("docker run for the test Postgres lacks %s:\n%s", want, got)
		}
	}
}

func TestAnOldTestPostgresIsTurnedToNoFsyncAndRestarted(t *testing.T) {
	got := runTestServicesUp(t, "FAKE_EXISTS=1", "FAKE_FSYNC=on")
	for _, want := range []string{"SET fsync = off", "SET synchronous_commit = off", "SET full_page_writes = off", "restart "} {
		if !strings.Contains(got, want) {
			t.Errorf("an already running test Postgres with fsync on was not fixed, missing %q:\n%s", want, got)
		}
	}
}

func TestATestPostgresAlreadyWithoutFsyncIsLeftAlone(t *testing.T) {
	got := runTestServicesUp(t, "FAKE_EXISTS=1", "FAKE_FSYNC=off")
	if strings.Contains(got, "ALTER SYSTEM") || strings.Contains(got, "restart ") {
		t.Errorf("a test Postgres with fsync already off was changed and restarted:\n%s", got)
	}
}
