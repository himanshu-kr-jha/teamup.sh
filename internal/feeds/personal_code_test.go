package feeds

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// grantProject puts a repository in a new TeamUp project and gives a person
// access to it, as internal/integrations records an approved request.
func (w *world) grantProject(repo, user uuid.UUID) (project, grant uuid.UUID) {
	w.t.Helper()
	if err := w.pool.QueryRow(w.ctx, `
		INSERT INTO projects (org_id, name, key, lead_id) VALUES ($1, 'Billing', 'BIL', $2) RETURNING id
	`, w.org.ID, w.org.OwnerID).Scan(&project); err != nil {
		w.t.Fatal(err)
	}
	if _, err := w.pool.Exec(w.ctx, `UPDATE code_repositories SET project_id = $2 WHERE id = $1`, repo, project); err != nil {
		w.t.Fatal(err)
	}
	if err := w.pool.QueryRow(w.ctx, `
		INSERT INTO project_access_grants (org_id, project_id, user_id, level) VALUES ($1, $2, $3, 'read') RETURNING id
	`, w.org.ID, project, user).Scan(&grant); err != nil {
		w.t.Fatal(err)
	}
	return project, grant
}

func (w *world) selfCodeFeed(a Actor, source, repository string) (*Feed, error) {
	f, _, err := w.svc.Create(w.ctx, a, CreateInput{Name: "My code", Source: source, RepositoryID: repository,
		Destination: DestinationInput{Type: DestinationPerson, ID: a.UserID.String()}})
	return f, err
}

// A plain member's own GitHub or Bitbucket feed reads one repository they can
// see: a public one, or one of a project they hold access to. Never every
// repository, and never a private one they cannot reach.
func TestAMemberFollowsOnlyTheRepositoriesTheyCanSee(t *testing.T) {
	w := newWorld(t)
	// connect makes the first, third, ... repository private.
	_, repos := w.connect(SourceGitHub, "active", "acme/payroll", "acme/site", "acme/billing")
	_, grant := w.grantProject(repos["acme/billing"], w.member.UserID)

	if _, err := w.selfCodeFeed(w.member, SourceGitHub, ""); apperrors.HTTPStatus(err) != http.StatusForbidden {
		t.Errorf("every repository is for organization admins: %v", err)
	}
	if _, err := w.selfCodeFeed(w.member, SourceGitHub, repos["acme/payroll"].String()); apperrors.HTTPStatus(err) != http.StatusForbidden {
		t.Errorf("a private repository without access: %v", err)
	}
	if f, err := w.selfCodeFeed(w.member, SourceGitHub, repos["acme/site"].String()); err != nil || !f.Personal {
		t.Errorf("a public repository: %+v %v", f, err)
	}
	if _, err := w.selfCodeFeed(w.member, SourceGitHub, repos["acme/billing"].String()); err != nil {
		t.Errorf("a private repository of a project they hold access to: %v", err)
	}

	src, err := w.svc.Repositories(w.ctx, w.member, SourceGitHub, nil)
	if err != nil || !src.Connected || src.Every || len(src.Repositories) != 2 ||
		src.Repositories[0].Name != "acme/billing" || src.Repositories[1].Name != "acme/site" {
		t.Errorf("a member is offered what they can see, and not every repository: %+v %v", src, err)
	}

	if _, err := w.pool.Exec(w.ctx, `UPDATE project_access_grants SET revoked_at = NOW() WHERE id = $1`, grant); err != nil {
		t.Fatal(err)
	}
	if _, err := w.selfCodeFeed(w.member, SourceGitHub, repos["acme/billing"].String()); apperrors.HTTPStatus(err) != http.StatusForbidden {
		t.Errorf("access taken away: %v", err)
	}
	if src, _ := w.svc.Repositories(w.ctx, w.member, SourceGitHub, nil); len(src.Repositories) != 1 {
		t.Errorf("access taken away, the form offers less: %+v", src)
	}

	// An organization admin's own feed may read everything, as any feed of theirs.
	if _, err := w.selfCodeFeed(w.admin, SourceGitHub, ""); err != nil {
		t.Errorf("an admin's own feed of every repository: %v", err)
	}
	if src, _ := w.svc.Repositories(w.ctx, w.admin, SourceGitHub, nil); !src.Every || len(src.Repositories) != 3 {
		t.Errorf("an admin sees every repository: %+v", src)
	}
	if src, _ := w.svc.Repositories(w.ctx, w.chanAdmin, SourceGitHub, &w.channel); !src.Every || len(src.Repositories) != 3 {
		t.Errorf("a channel's admin, for that channel, too: %+v", src)
	}

	// The route the form calls, without a channel, for a plain member.
	status, body := call(t, w.api(w.member), http.MethodGet, "/api/feed-repositories?source=github", nil)
	if status != http.StatusOK || body["every"] != false || len(body["repositories"].([]any)) != 1 {
		t.Errorf("the route: %d %v", status, body)
	}
	status, body = call(t, w.api(w.member), http.MethodPost, "/api/feeds", map[string]any{
		"name": "Payroll", "source": "github", "repositoryId": "",
		"destination": map[string]any{"type": "person", "id": w.member.UserID.String()},
	})
	if status != http.StatusForbidden {
		t.Errorf("every repository over HTTP: %d %v", status, body)
	}
}

// The cap holds against many creates at once.
func TestThePersonalFeedCapHoldsUnderConcurrentCreates(t *testing.T) {
	w := newWorld(t)
	var wg sync.WaitGroup
	for i := range 2 * maxPersonalFeeds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = w.selfFeed(w.member, "Feed "+strings.Repeat("x", i+1))
		}()
	}
	wg.Wait()
	var n int
	if err := w.pool.QueryRow(w.ctx, `SELECT count(*) FROM feeds f WHERE f.personal
		AND EXISTS (SELECT 1 FROM feed_destinations d WHERE d.feed_id = f.id AND d.user_id = $1)`, w.member.UserID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != maxPersonalFeeds {
		t.Errorf("personal feeds: %d, want %d", n, maxPersonalFeeds)
	}
}
