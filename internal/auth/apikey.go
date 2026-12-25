package auth

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/observability"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Personal API keys (.scratch/api-keys/design.md). A request with a key is
// signed in as the key's owner, exactly as a session is, and so reaches the
// same handlers and the same permission checks; what a key adds is a short
// list of routes it may reach at all, and a mark on what it changed. The keys
// themselves are internal/apikeys'; this package only knows how to ask.

// APIKeyPrefix starts every key, so a key is told from a session token without
// parsing it, and a leaked one is recognised by secret scanners.
const APIKeyPrefix = "tuk_"

// PermAPIKeys sees and revokes everybody's keys and sets the organization's
// switches.
const PermAPIKeys = "api_keys.manage"

// APIKey is the key a request was made with.
type APIKey struct {
	ID       uuid.UUID
	Name     string
	ReadOnly bool
	// ExpiresAt is nil for a key that never expires.
	ExpiresAt *time.Time
	// OwnerName is the name of the person the key belongs to, for an agent to
	// say whom it acts as.
	OwnerName string
}

// KeyIdentity is who a key signs in as.
type KeyIdentity struct {
	UserID             uuid.UUID
	OrgID              uuid.UUID
	Email              string
	Roles              []string
	MustChangePassword bool
	Key                APIKey
}

// KeyAuthenticator is what internal/apikeys gives the middleware.
type KeyAuthenticator interface {
	// AuthenticateKey answers who a key is, or an error whose code says why it
	// is refused (UNAUTHORIZED or FORBIDDEN) in a message fit for its holder.
	AuthenticateKey(ctx context.Context, token, clientIP string) (*KeyIdentity, error)
	// KeyMayReach refuses, with FORBIDDEN, a route a key may not use.
	KeyMayReach(method, route string, key APIKey) error
	// KeyRequestDone runs after the handler of every request made with a key.
	KeyRequestDone(c *gin.Context)
}

// SetKeyAuthenticator turns API keys on. Without one a key is refused like any
// other token that is not a session.
func (s *Service) SetKeyAuthenticator(k KeyAuthenticator) { s.keys = k }

type apiKeyCtx struct{}

// APIKeyFrom is the key the request behind ctx was made with, or nil for a
// session.
func APIKeyFrom(ctx context.Context) *APIKey {
	k, _ := ctx.Value(apiKeyCtx{}).(*APIKey)
	return k
}

// WithAPIKey marks ctx as a request made with key, for tests and for work done
// for a key outside its request.
func WithAPIKey(ctx context.Context, key *APIKey) context.Context {
	return context.WithValue(ctx, apiKeyCtx{}, key)
}

// bearerKey is the API key in the Authorization header, if it holds one. The
// header is read before the cookie: a client that names a key means the key.
func bearerKey(c *gin.Context) (string, bool) {
	token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	token = strings.TrimSpace(token)
	if !ok || !strings.HasPrefix(token, APIKeyPrefix) {
		return "", false
	}
	return token, true
}

// refuseKey answers a key that cannot be used. A 401 says how to authenticate,
// and deliberately offers no OAuth metadata: TeamUp has none for MCP clients.
func refuseKey(c *gin.Context, err error) {
	status := apperrors.HTTPStatus(err)
	if status == http.StatusUnauthorized {
		c.Header("WWW-Authenticate", `Bearer realm="TeamUp"`)
	}
	c.AbortWithStatusJSON(status, gin.H{"error": apperrors.PublicMessage(err, "This API key cannot be used.")})
}

// keyMiddleware signs a request in with its API key.
func (s *Service) keyMiddleware(c *gin.Context, token string) {
	if s.keys == nil {
		refuseKey(c, apperrors.New(apperrors.CodeUnauthorized, "This API key is not valid."))
		return
	}
	ctx := c.Request.Context()
	session := signedIn(ctx, token)
	var who *KeyIdentity
	if session != nil {
		who = &session.who
	} else {
		var err error
		who, err = s.keys.AuthenticateKey(ctx, token, c.ClientIP())
		if err != nil {
			// Debug only, as an expired key is routine. The error never carries the key.
			logger := observability.Logger(ctx)
			logger.Debug().Err(err).Str("path", c.FullPath()).Msg("API key refused")
			refuseKey(c, err)
			return
		}
	}
	if err := s.keys.KeyMayReach(c.Request.Method, c.FullPath(), who.Key); err != nil {
		refuseKey(c, err)
		return
	}

	key := who.Key
	c.Set("user_id", who.UserID.String())
	c.Set("org_id", who.OrgID.String())
	c.Set("user_roles", who.Roles)
	c.Set("user_email", who.Email)
	c.Set("must_change_password", who.MustChangePassword)
	c.Set("api_key", &key)
	ctx = observability.WithUserID(WithAPIKey(ctx, &key), who.UserID.String())
	c.Request = c.Request.WithContext(observability.WithOrgID(ctx, who.OrgID.String()))

	if session == nil {
		perms, err := s.PermissionsOf(c.Request.Context(), who.UserID)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "could not read your permissions"})
			return
		}
		session = &KeySession{token: token, who: *who, perms: perms}
	}
	c.Set("user_permissions", session.perms)
	c.Request = c.Request.WithContext(WithKeySession(c.Request.Context(), session))

	if who.MustChangePassword {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"error":              "set your own password before continuing",
			"mustChangePassword": true,
		})
		return
	}
	for _, h := range s.afterSignIn {
		if h(c); c.IsAborted() {
			return
		}
	}
	c.Next()
	s.keys.KeyRequestDone(c)
}

// apiKeyFromGin is the key a request was made with, or nil.
func apiKeyFromGin(c *gin.Context) *APIKey {
	v, ok := c.Get("api_key")
	if !ok {
		return nil
	}
	k, _ := v.(*APIKey)
	return k
}

// KeySession is a request already signed in with an API key: the key's token,
// who it signs in as and what they may do. The MCP endpoint carries it on the
// requests its tools make in process, so a tool call costs one lookup of the
// key, not one per request it makes. Only code in this process can put it on
// a context; nothing a client sends can.
type KeySession struct {
	token string
	who   KeyIdentity
	perms []string
}

type keySessionCtx struct{}

// WithKeySession marks ctx as already signed in with s.
func WithKeySession(ctx context.Context, s *KeySession) context.Context {
	return context.WithValue(ctx, keySessionCtx{}, s)
}

// KeySessionFrom is the key session behind ctx, or nil.
func KeySessionFrom(ctx context.Context) *KeySession {
	s, _ := ctx.Value(keySessionCtx{}).(*KeySession)
	return s
}

// signedIn is the session on ctx when it is for token, the key the request
// names; a session for another key is never borrowed.
func signedIn(ctx context.Context, token string) *KeySession {
	s := KeySessionFrom(ctx)
	if s == nil || subtle.ConstantTimeCompare([]byte(s.token), []byte(token)) != 1 {
		return nil
	}
	return s
}
