package scripts

// Call recording in the production stack (.scratch/call-recording-live/spec.md,
// AC-F, G5, I1, I2), written before the build. The compose files are read as
// YAML, the way docker compose reads them, and the docs as text.

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type composeFile struct {
	Services map[string]map[string]any `yaml:"services"`
	Volumes  map[string]any            `yaml:"volumes"`
}

func readCompose(t *testing.T, path string) (composeFile, string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var c composeFile
	if err := yaml.Unmarshal(raw, &c); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return c, string(raw)
}

func egressService(t *testing.T, c composeFile, file string) map[string]any {
	t.Helper()
	svc, ok := c.Services["livekit-egress"]
	if !ok {
		t.Fatalf("%s has no livekit-egress service", file)
	}
	return svc
}

// dig walks nested maps by key.
func dig(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func strs(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func has(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// env is a service's environment, written as a map or as a list of K=V.
func env(svc map[string]any) map[string]string {
	out := map[string]string{}
	switch e := svc["environment"].(type) {
	case map[string]any:
		for k, v := range e {
			if v != nil {
				out[k] = fmt.Sprint(v)
			}
		}
	case []any:
		for _, x := range e {
			if s, ok := x.(string); ok {
				k, v, _ := strings.Cut(s, "=")
				out[k] = v
			}
		}
	}
	return out
}

func yamlString(v any) string {
	b, _ := yaml.Marshal(v)
	return string(b)
}

// serviceText is the raw text of one service's block, comments included.
func serviceText(raw, name string) string {
	start := strings.Index(raw, "\n  "+name+":")
	if start < 0 {
		return ""
	}
	rest := raw[start+1:]
	next := regexp.MustCompile(`\n  [a-z][a-z0-9-]*:\s*\n`).FindStringIndex(rest[len(name)+3:])
	if next == nil {
		return rest
	}
	return rest[:len(name)+3+next[0]]
}

// F1.
func TestProductionComposeRunsAPinnedLimitedEgress(t *testing.T) {
	c, _ := readCompose(t, "../docker-compose.prod.yml")
	eg := egressService(t, c, "docker-compose.prod.yml")

	image, _ := eg["image"].(string)
	if !regexp.MustCompile(`^livekit/egress:v\d+\.\d+\.\d+@sha256:[0-9a-f]{64}$`).MatchString(image) {
		t.Errorf("pinned by tag and digest, as every other image: %q", image)
	}
	if eg["restart"] != "unless-stopped" {
		t.Errorf("restart: unless-stopped, got %v", eg["restart"])
	}
	if _, ok := eg["ports"]; ok {
		t.Errorf("no published ports: %v", eg["ports"])
	}
	if !has(strs(eg["profiles"]), "recording") {
		t.Errorf("in the recording profile, so a plain deploy does not start it: %v", eg["profiles"])
	}
	if !has(strs(eg["security_opt"]), "no-new-privileges:true") {
		t.Errorf("no-new-privileges, as every service: %v", eg["security_opt"])
	}
	limits := dig(eg, "deploy", "resources", "limits")
	if cpus := dig(limits, "cpus"); cpus != "2" {
		t.Errorf("cpus: '2', got %v", cpus)
	}
	if mem := dig(limits, "memory"); mem != "3G" {
		t.Errorf("memory: 3G, got %v", mem)
	}
	if pids, ok := dig(limits, "pids").(int); !ok || pids <= 0 {
		t.Errorf("a process limit: %v", dig(limits, "pids"))
	}
	if eg["healthcheck"] == nil {
		t.Errorf("a healthcheck on its health port (F4)")
	}
}

// F2.
func TestOnlyEgressGetsSysAdmin(t *testing.T) {
	c, raw := readCompose(t, "../docker-compose.prod.yml")
	eg := egressService(t, c, "docker-compose.prod.yml")
	if !has(strs(eg["cap_add"]), "SYS_ADMIN") {
		t.Errorf("headless Chrome needs SYS_ADMIN: %v", eg["cap_add"])
	}
	for name, svc := range c.Services {
		if name != "livekit-egress" && has(strs(svc["cap_add"]), "SYS_ADMIN") {
			t.Errorf("%s must not have SYS_ADMIN", name)
		}
	}
	text := serviceText(raw, "livekit-egress")
	if !regexp.MustCompile(`(?i)#.*(chrome|chromium)`).MatchString(text) {
		t.Errorf("a comment says why Egress differs from the rest (Chrome): %q", text)
	}
}

// F3.
func TestEgressConfigTakesSecretsFromEnvOnly(t *testing.T) {
	c, _ := readCompose(t, "../docker-compose.prod.yml")
	eg := egressService(t, c, "docker-compose.prod.yml")
	body := env(eg)["EGRESS_CONFIG_BODY"]
	if body == "" {
		t.Fatalf("EGRESS_CONFIG_BODY is set: %v", eg["environment"])
	}
	for _, want := range []string{
		"${LIVEKIT_API_KEY:?", "${LIVEKIT_API_SECRET:?", "${REDIS_PASSWORD:?",
		"ws_url: ws://livekit:7880", "health_port:", "cpu_cost:",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the config has %q: %s", want, body)
		}
	}
	for _, secret := range []string{"FILES_SECRET", "MINIO_SECRET", "AWS_SECRET", "FILES_ACCESS", "MINIO_ACCESS"} {
		if strings.Contains(yamlString(eg), secret) {
			t.Errorf("no storage secret in compose; the app passes it per request: %s", secret)
		}
	}
	mounted := false
	for _, v := range strs(eg["volumes"]) {
		mounted = mounted || strings.HasPrefix(v, "egress-tmp:")
	}
	if !mounted {
		t.Errorf("temporary files on the egress-tmp volume: %v", eg["volumes"])
	}
	if _, ok := c.Volumes["egress-tmp"]; !ok {
		t.Errorf("egress-tmp is a named volume: %v", c.Volumes)
	}
}

// F5.
func TestRecordingSettingsAreInComposeAndOffByDefault(t *testing.T) {
	c, _ := readCompose(t, "../docker-compose.prod.yml")
	app := env(c.Services["teamup"])
	defaults := map[string]string{
		"TEAMUP_RECORDING_ENABLED":        "false",
		"TEAMUP_RECORDING_MAX_CONCURRENT": "1",
		"TEAMUP_RECORDING_MAX_MINUTES":    "180",
	}
	for k, want := range defaults {
		v, ok := app[k]
		if !ok {
			t.Errorf("the app has %s", k)
			continue
		}
		// Either the value itself or ${SOMETHING:-value}.
		if v != want && !regexp.MustCompile(`^\$\{[A-Z_]+:-`+regexp.QuoteMeta(want)+`\}$`).MatchString(v) {
			t.Errorf("%s defaults to %s in production, got %q", k, want, v)
		}
	}
	example, err := os.ReadFile("../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	for k := range defaults {
		if !regexp.MustCompile(`(?m)^#?\s*` + k + `=`).Match(example) {
			t.Errorf(".env.example names %s", k)
		}
	}
}

// F7.
func TestDevAndProdComposeUseTheSameEgressImage(t *testing.T) {
	prod, _ := readCompose(t, "../docker-compose.prod.yml")
	dev, _ := readCompose(t, "../docker-compose.yml")
	p := egressService(t, prod, "docker-compose.prod.yml")
	d := egressService(t, dev, "docker-compose.yml")
	if p["image"] != d["image"] {
		t.Errorf("development runs what ships: dev %v, prod %v", d["image"], p["image"])
	}
	body := env(d)["EGRESS_CONFIG_BODY"]
	for _, want := range []string{"ws_url: ws://livekit:7880", "health_port:", "cpu_cost:"} {
		if !strings.Contains(body, want) {
			t.Errorf("the dev config has the same shape (%q): %s", want, body)
		}
	}
}

// F8.
func TestAPlainDeployDoesNotStartTheRecorder(t *testing.T) {
	c, _ := readCompose(t, "../docker-compose.prod.yml")
	egressService(t, c, "docker-compose.prod.yml")
	for name, svc := range c.Services {
		if name == "livekit-egress" {
			continue
		}
		deps := dig(svc, "depends_on")
		if m, ok := deps.(map[string]any); ok {
			if _, on := m["livekit-egress"]; on {
				t.Errorf("%s depends on the recorder, so a plain up would need it", name)
			}
		}
		if has(strs(deps), "livekit-egress") {
			t.Errorf("%s depends on the recorder", name)
		}
	}
	deploy, err := os.ReadFile("deploy.sh")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(deploy), "--profile recording") {
		t.Errorf("deploy.sh must not turn the recorder on; the server's .env does, with COMPOSE_PROFILES=recording")
	}
}

// section is one "### Title" section of a Markdown file, up to the next heading
// of the same or a higher level.
func section(t *testing.T, path, title string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	start := strings.Index(text, "\n"+title+"\n")
	if start < 0 {
		t.Fatalf("%s has no %q section", path, title)
	}
	level := strings.Count(strings.Fields(title)[0], "#")
	rest := text[start+len(title)+2:]
	end := regexp.MustCompile(`\n#{1,` + string(rune('0'+level)) + `} `).FindStringIndex(rest)
	if end == nil {
		return rest
	}
	return rest[:end[0]]
}

// F11, I1.
func TestTheDeploymentDocsSayHowToTurnRecordingOn(t *testing.T) {
	s := section(t, "../docs/DEPLOYMENT.md", "### Recording")
	for _, want := range []string{
		"COMPOSE_PROFILES=recording", "TEAMUP_RECORDING_ENABLED=true", "TEAMUP_RECORDING_MAX_CONCURRENT",
		"4 vCPU", "8 GB", "recording server", "Organization settings", "90 days",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the Recording section says %q", want)
		}
	}
	if strings.Contains(s, "Recording is not available in this stack") {
		t.Errorf("the old 'not available' text is rewritten")
	}
}

// G5, I1.
func TestTheDeploymentDocsGiveTheVersionDeleteSteps(t *testing.T) {
	s := section(t, "../docs/DEPLOYMENT.md", "### Recording")
	for _, want := range []string{
		"teamup-files", "s3:ListBucketVersions", "s3:DeleteObjectVersion",
		"arn:aws:s3:::teamup-cognecto-files/org-*/recordings/*", "org-*/recordings/*", "IAM",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("the AWS console steps name %q", want)
		}
	}
	if !regexp.MustCompile(`(?m)^\s*1\. `).MatchString(s) {
		t.Errorf("the console steps are numbered, for the owner to follow")
	}
}

// I2.
func TestBuildAndDeploySaysARecordingHoldsTheDeploy(t *testing.T) {
	raw, err := os.ReadFile("../docs/BUILD-AND-DEPLOY.md")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?i)recording[^.\n]*(hold|wait)|(hold|wait)[^.\n]*recording`).Match(raw) {
		t.Errorf("BUILD-AND-DEPLOY.md says a running recording holds a deploy like a call does")
	}
}

// An empty FILES_ACCESS_KEY= line means the instance's IAM role, so the app
// must get it empty, not the MinIO container's key: ":-" would fall back on
// empty, "-" only when the line is missing.
func TestAnEmptyFilesKeyReachesTheAppEmpty(t *testing.T) {
	c, _ := readCompose(t, "../docker-compose.prod.yml")
	e := env(c.Services["teamup"])
	for name, want := range map[string]string{
		"TEAMUP_MINIO_ACCESS_KEY": "${FILES_ACCESS_KEY-${MINIO_ACCESS_KEY}}",
		"TEAMUP_MINIO_SECRET_KEY": "${FILES_SECRET_KEY-${MINIO_SECRET_KEY}}",
	} {
		if e[name] != want {
			t.Errorf("%s = %q, want %q", name, e[name], want)
		}
	}
}

// Web push. Production signed every push with the built-in subject because
// compose passed no TEAMUP_VAPID_* at all, and Apple refused it. The subject
// and keys now reach the app from .env, each optional: an empty one means the
// app's own choice (the subject from TEAMUP_BASE_URL, the wizard's keys), so a
// .env with none of these lines changes nothing.
func TestWebPushSettingsReachTheAppAndAreOptional(t *testing.T) {
	c, _ := readCompose(t, "../docker-compose.prod.yml")
	e := env(c.Services["teamup"])
	for name, want := range map[string]string{
		"TEAMUP_VAPID_SUBJECT":     "${VAPID_SUBJECT:-}",
		"TEAMUP_VAPID_PUBLIC_KEY":  "${VAPID_PUBLIC_KEY:-}",
		"TEAMUP_VAPID_PRIVATE_KEY": "${VAPID_PRIVATE_KEY:-}",
	} {
		if e[name] != want {
			t.Errorf("%s = %q, want %q", name, e[name], want)
		}
	}
	for _, doc := range []string{"../.env.example", "../docs/DEPLOYMENT.md"} {
		raw, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "VAPID_SUBJECT") {
			t.Errorf("%s does not say how to set the web push subject", doc)
		}
	}
}
