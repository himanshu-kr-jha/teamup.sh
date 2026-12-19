package drive

// What the Drive stage 5 tests add to the stage 4 world: team folders and the
// organization folder as GET /drive/spaces lists them, the Teams routes of
// internal/org with Drive wired into them as cmd/teamup wires it (so deleting
// a team hands its folder over), and the storage routes of internal/quota (so
// an administrator reads a team folder's size).
//
// Written before the build, from .scratch/drive/spec.md section 5; the names
// the spec does not fix are in .scratch/drive/stage-5-test-contract.md.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/org"
	"github.com/teamup/teamup/internal/quota"
	"github.com/teamup/teamup/internal/testsupport"
)

// Drive is what internal/org asks to hand a deleted team's folder over.
var _ org.TeamFolders = (*Service)(nil)

// teamWorld is the stage 4 world with the organization's Teams routes, Drive
// wired into them, and the storage routes.
type teamWorld struct {
	*shareWorld
	orgs *org.Service
}

func newTeamWorld(t *testing.T) *teamWorld {
	t.Helper()
	sw := newShareWorld(t)
	orgs := org.NewService(sw.pool)
	orgs.SetTeamFolders(sw.svc)
	return &teamWorld{shareWorld: sw, orgs: orgs}
}

// everything mounts the file, Drive, organization and storage routes under
// /api behind a stand-in session, as cmd/teamup mounts them.
func (w *teamWorld) everything(s session) *gin.Engine {
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", s.org.String())
		c.Set("user_id", s.user.String())
		c.Set("user_roles", []string{s.role})
		if s.perms != nil {
			c.Set("user_permissions", s.perms)
		}
		c.Next()
	})
	files.RegisterRoutes(api, w.files)
	RegisterRoutes(api, w.svc)
	org.RegisterRoutes(api, w.orgs)
	quota.RegisterRoutes(api, w.quota)
	return r
}

// call is one request as who, to any of the routes everything mounts.
func (w *teamWorld) call(who uuid.UUID, method, path string, body any) *httptest.ResponseRecorder {
	w.t.Helper()
	return send(w.t, w.everything(w.as(who)), method, path, body)
}

// ── People and teams ─────────────────────────────────────────────────────

// teamUnder makes a team with a manager (or none) and a parent (or none).
func (w *teamWorld) teamUnder(name string, manager, parent *uuid.UUID, members ...uuid.UUID) uuid.UUID {
	w.t.Helper()
	return testsupport.SeedTeam(w.t, w.pool, w.org, name, manager, parent, members...)
}

// deactivate does to a person what DELETE /api/users/:id does to them.
func (w *teamWorld) deactivate(who uuid.UUID) {
	w.t.Helper()
	w.exec(`UPDATE users SET is_active = false, deleted_at = NOW() WHERE id = $1`, who)
}

func ptr(id uuid.UUID) *uuid.UUID { return &id }

// forgetNotes drops what the notifier recorded so far (Cy's "shared with
// you" while a fixture is built), so a test counts only what follows.
func (w *teamWorld) forgetNotes() {
	w.notes.mu.Lock()
	defer w.notes.mu.Unlock()
	w.notes.sent = nil
}

// ── Spaces ───────────────────────────────────────────────────────────────

type teamSpaceJSON struct {
	TeamID uuid.UUID `json:"teamId"`
	Name   string    `json:"name"`
	RootID uuid.UUID `json:"rootId"`
}

type allSpacesJSON struct {
	MyFiles      uuid.UUID       `json:"myFiles"`
	Teams        []teamSpaceJSON `json:"teams"`
	Organization uuid.UUID       `json:"organization"`
}

func (w *teamWorld) spacesOf(who uuid.UUID) allSpacesJSON {
	w.t.Helper()
	rec := w.do(who, http.MethodGet, "/api/drive/spaces", nil)
	expectCode(w.t, rec, http.StatusOK, "GET /drive/spaces")
	s := decode[allSpacesJSON](w.t, rec)
	if s.Teams == nil {
		w.t.Fatalf("GET /drive/spaces answers teams as a list, never null: %s", rec.Body.String())
	}
	return s
}

// teamRootOf is the root of a team's folder as somebody listed on it finds it.
func (w *teamWorld) teamRootOf(who, team uuid.UUID) uuid.UUID {
	w.t.Helper()
	for _, s := range w.spacesOf(who).Teams {
		if s.TeamID == team {
			return s.RootID
		}
	}
	w.t.Fatalf("team %s is not among the spaces of %s", team, who)
	return uuid.Nil
}

func teamIDs(spaces []teamSpaceJSON) []uuid.UUID {
	out := []uuid.UUID{}
	for _, s := range spaces {
		out = append(out, s.TeamID)
	}
	return out
}

func hasID(ids []uuid.UUID, id uuid.UUID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// ── Items with where they came from ──────────────────────────────────────

// handedItemJSON is an Item with the field stage 5 adds.
type handedItemJSON struct {
	itemJSON
	HandedOverFromTeam *namedJSON `json:"handedOverFromTeam"`
}

type handedFolderJSON struct {
	Folder handedItemJSON   `json:"folder"`
	Path   []crumb          `json:"path"`
	Role   string           `json:"role"`
	Items  []handedItemJSON `json:"items"`
}

func (w *teamWorld) open(who, folder uuid.UUID) handedFolderJSON {
	w.t.Helper()
	rec := w.do(who, http.MethodGet, folderPath(folder), nil)
	expectCode(w.t, rec, http.StatusOK, "GET /drive/folders/"+folder.String())
	return decode[handedFolderJSON](w.t, rec)
}

// child finds an item in a folder by name, or fails.
func (f handedFolderJSON) child(t *testing.T, name string) handedItemJSON {
	t.Helper()
	for _, it := range f.Items {
		if it.Name == name {
			return it
		}
	}
	var names []string
	for _, it := range f.Items {
		names = append(names, it.Name)
	}
	t.Fatalf("no %q in %s, which holds %v", name, f.Folder.Name, names)
	return handedItemJSON{}
}

func (f handedFolderJSON) has(name string) bool {
	for _, it := range f.Items {
		if it.Name == name {
			return true
		}
	}
	return false
}

// ── Deleting a team ──────────────────────────────────────────────────────

type handoverJSON struct {
	DefaultReceiverID uuid.UUID `json:"defaultReceiverId"`
	FileCount         int       `json:"fileCount"`
	Bytes             int64     `json:"bytes"`
}

func (w *teamWorld) handoverOf(who, team uuid.UUID) handoverJSON {
	w.t.Helper()
	rec := w.call(who, http.MethodGet, "/api/teams/"+team.String()+"/folder-handover", nil)
	expectCode(w.t, rec, http.StatusOK, "GET /teams/:id/folder-handover")
	return decode[handoverJSON](w.t, rec)
}

// deleteTeam is DELETE /api/teams/:id, with ?folderTo= when folderTo is not
// empty (it is sent as given, so a test can send something that is not an id).
func (w *teamWorld) deleteTeam(who, team uuid.UUID, folderTo string) *httptest.ResponseRecorder {
	w.t.Helper()
	path := "/api/teams/" + team.String()
	if folderTo != "" {
		path += "?folderTo=" + folderTo
	}
	return w.call(who, http.MethodDelete, path, nil)
}

func (w *teamWorld) teamDeleted(team uuid.UUID) bool {
	return w.count(`SELECT COUNT(*) FROM teams WHERE id = $1 AND deleted_at IS NOT NULL`, team) == 1
}

// teamItems counts what is still in a team's space.
func (w *teamWorld) teamItems(team uuid.UUID) int {
	return w.count(`SELECT COUNT(*) FROM drive_items WHERE space_kind = 'team' AND space_team_id = $1`, team)
}

type auditJSON struct {
	ActorID      *uuid.UUID
	ResourceType string
	ResourceID   *uuid.UUID
	New          map[string]any
}

// audits lists the organization's audit rows of one action, oldest first.
func (w *teamWorld) audits(action string) []auditJSON {
	w.t.Helper()
	rows, err := w.pool.Query(w.ctx(), `
		SELECT user_id, COALESCE(resource_type, ''), resource_id, COALESCE(new_value, 'null'::jsonb)
		FROM audit_logs WHERE org_id = $1 AND action = $2 ORDER BY created_at`, w.org.ID, action)
	if err != nil {
		w.t.Fatalf("read audit_logs: %v", err)
	}
	defer rows.Close()
	var out []auditJSON
	for rows.Next() {
		var a auditJSON
		var raw []byte
		if err := rows.Scan(&a.ActorID, &a.ResourceType, &a.ResourceID, &raw); err != nil {
			w.t.Fatalf("read audit_logs: %v", err)
		}
		if err := json.Unmarshal(raw, &a.New); err != nil {
			w.t.Fatalf("audit new_value %s: %v", raw, err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		w.t.Fatalf("read audit_logs: %v", err)
	}
	return out
}

// ── Storage, as an administrator reads it ────────────────────────────────

type storageTeamJSON struct {
	TeamID          uuid.UUID `json:"teamId"`
	Name            string    `json:"name"`
	TeamFolderBytes int64     `json:"teamFolderBytes"`
}

func (w *teamWorld) storageTeams(who uuid.UUID) []storageTeamJSON {
	w.t.Helper()
	rec := w.call(who, http.MethodGet, "/api/storage/teams", nil)
	expectCode(w.t, rec, http.StatusOK, "GET /storage/teams")
	return decode[struct {
		Teams []storageTeamJSON `json:"teams"`
	}](w.t, rec).Teams
}

func folderBytesOf(teams []storageTeamJSON, team uuid.UUID) (int64, bool) {
	for _, t := range teams {
		if t.TeamID == team {
			return t.TeamFolderBytes, true
		}
	}
	return 0, false
}
