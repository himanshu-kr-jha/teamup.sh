package mailbox

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// sharedRoutes mounts the shared inbox routes on the administrator's group
// (/mail/admin, already needing mail.manage).
func (h *handler) sharedRoutes(admin *gin.RouterGroup) {
	admin.GET("/shared", h.listShared)
	admin.POST("/shared", h.makeShared)
	admin.PATCH("/shared/:id", h.changeShared)
	admin.DELETE("/shared/:id", h.removeShared)
	admin.PUT("/shared/:id/grants", h.setGrants)
}

func (h *handler) listShared(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.SharedInboxes(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not load the shared inboxes.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"shared": out})
}

func (h *handler) makeShared(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	var body SharedInput
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.MakeShared(c.Request.Context(), org, actor, body)
	if err != nil {
		// A reserved address says so, as a person's address change does.
		if reserved, _ := apperrors.GetDetails(err)["reserved"].(bool); reserved {
			c.JSON(http.StatusConflict, gin.H{"error": apperrors.PublicMessage(err, ""), "fields": apperrors.GetFields(err), "reserved": true})
			return
		}
		httpx.Error(c, err, "Could not make the shared inbox.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) changeShared(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c, SentenceSharedNotFound)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.ChangeShared(c.Request.Context(), org, actor, id, body.Name)
	if err != nil {
		httpx.Error(c, err, "Could not change the shared inbox.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) removeShared(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c, SentenceSharedNotFound)
	if !ok {
		return
	}
	if err := h.s.RemoveShared(c.Request.Context(), org, actor, id); err != nil {
		httpx.Error(c, err, "Could not remove the shared inbox.")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handler) setGrants(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c, SentenceSharedNotFound)
	if !ok {
		return
	}
	var body []Grant
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.SetGrants(c.Request.Context(), org, actor, id, body)
	if err != nil {
		httpx.Error(c, err, "Could not change who can use the shared inbox.")
		return
	}
	c.JSON(http.StatusOK, out)
}
