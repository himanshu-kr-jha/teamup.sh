package main

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
)

// A call to the MCP endpoint is a POST whatever the tool does; it is the
// tool's own requests that count as reads or writes against the key.
func TestAnMCPRequestCountsAsAReadForTheKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	key := &auth.APIKey{ID: uuid.New(), Name: "agent"}
	who := map[string][2]string{}
	r := gin.New()
	record := func(c *gin.Context) {
		c.Set("api_key", key)
		who[c.Request.Method+" "+c.FullPath()] = [2]string{byAPIKey(c), byAPIKeyWrite(c)}
	}
	r.POST("/api/mcp", record)
	r.POST("/api/tasks", record)
	r.GET("/api/tasks", record)
	for _, req := range []struct{ method, path string }{{"POST", "/api/mcp"}, {"POST", "/api/tasks"}, {"GET", "/api/tasks"}} {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(req.method, req.path, nil))
	}
	want := "k:" + key.ID.String()
	if got := who["POST /api/mcp"]; got[0] != want || got[1] != "" {
		t.Errorf("the MCP request: %v", got)
	}
	if got := who["POST /api/tasks"]; got[0] != want || got[1] != want {
		t.Errorf("a change a tool makes: %v", got)
	}
	if got := who["GET /api/tasks"]; got[0] != want || got[1] != "" {
		t.Errorf("a read a tool makes: %v", got)
	}
}
