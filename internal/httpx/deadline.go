package httpx

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// ScanDeadline is how long a request that finishes an upload may take to
// answer. Finishing one scans the file for viruses, which may take up to the
// scanner's own 3 minutes (a database reload, a 256 MiB file, a wait for a
// turn), past the server's usual 30 seconds (.scratch/mail/spec.md, section
// 11, "Timeouts"). The reverse proxy waits 300 seconds.
const ScanDeadline = 4 * time.Minute

// answerMargin is how long before the write deadline the request's work is
// told to stop, so there is still time to answer in words.
const answerMargin = 15 * time.Second

// LongWrite lifts the server's write deadline for one route to d from now,
// and gives the request's context a deadline answerMargin before it: work
// that waits past it (a scanner turn, several files in a row) stops in time
// for the handler to answer, rather than the proxy answering 504.
func LongWrite(d time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(d))
		ctx, cancel := context.WithTimeout(c.Request.Context(), d-answerMargin)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}
