package integrations

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/chat"
	"github.com/teamup/teamup/internal/feeds"
	"github.com/teamup/teamup/internal/tasks"
	"github.com/teamup/teamup/internal/testsupport"
)

// feedsWorld is an organization connected to GitHub and Bitbucket, with a
// channel, the real chat and feeds services, and integrations sending to them.
type feedsWorld struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	org     *testsupport.Org
	channel uuid.UUID
	s       *Service
	feeds   *feeds.Service
	admin   feeds.Actor
}

const bbHookSecret = "bitbucket-webhook-secret"

func newFeedsWorld(t *testing.T) *feedsWorld {
	t.Helper()
	pool := testsupport.DB(t)
	org := testsupport.SeedOrg(t, pool)
	channel := testsupport.SeedChannel(t, pool, org, "dev-"+uuid.NewString()[:6], org.OwnerID)
	chatSvc := chat.NewService(pool, nil)
	chatSvc.SetLogger(zerolog.Nop())
	feedsSvc, err := feeds.NewService(pool, chatSvc, feeds.Config{BaseURL: "https://teamup.example", Secret: "a-test-auth-secret-of-at-least-32-characters"})
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, Config{BaseURL: "https://teamup.example", Secret: "a-server-secret-long-enough"}, tasks.NewService(pool))
	s.SetLogger(zerolog.New(zerolog.NewTestWriter(t)))
	s.SetFeeds(feedsSvc)
	return &feedsWorld{t: t, ctx: context.Background(), pool: pool, org: org, channel: channel, s: s, feeds: feedsSvc,
		admin: feeds.Actor{OrgID: org.ID, UserID: org.OwnerID, OrgAdmin: true}}
}

// connect makes an active connection with its webhook secret sealed, as
// connecting does, and returns its hook key.
func (w *feedsWorld) connect(provider string) string {
	w.t.Helper()
	var sealed []byte
	var err error
	if provider == "github" {
		sealed, err = w.s.box.Seal(githubSecrets{WebhookSecret: webhookSecret})
	} else {
		sealed, err = w.s.box.Seal(bitbucketSecrets{WebhookSecret: bbHookSecret})
	}
	if err != nil {
		w.t.Fatal(err)
	}
	key := randomKey()
	if _, err := w.pool.Exec(w.ctx, `
		INSERT INTO code_connections (org_id, provider, account, hook_key, secrets, status)
		VALUES ($1, $2, 'acme', $3, $4, 'active')`, w.org.ID, provider, key, sealed); err != nil {
		w.t.Fatal(err)
	}
	return key
}

// repository is a repository the connection has seen, by name.
func (w *feedsWorld) repository(name string) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.pool.QueryRow(w.ctx, `SELECT id FROM code_repositories WHERE org_id = $1 AND full_name = $2`, w.org.ID, name).Scan(&id); err != nil {
		w.t.Fatalf("repository %s: %v", name, err)
	}
	return id
}

func (w *feedsWorld) feed(source string, repository uuid.UUID) *feeds.Feed {
	w.t.Helper()
	in := feeds.CreateInput{Name: "Code", Source: source,
		Destination: feeds.DestinationInput{Type: feeds.DestinationChannel, ID: w.channel.String()}}
	if repository != uuid.Nil {
		in.RepositoryID = repository.String()
	}
	f, _, err := w.feeds.Create(w.ctx, w.admin, in)
	if err != nil {
		w.t.Fatal(err)
	}
	return f
}

// cards are the cards queued for a feed, oldest first.
func (w *feedsWorld) cards(f *feeds.Feed) []feeds.Card {
	w.t.Helper()
	events, err := w.feeds.Events(w.ctx, w.admin, f.ID, 200)
	if err != nil {
		w.t.Fatal(err)
	}
	out := make([]feeds.Card, len(events))
	for i, e := range events {
		out[len(events)-1-i] = e.Card
	}
	return out
}

func TestGitHubEventsReachTheFeedsOfTheirRepository(t *testing.T) {
	w := newFeedsWorld(t)
	hookKey := w.connect("github")
	send := func(kind, delivery string, payload any) {
		t.Helper()
		body, _ := json.Marshal(payload)
		if err := w.s.GitHubEvent(w.ctx, hookKey, kind, delivery, sign(body), body); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
	repo := map[string]any{"id": 1, "full_name": "acme/billing-api", "html_url": "https://github.com/acme/billing-api",
		"private": true, "default_branch": "main"}
	pull := func(state string, merged bool) map[string]any {
		return map[string]any{"number": 12, "title": "Send invoice reminders", "state": state, "merged": merged,
			"html_url": "https://github.com/acme/billing-api/pull/12", "user": map[string]any{"login": "asha"},
			"head": map[string]any{"ref": "bil-31-reminders", "sha": "5f1d0e8c9b7a6f5e4d3c2b1a09f8e7d6c5b4a392"},
			"base": map[string]any{"ref": "main"}, "merge_commit_sha": "a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0",
			"requested_reviewers": []any{map[string]any{"login": "ravi"}}}
	}

	// The repository is known once GitHub has said anything about it.
	send("pull_request", "d1", map[string]any{"action": "opened", "pull_request": pull("open", false), "repository": repo,
		"sender": map[string]any{"login": "asha"}})
	billing := w.feed("github", w.repository("acme/billing-api"))
	every := w.feed("github", uuid.Nil)
	if c := w.cards(billing); len(c) != 0 {
		t.Fatalf("a feed made afterwards has nothing from before: %+v", c)
	}

	send("pull_request", "d2", map[string]any{"action": "opened", "pull_request": pull("open", false), "repository": repo,
		"sender": map[string]any{"login": "asha"}})
	send("pull_request_review", "d3", map[string]any{"action": "submitted", "review": map[string]any{"state": "approved",
		"user": map[string]any{"login": "ravi"}}, "pull_request": pull("open", false), "repository": repo})
	send("check_suite", "d4", map[string]any{"action": "completed", "check_suite": map[string]any{
		"conclusion": "failure", "head_sha": "5f1d0e8c9b7a6f5e4d3c2b1a09f8e7d6c5b4a392", "head_branch": "bil-31-reminders",
		"app": map[string]any{"name": "GitHub Actions"}, "pull_requests": []any{map[string]any{"number": 12}}}, "repository": repo})
	send("pull_request", "d5", map[string]any{"action": "closed", "pull_request": pull("closed", true), "repository": repo,
		"sender": map[string]any{"login": "ravi"}})
	send("push", "d6", map[string]any{"ref": "refs/heads/main", "after": "a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0",
		"compare": "https://github.com/acme/billing-api/compare/5f1d0e8c9b7a...a9b8c7d6e5f4", "repository": repo,
		"pusher": map[string]any{"name": "ravi"}, "commits": []any{
			map[string]any{"id": "a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0", "message": "Merge pull request #12\n\nSend invoice reminders",
				"timestamp": "2026-12-24T11:02:15Z", "author": map[string]any{"name": "Ravi", "username": "ravi"}}}})
	send("push", "d7", map[string]any{"ref": "refs/heads/bil-31-reminders", "after": "5f1d", "repository": repo,
		"commits": []any{}})
	// A repeated delivery is acted on once, as it always was.
	send("pull_request_review", "d3", map[string]any{"action": "submitted", "review": map[string]any{"state": "approved",
		"user": map[string]any{"login": "ravi"}}, "pull_request": pull("open", false), "repository": repo})

	got := w.cards(billing)
	events := []string{}
	for _, c := range got {
		events = append(events, c.Event)
	}
	want := []string{"pull.opened", "pull.approved", "build.failed", "pull.merged", "push.done"}
	if len(events) != len(want) {
		t.Fatalf("events: %v, want %v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("events: %v, want %v", events, want)
		}
	}
	opened, approved, ci, merged, push := got[0], got[1], got[2], got[3], got[4]
	if opened.Kind != feeds.KindPull || opened.Source != "github" || opened.Title != "#12 Send invoice reminders" ||
		opened.URL != "https://github.com/acme/billing-api/pull/12" || opened.Project != "billing-api" ||
		opened.ChangeKey != "pull:github/acme/billing-api#12" || opened.Commit != "5f1d0e8c9b7a6f5e4d3c2b1a09f8e7d6c5b4a392" {
		t.Errorf("opened: %+v", opened)
	}
	if c := opened.Code; c == nil || c.Repository != "acme/billing-api" || c.Number != 12 || c.Author != "asha" ||
		c.Head != "bil-31-reminders" || c.Base != "main" || c.State != "open" || len(c.Reviews) != 1 ||
		c.Reviews[0] != (feeds.Review{Name: "ravi", State: "requested"}) {
		t.Errorf("opened's code: %+v", opened.Code)
	}
	if approved.Status != "success" || approved.Code.Actor != "ravi" || approved.Code.Reviews[0].State != "approved" {
		t.Errorf("approved: %+v %+v", approved, approved.Code)
	}
	if ci.Kind != feeds.KindBuild || ci.Status != "failure" || !ci.Alert || ci.Pipeline == nil || ci.Pipeline.Name != "GitHub Actions" ||
		ci.Code == nil || ci.Code.Checks != "failing" || ci.ChangeKey != "pull:github/acme/billing-api#12" ||
		ci.URL != "https://github.com/acme/billing-api/pull/12/checks" {
		t.Errorf("a failed check suite: %+v %+v", ci, ci.Code)
	}
	if merged.Code.State != "merged" || merged.Code.Actor != "ravi" || merged.Code.Checks != "failing" ||
		merged.Code.MergeCommit != "a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0" || merged.Commit != "a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0" {
		t.Errorf("merged: %+v %+v", merged, merged.Code)
	}
	if push.Kind != feeds.KindPush || push.Title != "Pushed 1 commit to main" || push.Text != "Merge pull request #12" ||
		push.Branch != "main" || push.ChangeKey != "commit:a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b0" ||
		push.Code.Author != "ravi" || push.URL != "https://github.com/acme/billing-api/compare/5f1d0e8c9b7a...a9b8c7d6e5f4" {
		t.Errorf("push: %+v %+v", push, push.Code)
	}
	if len(w.cards(every)) != len(want) {
		t.Errorf("the every-repository feed has them too: %d", len(w.cards(every)))
	}

	// Another repository's events do not reach a feed of this one.
	other := map[string]any{"id": 2, "full_name": "acme/web", "html_url": "https://github.com/acme/web", "default_branch": "main"}
	send("pull_request", "d8", map[string]any{"action": "opened", "pull_request": pull("open", false), "repository": other,
		"sender": map[string]any{"login": "asha"}})
	if len(w.cards(billing)) != len(want) || len(w.cards(every)) != len(want)+1 {
		t.Error("only the every-repository feed hears of another repository")
	}

	// Disconnecting removes the feeds.
	if err := w.s.Disconnect(w.ctx, w.org.ID, "github"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.feeds.Get(w.ctx, w.admin, billing.ID); err == nil {
		t.Error("the feed went with the connection")
	}
}

func TestBitbucketEventsReachTheFeedsOfTheirRepository(t *testing.T) {
	w := newFeedsWorld(t)
	hookKey := w.connect("bitbucket")
	send := func(kind, delivery string, payload any) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		if err := w.s.BitbucketEvent(w.ctx, hookKey, kind, delivery, signWith(bbHookSecret, raw), raw); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
	repo := map[string]any{"uuid": "{r1}", "full_name": "acme/cortex", "is_private": true,
		"links":      map[string]any{"html": map[string]any{"href": "https://bitbucket.org/acme/cortex"}},
		"mainbranch": map[string]any{"name": "develop"}}
	alice := map[string]any{"uuid": "{alice}", "display_name": "Alice"}
	bob := map[string]any{"uuid": "{bob}", "display_name": "Bob"}
	pull := func(state string, reviewers ...any) map[string]any {
		return map[string]any{"id": 3, "title": "Better ranking", "state": state, "author": alice,
			"source":       map[string]any{"branch": map[string]any{"name": "feature/ranking"}, "commit": map[string]any{"hash": "c0ffee00"}},
			"destination":  map[string]any{"branch": map[string]any{"name": "develop"}},
			"merge_commit": map[string]any{"hash": "beef0000"},
			"reviewers":    reviewers, "links": map[string]any{"html": map[string]any{"href": "https://bitbucket.org/acme/cortex/pull-requests/3"}},
			"created_on": "2026-12-24T09:00:00Z", "updated_on": "2026-12-24T09:00:00Z"}
	}
	send("repo:created", "", map[string]any{"repository": repo})
	f := w.feed("bitbucket", w.repository("acme/cortex"))

	send("pullrequest:created", "b1", map[string]any{"actor": alice, "pullrequest": pull("OPEN"), "repository": repo})
	send("pullrequest:updated", "b2", map[string]any{"actor": alice, "pullrequest": pull("OPEN", bob), "repository": repo})
	send("pullrequest:changes_request_created", "b3", map[string]any{"actor": bob, "pullrequest": pull("OPEN", bob),
		"repository": repo, "changes_request": map[string]any{"user": bob}})
	send("repo:commit_status_updated", "b4", map[string]any{"repository": repo, "commit_status": map[string]any{
		"state": "SUCCESSFUL", "name": "Pipeline #41", "refname": "feature/ranking", "url": "https://bitbucket.org/acme/cortex/pipelines/41",
		"commit": map[string]any{"hash": "c0ffee00"}}})
	send("pullrequest:fulfilled", "b5", map[string]any{"actor": bob, "pullrequest": pull("MERGED", bob), "repository": repo})
	send("repo:push", "b6", map[string]any{"repository": repo, "actor": bob, "push": map[string]any{"changes": []any{
		map[string]any{"new": map[string]any{"type": "branch", "name": "develop", "target": map[string]any{"hash": "beef0000"}},
			"links":   map[string]any{"html": map[string]any{"href": "https://bitbucket.org/acme/cortex/branches/compare/beef0000..c0ffee00"}},
			"commits": []any{map[string]any{"hash": "beef0000", "message": "Merged in feature/ranking (pull request #3)\n", "date": "2026-12-24T10:00:00Z"}}},
		map[string]any{"new": map[string]any{"type": "branch", "name": "feature/other"}, "commits": []any{}},
	}}})

	got := w.cards(f)
	events := []string{}
	for _, c := range got {
		events = append(events, c.Event)
	}
	want := "pull.opened,pull.review_requested,pull.changes_requested,build.done,pull.merged,push.done"
	if joined := join(events); joined != want {
		t.Fatalf("events: %s, want %s", joined, want)
	}
	asked, changes, build, merged, push := got[1], got[2], got[3], got[4], got[5]
	if asked.Code.Actor != "Bob" || asked.ChangeKey != "pull:bitbucket/acme/cortex#3" {
		t.Errorf("review asked: %+v %+v", asked, asked.Code)
	}
	if changes.Status != "warning" || changes.Code.Actor != "Bob" || changes.Code.Reviews[0] != (feeds.Review{Name: "Bob", State: "changes_requested"}) {
		t.Errorf("changes asked for: %+v %+v", changes, changes.Code)
	}
	if build.Pipeline == nil || build.Pipeline.Name != "Pipeline #41" || build.URL != "https://bitbucket.org/acme/cortex/pipelines/41" ||
		build.Commit != "c0ffee00" || build.Code == nil || build.Code.Number != 3 || build.Code.Checks != "passing" {
		t.Errorf("build: %+v %+v", build, build.Code)
	}
	if merged.Code.MergeCommit != "beef0000" || merged.Code.State != "merged" || merged.Code.Actor != "Bob" {
		t.Errorf("merged: %+v", merged.Code)
	}
	if push.Branch != "develop" || push.Commit != "beef0000" || push.Code.Author != "Bob" || push.Text != "Merged in feature/ranking (pull request #3)" {
		t.Errorf("push: %+v %+v", push, push.Code)
	}
}

func join(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ","
		}
		out += v
	}
	return out
}
