package notetaker

// The Notes tab asks for the running notes of a call that may have none yet:
// that is an answer ("none"), not a missing page, for whoever may read them.

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/teamup/teamup/internal/testsupport"
)

func TestTheNotesTabHearsNoneForACallWithoutNotes(t *testing.T) {
	w := newWorld(t)
	got := call(t, w.reader(t, w.bo), http.MethodGet, "/api/calls/"+w.callID.String()+"/live-notes", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("somebody in the call: %d %s", got.Code, got.Body.String())
	}
	var notes Notes
	if err := json.Unmarshal(got.Body.Bytes(), &notes); err != nil {
		t.Fatal(err)
	}
	if notes.Status != "none" || len(notes.Transcript) != 0 {
		t.Errorf("no notes yet: %+v", notes)
	}
	// Somebody who was never in it still gets nothing at all.
	if got := call(t, w.reader(t, w.carol), http.MethodGet, "/api/calls/"+w.callID.String()+"/live-notes", nil); got.Code != http.StatusNotFound {
		t.Errorf("somebody not in the call: got %d, want 404", got.Code)
	}
	// Another organization's administrator, who reads every meeting's notes there.
	other := testsupport.SeedOrg(t, w.svc.db)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api")
	api.Use(func(c *gin.Context) {
		c.Set("org_id", other.ID.String())
		c.Set("user_id", other.OwnerID.String())
		c.Set("user_roles", []string{"owner"})
		c.Set("user_permissions", []string{"notes.read_all"})
		c.Next()
	})
	RegisterRoutes(api, w.svc)
	if got := call(t, r, http.MethodGet, "/api/calls/"+w.callID.String()+"/live-notes", nil); got.Code != http.StatusNotFound {
		t.Errorf("another organization: got %d, want 404", got.Code)
	}
}

func TestTheNotesTabReadsTheRunningNotes(t *testing.T) {
	w := newWorld(t)
	if _, err := w.svc.db.Exec(t.Context(), `INSERT INTO meeting_notes (call_id, org_id, status) VALUES ($1, $2, 'taking')`, w.callID, w.orgID); err != nil {
		t.Fatal(err)
	}
	got := call(t, w.reader(t, w.bo), http.MethodGet, "/api/calls/"+w.callID.String()+"/live-notes", nil)
	var notes Notes
	_ = json.Unmarshal(got.Body.Bytes(), &notes)
	if got.Code != http.StatusOK || notes.Status != "taking" {
		t.Errorf("notes being taken: %d %+v", got.Code, notes)
	}
}
