package notetaker

// The Notes tab in a call (the Call board) shows the note-taker's running notes
// while the meeting is on: what it has saved so far, read through the minutes
// endpoint, to the same people and no others.

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/teamup/teamup/internal/testsupport"
)

func TestTheRunningNotesAreReadDuringTheCall(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := w.svc.db.Exec(ctx, `INSERT INTO meeting_notes (call_id, org_id, status) VALUES ($1, $2, 'taking')`, w.callID, w.orgID); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	if _, err := w.svc.db.Exec(ctx, `INSERT INTO meeting_note_segments (call_id, user_id, speaker_name, started_at, ended_at, text)
		VALUES ($1, $2, 'Ada Archer', $3, $4, 'We ship 2.14 today')`, w.callID, w.ada, at, at.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}

	got := call(t, w.reader(t, w.bo), http.MethodGet, "/api/calls/"+w.callID.String()+"/minutes", nil)
	if got.Code != http.StatusOK {
		t.Fatalf("somebody in the call: %d %s", got.Code, got.Body.String())
	}
	var notes Notes
	if err := json.Unmarshal(got.Body.Bytes(), &notes); err != nil {
		t.Fatal(err)
	}
	if notes.Status != "taking" || notes.Minutes != nil {
		t.Errorf("still taking notes, with no minutes yet: %+v", notes)
	}
	if len(notes.Transcript) != 1 || notes.Transcript[0].Text != "We ship 2.14 today" || notes.Transcript[0].Speaker != "Ada Archer" {
		t.Errorf("the running notes: %+v", notes.Transcript)
	}

	// Carol was never in the call: nothing to read.
	if got := call(t, w.reader(t, w.carol), http.MethodGet, "/api/calls/"+w.callID.String()+"/minutes", nil); got.Code != http.StatusNotFound {
		t.Errorf("somebody not in the call: got %d, want 404", got.Code)
	}

	// Another organization's administrator: nothing either.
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
	if got := call(t, r, http.MethodGet, "/api/calls/"+w.callID.String()+"/minutes", nil); got.Code != http.StatusNotFound {
		t.Errorf("another organization: got %d, want 404", got.Code)
	}
}
