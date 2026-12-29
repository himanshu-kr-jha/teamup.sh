package tasks

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/teamup/teamup/internal/testsupport"
)

// Saved views are a person's own named boards, kept on the server so they
// follow them to every device. Nobody else, in or out of the organization,
// sees or changes them.

func sendView(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func decodeView(t *testing.T, w *httptest.ResponseRecorder) TaskView {
	t.Helper()
	var v TaskView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	return v
}

func listViews(t *testing.T, r *gin.Engine) []TaskView {
	t.Helper()
	w := getJSON(t, r, "/api/tasks/views")
	if w.Code != http.StatusOK {
		t.Fatalf("list views: %d %s", w.Code, w.Body.String())
	}
	var got struct {
		Views []TaskView `json:"views"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got.Views
}

func TestSavedViewsAreKeptRenamedAndDeleted(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	r := asOwner(t, svc, org)

	if got := listViews(t, r); len(got) != 0 {
		t.Fatalf("a new person has views: %v", got)
	}
	w := sendView(t, r, http.MethodPost, "/api/tasks/views", `{"name":"  Stand-up  ","config":{"view":"team","filters":{"projects":["PHO"]}}}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	standup := decodeView(t, w)
	if standup.Name != "Stand-up" || !strings.Contains(string(standup.Config), `"PHO"`) || standup.Position != 1 {
		t.Errorf("created %+v", standup)
	}
	second := decodeView(t, sendView(t, r, http.MethodPost, "/api/tasks/views", `{"name":"Bugs","config":{}}`))
	if second.Position != 2 {
		t.Errorf("second view position %d, want 2", second.Position)
	}
	if got := listViews(t, r); len(got) != 2 || got[0].ID != standup.ID || got[1].ID != second.ID {
		t.Errorf("listed %+v", got)
	}

	w = sendView(t, r, http.MethodPatch, "/api/tasks/views/"+standup.ID.String(), `{"name":"Morning"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("rename: %d %s", w.Code, w.Body.String())
	}
	if v := decodeView(t, w); v.Name != "Morning" || !strings.Contains(string(v.Config), `"PHO"`) {
		t.Errorf("rename changed the config or missed the name: %+v", v)
	}
	w = sendView(t, r, http.MethodPatch, "/api/tasks/views/"+standup.ID.String(), `{"config":{"view":"mine"}}`)
	if v := decodeView(t, w); w.Code != http.StatusOK || v.Name != "Morning" || string(v.Config) != `{"view":"mine"}` {
		t.Errorf("config change: %d %+v %s", w.Code, v, v.Config)
	}

	if w := sendView(t, r, http.MethodDelete, "/api/tasks/views/"+second.ID.String(), ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body.String())
	}
	if w := sendView(t, r, http.MethodDelete, "/api/tasks/views/"+second.ID.String(), ""); w.Code != http.StatusNotFound {
		t.Errorf("delete twice: %d", w.Code)
	}
	if got := listViews(t, r); len(got) != 1 {
		t.Errorf("after delete: %+v", got)
	}
}

func TestSavedViewsRefuseWhatCannotBeKept(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	r := asOwner(t, svc, org)
	first := decodeView(t, sendView(t, r, http.MethodPost, "/api/tasks/views", `{"name":"Mine","config":{}}`))
	other := decodeView(t, sendView(t, r, http.MethodPost, "/api/tasks/views", `{"name":"Other","config":{}}`))

	cases := []struct {
		name, method, path, body string
		status                   int
		want                     string
	}{
		{"no name", http.MethodPost, "/api/tasks/views", `{"name":"  ","config":{}}`, 400, `"name"`},
		{"long name", http.MethodPost, "/api/tasks/views", `{"name":"` + strings.Repeat("x", 61) + `","config":{}}`, 400, `"name"`},
		{"config not an object", http.MethodPost, "/api/tasks/views", `{"name":"A","config":[1]}`, 400, `"config"`},
		{"no config", http.MethodPost, "/api/tasks/views", `{"name":"A"}`, 400, `"config"`},
		{"huge config", http.MethodPost, "/api/tasks/views", `{"name":"A","config":{"x":"` + strings.Repeat("x", MaxTaskViewConfig) + `"}}`, 400, `"config"`},
		{"same name, other case", http.MethodPost, "/api/tasks/views", `{"name":"MINE","config":{}}`, 409, viewNameTaken},
		{"rename onto another", http.MethodPatch, "/api/tasks/views/" + other.ID.String(), `{"name":"mine"}`, 409, viewNameTaken},
		{"bad id", http.MethodPatch, "/api/tasks/views/nope", `{"name":"x"}`, 400, "invalid viewId"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := sendView(t, r, tc.method, tc.path, tc.body)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
				t.Errorf("want %d %q, got %d %s", tc.status, tc.want, w.Code, w.Body.String())
			}
		})
	}
	// Renaming a view to its own name in another case is fine.
	if w := sendView(t, r, http.MethodPatch, "/api/tasks/views/"+first.ID.String(), `{"name":"MINE"}`); w.Code != http.StatusOK {
		t.Errorf("recase own name: %d %s", w.Code, w.Body.String())
	}
}

func TestNobodyKeepsMoreThanTwentyViews(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	r := asOwner(t, svc, org)
	for i := 1; i <= MaxTaskViews; i++ {
		if w := sendView(t, r, http.MethodPost, "/api/tasks/views", fmt.Sprintf(`{"name":"View %d","config":{}}`, i)); w.Code != http.StatusCreated {
			t.Fatalf("view %d: %d %s", i, w.Code, w.Body.String())
		}
	}
	w := sendView(t, r, http.MethodPost, "/api/tasks/views", `{"name":"One too many","config":{}}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), viewsFull) {
		t.Errorf("21st view: %d %s", w.Code, w.Body.String())
	}
	// Somebody else in the organization has their own twenty.
	member := testsupport.SeedUser(t, pool, org, "views-"+org.Subdomain+"@example.test", "member")
	if w := sendView(t, asUser(t, svc, org.ID, member, "member"), http.MethodPost, "/api/tasks/views", `{"name":"View 1","config":{}}`); w.Code != http.StatusCreated {
		t.Errorf("another person's first view: %d %s", w.Code, w.Body.String())
	}
}

func TestSavedViewsAreTheirOwnersAlone(t *testing.T) {
	svc, pool := newService(t)
	org := testsupport.SeedOrg(t, pool)
	owner := asOwner(t, svc, org)
	view := decodeView(t, sendView(t, owner, http.MethodPost, "/api/tasks/views", `{"name":"Private","config":{"a":1}}`))

	colleague := testsupport.SeedUser(t, pool, org, "colleague-"+org.Subdomain+"@example.test", "admin")
	other := testsupport.SeedOrg(t, pool)
	for name, r := range map[string]*gin.Engine{
		"a colleague": asUser(t, svc, org.ID, colleague, "admin"),
		// The same person id under another organization's session.
		"another organization": asUser(t, svc, other.ID, org.OwnerID, "owner"),
	} {
		t.Run(name, func(t *testing.T) {
			if got := listViews(t, r); len(got) != 0 {
				t.Errorf("sees %+v", got)
			}
			if w := sendView(t, r, http.MethodPatch, "/api/tasks/views/"+view.ID.String(), `{"name":"Mine now"}`); w.Code != http.StatusNotFound {
				t.Errorf("rename: %d %s", w.Code, w.Body.String())
			}
			if w := sendView(t, r, http.MethodDelete, "/api/tasks/views/"+view.ID.String(), ""); w.Code != http.StatusNotFound {
				t.Errorf("delete: %d %s", w.Code, w.Body.String())
			}
		})
	}
	if got := listViews(t, owner); len(got) != 1 || got[0].Name != "Private" {
		t.Errorf("the owner's view changed: %+v", got)
	}
}
