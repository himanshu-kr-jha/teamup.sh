package observability

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
)

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedLog) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedLog) lines() []map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	for _, raw := range strings.Split(b.buf.String(), "\n") {
		var line map[string]any
		if json.Unmarshal([]byte(raw), &line) == nil {
			out = append(out, line)
		}
	}
	return out
}

var plainRequestID = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// Backend hardening, December 2026, section 14, criteria 1 and 2: every
// request carries a correlation id, in the response and in the access log, so
// an nginx line can be matched to an app line.
func TestEveryRequestCarriesACorrelationID(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := []struct {
		name string
		sent string
		echo bool
	}{
		{"none sent", "", false},
		{"a plain one sent", "abc-123", true},
		{"one far too long", strings.Repeat("a", 200), false},
		{"one with markup", "<script>", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := &lockedLog{}
			r := gin.New()
			r.Use(CorrelationIDMiddleware())
			r.Use(GinLogger(zerolog.New(logs)))
			var seen string
			r.GET("/x", func(c *gin.Context) {
				seen = CorrelationID(c.Request.Context())
				c.Status(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "/x", nil)
			if tc.sent != "" {
				req.Header.Set("X-Request-ID", tc.sent)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			got := w.Header().Get("X-Request-ID")
			if !plainRequestID.MatchString(got) {
				t.Fatalf("response X-Request-ID = %q, want 1-64 characters of [A-Za-z0-9-]", got)
			}
			if tc.echo && got != tc.sent {
				t.Errorf("response X-Request-ID = %q, want the caller's %q", got, tc.sent)
			}
			if !tc.echo && got == tc.sent {
				t.Errorf("the caller's unusable X-Request-ID %q was echoed", tc.sent)
			}
			if seen != got {
				t.Errorf("the request context carries %q, the response says %q", seen, got)
			}
			var access map[string]any
			for _, line := range logs.lines() {
				if line["message"] == "HTTP request" {
					access = line
				}
			}
			if access == nil {
				t.Fatal("no access log line")
			}
			if access["correlation_id"] != got {
				t.Errorf("access log correlation_id = %v, want %q", access["correlation_id"], got)
			}
		})
	}
}
