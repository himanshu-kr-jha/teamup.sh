package apikeys

import (
	"net/http"
	"testing"

	"github.com/teamup/teamup/internal/auth"
)

// Saved board views are a person's own screen settings, not tasks: an API key
// reaches none of their routes.
func TestAKeyCannotReachSavedViews(t *testing.T) {
	for _, r := range []struct{ method, route string }{
		{http.MethodGet, "/api/tasks/views"},
		{http.MethodPost, "/api/tasks/views"},
		{http.MethodPatch, "/api/tasks/views/:viewId"},
		{http.MethodDelete, "/api/tasks/views/:viewId"},
	} {
		if err := MayReach(r.method, r.route, auth.APIKey{}); err == nil {
			t.Errorf("a key may reach %s %s", r.method, r.route)
		}
	}
}
