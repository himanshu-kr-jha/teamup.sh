package feeds

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// Stage 2's payloads: GitLab, Tekton's older pipeline status, Harbor's
// replication details and its default payload format.
func TestReadingStageTwoPayloads(t *testing.T) {
	mr := func(state string) *Code {
		return &Code{Provider: "gitlab", Repository: "acme/billing-api", Number: 12,
			Head: "bil-31-invoice-reminders", Base: "main", State: state}
	}
	opened := mr("open")
	opened.Author = "Asha Rao"
	opened.Reviews = []Review{{Name: "Ravi Kumar", State: "requested"}}
	approved := mr("open")
	approved.Actor = "Ravi Kumar"
	approved.Reviews = []Review{{Name: "Ravi Kumar", State: "approved"}, {Name: "Meera Iyer", State: "requested"}}

	cases := []struct {
		file      string
		feed      Feed
		delivery  string // "body" is the sha256 of the body, after the prefix
		prefix    string
		want      Card
		anyTimeOK bool
	}{
		{
			file:     "gitlab-merge-request-opened.json",
			delivery: "gitlab:3a8f1c6e-0b2d-4e7a-9c51-d2f8e6a4b710",
			want: Card{V: 1, Kind: "pull", Source: "gitlab", Event: "pull.opened", Status: "running",
				Title: "!12 Send invoice reminders", URL: "https://gitlab.example.com/acme/billing-api/-/merge_requests/12",
				Project: "billing-api", Commit: "5f1d0e8c9b7a6f5e4d3c2b1a09f8e7d6c5b4a392", Branch: "bil-31-invoice-reminders",
				Code: opened, OccurredAt: at("2026-12-24T10:12:03Z"), ChangeKey: "pull:gitlab/acme/billing-api#12"},
		},
		{
			file:     "gitlab-merge-request-approved.json",
			feed:     Feed{Project: "billing"},
			delivery: "gitlab:6f2c9a1e-4b8d-4f3a-a7c2-1e9d8b7a6c54",
			want: Card{V: 1, Kind: "pull", Source: "gitlab", Event: "pull.approved", Status: "success",
				Title: "!12 Send invoice reminders", URL: "https://gitlab.example.com/acme/billing-api/-/merge_requests/12",
				Project: "billing", Commit: "5f1d0e8c9b7a6f5e4d3c2b1a09f8e7d6c5b4a392", Branch: "bil-31-invoice-reminders",
				Code: approved, OccurredAt: at("2026-12-24T10:40:00Z"), ChangeKey: "pull:gitlab/acme/billing-api#12"},
		},
		{
			file:     "gitlab-pipeline-failed.json",
			delivery: "gitlab:0e1f2a3b-4c5d-4e6f-8a9b-0c1d2e3f4a5b",
			want: Card{V: 1, Kind: "build", Source: "gitlab", Event: "build.failed", Status: "failure", Alert: true,
				Title: "Build and test failed", URL: "https://gitlab.example.com/acme/billing-api/-/pipelines/31337",
				Project: "billing-api", Commit: "5f1d0e8c9b7a6f5e4d3c2b1a09f8e7d6c5b4a392", Branch: "bil-31-invoice-reminders",
				DurationSeconds: intp(268),
				Pipeline:        &Pipeline{Name: "Build and test", Run: "#208", Task: "test", Step: "unit-tests"},
				Code: &Code{Provider: "gitlab", Repository: "acme/billing-api", Number: 12,
					Head: "bil-31-invoice-reminders", Base: "main", State: "open", Checks: "failing"},
				OccurredAt: at("2026-12-24T10:16:52Z"), ChangeKey: "pull:gitlab/acme/billing-api#12"},
		},
		{
			file:     "gitlab-push.json",
			delivery: "gitlab:9d8c7b6a-5f4e-4d3c-8b2a-1f0e9d8c7b6a",
			want: Card{V: 1, Kind: "push", Source: "gitlab", Event: "push.done", Status: "info",
				Title:   "Pushed 2 commits to main",
				Text:    "Merge branch 'bil-31-invoice-reminders' into 'main'\nSend invoice reminders",
				URL:     "https://gitlab.example.com/acme/billing-api/-/compare/5f1d0e8c9b7a6f5e4d3c2b1a09f8e7d6c5b4a392...a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0",
				Project: "billing-api", Commit: "a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0", Branch: "main",
				Code:       &Code{Provider: "gitlab", Repository: "acme/billing-api", Author: "Ravi Kumar", Commits: intp(2)},
				OccurredAt: at("2026-12-24T11:02:15Z"), ChangeKey: "commit:a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0"},
		},
		{
			file:     "tekton-pipelinerun-failed-taskruns.json",
			feed:     Feed{DashboardURL: "https://tekton.example.com/"},
			delivery: "ce:/apis/tekton.dev/v1beta1/namespaces/ci/pipelineruns/nightly-e2e-x4k8m#2c4e6a8b-0d1f-4a3c-9e5b-7d9f1b3d5f70",
			want: Card{V: 1, Kind: "build", Source: "tekton", Event: "build.failed", Status: "failure", Alert: true,
				Title: "nightly-e2e failed", Text: "Tasks Completed: 2 (Failed: 1, Cancelled 0), Skipped: 0",
				URL:     "https://tekton.example.com/#/namespaces/ci/pipelineruns/nightly-e2e-x4k8m",
				Project: "storefront", Commit: "d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0", DurationSeconds: intp(849),
				Pipeline:   &Pipeline{Name: "nightly-e2e", Run: "nightly-e2e-x4k8m", Task: "browser-tests", Step: "playwright"},
				OccurredAt: at("2026-12-24T02:14:09.118204Z"), ChangeKey: "commit:d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b7c8d9e0"},
		},
		{
			file:     "harbor-replication-detail.json",
			delivery: "ce:/projects/1/webhook/policies/8#7a8b9c0d-1e2f-4a3b-8c4d-5e6f7a8b9c0d",
			want: Card{V: 1, Kind: "image", Source: "harbor", Event: "replication.done", Status: "success",
				Title: "Replicated", Text: "2 copied", Project: "billing-api", Version: "1.4.2",
				Image: &Image{Repository: "billing-api", Tag: "1.4.2"},
				Replication: &Replication{Trigger: "EVENT_BASED", Source: "harbor.example.com/library",
					Destination: "harbor-dr.example.com/mirror", Succeeded: intp(2), Failed: intp(0)},
				OccurredAt: at("2026-12-24T09:41:20Z"), ChangeKey: "version:billing-api@1.4.2"},
		},
		{
			file:   "harbor-default-push.json",
			prefix: "harbor:sha256:",
			want: Card{V: 1, Kind: "image", Source: "harbor", Event: "image.pushed", Status: "success",
				Title: "Image pushed library/billing-api:1.4.2", Text: "Pushed by robot$ci-pusher",
				Project: "billing-api", Version: "1.4.2",
				Image: &Image{Repository: "library/billing-api", Tag: "1.4.2",
					Digest: "sha256:954b378c375d852eb3c63ab88978f640b4348b01c1b3456a024a81536dafbbf4",
					URL:    "harbor.example.com/library/billing-api:1.4.2"},
				OccurredAt: at("2026-12-24T09:14:02Z"), ChangeKey: "version:billing-api@1.4.2"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			h, body := loadFixture(t, tc.file)
			feed := tc.feed
			card, delivery, err := Read(h, body, &feed)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			want := tc.delivery
			if tc.prefix != "" {
				sum := sha256.Sum256(body)
				want = tc.prefix + hex.EncodeToString(sum[:])
			}
			if delivery != want {
				t.Errorf("delivery id:\n got %q\nwant %q", delivery, want)
			}
			if !reflect.DeepEqual(card, tc.want) {
				got, _ := json.MarshalIndent(card, "", "  ")
				w, _ := json.MarshalIndent(tc.want, "", "  ")
				t.Errorf("card:\n got %s\nwant %s", got, w)
			}
		})
	}
}

func TestGitLabsMergeRequestActions(t *testing.T) {
	h, body := loadFixture(t, "gitlab-merge-request-opened.json")
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	attrs := payload["object_attributes"].(map[string]any)
	read := func(action string, changes map[string]any, extra map[string]any) Card {
		t.Helper()
		attrs["action"] = action
		for k, v := range extra {
			attrs[k] = v
		}
		payload["changes"] = changes
		raw, _ := json.Marshal(payload)
		c, _, err := Read(h, raw, &Feed{})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := read("reopen", nil, nil); c.Event != "pull.reopened" {
		t.Errorf("reopen: %s", c.Event)
	}
	if c := read("close", nil, map[string]any{"state": "closed"}); c.Event != "pull.closed" || c.Code.State != "closed" || c.Status != "cancelled" {
		t.Errorf("close: %+v", c)
	}
	c := read("merge", nil, map[string]any{"state": "merged", "merge_commit_sha": "feedbeef00000000000000000000000000000001"})
	if c.Event != "pull.merged" || c.Code.State != "merged" || c.Code.MergeCommit != "feedbeef00000000000000000000000000000001" ||
		c.Commit != "feedbeef00000000000000000000000000000001" || c.Code.Actor != "Asha Rao" {
		t.Errorf("merge: %+v %+v", c, c.Code)
	}
	attrs["state"], attrs["merge_commit_sha"] = "opened", nil
	if c := read("unapproved", nil, nil); c.Event != "pull.reviewed" || c.Text != "Approval withdrawn" {
		t.Errorf("unapproved: %+v", c)
	}
	asked := map[string]any{"reviewers": map[string]any{
		"previous": []any{map[string]any{"name": "Ravi Kumar", "username": "ravi"}},
		"current":  []any{map[string]any{"name": "Ravi Kumar", "username": "ravi"}, map[string]any{"name": "Meera Iyer", "username": "meera"}},
	}}
	if c := read("update", asked, nil); c.Event != "pull.review_requested" || c.Code.Actor != "Meera Iyer" {
		t.Errorf("a reviewer added: %+v %+v", c, c.Code)
	}
	ready := map[string]any{"draft": map[string]any{"previous": true, "current": false}}
	if c := read("update", ready, nil); c.Event != "pull.ready" {
		t.Errorf("out of draft: %s", c.Event)
	}
	if c := read("update", nil, map[string]any{"oldrev": "0000000000000000000000000000000000000001"}); c.Event != "pull.updated" {
		t.Errorf("new commits: %s", c.Event)
	}
	delete(attrs, "oldrev")
	if c := read("open", nil, map[string]any{"draft": true}); c.Code.State != "draft" {
		t.Errorf("a draft: %+v", c.Code)
	}
}

func TestGitLabsPipelineStatusesAndPushesElsewhere(t *testing.T) {
	h, body := loadFixture(t, "gitlab-pipeline-failed.json")
	var payload map[string]any
	_ = json.Unmarshal(body, &payload)
	attrs := payload["object_attributes"].(map[string]any)
	for status, event := range map[string]string{
		"created": "build.queued", "pending": "build.queued", "manual": "build.queued", "running": "build.started",
		"success": "build.done", "failed": "build.failed", "canceled": "build.cancelled", "skipped": "build.cancelled",
	} {
		attrs["status"] = status
		raw, _ := json.Marshal(payload)
		c, _, err := Read(h, raw, &Feed{})
		if err != nil || c.Event != event {
			t.Errorf("%s: %s %v", status, c.Event, err)
		}
	}
	// A branch pipeline, not a merge request's: keyed by its commit.
	delete(payload, "merge_request")
	attrs["status"] = "success"
	raw, _ := json.Marshal(payload)
	c, _, _ := Read(h, raw, &Feed{})
	if c.Code == nil || c.Code.Number != 0 || c.ChangeKey != "commit:5f1d0e8c9b7a6f5e4d3c2b1a09f8e7d6c5b4a392" || c.Pipeline.Task != "" {
		t.Errorf("a branch pipeline: %+v %+v", c, c.Code)
	}

	h, body = loadFixture(t, "gitlab-push.json")
	_ = json.Unmarshal(body, &payload)
	payload["ref"] = "refs/heads/bil-31-invoice-reminders"
	raw, _ = json.Marshal(payload)
	c, _, _ = Read(h, raw, &Feed{})
	if c.Event != "gitlab.push" || Chooses(DefaultEventsFor(SourceGitLab), c.Event) {
		t.Errorf("a push to another branch is chosen by nobody by default: %s", c.Event)
	}

	h.Set("X-Gitlab-Event", "Job Hook")
	c, _, err := Read(h, []byte(`{"object_kind":"build","build_name":"unit-tests"}`), &Feed{})
	if err != nil || c.Event != "gitlab.build" || c.Kind != KindPlain {
		t.Errorf("any other GitLab event is a plain card: %+v %v", c, err)
	}

	// No delivery headers at all: the body's hash, which a retry repeats.
	h = http.Header{"X-Gitlab-Event": {"Push Hook"}}
	_, a, _ := Read(h, raw, &Feed{})
	_, b, _ := Read(h, raw, &Feed{})
	if a != b || !strings.HasPrefix(a, "gitlab:sha256:") {
		t.Errorf("with no delivery header the body decides: %q %q", a, b)
	}
}
