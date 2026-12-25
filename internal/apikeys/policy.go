package apikeys

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/teamup/teamup/internal/auth"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// What a key may reach: tasks and projects, as the owner decided on 25
// December 2026, and nothing else. Routes are named as registered, so a key
// reaches exactly the handlers the app uses, with every permission check they
// make. Anything not listed is refused, which is what keeps chat, calls, files,
// administration, sign-in and the keys themselves out of a key's reach.

type reach struct {
	Method, Route string
	// Write is a change, refused to a read-only key.
	Write bool
}

// MCPRoute is where the MCP server answers.
const MCPRoute = "/api/mcp"

var reachable = []reach{
	{http.MethodGet, "/api/tasks", false},
	{http.MethodGet, "/api/tasks/:id", false},
	{http.MethodGet, "/api/tasks/:id/comments", false},
	{http.MethodGet, "/api/tasks/:id/activities", false},
	{http.MethodGet, "/api/tasks/:id/watchers", false},
	{http.MethodGet, "/api/tasks/:id/code", false},
	{http.MethodGet, "/api/tasks/assignable-users", false},
	{http.MethodGet, "/api/labels", false},
	{http.MethodGet, "/api/projects", false},
	// The MCP endpoint itself is a POST for every call, reads included; each
	// tool's own requests are checked against this list again.
	{http.MethodPost, MCPRoute, false},
	// Stateless, the endpoint answers these with 405, which a client needs to
	// see rather than a refusal it would take for a broken key.
	{http.MethodGet, MCPRoute, false},
	{http.MethodDelete, MCPRoute, false},

	{http.MethodPost, "/api/tasks", true},
	{http.MethodPatch, "/api/tasks/:id", true},
	{http.MethodPost, "/api/tasks/:id/project", true},
	{http.MethodPost, "/api/tasks/:id/comments", true},
	{http.MethodPost, "/api/tasks/:id/labels", true},
	{http.MethodDelete, "/api/tasks/:id/labels/:labelId", true},
	{http.MethodPost, "/api/tasks/:id/watchers", true},
	{http.MethodDelete, "/api/tasks/:id/watchers/:userId", true},
	{http.MethodPost, "/api/tasks/:id/branches", true},
}

var (
	errUnreachable = apperrors.New(apperrors.CodeForbidden,
		"API keys cannot be used for this. They reach tasks and projects only.")
	errReadOnly = apperrors.New(apperrors.CodeForbidden,
		"This API key is read-only. Make a read-write key to change tasks.")
)

// MayReach refuses a route a key may not use.
func MayReach(method, route string, key auth.APIKey) error {
	i := slices.IndexFunc(reachable, func(r reach) bool { return r.Method == method && r.Route == route })
	if i < 0 {
		return errUnreachable
	}
	if reachable[i].Write && key.ReadOnly {
		return errReadOnly
	}
	return nil
}

// IsWrite says whether a request with this method changes something.
func IsWrite(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

// CheckRoutes fails start-up when the list names a route that does not exist,
// so a renamed route can never quietly fall out of a key's reach, or a typo
// leave a hole nobody notices.
func CheckRoutes(router *gin.Engine) error {
	have := map[string]bool{}
	for _, r := range router.Routes() {
		have[r.Method+" "+r.Path] = true
	}
	for _, r := range reachable {
		if !have[r.Method+" "+r.Route] {
			return fmt.Errorf("API keys may reach %s %s, which is not a route", r.Method, r.Route)
		}
	}
	return nil
}
