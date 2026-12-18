package drive

// What the Drive stage 4 tests add to the stage 2 world: sharing as the
// browser asks for it, Shared with me, teams, and a notifier that records what
// it was asked to send.
//
// Written before the build, from .scratch/drive/spec.md section 4; the names
// the spec does not fix are in .scratch/drive/stage-4-test-contract.md.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// ── Notifications ────────────────────────────────────────────────────────

// sent is one notification Drive asked for.
type sent struct {
	org, user   uuid.UUID
	kind, title string
	body        string
	data        map[string]any
}

// notifier stands in for internal/notifications' Notify, which every other
// service is given through SetNotifier.
type notifier struct {
	mu   sync.Mutex
	sent []sent
}

func (n *notifier) Notify(_ context.Context, orgID, userID uuid.UUID, kind, title, body string, data map[string]any) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, sent{org: orgID, user: userID, kind: kind, title: title, body: body, data: data})
	return nil
}

// to lists what was sent to one person.
func (n *notifier) to(user uuid.UUID) []sent {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []sent
	for _, s := range n.sent {
		if s.user == user {
			out = append(out, s)
		}
	}
	return out
}

func (n *notifier) all() []sent {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]sent(nil), n.sent...)
}

// shareWorld is the stage 2 world with a notifier wired into Drive.
type shareWorld struct {
	*world
	notes *notifier
}

func newShareWorld(t *testing.T) *shareWorld {
	t.Helper()
	w := newWorld(t)
	n := &notifier{}
	w.svc.SetNotifier(n)
	return &shareWorld{world: w, notes: n}
}

// ── Teams ────────────────────────────────────────────────────────────────

// team makes a team of the world's organization with these direct members.
func (w *world) team(name string, members ...uuid.UUID) uuid.UUID {
	w.t.Helper()
	return testsupport.SeedTeam(w.t, w.pool, w.org, name, nil, nil, members...)
}

func (w *world) joinTeam(team, user uuid.UUID) {
	w.t.Helper()
	w.exec(`INSERT INTO team_members (team_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, team, user)
}

func (w *world) leaveTeam(team, user uuid.UUID) {
	w.t.Helper()
	w.exec(`DELETE FROM team_members WHERE team_id = $1 AND user_id = $2`, team, user)
}

// ── Sharing JSON (see the contract) ──────────────────────────────────────

type namedJSON struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type grantJSON struct {
	ID         uuid.UUID  `json:"id"`
	User       *namedJSON `json:"user"`
	Team       *namedJSON `json:"team"`
	Role       string     `json:"role"`
	Inherited  bool       `json:"inherited"`
	FromFolder *namedJSON `json:"fromFolder"`
}

type sharingJSON struct {
	Owner      namedJSON   `json:"owner"`
	LinkAccess string      `json:"linkAccess"`
	Grants     []grantJSON `json:"grants"`
}

// grantFor finds the grant to a person or a team, inherited or not.
func (s sharingJSON) grantFor(id uuid.UUID) *grantJSON {
	for i, g := range s.Grants {
		if (g.User != nil && g.User.ID == id) || (g.Team != nil && g.Team.ID == id) {
			return &s.Grants[i]
		}
	}
	return nil
}

type sharedItemJSON struct {
	itemJSON
	SharedByName string    `json:"sharedByName"`
	SharedAt     time.Time `json:"sharedAt"`
}

// to is one grant as PUT /sharing takes it.
type to struct {
	user, team uuid.UUID
	role       string
}

func toUser(id uuid.UUID, role string) to { return to{user: id, role: role} }
func toTeam(id uuid.UUID, role string) to { return to{team: id, role: role} }

func grantsBody(grants []to) []map[string]any {
	out := []map[string]any{}
	for _, g := range grants {
		m := map[string]any{"role": g.role}
		if g.user != uuid.Nil {
			m["userId"] = g.user
		}
		if g.team != uuid.Nil {
			m["teamId"] = g.team
		}
		out = append(out, m)
	}
	return out
}

// putSharing replaces an item's own grants and sets its link access, as who.
func (w *world) putSharing(who, item uuid.UUID, linkAccess string, grants ...to) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.do(who, http.MethodPut, "/api/drive/items/"+item.String()+"/sharing", map[string]any{
		"grants": grantsBody(grants), "linkAccess": linkAccess,
	})
}

// share is putSharing that must succeed.
func (w *world) share(who, item uuid.UUID, linkAccess string, grants ...to) sharingJSON {
	w.t.Helper()
	rec := w.putSharing(who, item, linkAccess, grants...)
	expectCode(w.t, rec, http.StatusOK, "PUT /drive/items/:id/sharing")
	return decode[sharingJSON](w.t, rec)
}

func (w *world) sharing(who, item uuid.UUID) sharingJSON {
	w.t.Helper()
	rec := w.do(who, http.MethodGet, "/api/drive/items/"+item.String()+"/sharing", nil)
	expectCode(w.t, rec, http.StatusOK, "GET /drive/items/:id/sharing")
	return decode[sharingJSON](w.t, rec)
}

func (w *world) sharedWith(who uuid.UUID) []sharedItemJSON {
	w.t.Helper()
	rec := w.do(who, http.MethodGet, "/api/drive/shared", nil)
	expectCode(w.t, rec, http.StatusOK, "GET /drive/shared")
	return decode[struct {
		Items []sharedItemJSON `json:"items"`
	}](w.t, rec).Items
}

func sharedNames(items []sharedItemJSON) []string {
	out := []string{}
	for _, it := range items {
		out = append(out, it.Name)
	}
	return out
}

// get is a GET as who, for its status.
func (w *world) get(who uuid.UUID, path string) *httptest.ResponseRecorder {
	w.t.Helper()
	return w.do(who, http.MethodGet, path, nil)
}

func folderPath(id uuid.UUID) string { return "/api/drive/folders/" + id.String() }
func itemPath(id uuid.UUID) string   { return "/api/drive/items/" + id.String() }
func linkPath(id uuid.UUID) string   { return "/api/drive/items/" + id.String() + "/link" }

func (w *world) grantRows(item uuid.UUID) int {
	return w.count(`SELECT COUNT(*) FROM drive_grants WHERE item_id = $1`, item)
}

// fetch downloads a presigned link and answers its status and body.
func (w *world) fetch(rawURL string) (int, []byte) {
	w.t.Helper()
	resp, err := http.Get(rawURL)
	if err != nil {
		w.t.Fatalf("GET %s: %v", rawURL, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		w.t.Fatalf("read %s: %v", rawURL, err)
	}
	return resp.StatusCode, body
}
