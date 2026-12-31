package webmail

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
)

// The routes of mail and the rest of TeamUp (stage 6);
// internal/webmail/API-stage6.md has their shapes.

func registerTogether(g *gin.RouterGroup, h *handler) {
	g.POST("/boxes/:box/messages/:id/task", httpx.LongWrite(httpx.ScanDeadline), h.makeTask)
	g.POST("/boxes/:box/messages/:id/share", httpx.LongWrite(httpx.ScanDeadline), h.share)
	g.POST("/boxes/:box/messages/:id/attachments/save", httpx.LongWrite(httpx.ScanDeadline), h.saveToDrive)
}

func (h *handler) makeTask(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body TaskBody
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.MakeTask(c.Request.Context(), org, user, box, c.Param("id"), body,
		auth.GetUserFromContext(c).Can(auth.PermTasksAll))
	if err != nil {
		fail(c, err, "Could not make the task.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) share(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body ShareBody
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.Share(c.Request.Context(), org, user, box, c.Param("id"), body,
		auth.GetUserFromContext(c).Can(auth.PermChannelsAll))
	if err != nil {
		fail(c, err, "Could not share the mail.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) saveToDrive(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body SaveBody
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.SaveToDrive(c.Request.Context(), org, user, box, c.Param("id"), body)
	if err != nil {
		fail(c, err, "Could not save to Drive.")
		return
	}
	c.JSON(http.StatusCreated, out)
}
