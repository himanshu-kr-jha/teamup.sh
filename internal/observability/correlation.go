package observability

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/gin-gonic/gin"
)

// requestIDHeader carries the id between nginx, the app and whoever is reading
// the logs: nginx sets it from $request_id, and a line in one log can then be
// found in the other.
const requestIDHeader = "X-Request-ID"

// maxRequestIDLength bounds what a caller can make the logs carry.
const maxRequestIDLength = 64

// CorrelationIDMiddleware gives every request a correlation id: the caller's
// X-Request-ID when it is 1-64 characters of [A-Za-z0-9-], otherwise a
// generated one. It stores it with WithCorrelationID, echoes it in the
// X-Request-ID response header, and GinLogger logs it as correlation_id.
// It runs before GinLogger.
func CorrelationIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(requestIDHeader)
		if !usableRequestID(id) {
			id = newRequestID()
		}
		c.Request = c.Request.WithContext(WithCorrelationID(c.Request.Context(), id))
		c.Header(requestIDHeader, id)
		c.Next()
	}
}

// usableRequestID is true for 1-64 characters of letters, digits and hyphens:
// what an id from nginx or another service looks like, and nothing that can
// carry markup or a line break into a log.
func usableRequestID(id string) bool {
	if id == "" || len(id) > maxRequestIDLength {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		switch {
		case ch >= 'a' && ch <= 'z', ch >= 'A' && ch <= 'Z', ch >= '0' && ch <= '9', ch == '-':
		default:
			return false
		}
	}
	return true
}

func newRequestID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand does not fail on a working system; a fixed id is still
		// better than none.
		return "unknown"
	}
	return hex.EncodeToString(b)
}
