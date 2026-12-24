package webmail

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/mailbox"
)

// OutOfOffice is a person's automatic reply, GET and PUT
// /api/mail/me/out-of-office. The mailboxes keep it (approved leave makes it
// too) and the engine sends it.
type OutOfOffice = mailbox.OutOfOffice

func (h *handler) getOutOfOffice(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.boxes.OutOfOffice(c.Request.Context(), org, user)
	if err != nil {
		fail(c, err, "Could not read your automatic reply.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) putOutOfOffice(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var body OutOfOffice
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.boxes.SetOutOfOffice(c.Request.Context(), org, user, body)
	if err != nil {
		fail(c, err, "Could not save your automatic reply.")
		return
	}
	c.JSON(http.StatusOK, out)
}
