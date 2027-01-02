package calls

// "Notes ready" on Past calls (the Side5Meetings board): a call whose minutes
// are written says so, to whoever may read them.

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (e *lkEnv) listAs(t *testing.T, user uuid.UUID, perms ...string) map[string]bool {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", e.org.ID.String())
		c.Set("user_id", user.String())
		c.Set("user_roles", []string{"member"})
		c.Set("user_permissions", perms)
		c.Next()
	})
	RegisterRoutes(api, e.svc)
	w := doJSON(t, r, http.MethodGet, "/api/calls", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list calls: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Calls []struct {
			ID         string `json:"id"`
			NotesReady bool   `json:"notesReady"`
		} `json:"calls"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, c := range body.Calls {
		out[c.ID] = c.NotesReady
	}
	return out
}

func TestPastCallsSayWhenTheirNotesAreReady(t *testing.T) {
	e := newLK(t)
	asha := e.person(t, "Asha Asker", "member")
	ben := e.person(t, "Ben Bystander", "member")
	withNotes := e.call(t, asha, ben)
	writing := e.call(t, asha, ben)
	e.exec(t, `UPDATE call_participants SET joined_at = NOW() WHERE call_id = ANY($1)`, []uuid.UUID{withNotes.ID, writing.ID})
	e.exec(t, `INSERT INTO meeting_notes (call_id, org_id, status, minutes) VALUES ($1, $2, 'ready', '{"summary":"ok"}')`, withNotes.ID, e.org.ID)
	e.exec(t, `INSERT INTO meeting_notes (call_id, org_id, status) VALUES ($1, $2, 'writing')`, writing.ID, e.org.ID)

	got := e.listAs(t, ben, "notes.read_own")
	if !got[withNotes.ID.String()] {
		t.Error("a call with its minutes written says Notes ready")
	}
	if got[writing.ID.String()] {
		t.Error("minutes still being written are not ready")
	}
	// Somebody who may not read meeting notes is not told there are some.
	if got := e.listAs(t, ben); got[withNotes.ID.String()] {
		t.Error("without the permission to read notes, no Notes ready")
	}
}
