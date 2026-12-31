package httpx

// The routes that finish an upload scan it, which may outlast the server's
// usual 30 seconds (.scratch/mail/spec.md, section 11, "Timeouts of the
// requests that finish an upload"): LongWrite lifts the write deadline, and
// gives the request a deadline of its own a margin before it, so the handler
// still answers in words before the proxy gives up.

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestLongWriteGivesTheRequestADeadline(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	var deadline time.Time
	var has bool
	r.GET("/finish", LongWrite(ScanDeadline), func(c *gin.Context) {
		deadline, has = c.Request.Context().Deadline()
		c.Status(http.StatusNoContent)
	})
	start := time.Now()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/finish", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("the handler ran: %d", w.Code)
	}
	if !has {
		t.Fatal("the request has a deadline")
	}
	want := start.Add(ScanDeadline - answerMargin)
	if d := deadline.Sub(want); d < -time.Second || d > time.Second {
		t.Errorf("the deadline is %s before the write deadline: %s, want about %s", answerMargin, deadline, want)
	}
	if ScanDeadline-answerMargin <= 3*time.Minute {
		t.Errorf("the request still has room for the scanner's own 3 minutes: %s", ScanDeadline-answerMargin)
	}
}
