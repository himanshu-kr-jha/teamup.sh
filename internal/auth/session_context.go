package auth

import (
	"context"

	"github.com/gin-gonic/gin"
)

// sessionKey is where CarrySession leaves the session on a request's context.
type sessionKey struct{}

// CarrySession is a handler that copies the session (GetUserFromContext) onto
// the request's context, so a service that is handed only the context, even
// through another package's route, can still read the caller's permissions
// with SessionFrom. It reads the session as it is on this request; nothing is
// cached across requests.
func CarrySession(c *gin.Context) {
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), sessionKey{}, GetUserFromContext(c)))
	c.Next()
}

// SessionFrom is the session CarrySession put on ctx, or nil when none was.
func SessionFrom(ctx context.Context) *UserContext {
	u, _ := ctx.Value(sessionKey{}).(*UserContext)
	return u
}
