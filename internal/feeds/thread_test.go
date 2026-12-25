package feeds

import (
	"slices"
	"testing"
	"time"
)

const (
	headSHA  = "9f2c4e1a7b3d5f60718293a4b5c6d7e8f9012345"
	mergeSHA = "0a1b2c3d4e5f60718293a4b5c6d7e8f901234567"
)

func card(c Card) Card {
	Normalise(&c)
	return c
}

func TestThreadKeys(t *testing.T) {
	tests := []struct {
		name string
		card Card
		want []string
	}{
		{"a pull request: its key first, then its head commit",
			Card{Event: "pull.opened", Commit: headSHA,
				Code: &Code{Provider: "github", Repository: "Acme/Billing-API", Number: 12}},
			[]string{"pull:github/acme/billing-api#12", "commit:" + headSHA}},
		{"a merge adds its merge commit",
			Card{Event: "pull.merged", Commit: mergeSHA,
				Code: &Code{Provider: "github", Repository: "acme/billing-api", Number: 12, MergeCommit: mergeSHA}},
			[]string{"pull:github/acme/billing-api#12", "commit:" + mergeSHA}},
		{"a pull request's CI", Card{Event: "build.done", Commit: headSHA,
			Code: &Code{Provider: "bitbucket", Repository: "acme/billing-api", Number: 3}},
			[]string{"pull:bitbucket/acme/billing-api#3", "commit:" + headSHA}},
		{"a Tekton build: its commit, lower case, and its version",
			Card{Event: "build.done", Project: "Billing-API", Commit: "9F2C4E1A", Version: "v1.4.2"},
			[]string{"commit:9f2c4e1a", "version:billing-api@1.4.2"}},
		{"an image tagged with a commit", Card{Event: "image.pushed", Project: "billing-api", Version: "9f2c4e1",
			Image: &Image{Repository: "acme/billing-api", Tag: "9f2c4e1"}},
			[]string{"commit:9f2c4e1", "version:billing-api@9f2c4e1"}},
		{"an image tagged with a version", Card{Event: "image.pushed", Project: "billing-api", Version: "1.4.2",
			Image: &Image{Repository: "acme/billing-api", Tag: "1.4.2"}},
			[]string{"version:billing-api@1.4.2"}},
		{"a build number is not a commit", Card{Event: "image.pushed", Project: "billing-api", Version: "20261225",
			Image: &Image{Repository: "acme/billing-api", Tag: "20261225"}},
			[]string{"version:billing-api@20261225"}},
		{"a deploy of a version", Card{Event: "deploy.done", Project: "billing-api", Version: "1.4.2", Previous: "1.4.1"},
			[]string{"version:billing-api@1.4.2"}},
		{"a rollback joins the version it went back from, and nothing else",
			Card{Event: "rollback.done", Project: "billing-api", Version: "1.4.1", Previous: "1.4.2", Commit: "a1b2c3d"},
			[]string{"version:billing-api@1.4.2"}},
		{"a rollback that does not say from what joins nothing",
			Card{Event: "rollback.done", Project: "billing-api", Version: "1.4.1"}, nil},
		{"a commit that is not one", Card{Event: "build.done", Commit: "HEAD"}, nil},
		{"too short to be a commit", Card{Event: "build.done", Commit: "a1b2c3"}, nil},
		{"the test button's event joins nothing", Card{Event: "test", Commit: headSHA}, nil},
		{"nothing to join on", Card{Event: "deploy.done", Version: "1.4.2"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ThreadKeys(card(tt.card)); !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCommitKeysMatchByPrefix(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"commit:9f2c4e1", "commit:" + headSHA, true},
		{"commit:" + headSHA, "commit:9f2c4e1", true},
		{"commit:" + headSHA, "commit:" + headSHA, true},
		{"commit:9f2c4e2", "commit:" + headSHA, false},
		{"version:a@1", "version:a@1", true},
		{"version:a@1", "version:a@1.4", false},
	} {
		if got := keysMatch(tt.a, tt.b); got != tt.want {
			t.Errorf("keysMatch(%q, %q) = %v", tt.a, tt.b, got)
		}
	}
}

// step is one event of a change, at a minute past the start.
func step(minute int, c Card) Card {
	c.OccurredAt = time.Date(2026, 12, 25, 10, minute, 0, 0, time.UTC)
	return card(c)
}

var (
	opened      = Card{Event: "pull.opened", Code: &Code{Provider: "github", Repository: "acme/api", Number: 1}}
	approved    = Card{Event: "pull.approved", Code: &Code{Provider: "github", Repository: "acme/api", Number: 1}}
	merged      = Card{Event: "pull.merged", Code: &Code{Provider: "github", Repository: "acme/api", Number: 1}}
	closed      = Card{Event: "pull.closed", Code: &Code{Provider: "github", Repository: "acme/api", Number: 1}}
	ciStarted   = Card{Event: "build.started", Pipeline: &Pipeline{Name: "GitHub Actions"}}
	ciPassed    = Card{Event: "build.done", Pipeline: &Pipeline{Name: "GitHub Actions"}}
	tektonFail  = Card{Event: "build.failed", Pipeline: &Pipeline{Name: "build-and-push"}}
	tektonPass  = Card{Event: "build.done", Pipeline: &Pipeline{Name: "build-and-push"}}
	tektonTask  = Card{Event: "task.failed", Pipeline: &Pipeline{Name: "build-and-push", Task: "unit-tests"}}
	tektonStop  = Card{Event: "build.cancelled", Pipeline: &Pipeline{Name: "build-and-push"}}
	pushed      = Card{Event: "image.pushed", Image: &Image{Repository: "acme/api", Tag: "1.4.2"}}
	scanned     = Card{Event: "scan.done", Image: &Image{Repository: "acme/api", Tag: "1.4.2"}}
	scannedHigh = Card{Event: "scan.done", Status: "warning", Image: &Image{Repository: "acme/api", Tag: "1.4.2"}}
	scanFailed  = Card{Event: "scan.failed", Image: &Image{Repository: "acme/api", Tag: "1.4.2"}}
	booked      = Card{Event: "deploy.booked", Version: "1.4.2", Environment: "production"}
	deployed    = Card{Event: "deploy.done", Version: "1.4.2", Environment: "production"}
	deployFail  = Card{Event: "deploy.failed", Version: "1.4.2", Environment: "production"}
	rolledBack  = Card{Event: "rollback.done", Version: "1.4.1", Previous: "1.4.2", Environment: "production"}
	stagingUp   = Card{Event: "deploy.done", Version: "1.4.2", Environment: "staging"}
	e2eFailed   = Card{Event: "e2e.failed", Status: "failure"}
)

func TestChangeOf(t *testing.T) {
	tests := []struct {
		name          string
		cards         []Card
		stage, status string
		event         string
	}{
		{"nothing moved: no change badge", []Card{step(0, opened), step(1, approved)}, "", "", ""},
		{"CI running is pending", []Card{step(0, opened), step(1, ciStarted)}, StagePending, StatusPending, "build.started"},
		{"CI passed is built", []Card{step(0, opened), step(1, ciStarted), step(2, ciPassed), step(3, approved)},
			StageBuilt, StatusSuccess, "build.done"},
		{"merged", []Card{step(0, opened), step(1, ciPassed), step(2, merged)}, StageMerged, StatusSuccess, "pull.merged"},
		{"closed without merging", []Card{step(0, opened), step(1, closed)}, StageClosed, StatusCancelled, "pull.closed"},
		{"the image is built", []Card{step(0, tektonPass), step(1, pushed)}, StageBuilt, StatusSuccess, "image.pushed"},
		{"scanned clean", []Card{step(0, pushed), step(1, scanned)}, StageScanned, StatusSuccess, "scan.done"},
		{"scanned with High findings is amber", []Card{step(0, pushed), step(1, scannedHigh)},
			StageScanned, StatusWarning, "scan.done"},
		{"a deploy booked is pending", []Card{step(0, scanned), step(1, booked)}, StagePending, StatusPending, "deploy.booked"},
		{"deployed", []Card{step(0, opened), step(1, ciPassed), step(2, merged), step(3, tektonPass), step(4, pushed),
			step(5, scannedHigh), step(6, booked), step(7, deployed)}, StageDeployed, StatusSuccess, "deploy.done"},
		{"rolled back", []Card{step(0, deployed), step(1, rolledBack)}, StageRolledBack, StatusSuccess, "rollback.done"},
		{"rolled back, then deployed again", []Card{step(0, deployed), step(1, rolledBack), step(2, deployed)},
			StageDeployed, StatusSuccess, "deploy.done"},
		{"a rollback stands until that environment is deployed again",
			[]Card{step(0, deployed), step(1, rolledBack), step(2, stagingUp)}, StageRolledBack, StatusSuccess, "rollback.done"},
		{"the most recent of a standing failure and a rollback",
			[]Card{step(0, tektonFail), step(1, deployed), step(2, rolledBack), step(3, scanFailed)},
			StageFailed, StatusFailure, "scan.failed"},
		{"a build failed", []Card{step(0, opened), step(1, tektonFail)}, StageFailed, StatusFailure, "build.failed"},
		{"one build fails while another passes: failed until it passes",
			[]Card{step(0, opened), step(1, tektonFail), step(2, ciPassed)}, StageFailed, StatusFailure, "build.failed"},
		{"...and it passes on a re-run",
			[]Card{step(0, opened), step(1, tektonFail), step(2, ciPassed), step(3, tektonPass)},
			StageBuilt, StatusSuccess, "build.done"},
		{"a re-run that starts clears the failure until it ends",
			[]Card{step(0, tektonFail), step(1, Card{Event: "build.started", Pipeline: &Pipeline{Name: "build-and-push"}})},
			StagePending, StatusPending, "build.started"},
		{"a failed task is its pipeline's step", []Card{step(0, tektonTask), step(1, tektonPass)},
			StageBuilt, StatusSuccess, "build.done"},
		{"a cancelled build clears its failure, and moves nothing else",
			[]Card{step(0, ciPassed), step(1, tektonFail), step(2, tektonStop)}, StageBuilt, StatusSuccess, "build.done"},
		{"a later stage overrules a failed build",
			[]Card{step(0, tektonFail), step(1, deployed)}, StageDeployed, StatusSuccess, "deploy.done"},
		{"a lower stage does not overrule a failed deploy",
			[]Card{step(0, deployFail), step(1, pushed)}, StageFailed, StatusFailure, "deploy.failed"},
		{"a failed scan stands over a pushed image", []Card{step(0, scanFailed), step(1, pushed)},
			StageFailed, StatusFailure, "scan.failed"},
		{"an unknown failure stands until a stage succeeds after it",
			[]Card{step(0, e2eFailed), step(1, ciPassed)}, StageBuilt, StatusSuccess, "build.done"},
		{"read in the order they happened, not the order they came",
			[]Card{step(0, opened), step(5, ciPassed), step(1, ciStarted)}, StageBuilt, StatusSuccess, "build.done"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ChangeOf(tt.cards)
			if tt.stage == "" {
				if got != nil {
					t.Fatalf("want no badge, got %+v", got)
				}
				return
			}
			if got == nil || got.Stage != tt.stage || got.Status != tt.status || got.Event != tt.event {
				t.Fatalf("got %+v, want %s %s %s", got, tt.stage, tt.status, tt.event)
			}
		})
	}
}

func TestChangeNamesTheEventThatDecidedIt(t *testing.T) {
	got := ChangeOf([]Card{step(0, opened), step(1, tektonFail), step(2, ciPassed)})
	if got == nil || got.Title != "build-and-push failed" || !got.At.Equal(step(1, tektonFail).OccurredAt) {
		t.Fatalf("%+v", got)
	}
}
