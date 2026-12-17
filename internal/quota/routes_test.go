package quota

// The /api/storage routes, as a page and an administrator call them. Written
// before the build, from .scratch/drive/spec.md section 1 "Routes"; shapes the
// spec does not fix are in .scratch/drive/stage-1-test-contract.md.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// as is the signed-in router for one person. perms, when given, are exactly
// what their roles grant (as the auth middleware works them out); without
// them the role's defaults apply.
func (e *env) as(user uuid.UUID, role string, perms ...string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", e.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{role})
		if perms != nil {
			c.Set("user_permissions", perms)
		}
		c.Next()
	})
	RegisterRoutes(api, e.svc)
	return r
}

func call(t *testing.T, r *gin.Engine, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		switch b := body.(type) {
		case string:
			buf.WriteString(b)
		default:
			_ = json.NewEncoder(&buf).Encode(b)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func want(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("want %d, got %d: %s", code, w.Code, w.Body.String())
	}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return v
}

// Q-1: a member reads their own storage, in the shape the spec gives.
func TestQ1GetStorageMeAnswersAnyMember(t *testing.T) {
	e := newEnv(t)
	e.chatFile(e.ann, 1234, true)
	w := call(t, e.as(e.ann, "member", []string{}...), http.MethodGet, "/api/storage/me", nil)
	want(t, w, http.StatusOK)

	raw := decode[map[string]any](t, w)
	for _, key := range []string{"usedBytes", "quotaBytes", "state", "orgState", "orgQuotaBytes", "breakdown"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("Q-1: /storage/me carries %q: %s", key, w.Body.String())
		}
	}
	breakdown, _ := raw["breakdown"].(map[string]any)
	for _, key := range []string{"myFiles", "trash", "chat", "tasks", "meetings"} {
		if _, ok := breakdown[key]; !ok {
			t.Errorf("Q-1: the breakdown carries %q: %v", key, breakdown)
		}
	}
	m := decode[Me](t, w)
	if m.UsedBytes != 1234 || m.QuotaBytes == nil || *m.QuotaBytes != 5368709120 || m.State != OK || m.Breakdown.Chat != 1234 {
		t.Errorf("Q-1: %+v", m)
	}
	// No limit is null, not a number.
	e.setPerson(e.ann, ModeUnlimited, nil)
	w = call(t, e.as(e.ann, "member", []string{}...), http.MethodGet, "/api/storage/me", nil)
	if !strings.Contains(w.Body.String(), `"quotaBytes":null`) {
		t.Errorf("no limit is quotaBytes null: %s", w.Body.String())
	}
}

// Q-21: without storage.manage, every route but /storage/me is 403, members.manage included.
func TestQ21OnlyStorageManageReachesTheAdministratorRoutes(t *testing.T) {
	e := newEnv(t)
	routes := []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/storage/settings", nil},
		{http.MethodPut, "/api/storage/settings", map[string]any{"defaultQuotaBytes": 1000, "orgQuotaBytes": nil}},
		{http.MethodGet, "/api/storage/people", nil},
		{http.MethodPut, "/api/storage/people/" + e.bob.String(), map[string]any{"mode": "custom", "quotaBytes": 1}},
		{http.MethodGet, "/api/storage/teams", nil},
		{http.MethodGet, "/api/storage/changes", nil},
	}
	refused := map[string]*gin.Engine{
		"a member":                e.as(e.ann, "member", []string{}...),
		"members.manage only":     e.as(e.mo, "member", "members.manage"),
		"every other admin right": e.as(e.mo, "member", "org.settings", "members.manage", "roles.manage", "teams.manage", "tasks.all", "channels.all", "meetings.all"),
		"a manager by their role": e.as(e.mo, "manager"),
	}
	for who, r := range refused {
		for _, rt := range routes {
			if w := call(t, r, rt.method, rt.path, rt.body); w.Code != http.StatusForbidden {
				t.Errorf("Q-21: %s: %s %s answered %d, want 403: %s", who, rt.method, rt.path, w.Code, w.Body.String())
			}
		}
		if w := call(t, r, http.MethodGet, "/api/storage/me", nil); w.Code != http.StatusOK {
			t.Errorf("Q-21: %s still reads /storage/me: %d", who, w.Code)
		}
	}
	if n := e.count(`SELECT COUNT(*) FROM storage_quotas`) + e.count(`SELECT COUNT(*) FROM org_storage_settings`); n != 0 {
		t.Errorf("Q-21: nothing refused was written: %d rows", n)
	}

	allowed := map[string]*gin.Engine{
		"storage.manage alone":      e.as(e.mo, "member", "storage.manage"),
		"the admin role's defaults": e.as(e.hal, "admin"),
		"the owner":                 e.as(e.org.OwnerID, "owner"),
	}
	for who, r := range allowed {
		for _, rt := range routes {
			if w := call(t, r, rt.method, rt.path, rt.body); w.Code != http.StatusOK {
				t.Errorf("Q-21: %s: %s %s answered %d: %s", who, rt.method, rt.path, w.Code, w.Body.String())
			}
		}
	}
}

func TestSettingsReadAndChangeOverHTTP(t *testing.T) {
	e := newEnv(t)
	admin := e.as(e.hal, "admin")
	e.chatFile(e.ann, 500, true)

	w := call(t, admin, http.MethodGet, "/api/storage/settings", nil)
	want(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), `"orgQuotaBytes":null`) {
		t.Errorf("no total is null: %s", w.Body.String())
	}
	s := decode[Settings](t, w)
	if s.DefaultQuotaBytes != DefaultQuotaBytes || s.OrgUsedBytes != 500 || s.OrgState != OK {
		t.Errorf("Q-1/Q-17: the defaults and what is used: %+v", s)
	}

	w = call(t, admin, http.MethodPut, "/api/storage/settings", map[string]any{"defaultQuotaBytes": 2 << 30, "orgQuotaBytes": 550})
	want(t, w, http.StatusOK)
	s = decode[Settings](t, w)
	if s.DefaultQuotaBytes != 2<<30 || s.OrgQuotaBytes == nil || *s.OrgQuotaBytes != 550 || s.OrgState != Warning {
		t.Errorf("Q-16: the answer is the settings after the change, 500 of 550 bytes used is a warning: %+v", s)
	}

	// Back to no total.
	w = call(t, admin, http.MethodPut, "/api/storage/settings", `{"defaultQuotaBytes": 2147483648, "orgQuotaBytes": null}`)
	want(t, w, http.StatusOK)
	if s := decode[Settings](t, w); s.OrgQuotaBytes != nil {
		t.Errorf("Q-17: null takes the total away: %+v", s)
	}

	// Out of range is refused next to the field.
	w = call(t, admin, http.MethodPut, "/api/storage/settings", map[string]any{"defaultQuotaBytes": -5, "orgQuotaBytes": nil})
	want(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), `"defaultQuotaBytes"`) {
		t.Errorf("the refusal names the field: %s", w.Body.String())
	}
}

func TestQ19AndQ22PeopleOverHTTP(t *testing.T) {
	e := newEnv(t)
	admin := e.as(e.hal, "admin")
	e.chatFile(e.ann, 10, true)

	// Custom, then default again (Q-19).
	w := call(t, admin, http.MethodPut, "/api/storage/people/"+e.ann.String(), map[string]any{"mode": "custom", "quotaBytes": 20 << 30})
	want(t, w, http.StatusOK)
	p := decode[Person](t, w)
	if p.UserID != e.ann || p.QuotaBytes == nil || *p.QuotaBytes != 20<<30 || p.QuotaIsDefault || p.UsedBytes != 10 {
		t.Errorf("the answer is the person after the change: %+v", p)
	}
	w = call(t, admin, http.MethodPut, "/api/storage/people/"+e.ann.String(), map[string]any{"mode": "default"})
	want(t, w, http.StatusOK)
	if p := decode[Person](t, w); !p.QuotaIsDefault || p.QuotaBytes == nil || *p.QuotaBytes != DefaultQuotaBytes {
		t.Errorf("Q-19: back on the default: %+v", p)
	}
	if n := e.count(`SELECT COUNT(*) FROM storage_quotas WHERE user_id = $1`, e.ann); n != 0 {
		t.Errorf("Q-19: the row is gone: %d", n)
	}
	w = call(t, admin, http.MethodPut, "/api/storage/people/"+e.ann.String(), map[string]any{"mode": "unlimited"})
	want(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), `"quotaBytes":null`) {
		t.Errorf("no limit is null: %s", w.Body.String())
	}

	// Q-22: another organization's person, and somebody who does not exist.
	other := testsupport.SeedOrg(t, e.pool)
	stranger := testsupport.SeedUser(t, e.pool, other, "s-"+uuid.NewString()[:6]+"@example.test", "member")
	for _, id := range []string{stranger.String(), uuid.NewString()} {
		w = call(t, admin, http.MethodPut, "/api/storage/people/"+id, map[string]any{"mode": "custom", "quotaBytes": 1})
		want(t, w, http.StatusNotFound)
	}
	if n := e.count(`SELECT COUNT(*) FROM storage_quotas WHERE user_id = $1`, stranger); n != 0 {
		t.Errorf("Q-22: nothing changed: %d", n)
	}
	w = call(t, admin, http.MethodPut, "/api/storage/people/not-an-id", map[string]any{"mode": "default"})
	if w.Code != http.StatusBadRequest && w.Code != http.StatusNotFound {
		t.Errorf("a malformed id: %d", w.Code)
	}

	// Bad bodies.
	for _, body := range []any{
		map[string]any{"mode": "custom"},
		map[string]any{"mode": "custom", "quotaBytes": -1},
		map[string]any{"mode": "custom", "quotaBytes": MaxQuotaBytes + 1},
		map[string]any{"mode": "lots"},
		`not json`,
	} {
		if w := call(t, admin, http.MethodPut, "/api/storage/people/"+e.bob.String(), body); w.Code != http.StatusBadRequest {
			t.Errorf("%v is refused with 400: %d %s", body, w.Code, w.Body.String())
		}
	}

	// The list.
	w = call(t, admin, http.MethodGet, "/api/storage/people", nil)
	want(t, w, http.StatusOK)
	people := decode[People](t, w)
	if len(people.People) != 5 { // the owner, Ann, Bob, Hal, Mo
		t.Errorf("every active member: %d", len(people.People))
	}
	raw := decode[map[string]any](t, w)
	if _, ok := raw["formerMembersBytes"]; !ok {
		t.Errorf("formerMembersBytes is always there: %s", w.Body.String())
	}
	if _, ok := raw["guestBytes"]; !ok {
		t.Errorf("guestBytes is always there: %s", w.Body.String())
	}
}

// Q-23 and Q-25 over HTTP.
func TestQ23AndQ25ChangesAndTeamsOverHTTP(t *testing.T) {
	e := newEnv(t)
	admin := e.as(e.hal, "admin")
	testsupport.SeedTeam(t, e.pool, e.org, "Backend", nil, nil, e.ann, e.bob)
	testsupport.SeedTeam(t, e.pool, e.org, "Sales", nil, nil, e.ann)
	e.chatFile(e.ann, 100, true)

	want(t, call(t, admin, http.MethodPut, "/api/storage/people/"+e.bob.String(), map[string]any{"mode": "custom", "quotaBytes": 1000}), http.StatusOK)
	w := call(t, admin, http.MethodGet, "/api/storage/changes", nil)
	want(t, w, http.StatusOK)
	body := decode[struct {
		Changes []Change `json:"changes"`
	}](t, w)
	if len(body.Changes) != 1 || body.Changes[0].Action != "storage.person_quota_changed" || body.Changes[0].ActorName != "Hal Admin" || body.Changes[0].PersonName != "Bob Baker" {
		t.Errorf("Q-23: the change is listed: %+v", body.Changes)
	}

	w = call(t, admin, http.MethodGet, "/api/storage/teams", nil)
	want(t, w, http.StatusOK)
	teams := decode[struct {
		Teams []Team `json:"teams"`
	}](t, w)
	byName := map[string]Team{}
	for _, tm := range teams.Teams {
		byName[tm.Name] = tm
	}
	if byName["Backend"].MembersUsedBytes != 100 || byName["Sales"].MembersUsedBytes != 100 || byName["Backend"].MemberCount != 2 {
		t.Errorf("Q-25: Ann's 100 bytes in both teams: %+v", teams.Teams)
	}
}
