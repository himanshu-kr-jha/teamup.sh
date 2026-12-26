package feeds

import (
	"strings"
	"testing"
	"time"
)

func TestStatusSynonymsAreReadAndAnythingElseIsIgnored(t *testing.T) {
	cases := map[string]string{
		"success": "success", "SUCCEEDED": "success", "successful": "success", "ok": "success", "passed": "success", "pass": "success",
		"failure": "failure", "failed": "failure", "fail": "failure", "error": "failure", "Errored": "failure",
		"cancelled": "cancelled", "canceled": "cancelled", "aborted": "cancelled", "stopped": "cancelled",
		"running": "running", "in_progress": "running", "in-progress": "running", "started": "running",
		"pending": "pending", "queued": "pending", "waiting": "pending", "booked": "pending",
		"warning": "warning", "info": "info",
		"green": "", "": "", " ok ": "success",
	}
	for given, want := range cases {
		if got := readStatus(given); got != want {
			t.Errorf("status %q: want %q, got %q", given, want, got)
		}
	}
}

func TestWithNoStatusTheCatalogueOrTheEventsLastPartDecides(t *testing.T) {
	cases := map[string]string{
		"deploy.done":    "success",
		"deploy.booked":  "pending",
		"build.started":  "running",
		"rollback.done":  "success",
		"quota.exceeded": "warning",
		"image.pulled":   "info",
		"db.failed":      "failure",
		"db.failure":     "failure",
		"db.error":       "failure",
		"db.done":        "success",
		"db.succeeded":   "success",
		"db.success":     "success",
		"db.started":     "running",
		"db.migrated":    "info",
		"build.weird":    "info",
		"test":           "info",
	}
	for event, want := range cases {
		c := Card{Event: event}
		Normalise(&c)
		if c.Status != want {
			t.Errorf("%s: want %q, got %q", event, want, c.Status)
		}
	}
	given := Card{Event: "deploy.done", Status: "failed"}
	Normalise(&given)
	if given.Status != "failure" {
		t.Errorf("a status given wins over the catalogue: %q", given.Status)
	}
}

func TestOnlyFailuresAndRollbacksAlert(t *testing.T) {
	cases := []struct {
		event, status string
		alert         bool
	}{
		{"deploy.failed", "", true},
		{"build.failed", "", true},
		{"deploy.done", "", false},
		{"rollback.done", "", true},
		{"rollback.failed", "", true},
		{"scan.done", "warning", false},
		{"scan.failed", "", true},
		{"anything.custom", "error", true},
		{"build.cancelled", "", false},
	}
	for _, tc := range cases {
		c := Card{Event: tc.event, Status: tc.status}
		Normalise(&c)
		if c.Alert != tc.alert {
			t.Errorf("%s (%s): alert want %v, got %v", tc.event, tc.status, tc.alert, c.Alert)
		}
	}
}

func TestTitlesWhenThePayloadGivesNone(t *testing.T) {
	cases := []struct {
		name string
		card Card
		want string
	}{
		{"build with a pipeline", Card{Event: "build.done", Pipeline: &Pipeline{Name: "build-and-push"}}, "build-and-push passed"},
		{"build failed", Card{Event: "build.failed", Pipeline: &Pipeline{Name: "build-and-push"}}, "build-and-push failed"},
		{"build without a name", Card{Event: "build.started"}, "Build started"},
		{"task names the task", Card{Event: "task.failed", Pipeline: &Pipeline{Name: "build-and-push", Task: "unit-tests"}}, "unit-tests failed"},
		{"deploy", Card{Event: "deploy.done", Version: "1.4.2", Environment: "production"}, "Deployed 1.4.2 to production"},
		{"deploy without environment", Card{Event: "deploy.failed", Version: "1.4.2"}, "Deploy failed 1.4.2"},
		{"rollback", Card{Event: "rollback.done", Version: "1.4.1"}, "Rolled back to 1.4.1"},
		{"rollback with environment", Card{Event: "rollback.done", Version: "1.4.1", Environment: "production"}, "Rolled back to 1.4.1 in production"},
		{"image", Card{Event: "image.pushed", Image: &Image{Repository: "library/billing-api", Tag: "1.4.2"}}, "Image pushed library/billing-api:1.4.2"},
		{"image by digest", Card{Event: "image.deleted", Image: &Image{Repository: "library/billing-api", Digest: "sha256:954b378c375d852eb3c63ab88978f640"}}, "Image deleted library/billing-api@sha256:954b378c375d"},
		{"scan", Card{Event: "scan.done", Image: &Image{Repository: "library/billing-api", Tag: "1.4.2"}}, "Scan finished"},
		{"unknown", Card{Event: "db.migrated"}, "db.migrated"},
		{"given", Card{Event: "deploy.done", Title: "  Shipped it  "}, "Shipped it"},
	}
	for _, tc := range cases {
		c := tc.card
		Normalise(&c)
		if c.Title != tc.want {
			t.Errorf("%s: want %q, got %q", tc.name, tc.want, c.Title)
		}
	}
}

func TestTheSummaryAndTheMessageContent(t *testing.T) {
	c := Card{Event: "build.failed", Project: "billing-api", Pipeline: &Pipeline{Name: "build-and-push"}, Text: "Tasks Completed: 3 (Failed: 1, Cancelled 0), Skipped: 0"}
	Normalise(&c)
	if got := Summary(c); got != "billing-api: build-and-push failed" {
		t.Errorf("summary: %q", got)
	}
	if got := Content(c); got != "billing-api: build-and-push failed\nTasks Completed: 3 (Failed: 1, Cancelled 0), Skipped: 0" {
		t.Errorf("content: %q", got)
	}
	plain := Card{Event: "db.migrated"}
	Normalise(&plain)
	if Summary(plain) != "db.migrated" || Content(plain) != "db.migrated" {
		t.Errorf("no project, no text: %q %q", Summary(plain), Content(plain))
	}
	long := Card{Event: "x.y", Text: strings.Repeat("a", 5000)}
	Normalise(&long)
	if n := len([]rune(Content(long))); n > 4000 {
		t.Errorf("content is cut to 4000: %d", n)
	}
}

func TestTheChangeKey(t *testing.T) {
	cases := []struct {
		card Card
		want string
	}{
		{Card{Event: "build.done", Commit: "a1b2c3d", Project: "billing-api", Version: "1.4.2"}, "commit:a1b2c3d"},
		{Card{Event: "deploy.done", Project: "billing-api", Version: "1.4.2"}, "version:billing-api@1.4.2"},
		{Card{Event: "deploy.done", Version: "1.4.2"}, ""},
		{Card{Event: "deploy.done", Project: "billing-api"}, ""},
	}
	for _, tc := range cases {
		c := tc.card
		Normalise(&c)
		if c.ChangeKey != tc.want {
			t.Errorf("%+v: want %q, got %q", tc.card, tc.want, c.ChangeKey)
		}
	}
}

func TestKinds(t *testing.T) {
	cases := map[string]string{
		"build.done": "build", "task.failed": "build",
		"image.pushed": "image", "scan.done": "image", "replication.failed": "image", "quota.warning": "image", "retention.done": "image",
		"deploy.done": "deploy", "rollback.done": "deploy",
		"test": "plain", "db.migrated": "plain", "builder.done": "plain",
	}
	for event, want := range cases {
		c := Card{Event: event}
		Normalise(&c)
		if c.Kind != want {
			t.Errorf("%s: want %q, got %q", event, want, c.Kind)
		}
	}
}

func TestNormaliseCleansWhatCameFromOutside(t *testing.T) {
	c := Card{
		Event:   "deploy.done",
		Title:   "Deployed\x00 \x1b[31m1.4.2",
		Text:    "line one\nline\ttwo\r\n" + strings.Repeat("x", 3000),
		URL:     "javascript:alert(1)",
		Project: strings.Repeat("p", 200),
		Commit:  strings.Repeat("c", 100),
		Image:   &Image{Repository: "r", URL: "javascript:alert(1)"},
	}
	Normalise(&c)
	if c.Title != "Deployed [31m1.4.2" {
		t.Errorf("control characters dropped: %q", c.Title)
	}
	if !strings.HasPrefix(c.Text, "line one\nlinetwo\n") || len([]rune(c.Text)) != 2000 {
		t.Errorf("newlines kept, other control characters dropped, cut to 2000: %q... (%d)", c.Text[:20], len([]rune(c.Text)))
	}
	if c.URL != "" || c.Image.URL != "" {
		t.Errorf("a javascript: URL is dropped: %q %q", c.URL, c.Image.URL)
	}
	if len(c.Project) != 120 || len(c.Commit) != 64 {
		t.Errorf("lengths cut: project %d commit %d", len(c.Project), len(c.Commit))
	}
	if c.V != 1 || c.OccurredAt.IsZero() || c.OccurredAt.Location() != time.UTC {
		t.Errorf("version and time filled: %d %v", c.V, c.OccurredAt)
	}

	kept := Card{Event: "deploy.done", URL: "https://harbor.example.com/harbor/projects/1", Image: &Image{URL: "harbor.example.com/library/billing-api:1.4.2"}}
	Normalise(&kept)
	if kept.URL == "" || kept.Image.URL == "" {
		t.Errorf("an https link and a pull address are kept: %q %q", kept.URL, kept.Image.URL)
	}
	relative := Card{Event: "deploy.done", URL: "/relative/path"}
	Normalise(&relative)
	if relative.URL != "" {
		t.Errorf("a relative URL is not a link: %q", relative.URL)
	}
	negative := -5
	d := Card{Event: "deploy.done", DurationSeconds: &negative}
	Normalise(&d)
	if d.DurationSeconds != nil {
		t.Errorf("a negative duration is dropped: %v", *d.DurationSeconds)
	}
}

func TestChoosingEvents(t *testing.T) {
	cases := []struct {
		events []string
		event  string
		want   bool
	}{
		{[]string{"*"}, "anything.at.all", true},
		{[]string{"deploy.done"}, "deploy.done", true},
		{[]string{"deploy.done"}, "deploy.failed", false},
		{[]string{"other"}, "db.migrated", true},
		{[]string{"other"}, "deploy.done", false},
		{[]string{"deploy.done"}, "test", true},
		{[]string{"deploy.done"}, "db.migrated", false},
	}
	for _, tc := range cases {
		if got := Chooses(tc.events, tc.event); got != tc.want {
			t.Errorf("%v choosing %s: want %v", tc.events, tc.event, tc.want)
		}
	}
}

func TestTheCatalogue(t *testing.T) {
	groups := CatalogueGroups()
	names := []string{}
	for _, g := range groups {
		names = append(names, g.Name)
	}
	if strings.Join(names, ",") != "Builds,Tasks,Images,Deploys,Code,Other" {
		t.Errorf("groups: %v", names)
	}
	defaults := DefaultEvents()
	want := []string{"build.started", "build.done", "build.failed", "build.cancelled", "task.failed",
		"image.pushed", "image.deleted", "scan.done", "scan.failed", "replication.failed", "quota.warning", "quota.exceeded",
		"deploy.booked", "deploy.started", "deploy.done", "deploy.failed", "rollback.done", "rollback.failed", "other"}
	if strings.Join(defaults, ",") != strings.Join(want, ",") {
		t.Errorf("defaults:\n got %v\nwant %v", defaults, want)
	}
	if e, ok := catalogueEvent("deploy.done"); !ok || e.Title != "Deployed" || e.Status != "success" {
		t.Errorf("deploy.done: %+v", e)
	}
	if _, ok := catalogueEvent("other"); ok {
		t.Error("other is a choice, not an event")
	}
}
