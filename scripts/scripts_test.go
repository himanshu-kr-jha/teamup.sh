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
