package notetaker

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// Backend hardening, December 2026, section 4, criterion 1: with
// TEAMUP_AUTH_SECRET set, the note-taker's keys are not stored in the clear,
// and the settings still say a key is saved without returning it.
func TestNoteTakerKeysAreSealedAtRest(t *testing.T) {
	w := newWorld(t)
	if err := w.orgs.SetConfigSecret(strings.Repeat("a1b2c3d4", 8)); err != nil {
		t.Fatalf("SetConfigSecret: %v", err)
	}
	admin := w.router(t, w.ada, "admin")

	saved := call(t, admin, http.MethodPut, "/api/org/notetaker", map[string]any{
		"enabled": true, "sttKey": "sk-sarvam-at-rest", "llmProvider": "anthropic", "llmKey": "sk-ant-at-rest",
	})
	if saved.Code != http.StatusOK {
		t.Fatalf("save: %d %s", saved.Code, saved.Body.String())
	}

	var raw string
	if err := w.svc.db.QueryRow(context.Background(),
		`SELECT value::text FROM org_configs WHERE org_id = $1 AND key = $2`, w.orgID, ConfigKey).Scan(&raw); err != nil {
		t.Fatalf("read the stored row: %v", err)
	}
	for _, key := range []string{"sk-sarvam-at-rest", "sk-ant-at-rest"} {
		if strings.Contains(raw, key) {
			t.Errorf("the key %q is stored in the clear: %s", key, raw)
		}
	}

	got := call(t, admin, http.MethodGet, "/api/org/notetaker", nil)
	body := got.Body.String()
	if got.Code != http.StatusOK || !strings.Contains(body, `"llmKeySet":true`) || !strings.Contains(body, `"sttKeySet":true`) {
		t.Errorf("the settings should still say both keys are saved: %d %s", got.Code, body)
	}
	if strings.Contains(body, "at-rest") {
		t.Errorf("the settings returned a key: %s", body)
	}
	set, err := w.svc.Settings(context.Background(), w.orgID)
	if err != nil || set.LLMKey != "sk-ant-at-rest" || set.STTKey != "sk-sarvam-at-rest" {
		t.Errorf("the service must still read the keys it sealed: %+v %v", set, err)
	}
}
