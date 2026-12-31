package httpx

import (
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

// LongWrite lifts the server's write deadline for one route to d from now.
func LongWrite(d time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Now().Add(d))
		c.Next()
	}
}
