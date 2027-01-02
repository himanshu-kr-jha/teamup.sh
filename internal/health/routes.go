package health

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// RegisterRoutes serves the Health page to whoever may change the
// organization's settings, the same people the weekly email goes to.
func RegisterRoutes(rg *gin.RouterGroup, s *Service) {
	g := rg.Group("/org/health", requireSettings)
	g.GET("", s.getReport)
	g.GET("/settings", s.getSettings)
	g.PUT("/settings", s.putSettings)
	g.POST("/send", s.postSend)
}

func requireSettings(c *gin.Context) {
	if !auth.GetUserFromContext(c).Can(auth.PermOrgSettings) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "administrator access required"})
		return
	}
	c.Next()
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

func (s *Service) getReport(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	r, err := s.Build(c.Request.Context(), orgID, userID)
	if err != nil {
		httpx.Error(c, err, "The health check could not be read.")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, r)
}

func (s *Service) getSettings(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok {
		return
	}
	st, err := s.Settings(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "The weekly email's settings could not be read.")
		return
	}
	c.JSON(http.StatusOK, st)
}

func (s *Service) putSettings(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	var in SettingsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.Error(c, apperrors.New(apperrors.CodeValidation, "That request could not be read."), "")
		return
	}
	st, err := s.SetSettings(c.Request.Context(), orgID, userID, in)
	if err != nil {
		httpx.Error(c, err, "The weekly email's settings could not be saved.")
		return
	}
	c.JSON(http.StatusOK, st)
}

func (s *Service) postSend(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	if err := s.SendNow(c.Request.Context(), orgID, userID); err != nil {
		httpx.Error(c, err, "The health check could not be emailed.")
		return
	}
	c.Status(http.StatusNoContent)
}
