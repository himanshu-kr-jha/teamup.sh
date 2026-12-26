package feeds

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// fixture is a payload as testdata keeps it: the headers a tool sends, and
// its body. The Playwright spec reads the same files.
type fixture struct {
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

func loadFixture(t *testing.T, name string) (http.Header, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	h := http.Header{}
	for k, v := range f.Headers {
		h.Set(k, v)
	}
	return h, []byte(f.Body)
}

func intp(n int) *int { return &n }

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestReadingRealPayloads(t *testing.T) {
	cases := []struct {
		file     string
		project  string // the feed's own project
		delivery string
		want     Card
	}{
		{
			file:     "tekton-pipelinerun-successful.json",
			delivery: "ce:/apis/tekton.dev/v1/namespaces/ci/pipelineruns/build-and-push-7xk2p#0c3f7f2e-5f0c-4a43-9f6a-1b2e2f0d9b11",
			want: Card{V: 1, Kind: "build", Source: "tekton", Event: "build.done", Status: "success", Alert: false,
				Title: "build-and-push passed", Text: "Tasks Completed: 4 (Failed: 0, Cancelled 0), Skipped: 0",
				URL:     "https://console.example.com/k8s/ns/ci/tekton.dev~v1~PipelineRun/build-and-push-7xk2p",
				Project: "billing-api", Version: "1.4.2", Commit: "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678", Branch: "main",
				DurationSeconds: intp(130), Pipeline: &Pipeline{Name: "build-and-push", Run: "build-and-push-7xk2p"},
				OccurredAt: at("2026-12-24T09:12:41.528731Z"), ChangeKey: "commit:a1b2c3d4e5f60718293a4b5c6d7e8f9012345678"},
		},
		{
			file:     "tekton-pipelinerun-failed.json",
			delivery: "ce:/apis/tekton.dev/v1/namespaces/ci/pipelineruns/build-and-push-q9m4t#8d2b6f4a-3e91-4c5d-a7b2-9f0e1c2d3a4b",
			want: Card{V: 1, Kind: "build", Source: "tekton", Event: "build.failed", Status: "failure", Alert: true,
				Title: "build-and-push failed", Text: "Tasks Completed: 2 (Failed: 1, Cancelled 0), Skipped: 2",
				URL:     "https://console.example.com/k8s/ns/ci/tekton.dev~v1~PipelineRun/build-and-push-q9m4t",
				Project: "billing-api", Version: "1.5.0-rc.1", Commit: "b7c8d9e0f1a2b3c4d5e6f708192a3b4c5d6e7f80", Branch: "feature/invoices",
				DurationSeconds: intp(133), Pipeline: &Pipeline{Name: "build-and-push", Run: "build-and-push-q9m4t"},
				OccurredAt: at("2026-12-24T10:03:18.204117Z"), ChangeKey: "commit:b7c8d9e0f1a2b3c4d5e6f708192a3b4c5d6e7f80"},
		},
		{
			file:     "tekton-pipelinerun-cancelled.json",
			project:  "the feed's project",
			delivery: "ce:/apis/tekton.dev/v1/namespaces/ci/pipelineruns/release-hz7wd#e4f5a6b7-c8d9-4e0f-a1b2-c3d4e5f6a7b8",
			want: Card{V: 1, Kind: "build", Source: "tekton", Event: "build.cancelled", Status: "cancelled", Alert: false,
				Title: "release cancelled", Text: `PipelineRun "release-hz7wd" was cancelled`,
				URL:     "https://ci.example.com/runs/release-hz7wd",
				Project: "payments", Version: "2.0.0", Commit: "c0ffee1234567890c0ffee1234567890c0ffee12", Branch: "release/2.0",
				DurationSeconds: intp(82), Pipeline: &Pipeline{Name: "release", Run: "release-hz7wd"},
				OccurredAt: at("2026-12-24T11:20:02.99134Z"), ChangeKey: "commit:c0ffee1234567890c0ffee1234567890c0ffee12"},
		},
		{
			file:     "tekton-taskrun-failed.json",
			delivery: "ce:/apis/tekton.dev/v1/namespaces/ci/taskruns/build-and-push-q9m4t-unit-tests#5a6b7c8d-9e0f-4a1b-8c2d-3e4f5a6b7c8d",
			want: Card{V: 1, Kind: "build", Source: "tekton", Event: "task.failed", Status: "failure", Alert: true,
				Title: "unit-tests failed", Text: `"step-test" exited with code 1`,
				Project: "billing-api", Commit: "b7c8d9e0f1a2b3c4d5e6f708192a3b4c5d6e7f80", Branch: "feature/invoices",
				DurationSeconds: intp(95),
				Pipeline:        &Pipeline{Name: "build-and-push", Run: "build-and-push-q9m4t-unit-tests", Task: "unit-tests", Step: "test"},
				OccurredAt:      at("2026-12-24T10:03:12.771024Z"), ChangeKey: "commit:b7c8d9e0f1a2b3c4d5e6f708192a3b4c5d6e7f80"},
		},
		{
			file:     "harbor-artifact-pushed.json",
			delivery: "ce:/projects/1/webhook/policies/8#4b2f89a6-548d-4c12-9993-a1f5790b97d2",
			want: Card{V: 1, Kind: "image", Source: "harbor", Event: "image.pushed", Status: "success", Alert: false,
				Title: "Image pushed library/billing-api:1.4.2", Text: "Pushed by robot$ci-pusher",
				Project: "billing-api", Version: "1.4.2",
				Image: &Image{Repository: "library/billing-api", Tag: "1.4.2",
					Digest: "sha256:954b378c375d852eb3c63ab88978f640b4348b01c1b3456a024a81536dafbbf4",
					URL:    "harbor.example.com/library/billing-api:1.4.2"},
				OccurredAt: at("2026-12-24T09:14:02Z"), ChangeKey: "version:billing-api@1.4.2"},
		},
		{
			file:     "harbor-scan-completed.json",
			delivery: "ce:/projects/1/webhook/policies/8#c1d2e3f4-a5b6-4c7d-8e9f-0a1b2c3d4e5f",
			want: Card{V: 1, Kind: "image", Source: "harbor", Event: "scan.done", Status: "warning", Alert: false,
				Title: "Scan finished", Text: "12 vulnerabilities, 9 fixable",
				Project: "billing-api", Version: "1.4.2",
				Image: &Image{Repository: "library/billing-api", Tag: "1.4.2",
					Digest: "sha256:954b378c375d852eb3c63ab88978f640b4348b01c1b3456a024a81536dafbbf4",
					URL:    "harbor.example.com/library/billing-api:1.4.2"},
				Scan: &Scan{Status: "Success", Severity: "High", Total: intp(12), Fixable: intp(9),
					Counts: map[string]int{"High": 2, "Medium": 6, "Low": 4}, Scanner: "Trivy"},
				OccurredAt: at("2026-12-24T09:15:47Z"), ChangeKey: "version:billing-api@1.4.2"},
		},
		{
			file:     "harbor-scan-failed.json",
			delivery: "ce:/projects/1/webhook/policies/8#d4e5f6a7-b8c9-4d0e-9f1a-2b3c4d5e6f7a",
			want: Card{V: 1, Kind: "image", Source: "harbor", Event: "scan.failed", Status: "failure", Alert: true,
				Title: "Scan failed", Project: "billing-api", Version: "1.4.2",
				Image: &Image{Repository: "library/billing-api", Tag: "1.4.2",
					Digest: "sha256:954b378c375d852eb3c63ab88978f640b4348b01c1b3456a024a81536dafbbf4",
					URL:    "harbor.example.com/library/billing-api:1.4.2"},
				Scan:       &Scan{Status: "Error", Scanner: "Trivy"},
				OccurredAt: at("2026-12-24T09:16:10Z"), ChangeKey: "version:billing-api@1.4.2"},
		},
		{
			file:     "harbor-replication.json",
			project:  "registry",
			delivery: "ce:/projects/1/webhook/policies/8#e5f6a7b8-c9d0-4e1f-8a2b-3c4d5e6f7a8b",
			want: Card{V: 1, Kind: "image", Source: "harbor", Event: "replication.failed", Status: "failure", Alert: true,
				Title: "Replication failed", Text: "1 failed", Project: "registry",
				Image: &Image{Repository: "billing-api"},
				Replication: &Replication{Trigger: "EVENT_BASED", Source: "harbor.example.com/library",
					Destination: "harbor-dr.example.com/library", Succeeded: intp(0), Failed: intp(1)},
				OccurredAt: at("2026-12-24T09:30:55Z")},
		},
		{
			file:     "simple-deploy-done.json",
			delivery: "deploy-1.4.2-done-1766567400",
			want: Card{V: 1, Kind: "deploy", Source: "simple", Event: "deploy.done", Status: "success", Alert: false,
				Title: "Deployed 1.4.2 to production", Text: "Deployed in 2m 10s",
				URL:     "https://harbor.example.com/harbor/projects/1/repositories/billing-api",
				Project: "billing-api", Version: "1.4.2", Previous: "1.4.1", Environment: "production", Server: "vm-3.example.com",
				Commit: "a1b2c3d", Branch: "main", DurationSeconds: intp(130),
				OccurredAt: at("2026-12-24T14:30:00Z"), ChangeKey: "commit:a1b2c3d"},
		},
		{
			file:     "simple-rollback-done.json",
			delivery: "rollback-1.4.1-1766568072",
			want: Card{V: 1, Kind: "deploy", Source: "simple", Event: "rollback.done", Status: "success", Alert: true,
				Title: "Rolled back to 1.4.1 in production", Text: "Rolled back after a failed health check",
				Project: "billing-api", Version: "1.4.1", Previous: "1.4.2", Environment: "production", Server: "vm-3.example.com",
				DurationSeconds: intp(48), OccurredAt: at("2026-12-24T14:41:12Z"), ChangeKey: "version:billing-api@1.4.1"},
		},
		{
			file:     "generic-cloudevent.json",
			delivery: "ce:https://argocd.example.com/applications/billing-api#f6a7b8c9-d0e1-4f2a-9b3c-4d5e6f7a8b9c",
			want: Card{V: 1, Kind: "plain", Source: "cloudevents", Event: "io.argoproj.application.sync.succeeded", Status: "success",
				Title: "billing-api", Text: "Synced to a1b2c3d", URL: "https://argocd.example.com/applications/billing-api",
				Project: "billing-api", Version: "1.4.2", Environment: "staging",
				OccurredAt: at("2026-12-24T14:31:05Z"), ChangeKey: "version:billing-api@1.4.2"},
		},
		{
			file:     "unknown-event.json",
			delivery: "db-migrated-0074",
			want: Card{V: 1, Kind: "plain", Source: "simple", Event: "db.migrated", Status: "info",
				Title: "db.migrated", Text: "Applied 3 migrations", Project: "billing-api",
				OccurredAt: at("2026-12-24T14:29:30Z")},
		},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			h, body := loadFixture(t, tc.file)
			card, delivery, err := Read(h, body, &Feed{Project: tc.project})
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			if delivery != tc.delivery {
				t.Errorf("delivery id:\n got %q\nwant %q", delivery, tc.delivery)
			}
			if !reflect.DeepEqual(card, tc.want) {
				got, _ := json.MarshalIndent(card, "", "  ")
				want, _ := json.MarshalIndent(tc.want, "", "  ")
				t.Errorf("card:\n got %s\nwant %s", got, want)
			}
		})
	}
}

func TestATektonPipelineRunNamesItsPipelineAsTheProjectWhenNothingElseDoes(t *testing.T) {
	h, body := loadFixture(t, "tekton-pipelinerun-successful.json")
	var payload map[string]map[string]any
	_ = json.Unmarshal(body, &payload)
	labels := payload["pipelineRun"]["metadata"].(map[string]any)["labels"].(map[string]any)
	delete(labels, "app.kubernetes.io/part-of")
	body, _ = json.Marshal(payload)

	card, _, err := Read(h, body, &Feed{})
	if err != nil || card.Project != "build-and-push" {
		t.Errorf("project: %q %v", card.Project, err)
	}
	card, _, _ = Read(h, body, &Feed{Project: "billing"})
	if card.Project != "billing" {
		t.Errorf("the feed's project comes before the pipeline's name: %q", card.Project)
	}
}

func TestATektonEventInStructuredModeReadsTheSame(t *testing.T) {
	h, body := loadFixture(t, "tekton-pipelinerun-failed.json")
	envelope, _ := json.Marshal(map[string]any{
		"specversion": "1.0", "id": h.Get("Ce-Id"), "source": h.Get("Ce-Source"), "type": h.Get("Ce-Type"),
		"time": h.Get("Ce-Time"), "data": json.RawMessage(body),
	})
	structured := http.Header{"Content-Type": {"application/cloudevents+json; charset=utf-8"}}
	a, da, err := Read(structured, envelope, &Feed{})
	if err != nil {
		t.Fatal(err)
	}
	b, db, _ := Read(h, body, &Feed{})
	if !reflect.DeepEqual(a, b) || da != db {
		t.Errorf("structured and binary differ:\n%+v\n%+v", a, b)
	}

	// data_base64 is data too.
	encoded, _ := json.Marshal(map[string]any{
		"specversion": "1.0", "id": "x", "source": "s", "type": h.Get("Ce-Type"), "data_base64": body,
	})
	c, _, err := Read(http.Header{}, encoded, &Feed{})
	if err != nil || c.Event != "build.failed" || c.Pipeline == nil || c.Pipeline.Name != "build-and-push" {
		t.Errorf("data_base64: %+v %v", c, err)
	}
}

func TestReadingRefusesWhatIsNotOneEvent(t *testing.T) {
	cases := []struct {
		name    string
		header  http.Header
		body    string
		batch   bool
		message string
	}{
		{"no event", http.Header{"Content-Type": {"application/json"}}, `{"project":"billing-api"}`, false,
			"say which event this is: a CloudEvents type, or an event field"},
		{"not an object", http.Header{}, `["deploy.done"]`, false,
			"say which event this is: a CloudEvents type, or an event field"},
		{"a batch", http.Header{"Content-Type": {"application/cloudevents-batch+json"}}, `[{"specversion":"1.0"}]`, true, ""},
		{"invalid JSON", http.Header{"Content-Type": {"application/json"}}, `{"event": "deploy.done"`, false,
			"the body is not JSON"},
		{"a binary CloudEvent with no type", http.Header{"Ce-Specversion": {"1.0"}, "Ce-Id": {"1"}, "Ce-Source": {"s"}}, `{}`, false,
			"a CloudEvent needs a type"},
		{"a structured CloudEvent with no type", http.Header{}, `{"specversion":"1.0","id":"1","source":"s","data":{}}`, false,
			"a CloudEvent needs a type"},
		{"a CloudEvent with no id", http.Header{"Ce-Specversion": {"1.0"}, "Ce-Type": {"x.y"}, "Ce-Source": {"s"}}, `{}`, false,
			"a CloudEvent needs an id and a source"},
		{"a bad event name", http.Header{}, `{"event":"deploy done!"}`, false,
			"event is 1 to 100 of a-z, 0-9, dot, dash and underscore"},
	}
	for _, tc := range cases {
		_, _, err := Read(tc.header, []byte(tc.body), &Feed{})
		if tc.batch {
			if !errors.Is(err, ErrBatch) {
				t.Errorf("%s: want ErrBatch, got %v", tc.name, err)
			}
			continue
		}
		if apperrors.HTTPStatus(err) != http.StatusBadRequest || apperrors.GetMessage(err) != tc.message {
			t.Errorf("%s: want 400 %q, got %v", tc.name, tc.message, err)
		}
	}
}

func TestReadingKeepsOnlyPlainTextAndRealLinks(t *testing.T) {
	body := `{"event":"Deploy.Done","project":"billing\u0000-api\u001b","title":"` + strings.Repeat("t", 300) + `",
		"text":"line one\nline two\u0007","url":"javascript:alert(document.cookie)","version":"1.4.2",
		"durationSeconds":130.9,"occurredAt":"not a time","deliveryId":"d1"}`
	before := time.Now()
	card, _, err := Read(http.Header{}, []byte(body), &Feed{})
	if err != nil {
		t.Fatal(err)
	}
	if card.Event != "deploy.done" || card.Project != "billing-api" || len(card.Title) != 200 ||
		card.Text != "line one\nline two" || card.URL != "" || card.DurationSeconds == nil || *card.DurationSeconds != 130 {
		t.Errorf("card: %+v", card)
	}
	if card.OccurredAt.Before(before.Add(-time.Second)) {
		t.Errorf("an unreadable time is the time received: %v", card.OccurredAt)
	}
}

func TestTheSimpleJSONsDeliveryIDAndTime(t *testing.T) {
	read := func(h http.Header, body string) (Card, string) {
		t.Helper()
		c, id, err := Read(h, []byte(body), &Feed{Project: "fallback"})
		if err != nil {
			t.Fatal(err)
		}
		return c, id
	}
	if _, id := read(http.Header{"Idempotency-Key": {"key-1"}, "X-Delivery-Id": {"x-1"}}, `{"event":"deploy.done"}`); id != "key-1" {
		t.Errorf("Idempotency-Key: %q", id)
	}
	if _, id := read(http.Header{"X-Delivery-Id": {"x-1"}}, `{"event":"deploy.done"}`); id != "x-1" {
		t.Errorf("X-Delivery-Id: %q", id)
	}
	if _, id := read(http.Header{"X-Delivery-Id": {"x-1"}}, `{"event":"deploy.done","deliveryId":"body-1"}`); id != "body-1" {
		t.Errorf("the body's deliveryId first: %q", id)
	}
	_, a := read(http.Header{}, `{"event":"deploy.done"}`)
	_, b := read(http.Header{}, `{"event":"deploy.done"}`)
	if a == b || a == "" {
		t.Errorf("with no id each request is its own: %q %q", a, b)
	}
	_, long := read(http.Header{}, `{"event":"deploy.done","deliveryId":"`+strings.Repeat("d", 300)+`"}`)
	if len(long) > 200 || long == strings.Repeat("d", 200) {
		t.Errorf("a long id is not cut into somebody else's: %q", long)
	}
	c, _ := read(http.Header{}, `{"event":"deploy.done","time":"2026-12-24T14:30:00Z"}`)
	if !c.OccurredAt.Equal(at("2026-12-24T14:30:00Z")) || c.Project != "fallback" {
		t.Errorf("time is read as occurredAt, the feed's project fills in: %v %q", c.OccurredAt, c.Project)
	}

	longSource := strings.Repeat("s", 250)
	_, ce, err := Read(http.Header{"Ce-Specversion": {"1.0"}, "Ce-Type": {"x.y"}, "Ce-Id": {"1"}, "Ce-Source": {longSource}}, []byte(`{}`), &Feed{})
	if err != nil || !strings.HasPrefix(ce, "ce:") || len(ce) != 3+64 {
		t.Errorf("a long CloudEvents id is hashed: %q %v", ce, err)
	}
}

func TestAnyOtherCloudEventsTypeBecomesItsEventName(t *testing.T) {
	h := http.Header{"Ce-Specversion": {"1.0"}, "Ce-Type": {"Com.Example.Thing Happened/V1"}, "Ce-Id": {"1"}, "Ce-Source": {"s"}}
	c, _, err := Read(h, []byte(`not json at all`), &Feed{})
	if err != nil {
		t.Fatal(err)
	}
	if c.Event != "com.example.thing-happened-v1" || c.Title != "Com.Example.Thing Happened/V1" || c.Source != "cloudevents" {
		t.Errorf("%+v", c)
	}
}
