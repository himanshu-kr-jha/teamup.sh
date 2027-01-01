package mailbox

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// registerListRoutes mounts the alias and team address routes on the
// administrator's group (/mail/admin, which already needs mail.manage and a
// mail engine):
//
//	GET    /aliases              {aliases: [{id, address, domainId, people, createdAt}]}
//	POST   /aliases              {localPart, domainId, userIds}   201 the alias
//	PUT    /aliases/:id          {userIds}                        200 the alias
//	DELETE /aliases/:id                                           200 {deleted: true}
//	GET    /team-addresses       {teamAddresses: [{id, address, domainId, teamId, teamName, teamActive, people, createdAt}]}
//	POST   /team-addresses       {localPart, domainId, teamId}    201 the team address
//	DELETE /team-addresses/:id                                    200 {deleted: true}
func registerListRoutes(admin *gin.RouterGroup, h *handler) {
	admin.GET("/aliases", h.aliases)
	admin.POST("/aliases", h.makeAlias)
	admin.PUT("/aliases/:id", h.changeAlias)
	admin.DELETE("/aliases/:id", h.deleteAlias)
	admin.GET("/team-addresses", h.teamAddresses)
	admin.POST("/team-addresses", h.makeTeamAddress)
	admin.DELETE("/team-addresses/:id", h.deleteTeamAddress)
}

// listError answers an error of the alias and team address routes: an address
// that is taken or reserved says which, so the screen can say it under the
// field.
func listError(c *gin.Context, err error, fallback string) {
	if apperrors.GetDetails(err)["reserved"] != nil {
		reserved, _ := apperrors.GetDetails(err)["reserved"].(bool)
		c.JSON(http.StatusConflict, gin.H{"error": apperrors.PublicMessage(err, ""), "fields": apperrors.GetFields(err), "reserved": reserved})
		return
	}
	httpx.Error(c, err, fallback)
}

func (h *handler) aliases(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.Aliases(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not load the aliases.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"aliases": out})
}

func (h *handler) makeAlias(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	var body struct {
		LocalPart string      `json:"localPart"`
		DomainID  uuid.UUID   `json:"domainId"`
		UserIDs   []uuid.UUID `json:"userIds"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.MakeAlias(c.Request.Context(), org, actor, body.LocalPart, body.DomainID, body.UserIDs)
	if err != nil {
		listError(c, err, "Could not make the alias.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) changeAlias(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c, SentenceNoAlias)
	if !ok {
		return
	}
	var body struct {
		UserIDs []uuid.UUID `json:"userIds"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.ChangeAlias(c.Request.Context(), org, actor, id, body.UserIDs)
	if err != nil {
		listError(c, err, "Could not change the alias.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) deleteAlias(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c, SentenceNoAlias)
	if !ok {
		return
	}
	if err := h.s.DeleteAlias(c.Request.Context(), org, actor, id); err != nil {
		httpx.Error(c, err, "Could not delete the alias.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}

func (h *handler) teamAddresses(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.TeamAddresses(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not load the team addresses.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"teamAddresses": out})
}

func (h *handler) makeTeamAddress(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	var body struct {
		LocalPart string    `json:"localPart"`
		DomainID  uuid.UUID `json:"domainId"`
		TeamID    uuid.UUID `json:"teamId"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.MakeTeamAddress(c.Request.Context(), org, actor, body.LocalPart, body.DomainID, body.TeamID)
	if err != nil {
		listError(c, err, "Could not make the team address.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) deleteTeamAddress(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c, SentenceNoTeamAddr)
	if !ok {
		return
	}
	if err := h.s.DeleteTeamAddress(c.Request.Context(), org, actor, id); err != nil {
		httpx.Error(c, err, "Could not delete the team address.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": true})
}
