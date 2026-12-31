package httpx

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

// The top-bar search box cancels a search whose words have changed, and the
// query stops with the request's context. That is the caller going away, not
// the server failing: answered as a 500 it counted in the error rate and the
// logs as one, for every word somebody typed on past.
func TestARequestTheCallerCancelledIsNotAServerError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx)
	Error(c, fmt.Errorf("search messages: %w", context.Canceled), "search failed")
	if w.Code != StatusClientClosedRequest {
		t.Errorf("status %d, want %d", w.Code, StatusClientClosedRequest)
	}
}

// A context.Canceled while the caller is still there is a real failure.
func TestACancelledQueryWhileTheCallerWaitsIsStillAnError(t *testing.T) {
	code, _, _ := writeError(t, fmt.Errorf("search messages: %w", context.Canceled), "search failed")
	if code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500", code)
	}
}
