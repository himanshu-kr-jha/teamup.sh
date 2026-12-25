package apikeys

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
)

// What the security review of PR #261 asked for, and the owner's answers of
// 25 December 2026.

const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`

func toolCall(id int, name, args string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, name, args)
}

func TestAJSONRPCBatchIsRefusedBeforeAnythingRuns(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.bea, "agent", "write", 30)
	srv := httptest.NewServer(w.api)
	defer srv.Close()

	// No MCP-Protocol-Version header: the SDK would take it for 2025-03-26,
	// which still allowed batches, and run every call at once.
	var calls []string
	for i := range 50 {
		calls = append(calls, toolCall(i+2, "create_task", fmt.Sprintf(`{"title":"batched %d"}`, i)))
	}
	for _, body := range []string{
		"[" + initialize + "," + strings.Join(calls, ",") + "]",
		"  \n\t[" + strings.Join(calls, ",") + "]",
	} {
		code, raw, _ := post(t, srv, key, "", body, nil)
		if code != http.StatusBadRequest || !strings.Contains(raw, `"code":-32600`) || !strings.Contains(raw, "one message") {
			t.Errorf("a batch: %d %s", code, raw)
		}
	}
	var made int
	if err := w.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM tasks WHERE title LIKE 'batched %'`).Scan(&made); err != nil || made != 0 {
		t.Errorf("tasks made by a refused batch: %d %v", made, err)
	}
	// One message still works, with or without the header.
	if code, raw, _ := post(t, srv, key, "", toolCall(1, "whoami", `{}`), nil); code != http.StatusOK || !strings.Contains(raw, "agent") {
		t.Errorf("a single call without the header: %d %s", code, raw)
	}
}

func TestOneKeyRunsAFewToolCallsAtOnceAndNoMore(t *testing.T) {
	w := newWorld(t)
	id, key := w.newKey(w.bea, "agent", "read", 30)
	keyID := uuid.MustParse(id)
	srv := httptest.NewServer(w.api)
	defer srv.Close()
	headers := map[string]string{"MCP-Protocol-Version": "2025-06-18"}

	// Every slot of this key taken by calls still running.
	var held []func()
	for range MaxToolCallsPerKey {
		release, ok := w.mcp.slots.take(keyID)
		if !ok {
			t.Fatalf("only %d slots", len(held))
		}
		held = append(held, release)
	}
	code, raw, _ := post(t, srv, key, "", toolCall(1, "list_my_tasks", `{}`), headers)
	if code != http.StatusOK || !strings.Contains(raw, `"isError":true`) || !strings.Contains(raw, "at once") {
		t.Fatalf("one call too many: %d %s", code, raw)
	}
	// Another key is not held up by this one.
	_, other := w.newKey(w.cal, "other", "read", 30)
	if code, raw, _ := post(t, srv, other, "", toolCall(1, "list_my_tasks", `{}`), headers); code != http.StatusOK || strings.Contains(raw, `"isError":true`) {
		t.Errorf("another key: %d %s", code, raw)
	}
	held[0]()
	if code, raw, _ := post(t, srv, key, "", toolCall(1, "list_my_tasks", `{}`), headers); code != http.StatusOK || strings.Contains(raw, `"isError":true`) {
		t.Errorf("once a call finished: %d %s", code, raw)
	}
	for _, release := range held[1:] {
		release()
	}
	// And the slots are given back after each call.
	for range MaxToolCallsPerKey {
		release, ok := w.mcp.slots.take(keyID)
		if !ok {
			t.Fatal("a call kept its slot")
		}
		defer release()
	}
}

func TestAToolLooksTheKeyUpOncePerRequest(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.bea, "agent", "write", 30)
	srv := httptest.NewServer(w.api)
	defer srv.Close()
	headers := map[string]string{"MCP-Protocol-Version": "2025-06-18"}
	code, raw, _ := post(t, srv, key, "", toolCall(1, "create_task", `{"title":"Counted"}`), headers)
	if code != http.StatusOK || strings.Contains(raw, `"isError":true`) {
		t.Fatalf("create: %d %s", code, raw)
	}
	taskKey := regexp.MustCompile(`\\"key\\": \\"([A-Z]+-[0-9]+)\\"`).FindStringSubmatch(raw)
	if taskKey == nil {
		t.Fatalf("no key in %s", raw)
	}
	before := w.keys.lookups.Load()
	// get_task makes several requests of its own: the task, its comments, its
	// history and its code.
	code, raw, _ = post(t, srv, key, "", toolCall(2, "get_task", `{"task":"`+taskKey[1]+`"}`), headers)
	if code != http.StatusOK || strings.Contains(raw, `"isError":true`) || !strings.Contains(raw, "Counted") {
		t.Fatalf("get_task: %d %s", code, raw)
	}
	code, raw, _ = post(t, srv, key, "", toolCall(3, "search_tasks", `{"query":"Counted"}`), headers)
	if code != http.StatusOK || !strings.Contains(raw, "Counted") {
		t.Fatalf("search: %d %s", code, raw)
	}
	if got := w.keys.lookups.Load() - before; got != 2 {
		t.Errorf("two MCP requests looked the key up %d times", got)
	}
	// A key that stopped working stops the tool too: the lookup is per request.
	w.exec(`UPDATE api_keys SET revoked_at = NOW()`)
	if code, _, _ := post(t, srv, key, "", toolCall(4, "whoami", `{}`), headers); code != http.StatusUnauthorized {
		t.Errorf("revoked between requests: %d", code)
	}
	// What a tool asks for in process still meets the reach list and read-only.
	_, reader := w.newKey(w.bea, "reader", "read", 30)
	if _, raw, _ := post(t, srv, reader, "", toolCall(5, "create_task", `{"title":"no"}`), headers); !strings.Contains(raw, "read-only") {
		t.Errorf("read-only through a tool: %s", raw)
	}
}

func TestASignedInKeyInTheContextIsUsedOnlyForItsOwnToken(t *testing.T) {
	w := newWorld(t)
	_, bea := w.newKey(w.bea, "bea", "write", 30)
	_, cal := w.newKey(w.cal, "cal", "write", 30)
	// Bea's sign-in, carried on a request that names Cal's key, is not used:
	// the request is Cal's, looked up afresh.
	beaSession := w.signIn(t, bea)
	req := httptest.NewRequest(http.MethodGet, "/api/tasks?scope=mine", nil).WithContext(auth.WithKeySession(context.Background(), beaSession))
	req.Header.Set("Authorization", "Bearer "+cal)
	before := w.keys.lookups.Load()
	rec := httptest.NewRecorder()
	w.api.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || w.keys.lookups.Load() != before+1 {
		t.Errorf("another key's session reused: %d, %d lookups", rec.Code, w.keys.lookups.Load()-before)
	}
}

// signIn is the key session the middleware makes for a request with key.
func (w *world) signIn(t *testing.T, key string) *auth.KeySession {
	t.Helper()
	var got *auth.KeySession
	r := gin.New()
	r.Use(func(c *gin.Context) { c.Next() })
	probe := r.Group("/api")
	probe.Use(w.authSvc.AuthMiddleware())
	probe.GET("/tasks", func(c *gin.Context) { got = auth.KeySessionFrom(c.Request.Context()) })
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/tasks", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	r.ServeHTTP(rec, req)
	if got == nil {
		t.Fatalf("no key session: %d %s", rec.Code, rec.Body.String())
	}
	return got
}

func TestAnExpiredKeyGivesUpItsName(t *testing.T) {
	w := newWorld(t)
	id, _ := w.newKey(w.bea, "Laptop", "read", 30)
	w.exec(`UPDATE api_keys SET expires_at = NOW() - interval '1 minute' WHERE id = $1`, id)
	a := send(t, w.session(w.bea), http.MethodPost, "/api/api-keys", "", map[string]any{"name": "laptop", "scope": "read", "expiresInDays": 30})
	if a.code != http.StatusCreated {
		t.Fatalf("a new key with an expired key's name: %d %s", a.code, a.raw)
	}
	// A live one still holds it.
	a = send(t, w.session(w.bea), http.MethodPost, "/api/api-keys", "", map[string]any{"name": "LAPTOP", "scope": "read", "expiresInDays": 30})
	if fields, _ := a.body["fields"].(map[string]any); a.code != http.StatusBadRequest || fields["name"] == nil {
		t.Errorf("a second live key of that name: %d %s", a.code, a.raw)
	}
	// Somebody else's key of that name is theirs.
	w.newKey(w.cal, "laptop", "read", 30)
}

func TestAWarningThatCouldNotBeSentIsSentNextTime(t *testing.T) {
	w := newWorld(t)
	id, _ := w.newKey(w.bea, "soon", "read", 30)
	w.exec(`UPDATE api_keys SET expires_at = NOW() + interval '3 days' WHERE id = $1`, id)
	w.note.fail = true
	if _, err := w.svc.WarnExpiring(context.Background()); err != nil {
		t.Fatal(err)
	}
	w.note.fail = false
	if n, err := w.svc.WarnExpiring(context.Background()); err != nil || n != 1 || len(w.note.list) != 1 {
		t.Fatalf("after a failed warning: %d %v %+v", n, err, w.note.list)
	}
	if n, _ := w.svc.WarnExpiring(context.Background()); n != 0 || len(w.note.list) != 1 {
		t.Errorf("warned twice: %d %+v", n, w.note.list)
	}
}

func TestForbiddingNeverGivesExistingNeverKeysNinetyDays(t *testing.T) {
	w := newWorld(t)
	never, neverKey := w.newKey(w.bea, "forever", "read", 0)
	dated, _ := w.newKey(w.bea, "dated", "read", 30)
	gone, _ := w.newKey(w.cal, "gone", "read", 0)
	w.exec(`UPDATE api_keys SET revoked_at = NOW() WHERE id = $1`, gone)
	far, _ := w.newKey(w.stranger, "elsewhere", "read", 0)
	admin := w.session(w.admin, auth.PermAPIKeys)

	start := time.Now()
	if a := send(t, admin, http.MethodPut, "/api/api-keys/settings", "", map[string]any{"enabled": true, "allowNever": false}); a.code != http.StatusOK || a.body["keysGivenExpiry"] != float64(1) {
		t.Fatal(a.raw)
	}
	expiry := func(id string) *time.Time {
		var at *time.Time
		if err := w.db.QueryRow(context.Background(), `SELECT expires_at FROM api_keys WHERE id = $1`, id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	at := expiry(never)
	if at == nil || at.Before(start.Add(90*24*time.Hour-time.Minute)) || at.After(time.Now().Add(90*24*time.Hour+time.Minute)) {
		t.Fatalf("a never key now expires at %v", at)
	}
	if d := expiry(dated); d == nil || d.After(time.Now().Add(31*24*time.Hour)) {
		t.Errorf("a dated key changed: %v", d)
	}
	if expiry(gone) != nil || expiry(far) != nil {
		t.Error("a revoked key or another organization's key was given a date")
	}
	if len(w.note.list) != 1 || w.note.list[0].user != w.bea || w.note.list[0].kind != "apikey.expiring" ||
		!strings.Contains(w.note.list[0].title, "'forever' now expires on") {
		t.Errorf("the owner is told: %+v", w.note.list)
	}
	if a := send(t, w.api, http.MethodGet, "/api/tasks", neverKey, nil); a.code != http.StatusOK {
		t.Errorf("it works until then: %d", a.code)
	}
	var audited string
	_ = w.db.QueryRow(context.Background(), `SELECT COALESCE(new_value->>'keysGivenExpiry', '') FROM audit_logs WHERE action = 'api_key.settings_changed' ORDER BY created_at DESC LIMIT 1`).Scan(&audited)
	if audited != "1" {
		t.Errorf("the audit says how many keys were given a date: %q", audited)
	}
	// Allowing never again does not take the date away.
	send(t, admin, http.MethodPut, "/api/api-keys/settings", "", map[string]any{"enabled": true, "allowNever": true})
	if expiry(never) == nil {
		t.Error("allowing never again took the date away")
	}
	// The usual warning still comes a week before.
	w.exec(`UPDATE api_keys SET expires_at = NOW() + interval '3 days' WHERE id = $1`, never)
	if n, _ := w.svc.WarnExpiring(context.Background()); n != 1 {
		t.Errorf("the week's warning: %d", n)
	}
}

func TestAnUpdateSaysExactlyWhatItAppliedWhenAPartFails(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.admin, "agent", "write", 30)
	w.exec(`INSERT INTO labels (id, org_id, name) VALUES ('00000000-0000-0000-0000-0000000000e1', $1, 'backend')`, w.org.ID)
	s := connect(t, w, key, "")
	made, _, _ := tool(t, s, "create_task", map[string]any{"title": "Half done"})
	ref := made["created"].(map[string]any)["id"].(string)

	// A label that does not exist is found before anything changes.
	_, text, isErr := tool(t, s, "update_task", map[string]any{"task": ref, "status": "done", "addLabelIds": []string{uuid.NewString()}})
	if !isErr || !strings.Contains(text, "label") || !strings.Contains(text, "Nothing was changed") {
		t.Errorf("an unknown label: %s", text)
	}
	got, _, _ := tool(t, s, "get_task", map[string]any{"task": ref})
	if got["task"].(map[string]any)["status"] != "todo" {
		t.Errorf("changed after all: %v", got["task"])
	}

	// A part refused on the way, as by the rate limit.
	w.fault = func(c *gin.Context) bool {
		if c.Request.Method == http.MethodPost && c.FullPath() == "/api/tasks/:id/labels" {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "Too many requests. Try again in 20 seconds."})
			return true
		}
		return false
	}
	_, text, isErr = tool(t, s, "update_task", map[string]any{"task": ref, "status": "done", "addLabelIds": []string{"00000000-0000-0000-0000-0000000000e1"}})
	if !isErr || !strings.Contains(text, "429") || !strings.Contains(text, "Already applied: status") ||
		!strings.Contains(text, "Not applied: add label backend") {
		t.Errorf("a part refused: %s", text)
	}
	w.fault = nil
	got, _, _ = tool(t, s, "get_task", map[string]any{"task": ref})
	if got["task"].(map[string]any)["status"] != "done" {
		t.Errorf("what it says was applied was: %v", got["task"])
	}
}
