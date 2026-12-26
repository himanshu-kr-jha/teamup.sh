package webmail

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Invitations by mail (stage 7): the caller's own invitations, by the id
// the message's card and the calendar item carry.

func inviteTarget(c *gin.Context) (org, user, id uuid.UUID, ok bool) {
	org, user, ok = who(c)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": SentenceInviteNotFound})
		return org, user, id, false
	}
	return org, user, id, true
}

func (h *handler) getInvite(c *gin.Context) {
	org, user, id, ok := inviteTarget(c)
	if !ok {
		return
	}
	out, err := h.s.Invite(c.Request.Context(), org, user, id)
	if err != nil {
		fail(c, err, "Could not read the invitation.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) answerInvite(c *gin.Context) {
	org, user, id, ok := inviteTarget(c)
	if !ok {
		return
	}
	var req struct {
		Response string `json:"response"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": SentenceBadResponse})
		return
	}
	out, err := h.s.Answer(c.Request.Context(), org, user, id, req.Response)
	if err != nil {
		fail(c, err, "Could not answer the invitation.")
		return
	}
	c.JSON(http.StatusOK, out)
}
