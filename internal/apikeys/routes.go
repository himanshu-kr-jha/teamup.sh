package apikeys

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// RegisterRoutes is managing keys, in a signed-in session. None of these is
// on a key's reach, so a key can never make, list or revoke keys.
func RegisterRoutes(rg *gin.RouterGroup, s *Service) {
	h := &handler{s: s}
	rg.GET("/api-keys", h.mine)
	rg.POST("/api-keys", h.create)
	rg.GET("/api-keys/all", h.manager(h.all))
	rg.GET("/api-keys/settings", h.settings)
	rg.PUT("/api-keys/settings", h.manager(h.setSettings))
	rg.DELETE("/api-keys/:id", h.revoke)
}

type handler struct{ s *Service }

func sessionOf(c *gin.Context) (orgID, userID uuid.UUID, ok bool) {
	u := auth.GetUserFromContext(c)
	orgID, err1 := uuid.Parse(u.OrgID)
	userID, err2 := uuid.Parse(u.UserID)
	if err1 != nil || err2 != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return uuid.Nil, uuid.Nil, false
	}
	return orgID, userID, true
}

func (h *handler) manager(next gin.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !auth.GetUserFromContext(c).Can(auth.PermAPIKeys) {
			httpx.Error(c, apperrors.New(apperrors.CodeForbidden, "only an administrator can manage everybody's API keys"), "")
			return
		}
		next(c)
	}
}

func (h *handler) mine(c *gin.Context) {
	orgID, userID, ok := sessionOf(c)
	if !ok {
		return
	}
	keys, err := h.s.Mine(c.Request.Context(), orgID, userID)
	if err != nil {
		httpx.Error(c, err, "failed to list your API keys")
		return
	}
	st, err := h.s.SettingsOf(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "failed to list your API keys")
		return
	}
	c.JSON(http.StatusOK, gin.H{"keys": keys, "settings": st, "max": MaxPerPerson})
}

func (h *handler) create(c *gin.Context) {
	orgID, userID, ok := sessionOf(c)
	if !ok {
		return
	}
	var req struct {
		Name          string `json:"name"`
		Scope         string `json:"scope"`
		ExpiresInDays *int   `json:"expiresInDays"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	days := DefaultLifetime
	if req.ExpiresInDays != nil {
		days = *req.ExpiresInDays
	}
	key, secret, err := h.s.Create(c.Request.Context(), orgID, userID, NewKeyRequest{Name: req.Name, Scope: req.Scope, ExpiresInDays: days})
	if err != nil {
		httpx.Error(c, err, "failed to make the API key")
		return
	}
	// The secret is in the body of this one answer and nowhere else; it is not
	// cached on the way back.
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, gin.H{"key": key, "secret": secret})
}

func (h *handler) all(c *gin.Context) {
	orgID, _, ok := sessionOf(c)
	if !ok {
		return
	}
	keys, err := h.s.All(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "failed to list API keys")
		return
	}
	c.JSON(http.StatusOK, gin.H{"keys": keys})
}

func (h *handler) settings(c *gin.Context) {
	orgID, _, ok := sessionOf(c)
	if !ok {
		return
	}
	st, err := h.s.SettingsOf(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "failed to read the API key settings")
		return
	}
	c.JSON(http.StatusOK, st)
}

func (h *handler) setSettings(c *gin.Context) {
	orgID, userID, ok := sessionOf(c)
	if !ok {
		return
	}
	var req struct {
		Enabled    *bool `json:"enabled" binding:"required"`
		AllowNever *bool `json:"allowNever" binding:"required"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	st, dated, err := h.s.SetSettings(c.Request.Context(), orgID, userID, Settings{Enabled: *req.Enabled, AllowNever: *req.AllowNever})
	if err != nil {
		httpx.Error(c, err, "failed to save the API key settings")
		return
	}
	c.JSON(http.StatusOK, gin.H{"enabled": st.Enabled, "allowNever": st.AllowNever, "keysGivenExpiry": dated})
}

func (h *handler) revoke(c *gin.Context) {
	orgID, userID, ok := sessionOf(c)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	if err := h.s.Revoke(c.Request.Context(), orgID, userID, id,
		auth.GetUserFromContext(c).Can(auth.PermAPIKeys)); err != nil {
		httpx.Error(c, err, "failed to revoke the API key")
		return
	}
	c.Status(http.StatusNoContent)
}
