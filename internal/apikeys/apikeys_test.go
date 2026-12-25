package apikeys

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/auth"
)

func TestAKeyIsShownOnceAndKeptOnlyAsItsHash(t *testing.T) {
	w := newWorld(t)
	a := send(t, w.session(w.bea), http.MethodPost, "/api/api-keys", "", map[string]any{"name": "  Claude on my laptop ", "scope": "write"})
	if a.code != http.StatusCreated {
		t.Fatalf("make: %d %s", a.code, a.raw)
	}
	secret, _ := a.body["secret"].(string)
	if !LooksLikeKey(secret) || len(secret) != 47 || !strings.HasPrefix(secret, "tuk_") {
		t.Fatalf("secret: %q", secret)
	}
	if a.hdr.Get("Cache-Control") != "no-store" {
		t.Errorf("the answer carrying the secret is not stored: %q", a.hdr.Get("Cache-Control"))
	}
	key := a.body["key"].(map[string]any)
	if key["name"] != "Claude on my laptop" || key["scope"] != "write" || key["hint"] != secret[len(secret)-4:] {
		t.Errorf("key: %v", key)
	}
	// 90 days by default.
	expires, _ := time.Parse(time.RFC3339Nano, key["expiresAt"].(string))
	if d := time.Until(expires); d < 89*24*time.Hour || d > 91*24*time.Hour {
		t.Errorf("expires in %v", d)
	}

	var stored []byte
	var hint string
	if err := w.db.QueryRow(context.Background(), `SELECT token_hash, hint FROM api_keys`).Scan(&stored, &hint); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(secret))
	if !bytes.Equal(stored, sum[:]) || hint != secret[43:] {
		t.Errorf("only the SHA-256 and the last four are kept")
	}
	list := send(t, w.session(w.bea), http.MethodGet, "/api/api-keys", "", nil)
	if list.code != http.StatusOK || strings.Contains(list.raw, secret) || strings.Contains(list.raw, secret[4:20]) {
		t.Errorf("the list never carries the secret: %s", list.raw)
	}
	var audit string
	if err := w.db.QueryRow(context.Background(), `SELECT COALESCE(string_agg(action || ' ' || COALESCE(new_value::text, ''), '|'), '') FROM audit_logs`).Scan(&audit); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(audit, "api_key.created") || !strings.Contains(audit, "Claude on my laptop") || strings.Contains(audit, secret) {
		t.Errorf("made, audited, without the secret: %s", audit)
	}
}

func TestMakingAKeyChecksWhatIsAsked(t *testing.T) {
	w := newWorld(t)
	s := w.session(w.bea)
	for _, tc := range []struct {
		body  map[string]any
		field string
	}{
		{map[string]any{"name": "", "scope": "read"}, "name"},
		{map[string]any{"name": strings.Repeat("x", 61), "scope": "read"}, "name"},
		{map[string]any{"name": "a", "scope": "admin"}, "scope"},
		{map[string]any{"name": "a", "scope": "read", "expiresInDays": 7}, "expiresInDays"},
	} {
		a := send(t, s, http.MethodPost, "/api/api-keys", "", tc.body)
		fields, _ := a.body["fields"].(map[string]any)
		if a.code != http.StatusBadRequest || fields[tc.field] == nil {
			t.Errorf("%v: %d %s", tc.body, a.code, a.raw)
		}
	}
	w.newKey(w.bea, "Laptop", "read", 30)
	a := send(t, s, http.MethodPost, "/api/api-keys", "", map[string]any{"name": "laptop", "scope": "read"})
	if fields, _ := a.body["fields"].(map[string]any); a.code != http.StatusBadRequest || fields["name"] == nil {
		t.Errorf("a second live key of the same name: %d %s", a.code, a.raw)
	}
	_, never := w.newKey(w.bea, "Forever", "read", 0)
	if a := send(t, w.api, http.MethodGet, "/api/tasks", never, nil); a.code != http.StatusOK {
		t.Errorf("a key that never expires works: %d %s", a.code, a.raw)
	}
}

func TestAPersonHasAtMostTwentyLiveKeys(t *testing.T) {
	w := newWorld(t)
	var first string
	for i := range MaxPerPerson {
		id, _ := w.newKey(w.bea, "key "+string(rune('a'+i)), "read", 30)
		if i == 0 {
			first = id
		}
	}
	a := send(t, w.session(w.bea), http.MethodPost, "/api/api-keys", "", map[string]any{"name": "one more", "scope": "read"})
	if a.code != http.StatusConflict || !strings.Contains(a.raw, "20 API keys") {
		t.Fatalf("the 21st: %d %s", a.code, a.raw)
	}
	if a := send(t, w.session(w.bea), http.MethodDelete, "/api/api-keys/"+first, "", nil); a.code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", a.code, a.raw)
	}
	w.newKey(w.bea, "one more", "read", 30)
	// Somebody else's count is their own.
	w.newKey(w.cal, "mine", "read", 30)
}

func TestAKeyActsAsItsOwnerAndMarksWhatItDid(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.bea, "Claude on my laptop", "write", 90)

	created := send(t, w.api, http.MethodPost, "/api/tasks", key, map[string]any{"title": "Fix the sign-in loop", "priority": "high", "assigneeId": w.bea})
	if created.code != http.StatusCreated {
		t.Fatalf("create: %d %s", created.code, created.raw)
	}
	id := created.body["id"].(string)
	if created.body["reporterId"] != w.bea.String() || created.body["assigneeId"] != w.bea.String() {
		t.Errorf("done as the owner: %v", created.body)
	}
	if a := send(t, w.api, http.MethodPatch, "/api/tasks/"+id, key, map[string]any{"status": "in_progress"}); a.code != http.StatusOK {
		t.Fatalf("update: %d %s", a.code, a.raw)
	}
	comment := send(t, w.api, http.MethodPost, "/api/tasks/"+id+"/comments", key, map[string]any{"content": "Looking into it"})
	if comment.code != http.StatusCreated || comment.body["viaApiKey"] != "Claude on my laptop" {
		t.Fatalf("comment: %d %s", comment.code, comment.raw)
	}

	history := send(t, w.api, http.MethodGet, "/api/tasks/"+id+"/activities", key, nil)
	acts, _ := history.body["activities"].([]any)
	if len(acts) < 3 {
		t.Fatalf("history: %s", history.raw)
	}
	for _, raw := range acts {
		act := raw.(map[string]any)
		if act["viaApiKey"] != "Claude on my laptop" || act["userId"] != w.bea.String() {
			t.Errorf("each change is the owner's, via the key: %v", act)
		}
	}
	comments := send(t, w.api, http.MethodGet, "/api/tasks/"+id+"/comments", key, nil)
	if !strings.Contains(comments.raw, `"viaApiKey":"Claude on my laptop"`) {
		t.Errorf("the comment says so when read back: %s", comments.raw)
	}

	var marked, unmarked int
	if err := w.db.QueryRow(context.Background(), `
		SELECT COUNT(*) FILTER (WHERE api_key_id IS NOT NULL), COUNT(*) FILTER (WHERE api_key_id IS NULL) FROM task_activities`).
		Scan(&marked, &unmarked); err != nil {
		t.Fatal(err)
	}
	if marked != len(acts) || unmarked != 0 {
		t.Errorf("marked %d, unmarked %d", marked, unmarked)
	}

	var rows []string
	r, err := w.db.Query(context.Background(), `
		SELECT new_value->>'method' || ' ' || (new_value->>'route') || ' ' || (new_value->>'status') || ' ' || (new_value->>'keyName') || ' ' || COALESCE(host(ip_address), '')
		FROM audit_logs WHERE action = 'api_key.request' AND user_id = $1 ORDER BY created_at`, w.bea)
	if err != nil {
		t.Fatal(err)
	}
	for r.Next() {
		var s string
		_ = r.Scan(&s)
		rows = append(rows, s)
	}
	r.Close()
	want := []string{
		"POST /api/tasks 201 Claude on my laptop 192.0.2.1",
		"PATCH /api/tasks/:id 200 Claude on my laptop 192.0.2.1",
		"POST /api/tasks/:id/comments 201 Claude on my laptop 192.0.2.1",
	}
	if strings.Join(rows, "\n") != strings.Join(want, "\n") {
		t.Errorf("every change is audited, reads are not:\n%s", strings.Join(rows, "\n"))
	}
	var leaked bool
	if err := w.db.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM audit_logs WHERE new_value::text LIKE '%' || $1 || '%')`, key[4:]).Scan(&leaked); err != nil || leaked {
		t.Errorf("the secret is never in the audit log: %v %v", leaked, err)
	}
}

func TestAKeyCanDoNoMoreThanItsOwner(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.bea, "agent", "write", 30)
	// Bea manages nobody, so she cannot give Cal work, with a key or without.
	a := send(t, w.api, http.MethodPost, "/api/tasks", key, map[string]any{"title": "For Cal", "assigneeId": w.cal})
	if a.code != http.StatusForbidden || !strings.Contains(a.raw, "team you manage") {
		t.Errorf("the org chart applies: %d %s", a.code, a.raw)
	}
	// An administrator's key can, because the administrator can.
	_, adminKey := w.newKey(w.admin, "admin agent", "write", 30)
	if a := send(t, w.api, http.MethodPost, "/api/tasks", adminKey, map[string]any{"title": "For Cal", "assigneeId": w.cal}); a.code != http.StatusCreated {
		t.Errorf("an administrator's key: %d %s", a.code, a.raw)
	}
	// Taking the role away takes the power away from the key at once.
	w.exec(`DELETE FROM user_roles WHERE user_id = $1`, w.admin)
	if a := send(t, w.api, http.MethodPost, "/api/tasks", adminKey, map[string]any{"title": "For Cal again", "assigneeId": w.cal}); a.code != http.StatusForbidden {
		t.Errorf("after the role is gone: %d %s", a.code, a.raw)
	}
}

func TestAReadOnlyKeyReadsAndChangesNothing(t *testing.T) {
	w := newWorld(t)
	_, writer := w.newKey(w.bea, "writer", "write", 30)
	_, reader := w.newKey(w.bea, "reader", "read", 30)
	task := send(t, w.api, http.MethodPost, "/api/tasks", writer, map[string]any{"title": "Read me"})
	id := task.body["id"].(string)

	for _, path := range []string{"/api/tasks", "/api/tasks/" + id, "/api/tasks/" + id + "/comments", "/api/tasks/" + id + "/activities", "/api/projects", "/api/labels", "/api/tasks/assignable-users"} {
		if a := send(t, w.api, http.MethodGet, path, reader, nil); a.code != http.StatusOK {
			t.Errorf("GET %s: %d %s", path, a.code, a.raw)
		}
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/tasks"},
		{http.MethodPatch, "/api/tasks/" + id},
		{http.MethodPost, "/api/tasks/" + id + "/comments"},
		{http.MethodPost, "/api/tasks/" + id + "/watchers"},
	} {
		a := send(t, w.api, tc.method, tc.path, reader, map[string]any{"title": "x", "content": "x", "status": "done"})
		if a.code != http.StatusForbidden || !strings.Contains(a.raw, "read-only") {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, a.code, a.raw)
		}
	}
	got := send(t, w.api, http.MethodGet, "/api/tasks/"+id, reader, nil)
	if got.body["status"] != "todo" {
		t.Errorf("nothing changed: %v", got.body["status"])
	}
}

func TestAKeyReachesTasksAndProjectsOnly(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.admin, "everything", "write", 30)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/channels"},
		{http.MethodGet, "/api/api-keys"},
		{http.MethodPost, "/api/api-keys"},
		{http.MethodGet, "/api/api-keys/all"},
		{http.MethodPut, "/api/api-keys/settings"},
		{http.MethodDelete, "/api/api-keys/" + "00000000-0000-0000-0000-000000000000"},
		{http.MethodPost, "/api/projects"},
		{http.MethodDelete, "/api/tasks/00000000-0000-0000-0000-000000000000"},
		{http.MethodPost, "/api/labels"},
	} {
		a := send(t, w.api, tc.method, tc.path, key, map[string]any{"name": "x", "scope": "write", "enabled": true, "allowNever": true})
		if a.code != http.StatusForbidden || !strings.Contains(a.raw, "tasks and projects only") {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, a.code, a.raw)
		}
	}
	var keys int
	_ = w.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM api_keys`).Scan(&keys)
	if keys != 1 {
		t.Errorf("a key made no keys: %d", keys)
	}
}

func TestAKeyStopsWhenRevokedExpiredOrTurnedOff(t *testing.T) {
	w := newWorld(t)
	id, key := w.newKey(w.bea, "agent", "read", 30)
	ok := func(why string) {
		t.Helper()
		if a := send(t, w.api, http.MethodGet, "/api/tasks", key, nil); a.code != http.StatusOK {
			t.Errorf("%s: %d %s", why, a.code, a.raw)
		}
	}
	refused := func(why string, code int, says string) {
		t.Helper()
		a := send(t, w.api, http.MethodGet, "/api/tasks", key, nil)
		if a.code != code || !strings.Contains(a.raw, says) {
			t.Errorf("%s: %d %s", why, a.code, a.raw)
		}
		if code == http.StatusUnauthorized && a.hdr.Get("WWW-Authenticate") != `Bearer realm="TeamUp"` {
			t.Errorf("%s: WWW-Authenticate %q", why, a.hdr.Get("WWW-Authenticate"))
		}
	}
	ok("a new key")

	admin := w.session(w.admin, auth.PermAPIKeys)
	if a := send(t, admin, http.MethodPut, "/api/api-keys/settings", "", map[string]any{"enabled": false, "allowNever": true}); a.code != http.StatusOK {
		t.Fatalf("turn off: %d %s", a.code, a.raw)
	}
	refused("keys turned off", http.StatusForbidden, "turned off for this organization")
	if a := send(t, w.session(w.cal), http.MethodPost, "/api/api-keys", "", map[string]any{"name": "new", "scope": "read"}); a.code != http.StatusForbidden {
		t.Errorf("no new keys while off: %d %s", a.code, a.raw)
	}
	if a := send(t, w.session(w.cal), http.MethodPut, "/api/api-keys/settings", "", map[string]any{"enabled": true, "allowNever": true}); a.code != http.StatusForbidden {
		t.Errorf("a member cannot turn them back on: %d %s", a.code, a.raw)
	}
	send(t, admin, http.MethodPut, "/api/api-keys/settings", "", map[string]any{"enabled": true, "allowNever": true})
	ok("turned back on, the same key works again")

	w.exec(`UPDATE users SET is_active = false WHERE id = $1`, w.bea)
	refused("owner deactivated", http.StatusUnauthorized, "can no longer sign in")
	w.exec(`UPDATE users SET is_active = true, deleted_at = NOW() WHERE id = $1`, w.bea)
	refused("owner removed", http.StatusUnauthorized, "can no longer sign in")
	w.exec(`UPDATE users SET deleted_at = NULL WHERE id = $1`, w.bea)
	ok("owner back")

	w.exec(`UPDATE api_keys SET expires_at = NOW() - interval '1 minute' WHERE id = $1`, id)
	refused("expired", http.StatusUnauthorized, "expired on")
	w.exec(`UPDATE api_keys SET expires_at = NOW() + interval '1 day' WHERE id = $1`, id)
	ok("not expired")

	if a := send(t, w.session(w.bea), http.MethodDelete, "/api/api-keys/"+id, "", nil); a.code != http.StatusNoContent {
		t.Fatalf("revoke: %d %s", a.code, a.raw)
	}
	refused("revoked", http.StatusUnauthorized, "was revoked")
	if a := send(t, w.session(w.bea), http.MethodDelete, "/api/api-keys/"+id, "", nil); a.code != http.StatusNoContent {
		t.Errorf("revoking twice is fine: %d", a.code)
	}

	for _, bad := range []string{"tuk_short", "tuk_" + strings.Repeat("A", 43), key[:len(key)-1] + "x"} {
		a := send(t, w.api, http.MethodGet, "/api/tasks", bad, nil)
		if a.code != http.StatusUnauthorized || !strings.Contains(a.raw, "not valid") {
			t.Errorf("%q: %d %s", bad, a.code, a.raw)
		}
	}
}

func TestForbiddingNeverStopsOnlyNewKeysThatNeverExpire(t *testing.T) {
	w := newWorld(t)
	_, old := w.newKey(w.bea, "old", "read", 0)
	admin := w.session(w.admin, auth.PermAPIKeys)
	if a := send(t, admin, http.MethodPut, "/api/api-keys/settings", "", map[string]any{"enabled": true, "allowNever": false}); a.code != http.StatusOK {
		t.Fatal(a.raw)
	}
	a := send(t, w.session(w.bea), http.MethodPost, "/api/api-keys", "", map[string]any{"name": "new", "scope": "read", "expiresInDays": 0})
	if fields, _ := a.body["fields"].(map[string]any); a.code != http.StatusBadRequest || fields["expiresInDays"] == nil {
		t.Errorf("never is forbidden: %d %s", a.code, a.raw)
	}
	w.newKey(w.bea, "new", "read", 365)
	if a := send(t, w.api, http.MethodGet, "/api/tasks", old, nil); a.code != http.StatusOK {
		t.Errorf("an existing never key keeps working: %d", a.code)
	}
	st := send(t, w.session(w.bea), http.MethodGet, "/api/api-keys", "", nil)
	if s := st.body["settings"].(map[string]any); s["allowNever"] != false || s["enabled"] != true {
		t.Errorf("settings shown to members: %v", s)
	}
}

func TestAnAdministratorSeesAndRevokesEverybodysKeys(t *testing.T) {
	w := newWorld(t)
	beaKey, beaSecret := w.newKey(w.bea, "bea's agent", "write", 30)
	w.newKey(w.cal, "cal's agent", "read", 30)
	farKey, _ := w.newKey(w.stranger, "far away", "read", 30)

	if a := send(t, w.session(w.cal), http.MethodGet, "/api/api-keys/all", "", nil); a.code != http.StatusForbidden {
		t.Errorf("a member does not see everybody's keys: %d", a.code)
	}
	if a := send(t, w.session(w.cal), http.MethodDelete, "/api/api-keys/"+beaKey, "", nil); a.code != http.StatusNotFound {
		t.Errorf("to another member, somebody else's key does not exist: %d", a.code)
	}
	admin := w.session(w.admin, auth.PermAPIKeys)
	all := send(t, admin, http.MethodGet, "/api/api-keys/all", "", nil)
	if all.code != http.StatusOK || !strings.Contains(all.raw, "bea's agent") || !strings.Contains(all.raw, "cal's agent") ||
		strings.Contains(all.raw, "far away") || !strings.Contains(all.raw, `"owner":{`) {
		t.Fatalf("all, with owners, this organization only: %s", all.raw)
	}
	if a := send(t, admin, http.MethodDelete, "/api/api-keys/"+farKey, "", nil); a.code != http.StatusNotFound {
		t.Errorf("another organization's key does not exist here: %d", a.code)
	}
	if a := send(t, admin, http.MethodDelete, "/api/api-keys/"+beaKey, "", nil); a.code != http.StatusNoContent {
		t.Fatalf("admin revokes: %d %s", a.code, a.raw)
	}
	if a := send(t, w.api, http.MethodGet, "/api/tasks", beaSecret, nil); a.code != http.StatusUnauthorized {
		t.Errorf("revoked by an administrator: %d", a.code)
	}
	var byOwner string
	_ = w.db.QueryRow(context.Background(), `SELECT new_value->>'byOwner' FROM audit_logs WHERE action = 'api_key.revoked'`).Scan(&byOwner)
	if byOwner != "false" {
		t.Errorf("the audit says it was not the owner: %q", byOwner)
	}
}

func TestAnotherOrganizationsTaskReadsAsNotFound(t *testing.T) {
	w := newWorld(t)
	_, far := w.newKey(w.stranger, "far", "write", 30)
	_, near := w.newKey(w.bea, "near", "write", 30)
	task := send(t, w.api, http.MethodPost, "/api/tasks", far, map[string]any{"title": "Their secret plan"})
	if task.code != http.StatusCreated {
		t.Fatal(task.raw)
	}
	id, key := task.body["id"].(string), task.body["key"].(string)
	missing := send(t, w.api, http.MethodGet, "/api/tasks/00000000-0000-0000-0000-000000000001", near, nil)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/tasks/" + id},
		{http.MethodGet, "/api/tasks/" + key},
		{http.MethodPatch, "/api/tasks/" + id},
		{http.MethodPost, "/api/tasks/" + id + "/comments"},
	} {
		a := send(t, w.api, tc.method, tc.path, near, map[string]any{"status": "done", "content": "mine now"})
		if a.code != missing.code || a.code != http.StatusNotFound {
			t.Errorf("%s %s: %d %s (a missing task: %d %s)", tc.method, tc.path, a.code, a.raw, missing.code, missing.raw)
		}
	}
	list := send(t, w.api, http.MethodGet, "/api/tasks?search=secret", near, nil)
	if strings.Contains(list.raw, "Their secret plan") {
		t.Errorf("never listed: %s", list.raw)
	}
}

func TestLastUsedIsRecordedWithTheAddress(t *testing.T) {
	w := newWorld(t)
	id, key := w.newKey(w.bea, "agent", "read", 30)
	send(t, w.api, http.MethodGet, "/api/tasks", key, nil)
	mine := send(t, w.session(w.bea), http.MethodGet, "/api/api-keys", "", nil)
	k := mine.body["keys"].([]any)[0].(map[string]any)
	if k["id"] != id || k["lastUsedAt"] == nil || k["lastUsedIp"] != "192.0.2.1" {
		t.Errorf("last used: %v", k)
	}
}

func TestOwnersAreWarnedOnceAWeekBeforeAKeyExpires(t *testing.T) {
	w := newWorld(t)
	soon, _ := w.newKey(w.bea, "soon", "read", 30)
	w.newKey(w.bea, "later", "read", 30)
	gone, _ := w.newKey(w.bea, "gone", "read", 30)
	w.newKey(w.bea, "forever", "read", 0)
	w.exec(`UPDATE api_keys SET expires_at = NOW() + interval '3 days' WHERE id = $1 OR id = $2`, soon, gone)
	w.exec(`UPDATE api_keys SET revoked_at = NOW() WHERE id = $1`, gone)

	n, err := w.svc.WarnExpiring(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("warned %d, %v", n, err)
	}
	if len(w.note.list) != 1 || w.note.list[0].user != w.bea || w.note.list[0].kind != "apikey.expiring" ||
		!strings.Contains(w.note.list[0].title, "'soon' expires on") {
		t.Errorf("notes: %+v", w.note.list)
	}
	if n, _ := w.svc.WarnExpiring(context.Background()); n != 0 {
		t.Errorf("told once: %d", n)
	}
	mine := send(t, w.session(w.bea), http.MethodGet, "/api/api-keys", "", nil)
	if !strings.Contains(mine.raw, `"name":"soon"`) || strings.Count(mine.raw, `"expiringSoon":true`) != 1 {
		t.Errorf("Settings marks it too: %s", mine.raw)
	}
}

func TestTheReachListNamesOnlyRealRoutesAndChangesAreWrites(t *testing.T) {
	for _, r := range reachable {
		if r.Write != IsWrite(r.Method) && r.Route != MCPRoute {
			t.Errorf("%s %s: write %v", r.Method, r.Route, r.Write)
		}
		if !strings.HasPrefix(r.Route, "/api/tasks") && !strings.HasPrefix(r.Route, "/api/projects") &&
			r.Route != "/api/labels" && r.Route != MCPRoute {
			t.Errorf("%s %s is outside tasks and projects", r.Method, r.Route)
		}
	}
	if err := MayReach(http.MethodGet, "/api/api-keys", auth.APIKey{}); err == nil {
		t.Error("the keys routes are out of reach")
	}
}
