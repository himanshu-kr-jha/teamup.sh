package apikeys

import (
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/testsupport"
)

// MI-12 (.scratch/mail/spec.md, section 9): a key signs in as its owner by
// who they are, not by the address they sign in with, so moving their sign-in
// to a work address leaves it working.
func TestAKeyKeepsWorkingAcrossTheSwitch(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.bea, "Claude on my laptop", "write", 90)
	if a := send(t, w.api, http.MethodGet, "/api/tasks", key, nil); a.code != http.StatusOK {
		t.Fatalf("before: %d %s", a.code, a.raw)
	}

	testsupport.GiveWorkAddress(t, w.db, w.org.ID, w.bea, "bea@w"+uuid.NewString()[:8]+".test")

	if a := send(t, w.api, http.MethodGet, "/api/tasks", key, nil); a.code != http.StatusOK {
		t.Errorf("after: %d %s", a.code, a.raw)
	}
	created := send(t, w.api, http.MethodPost, "/api/tasks", key, map[string]any{"title": "Still me", "priority": "high", "assigneeId": w.bea})
	if created.code != http.StatusCreated || created.body["reporterId"] != w.bea.String() {
		t.Errorf("still acting as its owner: %d %s", created.code, created.raw)
	}
}
