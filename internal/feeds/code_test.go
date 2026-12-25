package feeds

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// connect gives the world's organization a connection to a code host and
// repositories in it, as internal/integrations stores them.
func (w *world) connect(provider, status string, repos ...string) (uuid.UUID, map[string]uuid.UUID) {
	w.t.Helper()
	var conn uuid.UUID
	if err := w.pool.QueryRow(w.ctx, `
		INSERT INTO code_connections (org_id, provider, account, hook_key, secrets, status)
		VALUES ($1, $2, 'acme', $3, '\x00', $4) RETURNING id
	`, w.org.ID, provider, uuid.NewString(), status).Scan(&conn); err != nil {
		w.t.Fatal(err)
	}
	ids := map[string]uuid.UUID{}
	for i, name := range repos {
		var id uuid.UUID
		if err := w.pool.QueryRow(w.ctx, `
			INSERT INTO code_repositories (org_id, connection_id, provider, external_id, full_name, html_url, private)
			VALUES ($1, $2, $3, $4, $5::text, 'https://example.test/' || $5::text, $6) RETURNING id
		`, w.org.ID, conn, provider, uuid.NewString(), name, i%2 == 0).Scan(&id); err != nil {
			w.t.Fatal(err)
		}
		ids[name] = id
	}
	return conn, ids
}

func codeCard(event string) Card {
	return Card{Source: "github", Event: event, Title: "#12 Send invoice reminders",
		Code: &Code{Provider: "github", Repository: "acme/billing-api", Number: 12}}
}

func TestCodeFeedsAreMadeForAConnectedRepository(t *testing.T) {
	w := newWorld(t)
	channel := DestinationInput{Type: DestinationChannel, ID: w.channel.String()}

	_, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "GitHub", Source: SourceGitHub, Destination: channel})
	if apperrors.GetMessage(err) == "" || apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Fatalf("no connection, no GitHub feed: %v", err)
	}

	_, repos := w.connect(SourceGitHub, "active", "acme/billing-api", "acme/web")
	_, other := w.connect(SourceBitbucket, "active", "acme/bb-only")

	if _, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "GitHub", Source: SourceGitHub, Destination: channel,
		RepositoryID: other["acme/bb-only"].String()}); apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("a repository of another connection is refused: %v", err)
	}
	if _, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "x", Source: "svn", Destination: channel}); apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("an unknown source is refused: %v", err)
	}

	// A channel's admin makes one; the address and verification are not theirs to set.
	f, secrets, err := w.svc.Create(w.ctx, w.chanAdmin, CreateInput{Name: "GitHub", Source: SourceGitHub, Destination: channel,
		RepositoryID: repos["acme/billing-api"].String(), Verify: &VerifyInput{Mode: VerifyHMAC}})
	if err != nil {
		t.Fatal(err)
	}
	if f.Source != SourceGitHub || f.Repository == nil || f.Repository.Name != "acme/billing-api" || !f.Repository.Private ||
		!f.Repository.Present || f.URLHint != "" || f.Verify.Mode != VerifyNone || secrets.URL != "" || secrets.Secret != "" {
		t.Errorf("a GitHub feed: %+v %+v %+v", f, f.Repository, secrets)
	}
	if got, want := f.Events, DefaultEventsFor(SourceGitHub); len(got) != len(want) || got[0] != want[0] {
		t.Errorf("its default events are the code ones: %v", got)
	}
	if _, _, err := w.svc.ReplaceToken(w.ctx, w.chanAdmin, f.ID); apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("a GitHub feed has no address to replace: %v", err)
	}

	every, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "All of GitHub", Source: SourceGitHub, Destination: channel})
	if err != nil || every.Repository != nil {
		t.Fatalf("every repository: %+v %v", every, err)
	}

	// The JSON: a repository, or null for every one.
	raw, _ := json.Marshal(f)
	var shown map[string]any
	_ = json.Unmarshal(raw, &shown)
	if keys(shown["repository"].(map[string]any)) != "id,name,present,private" {
		t.Errorf("repository JSON: %v", shown["repository"])
	}
}

func TestCodeEventsReachTheFeedsOfTheirRepository(t *testing.T) {
	w := newWorld(t)
	conn, repos := w.connect(SourceGitHub, "active", "acme/billing-api", "acme/web")
	channel := DestinationInput{Type: DestinationChannel, ID: w.channel.String()}
	one, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Billing", Source: SourceGitHub, Destination: channel,
		RepositoryID: repos["acme/billing-api"].String()})
	if err != nil {
		t.Fatal(err)
	}
	every, _, _ := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Everything", Source: SourceGitHub, Destination: channel, Project: strp("shop")})
	web, _, _ := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Web", Source: SourceGitHub, Destination: channel,
		RepositoryID: repos["acme/web"].String()})
	hook, _ := w.channelFeed(CreateInput{Name: "Tekton"})

	ev := CodeEvent{OrgID: w.org.ID, ConnectionID: conn, RepositoryID: repos["acme/billing-api"], Source: SourceGitHub,
		DeliveryID: "github:d1#pull-12", Card: codeCard("pull.opened")}
	if err := w.svc.PublishCode(w.ctx, ev); err != nil {
		t.Fatal(err)
	}
	queued := func(f *Feed) []EventRecord {
		t.Helper()
		events, err := w.svc.Events(w.ctx, w.admin, f.ID, 50)
		if err != nil {
			t.Fatal(err)
		}
		return events
	}
	if got := queued(one); len(got) != 1 || got[0].Card.Project != "billing-api" || got[0].Card.Kind != KindPull ||
		got[0].Card.ChangeKey != "pull:github/acme/billing-api#12" || got[0].State != StatePending {
		t.Errorf("the repository's feed, named after the repository: %+v", got)
	}
	if got := queued(every); len(got) != 1 || got[0].Card.Project != "shop" {
		t.Errorf("the every-repository feed, with its own project: %+v", got)
	}
	if len(queued(web)) != 0 || len(queued(hook)) != 0 {
		t.Error("another repository's feed and a webhook feed get nothing")
	}

	// The repository's TeamUp project names it, before the feed's.
	var project uuid.UUID
	if err := w.pool.QueryRow(w.ctx, `
		INSERT INTO projects (org_id, name, key, lead_id) VALUES ($1, 'Billing', 'BIL', $2) RETURNING id
	`, w.org.ID, w.org.OwnerID).Scan(&project); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(w.ctx, `UPDATE code_repositories SET project_id = $2 WHERE id = $1`, repos["acme/billing-api"], project); err != nil {
		t.Fatal(err)
	}
	ev.DeliveryID, ev.Card = "github:d2#pull-12", codeCard("pull.merged")
	if err := w.svc.PublishCode(w.ctx, ev); err != nil {
		t.Fatal(err)
	}
	if got := queued(every); len(got) != 2 || got[0].Card.Project != "Billing" {
		t.Errorf("the TeamUp project first: %+v", got[0].Card)
	}

	// A repeated delivery is queued once; a chosen-out event is skipped.
	if err := w.svc.PublishCode(w.ctx, ev); err != nil {
		t.Fatal(err)
	}
	if len(queued(one)) != 2 {
		t.Error("a repeated delivery is one event")
	}
	if _, _, err := w.svc.Update(w.ctx, w.admin, one.ID, UpdateInput{Events: []string{"pull.merged"}}); err != nil {
		t.Fatal(err)
	}
	ev.DeliveryID, ev.Card = "github:d3#pull-12", codeCard("pull.reviewed")
	_ = w.svc.PublishCode(w.ctx, ev)
	if got := queued(one); got[0].State != StateSkipped {
		t.Errorf("an event the feed does not choose is skipped: %+v", got[0])
	}

	// Delivered as any event is: a pull card in the channel.
	if err := w.svc.deliverDue(w.ctx); err != nil {
		t.Fatal(err)
	}
	var kind string
	if err := w.pool.QueryRow(w.ctx, `
		SELECT card->>'kind' FROM messages WHERE channel_id = $1 AND kind = 'bot' AND feed_id = $2 LIMIT 1
	`, w.channel, one.ID).Scan(&kind); err != nil || kind != KindPull {
		t.Errorf("posted: %q %v", kind, err)
	}
}

func TestRemovingAConnectionArchivesItsFeedsConversations(t *testing.T) {
	w := newWorld(t)
	conn, _ := w.connect(SourceBitbucket, "active", "acme/web")
	f, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Bitbucket", Source: SourceBitbucket,
		Destination: DestinationInput{Type: DestinationPerson, ID: w.member.UserID.String()}})
	if err != nil {
		t.Fatal(err)
	}
	inbox, err := w.chat.OpenFeedInbox(w.ctx, w.org.ID, f.ID, w.member.UserID, f.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.svc.ConnectionRemoved(w.ctx, conn); err != nil {
		t.Fatal(err)
	}
	var archived bool
	_ = w.pool.QueryRow(w.ctx, `SELECT is_archived FROM channels WHERE id = $1`, inbox).Scan(&archived)
	if !archived {
		t.Error("the person's conversation with the feed is archived")
	}
	if _, err := w.pool.Exec(w.ctx, `DELETE FROM code_connections WHERE id = $1`, conn); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.Get(w.ctx, w.admin, f.ID); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("the feed goes with its connection: %v", err)
	}
}

func TestTheRepositoriesAFeedCanRead(t *testing.T) {
	w := newWorld(t)
	src, err := w.svc.Repositories(w.ctx, w.admin, SourceGitHub, nil)
	if err != nil || src.Connected || len(src.Repositories) != 0 {
		t.Fatalf("nothing connected: %+v %v", src, err)
	}
	_, repos := w.connect(SourceGitHub, "active", "acme/web", "acme/billing-api", "acme/gone")
	if _, err := w.pool.Exec(w.ctx, `UPDATE code_repositories SET present = FALSE WHERE id = $1`, repos["acme/gone"]); err != nil {
		t.Fatal(err)
	}
	src, err = w.svc.Repositories(w.ctx, w.chanAdmin, SourceGitHub, &w.channel)
	if err != nil || !src.Connected || src.Account != "acme" || len(src.Repositories) != 2 || src.Repositories[0].Name != "acme/billing-api" {
		t.Errorf("a channel's admin sees the present repositories by name: %+v %v", src, err)
	}
	if _, err := w.svc.Repositories(w.ctx, w.member, SourceGitHub, &w.channel); apperrors.HTTPStatus(err) != http.StatusNotFound {
		t.Errorf("a plain member does not: %v", err)
	}
	if src, err := w.svc.Repositories(w.ctx, w.chanAdmin, SourceGitHub, nil); err != nil || src.Every || len(src.Repositories) != 1 {
		t.Errorf("without a channel, every repository is for organization admins; others see the public ones: %+v %v", src, err)
	}
	if _, err := w.svc.Repositories(w.ctx, w.admin, SourceWebhook, nil); apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("only code hosts have repositories: %v", err)
	}

	broken, _ := w.connect(SourceBitbucket, "broken")
	_ = broken
	if src, _ := w.svc.Repositories(w.ctx, w.admin, SourceBitbucket, nil); src.Connected {
		t.Error("a broken connection is not connected")
	}

	status, body := call(t, w.api(w.admin), http.MethodGet, "/api/feed-repositories?source=github", nil)
	if status != http.StatusOK || keys(body) != "account,connected,every,repositories" {
		t.Errorf("the route: %d %v", status, body)
	}
}

func TestGitLabFeedsAlwaysCheckTheirSecretToken(t *testing.T) {
	w := newWorld(t)
	f, secrets, err := w.svc.Create(w.ctx, w.chanAdmin, CreateInput{Name: "GitLab", Source: SourceGitLab,
		Destination: DestinationInput{Type: DestinationChannel, ID: w.channel.String()}})
	if err != nil {
		t.Fatal(err)
	}
	if f.Verify.Mode != VerifyHeader || f.Verify.Header != "X-Gitlab-Token" || secrets.URL == "" || secrets.Secret == "" {
		t.Fatalf("a GitLab feed: %+v %+v", f.Verify, secrets)
	}
	if _, _, err := w.svc.Update(w.ctx, w.chanAdmin, f.ID, UpdateInput{Verify: &VerifyInput{Mode: VerifyNone}}); apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("its token cannot be turned off: %v", err)
	}

	r := hookServer(w.svc)
	h, body := loadFixture(t, "gitlab-merge-request-opened.json")
	h.Del("X-Gitlab-Token")
	if got := postHook(t, r, path(secrets.URL), h, body); got.status != http.StatusUnauthorized {
		t.Errorf("no token: %d", got.status)
	}
	h.Set("X-Gitlab-Token", "tuh_not-the-one")
	if got := postHook(t, r, path(secrets.URL), h, body); got.status != http.StatusUnauthorized {
		t.Errorf("a wrong token: %d", got.status)
	}
	h.Set("X-Gitlab-Token", secrets.Secret)
	got := postHook(t, r, path(secrets.URL), h, body)
	if got.status != http.StatusAccepted || got.body["state"] != StatePending {
		t.Fatalf("the right token: %d %v", got.status, got.body)
	}
	events, _ := w.svc.Events(w.ctx, w.admin, f.ID, 10)
	if len(events) != 1 || events[0].Card.Event != "pull.opened" || events[0].Card.Code == nil {
		t.Errorf("queued: %+v", events)
	}
}

func TestATektonFeedsDashboardAddress(t *testing.T) {
	w := newWorld(t)
	if _, _, err := w.svc.Create(w.ctx, w.admin, CreateInput{Name: "Tekton", DashboardURL: strp("javascript:alert(1)"),
		Destination: DestinationInput{Type: DestinationChannel, ID: w.channel.String()}}); apperrors.HTTPStatus(err) != http.StatusBadRequest {
		t.Errorf("only an http or https address: %v", err)
	}
	f, _ := w.channelFeed(CreateInput{DashboardURL: strp(" https://tekton.example.com ")})
	if f.DashboardURL != "https://tekton.example.com" {
		t.Errorf("kept: %q", f.DashboardURL)
	}
	f, _, err := w.svc.Update(w.ctx, w.admin, f.ID, UpdateInput{DashboardURL: strp("")})
	if err != nil || f.DashboardURL != "" {
		t.Errorf("cleared: %+v %v", f, err)
	}
}

func strp(s string) *string { return &s }
