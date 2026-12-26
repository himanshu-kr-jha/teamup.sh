package feeds

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

func TestGlobMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, s string
		want       bool
	}{
		{"main", "main", true},
		{"main", "main2", false},
		{"main", "Main", false},
		{"release/*", "release/1.2", true},
		{"release/*", "release/1.2/hotfix", true},
		{"release/*", "release", false},
		{"*", "anything/at/all", true},
		{"feature-?", "feature-a", true},
		{"feature-?", "feature-ab", false},
		{"*-hotfix", "x-hotfix", true},
		{"a*b*c", "aXXbYYc", true},
		{"a*b*c", "aXXcYYb", false},
		{"", "", true},
		{"a.b", "aXb", false},
	} {
		if got := globMatch(c.pattern, c.s); got != c.want {
			t.Errorf("globMatch(%q, %q) = %v", c.pattern, c.s, got)
		}
	}
}

func TestFiltersAllow(t *testing.T) {
	failed := Card{Event: "build.failed", Status: StatusFailure, Alert: true, Environment: "Production", Branch: "main", Project: "Billing-API"}
	passed := Card{Event: "build.done", Status: StatusSuccess, Environment: "staging", Branch: "release/1.2", Project: "web"}
	rollback := Card{Event: "rollback.done", Status: StatusSuccess, Alert: true}
	bare := Card{Event: "image.pushed", Status: StatusSuccess}
	// A pull request, and its checks, name the branch it comes from; it goes into Base.
	intoMain := Card{Event: "pull.opened", Branch: "feature/x", Code: &Code{Number: 12, Head: "feature/x", Base: "main"}}
	mrPipeline := Card{Event: "build.done", Branch: "refs/merge-requests/3/head", Code: &Code{Number: 3, Head: "feature/y", Base: "main"}}

	for _, c := range []struct {
		name string
		f    Filters
		card Card
		want bool
	}{
		{"no filters pass anything", Filters{}, bare, true},
		{"failures only lets a failure in", Filters{FailuresOnly: true}, failed, true},
		{"failures only keeps a success out", Filters{FailuresOnly: true}, passed, false},
		{"failures only lets a rollback in", Filters{FailuresOnly: true}, rollback, true},
		{"environment ignores case", Filters{Environments: []string{"production"}}, failed, true},
		{"another environment is out", Filters{Environments: []string{"production"}}, passed, false},
		{"any of several environments", Filters{Environments: []string{"qa", "STAGING"}}, passed, true},
		{"no environment is out", Filters{Environments: []string{"production"}}, bare, false},
		{"branch exact", Filters{Branches: []string{"main"}}, failed, true},
		{"branch glob", Filters{Branches: []string{"main", "release/*"}}, passed, true},
		{"branch is case sensitive", Filters{Branches: []string{"MAIN"}}, failed, false},
		{"no branch is out", Filters{Branches: []string{"*"}}, bare, false},
		{"a pull request into the branch", Filters{Branches: []string{"main"}}, intoMain, true},
		{"a pull request from the branch", Filters{Branches: []string{"feature/*"}}, intoMain, true},
		{"a pull request between other branches is out", Filters{Branches: []string{"release/*"}}, intoMain, false},
		{"a merge request's pipeline, by its target", Filters{Branches: []string{"main"}}, mrPipeline, true},
		{"project ignores case", Filters{Projects: []string{"billing-api"}}, failed, true},
		{"another project is out", Filters{Projects: []string{"billing-api"}}, passed, false},
		{"all filters must pass", Filters{FailuresOnly: true, Environments: []string{"production"}, Branches: []string{"main"}, Projects: []string{"billing-api"}}, failed, true},
		{"one failing filter is enough to drop", Filters{FailuresOnly: true, Environments: []string{"staging"}}, failed, false},
	} {
		if got := c.f.Allows(c.card); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
	if !(Filters{}).Empty() || (Filters{FailuresOnly: true}).Empty() || (Filters{Projects: []string{"x"}}).Empty() {
		t.Error("Empty")
	}
}

func TestCleanFilters(t *testing.T) {
	got, msg := cleanFilters(Filters{
		Environments: []string{" production ", "Production", "", "staging"},
		Branches:     []string{"main", "main", " release/* "},
		Projects:     nil,
	})
	if msg != "" {
		t.Fatal(msg)
	}
	if strings.Join(got.Environments, ",") != "production,staging" || strings.Join(got.Branches, ",") != "main,release/*" {
		t.Errorf("cleaned: %+v", got)
	}
	if got.Projects == nil || got.Environments == nil || got.Branches == nil {
		t.Errorf("lists are never null: %+v", got)
	}
	long := strings.Repeat("a", 121)
	many := make([]string, 21)
	for i := range many {
		many[i] = "b" + strings.Repeat("x", i)
	}
	for name, f := range map[string]Filters{
		"too long":  {Branches: []string{long}},
		"too many":  {Projects: many},
		"two lines": {Environments: []string{"a\nb"}},
		"control":   {Environments: []string{"a\x00b"}},
	} {
		if _, msg := cleanFilters(f); msg == "" {
			t.Errorf("%s was accepted", name)
		}
	}
}

// Feeds with filters keep out what they do not pass, as skipped events.
func TestAFilteredFeedSkipsWhatItDoesNotPass(t *testing.T) {
	w := newWorld(t)
	f, _ := w.channelFeed(CreateInput{Filters: &Filters{FailuresOnly: true, Environments: []string{"production"}}})
	if !f.Filters.FailuresOnly || len(f.Filters.Environments) != 1 || f.Filters.Branches == nil {
		t.Fatalf("filters kept: %+v", f.Filters)
	}
	send := func(id, event, env string) Receipt {
		c := Card{Event: event, Environment: env}
		Normalise(&c)
		r, err := w.svc.Enqueue(w.ctx, f, c, id, false)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := send("1", "deploy.failed", "production"); r.State != StatePending {
		t.Errorf("a production failure: %s", r.State)
	}
	if r := send("2", "deploy.failed", "staging"); r.State != StateSkipped {
		t.Errorf("a staging failure: %s", r.State)
	}
	if r := send("3", "deploy.done", "production"); r.State != StateSkipped {
		t.Errorf("a production success: %s", r.State)
	}
	// The test button always posts.
	if e, err := w.svc.SendTest(w.ctx, w.admin, f.ID); err != nil || e.State != StatePending {
		t.Errorf("test event: %+v %v", e, err)
	}
	w.svc.deliverDue(w.ctx)
	if n := w.botMessages(w.channel); n != 2 {
		t.Errorf("posted %d, want the failure and the test", n)
	}
}

func TestFiltersAreChangedAndClearedOnUpdate(t *testing.T) {
	w := newWorld(t)
	f, _ := w.channelFeed(CreateInput{})
	if !f.Filters.Empty() {
		t.Fatalf("a new feed has none: %+v", f.Filters)
	}
	got, _, err := w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Filters: &Filters{Branches: []string{"main", "main"}}})
	if err != nil || len(got.Filters.Branches) != 1 {
		t.Fatalf("set: %+v %v", got, err)
	}
	// Leaving filters out leaves them.
	got, _, err = w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Name: strp("Renamed")})
	if err != nil || len(got.Filters.Branches) != 1 {
		t.Fatalf("untouched: %+v %v", got, err)
	}
	got, _, err = w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Filters: &Filters{}})
	if err != nil || !got.Filters.Empty() {
		t.Fatalf("cleared: %+v %v", got, err)
	}
	_, _, err = w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{Filters: &Filters{Branches: []string{strings.Repeat("a", 200)}}})
	if apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("a bad filter: %v", err)
	}
	_, _, err = w.svc.Create(w.ctx, w.admin, CreateInput{
		Name: "X", Destination: DestinationInput{Type: DestinationChannel, ID: w.channel.String()},
		Filters: &Filters{Projects: []string{"a\nb"}},
	})
	if apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("a bad filter on create: %v", err)
	}
}

func (w *world) selfFeed(a Actor, name string) (*Feed, error) {
	f, _, err := w.svc.Create(w.ctx, a, CreateInput{Name: name, Destination: DestinationInput{Type: DestinationPerson, ID: a.UserID.String()}})
	return f, err
}

func TestAnyoneMakesAndManagesTheirOwnPersonalFeed(t *testing.T) {
	w := newWorld(t)
	f, err := w.selfFeed(w.member, "My deploys")
	if err != nil {
		t.Fatalf("a member makes a feed to themselves: %v", err)
	}
	if !f.Personal || f.Destination.Type != DestinationPerson || f.Destination.ID != w.member.UserID {
		t.Fatalf("personal feed: %+v", f)
	}
	if _, err := w.svc.Get(w.ctx, w.member, f.ID); err != nil {
		t.Errorf("owner reads: %v", err)
	}
	if _, _, err := w.svc.Update(w.ctx, w.member, f.ID, UpdateInput{Filters: &Filters{FailuresOnly: true}}); err != nil {
		t.Errorf("owner edits: %v", err)
	}
	if _, err := w.svc.SendTest(w.ctx, w.member, f.ID); err != nil {
		t.Errorf("owner tests: %v", err)
	}
	if _, _, err := w.svc.ReplaceToken(w.ctx, w.member, f.ID); err != nil {
		t.Errorf("owner replaces the address: %v", err)
	}
	// Somebody else, even a channel admin, sees nothing of it.
	if _, err := w.svc.Get(w.ctx, w.chanAdmin, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("another person reads it: %v", err)
	}
	if err := w.svc.Delete(w.ctx, w.chanAdmin, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("another person deletes it: %v", err)
	}
	// An organization admin still sees and manages it.
	if _, err := w.svc.Get(w.ctx, w.admin, f.ID); err != nil {
		t.Errorf("an admin reads it: %v", err)
	}
	all, err := w.svc.List(w.ctx, w.admin, nil)
	if err != nil || len(all) != 1 {
		t.Errorf("an admin lists every feed: %v %v", all, err)
	}
	if err := w.svc.Delete(w.ctx, w.member, f.ID); err != nil {
		t.Errorf("owner deletes: %v", err)
	}
}

func TestMyFeedsAreThoseToMeAndNoChannelOrOtherPersonFeed(t *testing.T) {
	w := newWorld(t)
	mine, _ := w.selfFeed(w.member, "Mine")
	if _, err := w.selfFeed(w.chanAdmin, "Theirs"); err != nil {
		t.Fatal(err)
	}
	// A channel feed is not "mine"; a person feed an admin made for the member is.
	w.channelFeed(CreateInput{})
	made, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{
		Name: "From the admin", Destination: DestinationInput{Type: DestinationPerson, ID: w.member.UserID.String()},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := w.svc.ListMine(w.ctx, w.member)
	if err != nil || len(got) != 2 || got[0].ID != mine.ID || got[1].ID != made.ID {
		t.Fatalf("mine: %+v %v", got, err)
	}
	if got, err := w.svc.ListMine(w.ctx, w.chanAdmin); err != nil || len(got) != 1 || got[0].Name != "Theirs" {
		t.Errorf("another person's list: %+v %v", got, err)
	}
	// What an admin made for a person is theirs to manage (see feeds_test.go).
	if _, err := w.svc.Get(w.ctx, w.member, made.ID); err != nil {
		t.Errorf("a person manages the feed an admin made for them: %v", err)
	}
}

func TestAPersonalFeedPostsOnlyToItsOwnerAndAlertsOnlyOnFailure(t *testing.T) {
	w := newWorld(t)
	f, _ := w.selfFeed(w.member, "My deploys")
	other, _ := w.selfFeed(w.chanAdmin, "Not yours")
	_ = other
	var token string
	{
		_, s, err := w.svc.ReplaceToken(w.ctx, w.member, f.ID)
		if err != nil {
			t.Fatal(err)
		}
		token = s.Token
	}
	hook := func(body string) {
		t.Helper()
		if _, err := w.svc.Receive(w.ctx, token, Incoming{Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(body)}); err != nil {
			t.Fatal(err)
		}
	}
	hook(`{"event":"deploy.done","title":"Deployed"}`)
	hook(`{"event":"deploy.failed","title":"Deploy failed"}`)
	w.svc.deliverDue(w.ctx)
	inbox := w.inbox(f.ID, w.member.UserID)
	if inbox == uuid.Nil || w.botMessages(inbox) != 2 {
		t.Fatalf("inbox %s with %d messages", inbox, w.botMessages(inbox))
	}
	var elsewhere int
	_ = w.pool.QueryRow(w.ctx, `SELECT count(*) FROM messages WHERE kind = 'bot' AND feed_id = $1 AND channel_id <> $2`, f.ID, inbox).Scan(&elsewhere)
	if elsewhere != 0 {
		t.Errorf("%d messages went elsewhere", elsewhere)
	}
	notices := w.notifier.notices()
	if len(notices) != 1 || len(notices[0].to) != 1 || notices[0].to[0] != w.member.UserID {
		t.Errorf("only the failure notifies, and only the owner: %+v", notices)
	}
}

func TestPersonalFeedsAreCappedAndNotForOthers(t *testing.T) {
	w := newWorld(t)
	for i := 0; i < maxPersonalFeeds; i++ {
		if _, err := w.selfFeed(w.member, "Feed "+strings.Repeat("x", i+1)); err != nil {
			t.Fatalf("feed %d: %v", i, err)
		}
	}
	if _, err := w.selfFeed(w.member, "One too many"); apperrors.HTTPStatus(err) != http.StatusConflict && apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("past the cap: %v", err)
	}
	// Still no feeds into somebody else, or a team, for a plain member.
	if _, _, err := w.svc.Create(w.ctx, w.member, CreateInput{
		Name: "X", Destination: DestinationInput{Type: DestinationPerson, ID: w.chanAdmin.UserID.String()},
	}); apperrors.HTTPStatus(err) != http.StatusForbidden {
		t.Errorf("a feed to somebody else: %v", err)
	}
}

func TestFiltersAndPersonalFeedsOverHTTP(t *testing.T) {
	w := newWorld(t)
	r := w.api(w.member)
	code, body := call(t, r, http.MethodPost, "/api/feeds", map[string]any{
		"name":        "Mine",
		"destination": map[string]any{"type": "person", "id": w.member.UserID.String()},
		"filters":     map[string]any{"failuresOnly": true, "environments": []string{"production"}},
	})
	if code != http.StatusCreated {
		t.Fatalf("create: %d %v", code, body)
	}
	feed := checkFeed(t, body["feed"])
	if feed["personal"] != true {
		t.Errorf("personal: %v", feed["personal"])
	}
	filters := feed["filters"].(map[string]any)
	if keys(filters) != "branches,environments,failuresOnly,projects" || filters["failuresOnly"] != true {
		t.Errorf("filters: %v", filters)
	}
	code, body = call(t, r, http.MethodGet, "/api/feeds?mine=true", nil)
	if code != http.StatusOK || len(body["feeds"].([]any)) != 1 {
		t.Errorf("mine: %d %v", code, body)
	}
	if code, _ = call(t, r, http.MethodGet, "/api/feeds", nil); code != http.StatusForbidden {
		t.Errorf("every feed stays for admins: %d", code)
	}
	code, body = call(t, r, http.MethodPatch, "/api/feeds/"+feed["id"].(string), map[string]any{
		"filters": map[string]any{"branches": []string{strings.Repeat("a", 300)}},
	})
	if code != http.StatusBadRequest {
		t.Errorf("a bad filter: %d %v", code, body)
	}
}
