// Package scripts holds the repository's shell scripts; this tests the ones
// other tooling depends on.
package scripts

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
