package calls

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// The call history marks a call that has a recording its reader may watch,
// and only that call (D7).
func TestTheCallListMarksRecordedCalls(t *testing.T) {
	e, media, _ := recEnv(t)
	a := startConfirmed(t, e, media, time.Now(), "Marked")
	plain := e.call(t, e.org.OwnerID, a.boss)

	w := doJSON(t, e.as(t, a.boss, "manager"), http.MethodGet, "/api/calls", "")
	wantCode(t, w, http.StatusOK)
	var list struct {
		Calls []struct {
			ID       string `json:"id"`
			Recorded bool   `json:"recorded"`
		} `json:"calls"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range list.Calls {
		seen[c.ID] = c.Recorded
	}
	if !seen[a.call.ID.String()] {
		t.Errorf("the recorded call is marked: %s", w.Body.String())
	}
	if seen[plain.ID.String()] {
		t.Errorf("a call never recorded is not: %s", w.Body.String())
	}
}
