package observability

import "github.com/gin-gonic/gin"

// CorrelationIDMiddleware gives every request a correlation id: the caller's
// X-Request-ID when it is 1-64 characters of [A-Za-z0-9-], otherwise a
// generated one. It stores it with WithCorrelationID, echoes it in the
// X-Request-ID response header, and GinLogger logs it as correlation_id.
// It runs before GinLogger.
//
// TODO(impl): backend hardening December 2026, section 14, criteria 1-2.
func CorrelationIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) { c.Next() }
}
