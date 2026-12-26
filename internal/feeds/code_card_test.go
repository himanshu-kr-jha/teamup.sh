package feeds

import (
	"slices"
	"strings"
	"testing"
)

func TestPullAndPushCards(t *testing.T) {
	for event, kind := range map[string]string{
		"pull.opened": KindPull, "pull.merged": KindPull, "push.done": KindPush, "build.failed": KindBuild,
	} {
		c := Card{Event: event}
		Normalise(&c)
		if c.Kind != kind {
			t.Errorf("%s: kind %q, want %q", event, c.Kind, kind)
		}
	}
	for event, status := range map[string]string{
		"pull.opened": "running", "pull.ready": "running", "pull.reopened": "running", "pull.review_requested": "pending",
		"pull.approved": "success", "pull.changes_requested": "warning", "pull.reviewed": "info", "pull.updated": "info",
		"pull.merged": "success", "pull.closed": "cancelled", "push.done": "info",
	} {
		c := Card{Event: event}
		Normalise(&c)
		if c.Status != status || c.Alert {
			t.Errorf("%s: status %q alert %v, want %q and no alert", event, c.Status, c.Alert, status)
		}
	}

	push := Card{Event: "push.done", Branch: "main", Code: &Code{Commits: intp(3)}}
	Normalise(&push)
	if push.Title != "Pushed 3 commits to main" {
		t.Errorf("a push's title: %q", push.Title)
	}
	one := Card{Event: "push.done", Branch: "main", Code: &Code{Commits: intp(1)}}
	Normalise(&one)
	if one.Title != "Pushed 1 commit to main" {
		t.Errorf("one commit: %q", one.Title)
	}
	bare := Card{Event: "pull.merged"}
	Normalise(&bare)
	if bare.Title != "Merged" {
		t.Errorf("with nothing else, the catalogue's title: %q", bare.Title)
	}
}

func TestTheChangeKeyThreadsAPullRequestThenACommitThenAVersion(t *testing.T) {
	cases := []struct {
		card Card
		key  string
	}{
		{Card{Event: "pull.opened", Commit: "abc123", Code: &Code{Provider: "github", Repository: "Acme/Billing-API", Number: 12}},
			"pull:github/acme/billing-api#12"},
		// A CI result about a pull request joins the pull request.
		{Card{Event: "build.failed", Commit: "abc123", Code: &Code{Provider: "bitbucket", Repository: "acme/web", Number: 3}},
			"pull:bitbucket/acme/web#3"},
		// A push has no number: its commit.
		{Card{Event: "push.done", Commit: "abc123", Code: &Code{Provider: "github", Repository: "acme/web"}}, "commit:abc123"},
		{Card{Event: "deploy.done", Project: "billing-api", Version: "1.4.2"}, "version:billing-api@1.4.2"},
		{Card{Event: "pull.opened", Code: &Code{Number: 4}}, ""},
	}
	for _, tc := range cases {
		c := tc.card
		Normalise(&c)
		if c.ChangeKey != tc.key {
			t.Errorf("%s: key %q, want %q", c.Event, c.ChangeKey, tc.key)
		}
	}
}

func TestCodeAndReplicationAreCleanedLikeEverythingElse(t *testing.T) {
	reviews := make([]Review, 30)
	for i := range reviews {
		reviews[i] = Review{Name: "r\u0007" + strings.Repeat("x", i), State: "approved"}
	}
	c := Card{Event: "pull.opened", Code: &Code{
		Provider: "github", Repository: " acme/web\u0000 ", Number: -3, Author: strings.Repeat("a", 400),
		Head: "feature\nbranch", Base: "main", State: "open", Checks: "passing", Reviews: reviews,
		MergeCommit: strings.Repeat("f", 80), Commits: intp(-1),
	}, Replication: &Replication{Trigger: "EVENT\u001b", Source: strings.Repeat("s", 400), Failed: intp(-2)}}
	Normalise(&c)
	code := c.Code
	if code.Repository != "acme/web" || code.Number != 0 || len([]rune(code.Author)) != 120 || code.Head != "feature\nbranch" ||
		len(code.Reviews) != 20 || code.Reviews[0].Name != "r" || len(code.MergeCommit) != 64 || code.Commits != nil {
		t.Errorf("code: %+v", code)
	}
	r := c.Replication
	if r.Trigger != "EVENT" || len(r.Source) != 300 || r.Failed != nil {
		t.Errorf("replication: %+v", r)
	}
	empty := Card{Event: "pull.opened", Code: &Code{}, Replication: &Replication{}}
	Normalise(&empty)
	if empty.Code != nil || empty.Replication != nil {
		t.Errorf("empty blocks are dropped: %+v %+v", empty.Code, empty.Replication)
	}
}

func TestTheCatalogueOffersGroupsBySource(t *testing.T) {
	offered := func(source string) []string {
		var out []string
		for _, g := range CatalogueGroups() {
			if slices.Contains(g.Sources, source) {
				out = append(out, g.Name)
			}
		}
		return out
	}
	if got := strings.Join(offered(SourceWebhook), ","); got != "Builds,Tasks,Images,Deploys,Other" {
		t.Errorf("webhook: %s", got)
	}
	for _, s := range []string{SourceGitLab, SourceGitHub, SourceBitbucket} {
		if got := strings.Join(offered(s), ","); got != "Builds,Code" {
			t.Errorf("%s: %s", s, got)
		}
	}
	if strings.Join(DefaultEventsFor(SourceWebhook), ",") != strings.Join(DefaultEvents(), ",") {
		t.Error("a webhook feed's defaults are stage 1's")
	}
	want := "build.started,build.done,build.failed,build.cancelled," +
		"pull.opened,pull.ready,pull.reopened,pull.review_requested,pull.approved,pull.changes_requested,pull.merged,pull.closed,push.done"
	if got := strings.Join(DefaultEventsFor(SourceGitHub), ","); got != want {
		t.Errorf("a code feed's defaults:\n got %s\nwant %s", got, want)
	}
}
