package apikeys

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The MCP server, driven by the official SDK's own client over real HTTP, as
// Claude Code or Cursor would drive it, and by hand where the wire matters.

type withKey struct {
	key  string
	next http.RoundTripper
}

func (t withKey) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if t.key != "" {
		r.Header.Set("Authorization", "Bearer "+t.key)
	}
	return t.next.RoundTrip(r)
}

// connect is an MCP client session with key, at protocol version (latest when "").
func connect(t *testing.T, w *world, key, version string) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(w.api)
	t.Cleanup(srv.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "teamup-test", Version: "1"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint:             srv.URL + "/api/mcp",
		HTTPClient:           &http.Client{Transport: withKey{key, http.DefaultTransport}, Timeout: 20 * time.Second},
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	session, err := client.Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: version})
	if err != nil {
		t.Fatalf("connect at %q: %v", version, err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// tool calls a tool and answers its JSON text, and whether it is an error.
func tool(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) (map[string]any, string, bool) {
	t.Helper()
	res, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: %d content blocks", name, len(res.Content))
	}
	text := res.Content[0].(*mcp.TextContent).Text
	var out map[string]any
	if !res.IsError {
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			t.Fatalf("%s: not JSON: %s", name, text)
		}
	}
	return out, text, res.IsError
}

var allTools = []string{"comment_on_task", "create_task", "get_task", "link_branch_or_pr", "list_assignable_people",
	"list_labels", "list_my_tasks", "list_projects", "search_tasks", "update_task", "whoami"}

func TestTheMCPServerConnectsAtEveryVersionAndListsItsTools(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.bea, "Claude Code", "write", 30)
	for _, version := range []string{"", "2025-11-25", "2025-06-18", "2025-03-26"} {
		s := connect(t, w, key, version)
		init := s.InitializeResult()
		if init.ServerInfo.Name != "teamup" || init.Capabilities.Tools == nil || !strings.Contains(init.Instructions, "via API key") {
			t.Errorf("%q: %+v", version, init)
		}
		if version != "" && init.ProtocolVersion != version {
			t.Errorf("negotiated %q for %q", init.ProtocolVersion, version)
		}
		if version == "" && init.ProtocolVersion != "2026-07-28" {
			t.Errorf("the current version: %q", init.ProtocolVersion)
		}
		list, err := s.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tl := range list.Tools {
			names = append(names, tl.Name)
			if len(tl.Description) < 80 || tl.Annotations == nil {
				t.Errorf("%s says too little: %q", tl.Name, tl.Description)
			}
			schema, _ := json.Marshal(tl.InputSchema)
			if !strings.Contains(string(schema), `"type":"object"`) {
				t.Errorf("%s schema: %s", tl.Name, schema)
			}
		}
		slices.Sort(names)
		if strings.Join(names, ",") != strings.Join(allTools, ",") {
			t.Errorf("tools: %v", names)
		}
	}
}

func TestToolSchemasSayWhatIsRequiredAndAllowed(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.bea, "agent", "read", 30)
	list, err := connect(t, w, key, "").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	schemas := map[string]string{}
	for _, tl := range list.Tools {
		raw, _ := json.Marshal(tl.InputSchema)
		schemas[tl.Name] = string(raw)
		if tl.Annotations.ReadOnlyHint != slices.Contains([]string{"whoami", "list_projects", "list_my_tasks", "search_tasks", "get_task", "list_labels", "list_assignable_people"}, tl.Name) {
			t.Errorf("%s readOnlyHint %v", tl.Name, tl.Annotations.ReadOnlyHint)
		}
	}
	for name, wants := range map[string][]string{
		"create_task":       {`"required":["title"]`, `"enum":["todo","in_progress","in_review","done","blocked"]`, `"enum":["low","medium","high","urgent"]`, `"additionalProperties":false`},
		"update_task":       {`"required":["task"]`, `"addLabelIds"`, `"blockedOn"`},
		"comment_on_task":   {`"required":["task","text"]`},
		"get_task":          {`"required":["task"]`},
		"search_tasks":      {`"maximum":100`, `"minimum":1`, `"query"`},
		"list_my_tasks":     {`"enum":["assigned","created","added","all"]`},
		"link_branch_or_pr": {`"required":["task"]`, `"repositoryId"`},
	} {
		for _, want := range wants {
			if !strings.Contains(schemas[name], want) {
				t.Errorf("%s lacks %s: %s", name, want, schemas[name])
			}
		}
	}
}

func TestEveryToolWorksAsTheKeysOwner(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.bea, "Claude Code", "write", 30)
	w.exec(`INSERT INTO projects (id, org_id, name, key, created_at) VALUES ('00000000-0000-0000-0000-0000000000f1', $1, 'Photon', 'PHO', NOW())`, w.org.ID)
	w.exec(`INSERT INTO labels (id, org_id, name, color) VALUES ('00000000-0000-0000-0000-0000000000e1', $1, 'backend', '#123456')`, w.org.ID)
	s := connect(t, w, key, "")

	who, _, _ := tool(t, s, "whoami", nil)
	if k := who["key"].(map[string]any); k["name"] != "Claude Code" || k["access"] != "read and write" || who["user"].(map[string]any)["id"] != w.bea.String() || who["user"].(map[string]any)["name"] == "" {
		t.Errorf("whoami: %v", who)
	}
	projects, text, _ := tool(t, s, "list_projects", nil)
	if !strings.Contains(text, `"key": "PHO"`) || len(projects["projects"].([]any)) != 1 {
		t.Errorf("projects: %s", text)
	}
	if _, text, _ := tool(t, s, "list_labels", nil); !strings.Contains(text, "backend") {
		t.Errorf("labels: %s", text)
	}
	if _, text, _ := tool(t, s, "list_assignable_people", nil); !strings.Contains(text, w.bea.String()) || strings.Contains(text, w.cal.String()) {
		t.Errorf("people Bea may assign: %s", text)
	}

	created, text, isErr := tool(t, s, "create_task", map[string]any{
		"title": "Fix the sign-in loop", "description": "It loops.", "projectId": "00000000-0000-0000-0000-0000000000f1",
		"assigneeId": w.bea.String(), "priority": "high", "type": "bug", "dueDate": "2027-01-15",
		"labelIds": []string{"00000000-0000-0000-0000-0000000000e1"},
	})
	if isErr {
		t.Fatalf("create: %s", text)
	}
	task := created["created"].(map[string]any)
	if task["key"] != "PHO-1" || task["priority"] != "high" || task["type"] != "bug" || task["dueDate"] != "2027-01-15" ||
		task["assignee"] == "" || task["url"] != "https://teamup.example/tasks/"+task["id"].(string) {
		t.Errorf("created: %s", text)
	}

	updated, text, isErr := tool(t, s, "update_task", map[string]any{
		"task": "PHO-1", "status": "blocked", "blockedOn": map[string]any{"note": "Waiting for the identity provider"},
		"removeLabelIds": []string{"00000000-0000-0000-0000-0000000000e1"}, "dueDate": "",
	})
	if isErr {
		t.Fatalf("update: %s", text)
	}
	if u := updated["updated"].(map[string]any); u["status"] != "blocked" || u["labels"] != nil || u["dueDate"] != nil ||
		!strings.Contains(text, "Waiting for the identity provider") {
		t.Errorf("updated: %s", text)
	}
	if _, text, isErr := tool(t, s, "update_task", map[string]any{"task": "PHO-1"}); !isErr || !strings.Contains(text, "Say what to change") {
		t.Errorf("an update of nothing: %s", text)
	}

	if _, text, isErr := tool(t, s, "comment_on_task", map[string]any{"task": "PHO-1", "text": "Found it: the cookie path."}); isErr {
		t.Fatalf("comment: %s", text)
	}

	got, text, _ := tool(t, s, "get_task", map[string]any{"task": "pho-1"})
	if got["task"].(map[string]any)["description"] != "It loops." || !strings.Contains(text, "Found it: the cookie path.") ||
		!strings.Contains(text, `"viaApiKey": "Claude Code"`) || got["code"] == nil {
		t.Errorf("get_task: %s", text)
	}

	mine, text, _ := tool(t, s, "list_my_tasks", map[string]any{"status": "blocked"})
	if mine["shown"] != float64(1) || !strings.Contains(text, "PHO-1") {
		t.Errorf("mine: %s", text)
	}
	found, text, _ := tool(t, s, "search_tasks", map[string]any{"query": "sign-in", "limit": 5})
	if found["shown"] != float64(1) {
		t.Errorf("search: %s", text)
	}
	if found, _, _ := tool(t, s, "search_tasks", map[string]any{"query": "nothing like it"}); found["shown"] != float64(0) {
		t.Errorf("search for nothing: %v", found)
	}

	link, text, isErr := tool(t, s, "link_branch_or_pr", map[string]any{"task": "PHO-1"})
	if isErr || link["branchName"] != "pho-1-fix-the-sign-in-loop" || !strings.Contains(text, "PHO-1") {
		t.Errorf("link: %s", text)
	}
	if _, text, isErr := tool(t, s, "link_branch_or_pr", map[string]any{"task": "PHO-1", "repositoryId": "00000000-0000-0000-0000-0000000000aa"}); !isErr || !strings.Contains(text, "write access") {
		t.Errorf("starting a branch without access says why: %s", text)
	}

	// Everything the tools changed is Bea's, via the key.
	var unmarked int
	if err := w.db.QueryRow(context.Background(), `SELECT COUNT(*) FROM task_activities WHERE api_key_name IS DISTINCT FROM 'Claude Code' OR user_id <> $1`, w.bea).Scan(&unmarked); err != nil || unmarked != 0 {
		t.Errorf("unmarked history: %d %v", unmarked, err)
	}
}

func TestToolsReportRefusalsAsToolErrors(t *testing.T) {
	w := newWorld(t)
	_, reader := w.newKey(w.bea, "reader", "read", 30)
	_, far := w.newKey(w.stranger, "far", "write", 30)
	s := connect(t, w, far, "")
	created, _, _ := tool(t, s, "create_task", map[string]any{"title": "Not yours"})
	farTask := created["created"].(map[string]any)

	r := connect(t, w, reader, "")
	if _, text, isErr := tool(t, r, "create_task", map[string]any{"title": "x"}); !isErr || !strings.Contains(text, "read-only") {
		t.Errorf("a read-only key: %s", text)
	}
	for _, ref := range []string{farTask["id"].(string), farTask["key"].(string), "NOPE-404", "00000000-0000-0000-0000-000000000009"} {
		_, text, isErr := tool(t, r, "get_task", map[string]any{"task": ref})
		if !isErr || !strings.Contains(text, "404") {
			t.Errorf("%s: %s", ref, text)
		}
	}
	// Arguments that break the schema never reach TeamUp.
	if _, text, isErr := tool(t, r, "search_tasks", map[string]any{"status": "finished"}); !isErr || !strings.Contains(text, "status") {
		t.Errorf("a status that does not exist: %s", text)
	}
	if _, text, isErr := tool(t, r, "get_task", map[string]any{}); !isErr || !strings.Contains(text, "task") {
		t.Errorf("a missing argument: %s", text)
	}
	if _, err := r.CallTool(context.Background(), &mcp.CallToolParams{Name: "delete_everything"}); err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Errorf("an unknown tool is a protocol error: %v", err)
	}
}

// post sends one JSON-RPC message by hand.
func post(t *testing.T, srv *httptest.Server, key, origin, body string, header map[string]string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/mcp", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw), res.Header
}

func TestTheWireIsJSONRPCOverStreamableHTTP(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.bea, "agent", "read", 30)
	srv := httptest.NewServer(w.api)
	defer srv.Close()

	code, body, hdr := post(t, srv, key, "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"1"}}}`, nil)
	if code != http.StatusOK || !strings.HasPrefix(hdr.Get("Content-Type"), "application/json") ||
		!strings.Contains(body, `"protocolVersion":"2025-06-18"`) || !strings.Contains(body, `"tools":{`) || !strings.Contains(body, `"id":1`) {
		t.Errorf("initialize: %d %s %s", code, hdr.Get("Content-Type"), body)
	}
	if hdr.Get("Mcp-Session-Id") != "" {
		t.Errorf("stateless: no session id, got %q", hdr.Get("Mcp-Session-Id"))
	}
	code, body, _ = post(t, srv, key, "", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, map[string]string{"MCP-Protocol-Version": "2025-06-18"})
	if code != http.StatusOK || !strings.Contains(body, `"name":"create_task"`) {
		t.Errorf("tools/list: %d %s", code, body)
	}
	code, body, _ = post(t, srv, key, "", `{"jsonrpc":"2.0","id":3,"method":"no/such/method"}`, map[string]string{"MCP-Protocol-Version": "2025-06-18"})
	// The SDK refuses a method it does not know before dispatch, with a 400.
	if code != http.StatusBadRequest && !strings.Contains(body, `"code":-32601`) {
		t.Errorf("an unknown method: %d %s", code, body)
	}
	code, body, _ = post(t, srv, key, "", `{"jsonrpc":"2.0",`, nil)
	if code != http.StatusBadRequest && !strings.Contains(body, "-32700") {
		t.Errorf("not JSON: %d %s", code, body)
	}

	// GET and DELETE: no stream to open and no session to end.
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		req, _ := http.NewRequest(method, srv.URL+"/api/mcp", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Accept", "text/event-stream")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d", method, res.StatusCode)
		}
	}
}

func TestTheMCPEndpointTakesOnlyAKey(t *testing.T) {
	w := newWorld(t)
	_, key := w.newKey(w.bea, "agent", "read", 30)
	srv := httptest.NewServer(w.api)
	defer srv.Close()
	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"x","version":"1"}}}`

	code, body, hdr := post(t, srv, "", "", initialize, nil)
	if code != http.StatusUnauthorized || hdr.Get("WWW-Authenticate") == "" || strings.Contains(hdr.Get("WWW-Authenticate"), "resource_metadata") {
		t.Errorf("no key: %d %s %v", code, body, hdr)
	}
	code, _, _ = post(t, srv, "tuk_"+strings.Repeat("x", 43), "", initialize, nil)
	if code != http.StatusUnauthorized {
		t.Errorf("a made-up key: %d", code)
	}
	code, body, _ = post(t, srv, key, "https://evil.example", initialize, nil)
	if code != http.StatusForbidden {
		t.Errorf("another site's page: %d %s", code, body)
	}
	if code, _, _ := post(t, srv, key, "https://teamup.example", initialize, nil); code != http.StatusOK {
		t.Errorf("TeamUp's own origin: %d", code)
	}

	// Signed in with a browser's session and no key, the endpoint still refuses.
	browser := w.session(w.bea)
	w.mcp.Register(browser.Group("/api"))
	session := httptest.NewServer(browser)
	defer session.Close()
	if code, body, _ := post(t, session, "", "", initialize, nil); code != http.StatusUnauthorized || !strings.Contains(body, "takes an API key") {
		t.Errorf("a session alone: %d %s", code, body)
	}
}
