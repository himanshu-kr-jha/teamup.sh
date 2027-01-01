package virusscan_test

// The virus scanner in the production stack and in the tests
// (.scratch/mail/spec.md, section 11, "The scanner" and "How the tests run
// ClamAV"), written before the build: the compose file as docker compose
// reads it, the configuration files as clamd reads them. They are here, not
// beside the scripts, because CI's Go job runs this package, and because the
// client's own limits are written for these settings.

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/teamup/teamup/internal/virusscan"
)

const clamavImage = "clamav/clamav:1.4.7_base@sha256:6a9f4d117ac4a9714276effa0ef72e9569c70960c3c97a290d891832f02685c7"

// confValues reads a ClamAV configuration file: each setting's values, in
// order, comments and blank lines left out.
func confValues(t *testing.T, path string) map[string][]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	out := map[string][]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, _ := strings.Cut(line, " ")
		out[k] = append(out[k], strings.TrimSpace(v))
	}
	return out
}

func expectConf(t *testing.T, file string, got map[string][]string, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if vals := got[k]; len(vals) != 1 || vals[0] != v {
			t.Errorf("%s: %s is %q once, got %q", file, k, v, vals)
		}
	}
}

// One clamav service from the pinned image, behind its own profile, on a
// network of its own that only the app and the engine share, publishing no
// port; 3 GiB, the official minimum; its signatures on a volume; the
// milter on; freshclam every 6 hours. A plain deploy neither starts it nor
// needs a new setting.
func TestClamAVRunsPinnedOnItsOwnNetworkBehindItsProfile(t *testing.T) {
	c, raw := readCompose(t, "../../docker-compose.prod.yml")
	svc, ok := c.Services["clamav"]
	if !ok {
		t.Fatal("docker-compose.prod.yml has a clamav service")
	}
	if img, _ := svc["image"].(string); img != clamavImage {
		t.Errorf("clamav runs %s, got %q", clamavImage, img)
	}
	if got := strs(svc["profiles"]); len(got) != 1 || got[0] != "clamav" {
		t.Errorf("clamav is in the profile clamav alone, got %v", got)
	}
	if ports := svc["ports"]; ports != nil {
		t.Errorf("clamd's socket has no authentication: nothing is published, got %v", ports)
	}
	if nets := strs(dig(svc, "networks")); len(nets) != 1 || nets[0] != "clamav" {
		t.Errorf("clamav is on its own network only, got %v", nets)
	}
	for _, name := range []string{"teamup", "stalwart"} {
		nets, _ := dig(c.Services[name], "networks").(map[string]any)
		if _, on := nets["clamav"]; !on {
			t.Errorf("%s reaches the scanner on the clamav network: %s", name, yamlString(nets))
		}
		if _, on := nets["default"]; !on {
			t.Errorf("%s stays on the compose network too: %s", name, yamlString(nets))
		}
	}
	for name, s := range c.Services {
		if name == "clamav" || name == "teamup" || name == "stalwart" {
			continue
		}
		if nets, ok := dig(s, "networks").(map[string]any); ok {
			if _, on := nets["clamav"]; on {
				t.Errorf("%s is on the clamav network", name)
			}
		}
		if m, ok := dig(s, "depends_on").(map[string]any); ok {
			if _, on := m["clamav"]; on {
				t.Errorf("%s depends on the scanner, so a plain up would need it", name)
			}
		}
	}
	if dep := dig(c.Services["teamup"], "depends_on", "clamav"); dep != nil {
		t.Errorf("the app does not depend on the scanner")
	}
	if mem := yamlString(dig(svc, "deploy", "resources", "limits", "memory")); !strings.Contains(mem, "3G") {
		t.Errorf("clamav has a 3 GiB memory limit, got %s", mem)
	}
	if mem := yamlString(dig(svc, "deploy", "resources", "reservations", "memory")); !strings.Contains(mem, "1536M") {
		t.Errorf("clamav reserves 1.5 GiB, got %s", mem)
	}
	if pids := dig(svc, "deploy", "resources", "limits", "pids"); pids == nil {
		t.Errorf("clamav has a process limit, as every service")
	}
	if !has(strs(svc["security_opt"]), "no-new-privileges:true") {
		t.Errorf("clamav has no-new-privileges, as every service")
	}
	e := env(svc)
	if e["CLAMAV_NO_MILTERD"] != "false" {
		t.Errorf("the image starts clamav-milter only with CLAMAV_NO_MILTERD=false, got %q", e["CLAMAV_NO_MILTERD"])
	}
	// The image's start script passes --checks from FRESHCLAM_CHECKS (default
	// 1), which overrides Checks in freshclam.conf.
	if e["FRESHCLAM_CHECKS"] != "4" {
		t.Errorf("freshclam checks 4 times a day (owner decision 5 of 31 December), got %q", e["FRESHCLAM_CHECKS"])
	}
	if _, set := e["CLAMAV_NO_FRESHCLAMD"]; set {
		t.Errorf("production's freshclam runs")
	}
	if vols := strs(svc["volumes"]); !has(vols, "clamav-db:/var/lib/clamav") {
		t.Errorf("the signatures live on the volume clamav-db, got %v", vols)
	}
	if _, ok := c.Volumes["clamav-db"]; !ok {
		t.Errorf("the volume clamav-db is declared")
	}
	text := serviceText(raw, "clamav")
	for _, file := range []string{"clamd.conf", "clamav-milter.conf", "freshclam.conf"} {
		if !regexp.MustCompile(`target: /etc/clamav/` + regexp.QuoteMeta(file)).MatchString(text) {
			t.Errorf("clamav is given TeamUp's %s at /etc/clamav/%s", file, file)
		}
		if !strings.Contains(raw, "file: ./scripts/clamav/"+file) {
			t.Errorf("the config %s comes from scripts/clamav/%s", file, file)
		}
	}
	if regexp.MustCompile(`\$\{(CLAMAV|TEAMUP_CLAM|TEAMUP_VIRUS)[A-Z_]*:\?`).MatchString(raw) {
		t.Errorf("no scanner setting is required: a server without the scanner deploys with its .env as it is")
	}
	app := env(c.Services["teamup"])
	if app["TEAMUP_CLAMD_ADDR"] != "${TEAMUP_CLAMD_ADDR:-}" || app["TEAMUP_CLAMAV_MILTER"] != "${TEAMUP_CLAMAV_MILTER:-}" {
		t.Errorf("the app's scanner addresses are empty unless .env sets them: %q %q", app["TEAMUP_CLAMD_ADDR"], app["TEAMUP_CLAMAV_MILTER"])
	}
	deploy, err := os.ReadFile("../../scripts/deploy.sh")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(deploy), "--profile clamav") || strings.Contains(string(deploy), "COMPOSE_PROFILES=mail,clamav") {
		t.Errorf("deploy.sh never turns the scanner on; the server's .env does")
	}
}

// TeamUp's own clamd.conf, clamav-milter.conf and freshclam.conf hold the
// values the spec gives.
func TestClamAVConfigurationAsTheSpecSays(t *testing.T) {
	clamd := confValues(t, "../../scripts/clamav/clamd.conf")
	expectConf(t, "clamd.conf", clamd, map[string]string{
		"TCPSocket": "3310", "StreamMaxLength": "260M", "MaxFileSize": "260M", "MaxScanSize": "1024M",
		"MaxRecursion": "17", "MaxFiles": "10000", "MaxScanTime": "120000",
		"AlertExceedsMax": "no", "AlertEncrypted": "no", "AlertEncryptedArchive": "no", "AlertEncryptedDoc": "no",
		"ConcurrentDatabaseReload": "no", "MaxThreads": "4", "ReadTimeout": "180",
		"DatabaseDirectory": "/var/lib/clamav",
		// The image's start script waits for this socket before it starts the milter.
		"LocalSocket": "/tmp/clamd.sock",
	})
	if _, on := clamd["TCPAddr"]; on {
		t.Errorf("clamd listens on every address of its own network; the network is what keeps it private")
	}
	expectConf(t, "clamav-milter.conf", confValues(t, "../../scripts/clamav/clamav-milter.conf"), map[string]string{
		"MilterSocket": "inet:7357", "ClamdSocket": "tcp:127.0.0.1:3310",
		"OnClean": "Accept", "OnInfected": "Reject", "OnFail": "Defer",
		"RejectMsg": `"Message refused: it carries a virus (%v)."`, "AddHeader": "Replace",
		"MaxFileSize": "40M", "ReadTimeout": "180",
	})
	expectConf(t, "freshclam.conf", confValues(t, "../../scripts/clamav/freshclam.conf"), map[string]string{
		"Checks": "4", "DatabaseMirror": "database.clamav.net", "TestDatabases": "yes",
		"NotifyClamd": "/etc/clamav/clamd.conf",
	})
	if _, on := confValues(t, "../../scripts/clamav/freshclam.conf")["PrivateMirror"]; on {
		t.Errorf("no private mirror yet (spec, \"Not in stage 11\")")
	}
}

// The tests run the same image and the same configuration files, with one
// signature that matches the EICAR string and no committed file holding it.
func TestTestScannerIsProductions(t *testing.T) {
	script, err := os.ReadFile("../../scripts/clamav/test-clamav.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "IMAGE="+clamavImage+"\n") {
		t.Errorf("test-clamav.sh runs %s", clamavImage)
	}
	for _, file := range []string{"clamd.conf", "clamav-milter.conf"} {
		if !strings.Contains(string(script), `"$HERE/`+file+`"`) && !strings.Contains(string(script), "$HERE/"+file) {
			t.Errorf("test-clamav.sh gives the container the production %s", file)
		}
	}
	if strings.Contains(string(script), "freshclam --") || strings.Contains(string(script), "/init") {
		t.Errorf("the test scanner never downloads signatures, nor runs the image's start script, which would")
	}
	entries, err := os.ReadDir("../../scripts/clamav/test-db")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "teamup-test.ndb" {
		t.Fatalf("the test database is teamup-test.ndb alone, got %v", entries)
	}
	ndb, err := os.ReadFile("../../scripts/clamav/test-db/teamup-test.ndb")
	if err != nil {
		t.Fatal(err)
	}
	// Name:TargetType:Offset:HexSignature, the hex of the 68-byte EICAR string.
	eicarHex := "58354f2150254041505b345c505a58353428505e2937434329377d2445494341522d5354414e444152442d414e544956495255532d544553542d46494c452124482b482a"
	if got := strings.TrimSpace(string(ndb)); got != "TeamUp.Test.EICAR:0:*:"+eicarHex {
		t.Errorf("one body signature for the EICAR string, got %q", got)
	}
	if strings.Contains(string(ndb), "EICAR-STANDARD") {
		t.Errorf("the EICAR string itself is never committed")
	}
	env, err := os.ReadFile("../../web/e2e/test-services.env")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"E2E_CLAMD_PORT=$((_base + 78))", "E2E_CLAMAV_MILTER_PORT=$((_base + 79))",
		"TEAMUP_TEST_CLAMD=127.0.0.1:$E2E_CLAMD_PORT", "TEAMUP_TEST_CLAMAV_MILTER=$E2E_SERVICES_PREFIX-clamav:7357"} {
		if !strings.Contains(string(env), want) {
			t.Errorf("test-services.env sets %s", want)
		}
	}
	services, err := os.ReadFile("../../scripts/test-services.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(services), "scripts/clamav/test-clamav.sh") {
		t.Errorf("test-services.sh up starts the scanner")
	}
}

// The client's defaults agree with clamd's own settings: no more scans at
// once than clamd has threads, a wait as long as clamd's and the milter's,
// and chunks clamd takes.
func TestClientMatchesClamdConf(t *testing.T) {
	clamd := confValues(t, "../../scripts/clamav/clamd.conf")
	o := virusscan.DefaultOptions()
	if got := fmt.Sprint(o.MaxConcurrent); clamd["MaxThreads"][0] != got {
		t.Errorf("at most MaxThreads (%s) scans at once, the client allows %s", clamd["MaxThreads"][0], got)
	}
	if got := fmt.Sprint(int(o.Timeout.Seconds())); clamd["ReadTimeout"][0] != got {
		t.Errorf("the client waits as long as clamd's ReadTimeout (%s s), %s s", clamd["ReadTimeout"][0], got)
	}
	if o.ConnectTimeout.Seconds() != 5 || o.ChunkSize != 256<<10 {
		t.Errorf("connect within 5 s, 256 KiB chunks: %+v", o)
	}
}

// ── The compose file, read as docker compose reads it ─────────────────────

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
