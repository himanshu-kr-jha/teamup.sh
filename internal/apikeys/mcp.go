package apikeys

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/teamup/teamup/internal/auth"
)

// The MCP server (design section 8). It speaks Streamable HTTP through the
// official Go SDK, statelessly, so any replica answers any request. Every tool
// is a translation into the REST requests a key may make, sent in process
// through the same router with the caller's own key: a tool can do exactly
// what the same request with curl can, with the same validation, permission
// checks, rate limits, attribution and audit, and nothing else.

// MCP is the MCP endpoint.
type MCP struct {
	handler http.Handler
	// api is the router the tools' requests go through. Set once it exists,
	// which is after the routes, this one among them, are registered.
	api    atomic.Pointer[http.Handler]
	origin string
	slots  keySlots
}

const mcpInstructions = `TeamUp is a team workspace; these tools reach its tasks and projects, which work as an issue tracker.
Everything is done as the person who owns the API key, with exactly their permissions, and shows in the task's history as "via API key '<name>'".
Name a task by its key (such as PHO-12) or its id. Start with whoami, list_projects or list_my_tasks.
A read-only key can use the read tools only; the others answer that the key is read-only.`

// NewMCP is the MCP endpoint of a TeamUp at baseURL, reporting version.
func NewMCP(baseURL, version string) *MCP {
	m := &MCP{origin: originOf(baseURL)}
	server := mcp.NewServer(&mcp.Implementation{
		Name:    "teamup",
		Title:   "TeamUp",
		Version: version,
	}, &mcp.ServerOptions{Instructions: mcpInstructions})
	addTools(server, m)

	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// The listener is behind nginx, which answers on TeamUp's own name.
		DisableLocalhostProtection: true,
		MaxRequestBodyBytes:        maxMCPBody,
	})
	// The SDK hands each tool the token information found on the request, which
	// is how a tool knows whose key it runs with. The key was checked already,
	// by the middleware every signed-in route has; this only carries it on.
	verify := func(ctx context.Context, _ string, r *http.Request) (*mcpauth.TokenInfo, error) {
		c, ok := r.Context().Value(callerCtx{}).(*caller)
		if !ok {
			return nil, mcpauth.ErrInvalidToken
		}
		info := &mcpauth.TokenInfo{UserID: c.userID, Extra: map[string]any{callerExtra: c}}
		if c.key.ExpiresAt != nil {
			info.Expiration = *c.key.ExpiresAt
		}
		return info, nil
	}
	m.handler = mcpauth.RequireBearerToken(verify, &mcpauth.RequireBearerTokenOptions{AllowMissingExpiration: true})(streamable)
	return m
}

// SetAPI is the router the tools' requests go through.
func (m *MCP) SetAPI(h http.Handler) { m.api.Store(&h) }

// Register puts the endpoint on a signed-in group.
func (m *MCP) Register(rg *gin.RouterGroup) {
	rg.POST("/mcp", m.serve)
	// Stateless: there is no stream to open and no session to end, which a
	// client learns from a 405.
	rg.GET("/mcp", m.serve)
	rg.DELETE("/mcp", m.serve)
}

type callerCtx struct{}

const callerExtra = "teamup.caller"

// maxMCPBody is the most one MCP request may carry.
const maxMCPBody = 1 << 20

// caller is what a tool needs to make requests as the key's owner.
type caller struct {
	userID        string
	email         string
	orgID         string
	key           auth.APIKey
	authorization string
	// session is the key's sign-in, carried on the tool's own requests so they
	// do not look the key up again.
	session    *auth.KeySession
	remoteAddr string
	realIP     string
}

func (m *MCP) serve(c *gin.Context) {
	u := auth.GetUserFromContext(c)
	if u.APIKey == nil {
		// A session cookie is not enough: the endpoint is for agents, and an
		// agent's request carrying a browser's cookie is one to refuse.
		c.Header("WWW-Authenticate", `Bearer realm="TeamUp"`)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "The MCP endpoint takes an API key: send Authorization: Bearer tuk_... Make one in Settings, API keys."})
		return
	}
	// The transport asks servers to refuse other sites' pages, against DNS
	// rebinding. Agents send no Origin at all.
	if o := c.GetHeader("Origin"); o != "" && m.origin != "" && !strings.EqualFold(o, m.origin) {
		c.JSON(http.StatusForbidden, gin.H{"error": "requests from other sites are refused"})
		return
	}
	// One message per request. A JSON-RPC batch, which the SDK still takes
	// from a client that names no protocol version, would run every call in
	// it at once off a single request: refused before anything reads it.
	if c.Request.Method == http.MethodPost && c.Request.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxMCPBody+1))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "could not read the request"})
			return
		}
		if len(raw) > maxMCPBody {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "the request is larger than 1 MiB"})
			return
		}
		if trimmed := bytes.TrimLeft(raw, " \t\r\n"); len(trimmed) > 0 && trimmed[0] == '[' {
			c.JSON(http.StatusBadRequest, gin.H{"jsonrpc": "2.0", "id": nil, "error": gin.H{
				"code":    -32600,
				"message": "Batches are not accepted: send one message per request.",
			}})
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	}
	who := &caller{
		userID: u.UserID, email: u.Email, orgID: u.OrgID, key: *u.APIKey,
		authorization: c.GetHeader("Authorization"),
		session:       auth.KeySessionFrom(c.Request.Context()),
		remoteAddr:    c.Request.RemoteAddr,
		realIP:        c.GetHeader("X-Real-IP"),
	}
	r := c.Request.WithContext(context.WithValue(c.Request.Context(), callerCtx{}, who))
	m.handler.ServeHTTP(c.Writer, r)
}

func callerOf(req *mcp.CallToolRequest) (*caller, error) {
	if req.Extra == nil || req.Extra.TokenInfo == nil {
		return nil, fmt.Errorf("no API key on this request")
	}
	c, ok := req.Extra.TokenInfo.Extra[callerExtra].(*caller)
	if !ok {
		return nil, fmt.Errorf("no API key on this request")
	}
	return c, nil
}

// apiError is a refusal or a validation error from the REST API, which a tool
// reports as its result so the agent can read it and correct its call.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("TeamUp answered %d %s: %s", e.Status, http.StatusText(e.Status), e.Message)
}

// recorder is the little of http.ResponseWriter an in-process request needs.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }
func (r *recorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

// call makes one REST request as the caller and decodes its JSON answer into
// out, which may be nil. Anything but a 2xx is an *apiError with the API's own
// message.
func (m *MCP) call(ctx context.Context, c *caller, method, path string, query url.Values, body, out any) error {
	api := m.api.Load()
	if api == nil {
		return fmt.Errorf("TeamUp is still starting; try again")
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	target := "/api" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	if c.session != nil {
		ctx = auth.WithKeySession(ctx, c.session)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", c.authorization)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// The same client as the MCP request, so last used and the audit log name
	// the agent's address and not this server's.
	req.RemoteAddr = c.remoteAddr
	if c.realIP != "" {
		req.Header.Set("X-Real-IP", c.realIP)
	}
	rec := &recorder{header: http.Header{}}
	(*api).ServeHTTP(rec, req)
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	if rec.status < 200 || rec.status > 299 {
		var e struct {
			Error  string            `json:"error"`
			Fields map[string]string `json:"fields"`
		}
		_ = json.Unmarshal(rec.body.Bytes(), &e)
		msg := e.Error
		for field, problem := range e.Fields {
			msg += fmt.Sprintf(" %s: %s", field, problem)
		}
		if strings.TrimSpace(msg) == "" {
			msg = http.StatusText(rec.status)
		}
		return &apiError{Status: rec.status, Message: strings.TrimSpace(msg)}
	}
	if out == nil || rec.body.Len() == 0 {
		return nil
	}
	if err := json.Unmarshal(rec.body.Bytes(), out); err != nil {
		return fmt.Errorf("read TeamUp's answer: %w", err)
	}
	return nil
}

// textResult is a tool's answer: JSON an agent reads easily.
func textResult(v any) (*mcp.CallToolResult, any, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}}}, nil, nil
}

func originOf(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// dateOnly shows a time as the calendar day an agent would write.
func dateOnly(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.DateOnly)
}
