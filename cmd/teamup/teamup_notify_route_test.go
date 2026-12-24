package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A VM fetches teamup-notify with curl and no session:
// curl -fsSL https://teamup.example.com/teamup-notify -o /usr/local/bin/teamup-notify.
// If the route were missing, the SPA fallback would answer 200 with the web
// app's index.html, and curl -f would happily install a page of HTML as the
// command. So this checks the bytes, not only the status.
func TestTheServerHandsOutTeamupNotifyWithNoSession(t *testing.T) {
	srv := startServer(t, serverOptions{autoSetup: true})
	client := &http.Client{Timeout: 30 * time.Second}

	want, err := os.ReadFile(filepath.Join("..", "..", "scripts", "teamup-notify"))
	if err != nil {
		t.Fatal(err)
	}

	res, err := client.Get(srv.baseURL + "/teamup-notify")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	got, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}

	if res.StatusCode != http.StatusOK {
		t.Fatalf("status: want 200, got %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/x-shellscript; charset=utf-8" {
		t.Errorf("Content-Type: %q", ct)
	}
	if cd := res.Header.Get("Content-Disposition"); cd != "attachment; filename=teamup-notify" {
		t.Errorf("Content-Disposition: %q", cd)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the body is not scripts/teamup-notify (%d bytes, want %d); starts %q", len(got), len(want), firstLine(got))
	}
}

func firstLine(b []byte) string {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return string(b[:i])
	}
	return string(b)
}
