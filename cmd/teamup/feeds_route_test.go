package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// A feed's hook has no session, and managing feeds needs one. A route
// registered in the wrong group fails here, in the real binary. The whole way
// a person meets it runs too: make a feed for a channel, let a tool post a
// real Tekton event to its address, and read the card in the channel.
func TestAFeedsHookNeedsNoSessionAndPostsIntoItsChannel(t *testing.T) {
	srv := startServer(t, serverOptions{autoSetup: true})
	client := &http.Client{Timeout: 30 * time.Second}

	do := func(method, path, cookie, body string, header http.Header) (int, map[string]any) {
		t.Helper()
		req, err := http.NewRequest(method, srv.baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range header {
			req.Header[k] = v
		}
		if cookie != "" {
			req.Header.Set("Cookie", "at="+cookie)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return res.StatusCode, out
	}

	// Without a session: the hook answers for the token, not for the session.
	if status, body := do(http.MethodPost, "/api/hooks/tuf_"+strings.Repeat("A", 43), "", `{"event":"deploy.done"}`, nil); status != http.StatusNotFound ||
		body["error"] != "no feed has this address" {
		t.Errorf("an unknown token with no session: want 404, got %d %v", status, body)
	}
	if status, _ := do(http.MethodPost, "/api/hooks/nonsense", "", `{}`, nil); status != http.StatusNotFound {
		t.Errorf("a malformed token: want 404, got %d", status)
	}
	for _, path := range []string{"/api/feeds", "/api/feed-catalogue", "/api/feed-repositories?source=github"} {
		if status, _ := srv.get(path); status != http.StatusUnauthorized {
			t.Errorf("%s without a session: want 401, got %d", path, status)
		}
	}

	token := srv.login()
	// With one, the form asks which repositories a GitHub feed can read.
	if status, body := do(http.MethodGet, "/api/feed-repositories?source=github", token, "", nil); status != http.StatusOK ||
		body["connected"] != false {
		t.Errorf("repositories with no GitHub connected: want 200 and not connected, got %d %v", status, body)
	}
	status, ch := do(http.MethodPost, "/api/channels", token,
		`{"name":"deploys-`+uuid.NewString()[:8]+`","type":"group"}`, nil)
	if status != http.StatusCreated && status != http.StatusOK {
		t.Fatalf("make a channel: %d %v", status, ch)
	}
	channel, _ := ch["id"].(string)
	if channel == "" {
		if inner, ok := ch["channel"].(map[string]any); ok {
			channel, _ = inner["id"].(string)
		}
	}
	if channel == "" {
		t.Fatalf("no channel id in %v", ch)
	}

	status, made := do(http.MethodPost, "/api/feeds", token,
		`{"name":"Tekton","destination":{"type":"channel","id":"`+channel+`"}}`, nil)
	if status != http.StatusCreated {
		t.Fatalf("make a feed: %d %v", status, made)
	}
	url, _ := made["url"].(string)
	if !strings.HasPrefix(url, srv.baseURL+"/api/hooks/tuf_") {
		t.Fatalf("url: %q", url)
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "internal", "feeds", "testdata", "tekton-pipelinerun-failed.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Headers map[string]string `json:"headers"`
		Body    json.RawMessage   `json:"body"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	header := http.Header{}
	for k, v := range fixture.Headers {
		header.Set(k, v)
	}
	path := strings.TrimPrefix(url, srv.baseURL)
	if status, body := do(http.MethodPost, path, "", string(fixture.Body), header); status != http.StatusAccepted || body["state"] != "pending" {
		t.Fatalf("post the event with no session: %d %v", status, body)
	}

	deadline := time.Now().Add(20 * time.Second)
	for {
		status, page := do(http.MethodGet, "/api/channels/"+channel+"/messages", token, "", nil)
		if status != http.StatusOK {
			t.Fatalf("read the channel: %d %v", status, page)
		}
		msgs, _ := page["messages"].([]any)
		for _, m := range msgs {
			msg := m.(map[string]any)
			if msg["kind"] != "bot" {
				continue
			}
			card, _ := msg["card"].(map[string]any)
			bot, _ := msg["bot"].(map[string]any)
			if msg["userName"] != "Tekton" || bot["name"] != "Tekton" || card["event"] != "build.failed" ||
				msg["userId"] != "00000000-0000-0000-0000-000000000000" {
				t.Errorf("the bot message: %v", msg)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no bot message arrived: %v\n%s", page, srv.logs.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
}
