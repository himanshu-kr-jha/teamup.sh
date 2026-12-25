package scripts

// scripts/teamup-notify against an httptest server standing in for a feed
// (.scratch/feeds/design.md, section 7.1 and 8.3). No database is needed.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// hit is one request a fake feed received.
type hit struct {
	Path   string
	Header http.Header
	Body   []byte
}

func (h hit) JSON(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(h.Body, &m); err != nil {
		t.Fatalf("body is not JSON: %v\n%s", err, h.Body)
	}
	return m
}

// fakeFeed answers each request with the next status of statuses (the last one
// repeats), and remembers what it was sent.
type fakeFeed struct {
	*httptest.Server
	mu    sync.Mutex
	hits  []hit
	codes []int
	extra map[int]http.Header
}

func newFakeFeed(t *testing.T, codes ...int) *fakeFeed {
	t.Helper()
	if len(codes) == 0 {
		codes = []int{202}
	}
	f := &fakeFeed{codes: codes, extra: map[int]http.Header{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		n := len(f.hits)
		f.hits = append(f.hits, hit{Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
		code := f.codes[min(n, len(f.codes)-1)]
		f.mu.Unlock()
		for k, v := range f.extra[code] {
			w.Header()[k] = v
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"error":"nope"}`))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeFeed) Hits() []hit {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]hit(nil), f.hits...)
}

// toolBin makes a folder of symlinks to the tools a script needs and nothing
// else, so a test can leave one out (openssl) or put a fake in front.
func toolBin(t *testing.T, tools ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range tools {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not installed", tool)
		}
		if err := os.Symlink(p, filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

var notifyTools = []string{"curl", "tr", "sed", "od", "head", "date", "hostname", "mktemp", "rm", "cat", "sleep"}

type notifyRun struct {
	Code   int
	Stdout string
	Stderr string
}

// runNotify runs scripts/teamup-notify with a clean environment: only what the
// test gives it, so the developer's own TEAMUP_NOTIFY_* never leaks in.
func runNotify(t *testing.T, shell string, env []string, args ...string) notifyRun {
	t.Helper()
	cmd := exec.Command(shell, append([]string{"teamup-notify"}, args...)...)
	cmd.Dir = "."
	cmd.Env = append([]string{"HOME=" + t.TempDir(), "TMPDIR=" + t.TempDir()}, env...)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run: %v", err)
	}
	return notifyRun{code, out.String(), errb.String()}
}

// withPath is the usual environment: the needed tools, the feed's URL, and the
// real openssl (when installed) so signing works.
func notifyEnv(t *testing.T, feed *fakeFeed, extra ...string) []string {
	t.Helper()
	bin := toolBin(t, append(append([]string{}, notifyTools...), opensslIfAny()...)...)
	env := []string{"PATH=" + bin}
	if feed != nil {
		env = append(env, "TEAMUP_NOTIFY_URL="+feed.URL+"/api/hooks/tok_secret123")
	}
	return append(env, extra...)
}

func opensslIfAny() []string {
	if _, err := exec.LookPath("openssl"); err == nil {
		return []string{"openssl"}
	}
	return nil
}

func TestNotifyBuildsTheSimpleJSON(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	r := runNotify(t, "sh", notifyEnv(t, feed),
		"deploy.done", "--project", "billing-api", "--status", "success", "--version", "1.4.2",
		"--from", "1.4.1", "--env", "production", "--server", "vm-3", "--title", "Deployed 1.4.2",
		"--text", "all fine", "--link", "https://example.com/x", "--commit", "a1b2c3d",
		"--branch", "main", "--duration", "130", "--id", "my-id-1")
	if r.Code != 0 {
		t.Fatalf("exit %d: %s", r.Code, r.Stderr)
	}
	if !strings.Contains(r.Stdout, "sent") {
		t.Errorf("stdout should say it was sent: %q", r.Stdout)
	}
	hits := feed.Hits()
	if len(hits) != 1 {
		t.Fatalf("hits: %d", len(hits))
	}
	if hits[0].Path != "/api/hooks/tok_secret123" {
		t.Errorf("path %q", hits[0].Path)
	}
	if ct := hits[0].Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type %q", ct)
	}
	got := hits[0].JSON(t)
	want := map[string]any{
		"event": "deploy.done", "project": "billing-api", "status": "success", "version": "1.4.2",
		"previous": "1.4.1", "environment": "production", "server": "vm-3", "title": "Deployed 1.4.2",
		"text": "all fine", "url": "https://example.com/x", "commit": "a1b2c3d", "branch": "main",
		"durationSeconds": float64(130), "deliveryId": "my-id-1",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %#v, want %#v", k, got[k], v)
		}
	}
	if at, _ := got["occurredAt"].(string); !strings.HasSuffix(at, "Z") || len(at) != len("2026-12-24T14:30:00Z") {
		t.Errorf("occurredAt should be UTC RFC 3339: %q", at)
	}
}

func TestNotifyOnlySendsWhatWasGiven(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	r := runNotify(t, "sh", notifyEnv(t, feed, "TEAMUP_NOTIFY_PROJECT=teamup"), "build.started", "--quiet")
	if r.Code != 0 || r.Stdout != "" {
		t.Fatalf("exit %d, stdout %q (quiet prints nothing): %s", r.Code, r.Stdout, r.Stderr)
	}
	got := feed.Hits()[0].JSON(t)
	for _, k := range []string{"status", "version", "previous", "title", "text", "url", "commit", "branch", "durationSeconds", "environment"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s should be left out when not given", k)
		}
	}
	if got["project"] != "teamup" {
		t.Errorf("project from the environment: %v", got["project"])
	}
	if id, _ := got["deliveryId"].(string); len(id) < 16 {
		t.Errorf("a delivery id is always sent: %q", id)
	}
}

func TestNotifyEscapesText(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	nasty := "he said \"hi\" \\ back\tslash\nnew line\r\x01\x07 done"
	r := runNotify(t, "sh", notifyEnv(t, feed), "deploy.failed", "--text", nasty)
	if r.Code != 0 {
		t.Fatalf("exit %d: %s", r.Code, r.Stderr)
	}
	got := feed.Hits()[0].JSON(t)
	want := "he said \"hi\" \\ back\tslash\nnew line done"
	if got["text"] != want {
		t.Errorf("text = %q, want %q", got["text"], want)
	}
}

func TestNotifyDeliveryIDIsDifferentPerCallAndSameOnRetry(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t, 503, 503, 202)
	sleeps := fakeSleep(t)
	r := runNotify(t, "sh", notifyEnv(t, feed, "PATH="+sleeps.path(t)), "deploy.done")
	if r.Code != 0 {
		t.Fatalf("exit %d: %s", r.Code, r.Stderr)
	}
	hits := feed.Hits()
	if len(hits) != 3 {
		t.Fatalf("three attempts expected, got %d", len(hits))
	}
	first := hits[0].JSON(t)["deliveryId"]
	for i, h := range hits {
		if h.JSON(t)["deliveryId"] != first {
			t.Errorf("attempt %d used another delivery id", i+1)
		}
	}
	if got := sleeps.waited(t); got != "2 5" {
		t.Errorf("waits before the retries: %q, want \"2 5\"", got)
	}
	other := newFakeFeed(t)
	runNotify(t, "sh", notifyEnv(t, other), "deploy.done")
	runNotify(t, "sh", notifyEnv(t, other), "deploy.done")
	h := other.Hits()
	if h[0].JSON(t)["deliveryId"] == h[1].JSON(t)["deliveryId"] {
		t.Error("two calls must not share a delivery id")
	}
}

// fakeSleepBin is a folder with a sleep that records its argument and returns
// at once, in front of the tools a script needs.
type fakeSleepBin struct{ dir, log string }

func fakeSleep(t *testing.T) fakeSleepBin {
	t.Helper()
	dir := toolBin(t, append(append([]string{}, notifyTools...), opensslIfAny()...)...)
	_ = os.Remove(filepath.Join(dir, "sleep"))
	log := filepath.Join(t.TempDir(), "sleeps")
	script := "#!/bin/sh\necho \"$1\" >> '" + log + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "sleep"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return fakeSleepBin{dir, log}
}

func (f fakeSleepBin) path(t *testing.T) string { return f.dir }

func (f fakeSleepBin) waited(t *testing.T) string {
	b, _ := os.ReadFile(f.log)
	return strings.Join(strings.Fields(string(b)), " ")
}

func TestNotifyRetriesThenGivesUp(t *testing.T) {
	t.Parallel()
	for name, code := range map[string]int{"503": 503, "429": 429} {
		t.Run(name, func(t *testing.T) {
			feed := newFakeFeed(t, code)
			sleeps := fakeSleep(t)
			r := runNotify(t, "sh", notifyEnv(t, feed, "PATH="+sleeps.path(t)), "deploy.done")
			if r.Code != 5 {
				t.Fatalf("exit %d, want 5: %s", r.Code, r.Stderr)
			}
			if n := len(feed.Hits()); n != 3 {
				t.Errorf("3 attempts in all, got %d", n)
			}
			if strings.Contains(r.Stderr, "tok_secret123") {
				t.Errorf("the token must not be printed: %s", r.Stderr)
			}
		})
	}
}

func TestNotifyWaitsForRetryAfterWhenShort(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t, 429, 202)
	feed.extra[429] = http.Header{"Retry-After": {"7"}}
	sleeps := fakeSleep(t)
	r := runNotify(t, "sh", notifyEnv(t, feed, "PATH="+sleeps.path(t)), "deploy.done")
	if r.Code != 0 {
		t.Fatalf("exit %d: %s", r.Code, r.Stderr)
	}
	if got := sleeps.waited(t); got != "7" {
		t.Errorf("waited %q, want the 7 seconds the feed asked for", got)
	}

	feed = newFakeFeed(t, 429, 202)
	feed.extra[429] = http.Header{"Retry-After": {"120"}}
	sleeps = fakeSleep(t)
	runNotify(t, "sh", notifyEnv(t, feed, "PATH="+sleeps.path(t)), "deploy.done")
	if got := sleeps.waited(t); got != "2" {
		t.Errorf("a Retry-After over 30 seconds is not honoured: waited %q", got)
	}
}

func TestNotifyNoAnswerExits5(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	url := feed.URL
	feed.Close() // nothing listens any more
	sleeps := fakeSleep(t)
	r := runNotify(t, "sh", []string{"PATH=" + sleeps.path(t), "TEAMUP_NOTIFY_URL=" + url + "/api/hooks/tok"}, "deploy.done", "--timeout", "2")
	if r.Code != 5 {
		t.Fatalf("exit %d, want 5: %s", r.Code, r.Stderr)
	}
	if got := sleeps.waited(t); got != "2 5" {
		t.Errorf("waits %q", got)
	}
}

func TestNotifyRefusals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		code int
		want string
	}{
		{404, "replaced or deleted"},
		{401, "secret"},
		{400, "could not read"},
		{413, "too large"},
		{403, "refused"},
	} {
		feed := newFakeFeed(t, tc.code)
		r := runNotify(t, "sh", notifyEnv(t, feed), "deploy.done")
		if r.Code != 4 {
			t.Errorf("%d: exit %d, want 4", tc.code, r.Code)
		}
		if !strings.Contains(r.Stderr, tc.want) {
			t.Errorf("%d: stderr should say %q: %s", tc.code, tc.want, r.Stderr)
		}
		if n := len(feed.Hits()); n != 1 {
			t.Errorf("%d: a refusal is not retried, got %d attempts", tc.code, n)
		}
		if strings.Contains(r.Stderr, "tok_secret123") {
			t.Errorf("%d: the token must not be printed", tc.code)
		}
	}
}

func TestNotifyDuplicateIsSuccess(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t, 200)
	r := runNotify(t, "sh", notifyEnv(t, feed), "deploy.done")
	if r.Code != 0 || !strings.Contains(r.Stdout, "duplicate") {
		t.Errorf("exit %d stdout %q", r.Code, r.Stdout)
	}
}

func TestNotifyNotConfiguredExits3(t *testing.T) {
	t.Parallel()
	r := runNotify(t, "sh", notifyEnv(t, nil), "deploy.done")
	if r.Code != 3 {
		t.Fatalf("exit %d, want 3: %s", r.Code, r.Stderr)
	}
	if !strings.Contains(r.Stderr, "TEAMUP_NOTIFY_URL") {
		t.Errorf("say what to set: %s", r.Stderr)
	}
}

func TestNotifyUsageErrorsExit2(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	for name, args := range map[string][]string{
		"no event":          {},
		"unknown option":    {"deploy.done", "--wat"},
		"missing value":     {"deploy.done", "--version"},
		"bad event":         {"deploy done"},
		"bad event chars":   {"deploy/done"},
		"two events":        {"deploy.done", "build.done"},
		"bad duration":      {"deploy.done", "--duration", "soon"},
		"bad timeout":       {"deploy.done", "--timeout", "0"},
		"header not a pair": {"deploy.done", "--header", "nonsense"},
	} {
		r := runNotify(t, "sh", notifyEnv(t, feed), args...)
		if r.Code != 2 {
			t.Errorf("%s: exit %d, want 2 (%s)", name, r.Code, r.Stderr)
		}
	}
	if n := len(feed.Hits()); n != 0 {
		t.Errorf("a usage error sends nothing, got %d requests", n)
	}
}

func TestNotifyHelpExits0(t *testing.T) {
	t.Parallel()
	r := runNotify(t, "sh", notifyEnv(t, nil), "--help")
	if r.Code != 0 || !strings.Contains(r.Stdout, "usage: teamup-notify") {
		t.Errorf("exit %d stdout %q", r.Code, r.Stdout)
	}
}

func TestNotifyDryRunSendsNothing(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	r := runNotify(t, "sh", notifyEnv(t, feed), "deploy.done", "--project", "p", "--dry-run")
	if r.Code != 0 {
		t.Fatalf("exit %d: %s", r.Code, r.Stderr)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(r.Stdout), &m); err != nil || m["event"] != "deploy.done" || m["project"] != "p" {
		t.Errorf("dry run prints the JSON: %q (%v)", r.Stdout, err)
	}
	if n := len(feed.Hits()); n != 0 {
		t.Errorf("dry run sent %d requests", n)
	}
	// It needs no feed URL either.
	if r := runNotify(t, "sh", notifyEnv(t, nil), "deploy.done", "--dry-run"); r.Code != 0 {
		t.Errorf("dry run without a URL: exit %d", r.Code)
	}
	if strings.Contains(r.Stdout, "tok_secret123") {
		t.Error("dry run must not print the URL")
	}
}

func TestNotifyConfigFileIsParsedNeverRun(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	conf := filepath.Join(dir, "notify.env")
	body := "# a comment\n\n" +
		"TEAMUP_NOTIFY_URL=" + feed.URL + "/api/hooks/fromfile\n" +
		"TEAMUP_NOTIFY_PROJECT=\"from file\"\n" +
		"TEAMUP_NOTIFY_ENVIRONMENT='staging'\n" +
		"TEAMUP_NOTIFY_HEADER=X-Token: abc\n" +
		"OTHER=$(touch " + marker + ")\n" +
		"$(touch " + marker + ")\n" +
		"`touch " + marker + "`\n"
	if err := os.WriteFile(conf, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	r := runNotify(t, "sh", notifyEnv(t, nil, "TEAMUP_NOTIFY_CONFIG="+conf), "deploy.done")
	if r.Code != 0 {
		t.Fatalf("exit %d: %s", r.Code, r.Stderr)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the config file was executed")
	}
	h := feed.Hits()[0]
	if h.Path != "/api/hooks/fromfile" {
		t.Errorf("url from the file: %q", h.Path)
	}
	if h.Header.Get("X-Token") != "abc" {
		t.Errorf("header from the file: %v", h.Header)
	}
	got := h.JSON(t)
	if got["project"] != "from file" || got["environment"] != "staging" {
		t.Errorf("project %v environment %v", got["project"], got["environment"])
	}
}

func TestNotifyPrecedenceFlagsThenEnvironmentThenFile(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	conf := filepath.Join(t.TempDir(), "n.env")
	os.WriteFile(conf, []byte("TEAMUP_NOTIFY_URL="+feed.URL+"/api/hooks/file\nTEAMUP_NOTIFY_PROJECT=file\n"), 0o600)
	env := notifyEnv(t, nil, "TEAMUP_NOTIFY_CONFIG="+conf, "TEAMUP_NOTIFY_URL="+feed.URL+"/api/hooks/env", "TEAMUP_NOTIFY_PROJECT=env")

	runNotify(t, "sh", env, "deploy.done")
	runNotify(t, "sh", env, "deploy.done", "--feed-url", feed.URL+"/api/hooks/flag", "--project", "flag")
	h := feed.Hits()
	if h[0].Path != "/api/hooks/env" || h[0].JSON(t)["project"] != "env" {
		t.Errorf("environment beats the file: %s %v", h[0].Path, h[0].JSON(t)["project"])
	}
	if h[1].Path != "/api/hooks/flag" || h[1].JSON(t)["project"] != "flag" {
		t.Errorf("flags beat the environment: %s %v", h[1].Path, h[1].JSON(t)["project"])
	}
}

func TestNotifySignsTheBody(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl is not installed")
	}
	feed := newFakeFeed(t)
	r := runNotify(t, "sh", notifyEnv(t, feed, "TEAMUP_NOTIFY_SECRET=s3cret key"), "deploy.done", "--text", "sign me")
	if r.Code != 0 {
		t.Fatalf("exit %d: %s", r.Code, r.Stderr)
	}
	h := feed.Hits()[0]
	mac := hmac.New(sha256.New, []byte("s3cret key"))
	mac.Write(h.Body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if got := h.Header.Get("X-TeamUp-Signature"); got != want {
		t.Errorf("signature %q, want %q", got, want)
	}
}

func TestNotifyUnsignedWithoutSecret(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	runNotify(t, "sh", notifyEnv(t, feed), "deploy.done")
	if got := feed.Hits()[0].Header.Get("X-TeamUp-Signature"); got != "" {
		t.Errorf("no secret, no signature: %q", got)
	}
}

func TestNotifySecretWithoutOpensslExits2(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	bin := toolBin(t, notifyTools...) // no openssl
	r := runNotify(t, "sh", []string{"PATH=" + bin, "TEAMUP_NOTIFY_URL=" + feed.URL + "/x", "TEAMUP_NOTIFY_SECRET=k"}, "deploy.done")
	if r.Code != 2 || !strings.Contains(r.Stderr, "openssl") {
		t.Errorf("exit %d: %s", r.Code, r.Stderr)
	}
	if n := len(feed.Hits()); n != 0 {
		t.Errorf("nothing is sent unsigned when a secret was given: %d", n)
	}
}

// The URL carries the feed's secret token and a header may carry a key: neither
// may be in the arguments of any process, where `ps` shows them to everybody.
func TestNotifyKeepsURLAndHeaderOutOfArguments(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	bin := toolBin(t, append(append([]string{}, notifyTools...), opensslIfAny()...)...)
	real, _ := exec.LookPath("curl")
	argsLog := filepath.Join(t.TempDir(), "curl-args")
	_ = os.Remove(filepath.Join(bin, "curl"))
	fake := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '" + argsLog + "'\nexec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	r := runNotify(t, "sh", []string{
		"PATH=" + bin,
		"TEAMUP_NOTIFY_URL=" + feed.URL + "/api/hooks/tok_secret123",
		"TEAMUP_NOTIFY_HEADER=X-Api-Key: header_secret_456",
	}, "deploy.done")
	if r.Code != 0 {
		t.Fatalf("exit %d: %s", r.Code, r.Stderr)
	}
	args, _ := os.ReadFile(argsLog)
	if len(args) == 0 {
		t.Fatal("the fake curl was not used")
	}
	for _, secret := range []string{"tok_secret123", "header_secret_456", feed.URL, "X-Api-Key"} {
		if strings.Contains(string(args), secret) {
			t.Errorf("%q is in curl's arguments:\n%s", secret, args)
		}
	}
	// It did arrive, so it went through the config on standard input.
	h := feed.Hits()[0]
	if h.Path != "/api/hooks/tok_secret123" || h.Header.Get("X-Api-Key") != "header_secret_456" {
		t.Errorf("path %q, headers %v", h.Path, h.Header)
	}
}

// The signing key is as secret as the URL: it may not be in the arguments of
// openssl, or of any process, where `ps` shows it to everybody on the machine.
// The signature is still right for any key: one longer than a SHA-256 block,
// one whose bytes become zero when padded, and one that is not ASCII.
func TestNotifyKeepsTheSigningKeyOutOfArguments(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("openssl"); err != nil {
		t.Skip("openssl is not installed")
	}
	shells := []string{"sh"}
	if dash, err := exec.LookPath("dash"); err == nil {
		shells = append(shells, dash)
	}
	keys := []string{
		"sig_key_789",
		"6666\\\\" + `\` + "%s%d sig_key_789",
		strings.Repeat("sig_key_789-", 9), // 108 bytes: hashed first
		"sig_key_789 ключ",
	}
	for _, shell := range shells {
		for _, key := range keys {
			feed := newFakeFeed(t)
			bin := toolBin(t, append(append([]string{}, notifyTools...), "openssl")...)
			argsLog := filepath.Join(t.TempDir(), "args")
			for _, tool := range []string{"openssl", "curl"} {
				real, _ := exec.LookPath(tool)
				_ = os.Remove(filepath.Join(bin, tool))
				fake := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '" + argsLog + "'\nexec '" + real + "' \"$@\"\n"
				if err := os.WriteFile(filepath.Join(bin, tool), []byte(fake), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			r := runNotify(t, shell, []string{
				"PATH=" + bin,
				"TEAMUP_NOTIFY_URL=" + feed.URL + "/api/hooks/tok_secret123",
				"TEAMUP_NOTIFY_SECRET=" + key,
			}, "deploy.done", "--text", "sign me")
			if r.Code != 0 {
				t.Fatalf("%s, key %q: exit %d: %s", shell, key, r.Code, r.Stderr)
			}
			args, _ := os.ReadFile(argsLog)
			if !strings.Contains(string(args), "dgst") {
				t.Fatalf("%s: the fake openssl was not used:\n%s", shell, args)
			}
			if strings.Contains(string(args), "sig_key_789") {
				t.Errorf("%s: the signing key is in a process's arguments:\n%s", shell, args)
			}
			h := feed.Hits()[0]
			mac := hmac.New(sha256.New, []byte(key))
			mac.Write(h.Body)
			if got, want := h.Header.Get("X-TeamUp-Signature"), "sha256="+hex.EncodeToString(mac.Sum(nil)); got != want {
				t.Errorf("%s, key %q: signature %q, want %q", shell, key, got, want)
			}
		}
	}
}

func TestNotifyRunsUnderDash(t *testing.T) {
	t.Parallel()
	dash, err := exec.LookPath("dash")
	if err != nil {
		t.Skip("dash is not installed")
	}
	feed := newFakeFeed(t)
	r := runNotify(t, dash, notifyEnv(t, feed), "deploy.done", "--text", "a \"q\"\nb", "--duration", "9")
	if r.Code != 0 {
		t.Fatalf("exit %d: %s", r.Code, r.Stderr)
	}
	if got := feed.Hits()[0].JSON(t)["text"]; got != "a \"q\"\nb" {
		t.Errorf("text %q", got)
	}
}

func TestNotifyCleansUpItsTemporaryFiles(t *testing.T) {
	t.Parallel()
	feed := newFakeFeed(t)
	tmp := t.TempDir()
	env := append(notifyEnv(t, feed), "HOME="+t.TempDir(), "TMPDIR="+tmp)
	cmd := exec.Command("sh", "teamup-notify", "deploy.done")
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	left, _ := os.ReadDir(tmp)
	if len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

func TestEmbeddedNotifyIsTheScript(t *testing.T) {
	t.Parallel()
	disk, err := os.ReadFile("teamup-notify")
	if err != nil {
		t.Fatal(err)
	}
	if string(TeamupNotify) != string(disk) {
		t.Error("scripts.TeamupNotify is not scripts/teamup-notify")
	}
	if !strings.HasPrefix(string(TeamupNotify), "#!/bin/sh\n") {
		t.Error("it must be a POSIX sh script")
	}
	if strings.Contains(string(TeamupNotify), "\u2014") {
		t.Error("no em dash")
	}
}
