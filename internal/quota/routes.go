package quota

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

type handler struct {
	s *Service
}

// RegisterRoutes mounts /storage/* on the signed-in group. A member reads
// their own storage; everything else needs storage.manage.
func RegisterRoutes(rg *gin.RouterGroup, s *Service) {
	h := &handler{s: s}
	rg.GET("/storage/me", h.me)
	admin := rg.Group("/storage", require(auth.PermStorage))
	admin.GET("/settings", h.settings)
	admin.PUT("/settings", h.setSettings)
	admin.GET("/people", h.people)
	admin.PUT("/people/:id", h.setPerson)
	admin.GET("/teams", h.teams)
	admin.GET("/changes", h.changes)
}

func require(perm string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !auth.GetUserFromContext(c).Can(perm) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "your role does not allow this"})
			return
		}
		c.Next()
	}
}

func caller(c *gin.Context) (orgID, userID uuid.UUID, ok bool) {
	u := auth.GetUserFromContext(c)
	orgID, orgErr := uuid.Parse(u.OrgID)
	userID, userErr := uuid.Parse(u.UserID)
	if orgErr != nil || userErr != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return uuid.Nil, uuid.Nil, false
	}
	return orgID, userID, true
}

func (h *handler) me(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	m, err := h.s.Me(c.Request.Context(), orgID, userID)
	if err != nil {
		httpx.Error(c, err, "Your storage could not be read.")
		return
	}
	c.JSON(http.StatusOK, m)
}

func (h *handler) settings(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok {
		return
	}
	s, err := h.s.Settings(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "The storage settings could not be read.")
		return
	}
	c.JSON(http.StatusOK, s)
}

// readBody reads a JSON object keeping which keys were present, so a key
// sent as null can be told from a key left out.
func readBody(c *gin.Context) (map[string]json.RawMessage, bool) {
	raw, err := c.GetRawData()
	var body map[string]json.RawMessage
	if err == nil {
		err = json.Unmarshal(raw, &body)
	}
	if err != nil || body == nil {
		httpx.Error(c, apperrors.New(apperrors.CodeValidation, "That request could not be read."), "")
		return nil, false
	}
	return body, true
}

func isNull(v json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(v), []byte("null"))
}

// number reads key as a whole number: present tells whether it was sent at
// all, and n is nil when it was sent as null.
func number(body map[string]json.RawMessage, key string) (n *int64, present bool, err error) {
	v, present := body[key]
	if !present || isNull(v) {
		return nil, present, nil
	}
	var x int64
	if err := json.Unmarshal(v, &x); err != nil {
		return nil, true, apperrors.Field(apperrors.CodeValidation, key, "Enter a size from 0 to 102,400 GB.")
	}
	return &x, true, nil
}

func (h *handler) setSettings(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	body, ok := readBody(c)
	if !ok {
		return
	}
	defaultQuota, present, err := number(body, "defaultQuotaBytes")
	if err == nil && (!present || defaultQuota == nil) {
		err = apperrors.Field(apperrors.CodeValidation, "defaultQuotaBytes", "This is required.")
	}
	if err != nil {
		httpx.Error(c, err, "")
		return
	}
	orgQuota, present, err := number(body, "orgQuotaBytes")
	if err == nil && !present {
		err = apperrors.Field(apperrors.CodeValidation, "orgQuotaBytes", "This is required.")
	}
	if err != nil {
		httpx.Error(c, err, "")
		return
	}
	ctx := c.Request.Context()
	if err := h.s.SetSettings(ctx, orgID, userID, *defaultQuota, orgQuota); err != nil {
		httpx.Error(c, err, "The storage settings could not be saved.")
		return
	}
	s, err := h.s.Settings(ctx, orgID)
	if err != nil {
		httpx.Error(c, err, "The storage settings could not be read.")
		return
	}
	c.JSON(http.StatusOK, s)
}

func (h *handler) people(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok {
		return
	}
	p, err := h.s.People(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "Storage by person could not be read.")
		return
	}
	c.JSON(http.StatusOK, p)
}

func (h *handler) setPerson(c *gin.Context) {
	orgID, actorID, ok := caller(c)
	if !ok {
		return
	}
	person, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	body, ok := readBody(c)
	if !ok {
		return
	}
	var mode string
	if v, present := body["mode"]; !present || json.Unmarshal(v, &mode) != nil {
		httpx.Error(c, apperrors.Field(apperrors.CodeValidation, "mode", "Choose one of: default, custom, unlimited."), "")
		return
	}
	quotaBytes, _, err := number(body, "quotaBytes")
	if err != nil {
		httpx.Error(c, err, "")
		return
	}
	ctx := c.Request.Context()
	if err := h.s.SetPersonQuota(ctx, orgID, actorID, person, mode, quotaBytes); err != nil {
		httpx.Error(c, err, "The quota could not be saved.")
		return
	}
	p, err := h.s.Person(ctx, orgID, person)
	if err != nil {
		httpx.Error(c, err, "The quota could not be read.")
		return
	}
	c.JSON(http.StatusOK, p)
}

func (h *handler) teams(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok {
		return
	}
	t, err := h.s.Teams(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "Storage by team could not be read.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"teams": t})
}

func (h *handler) changes(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok {
		return
	}
	ch, err := h.s.Changes(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "Storage changes could not be read.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"changes": ch})
}
