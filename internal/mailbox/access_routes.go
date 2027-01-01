package mailbox

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
)

// The audited access routes (stage 8), under /api/mail/access, each needing
// mail.access (the owner holds it through "*"); internal/webmail/API-stage8.md
// has their shapes. Reading the mailbox itself is the mail screens' routes.

// SentenceNeedsAccess refuses somebody without mail.access, mail.manage
// holders included.
const SentenceNeedsAccess = "Only people allowed to read somebody else's mail can do this."

func (h *handler) accessRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/mail/access")
	g.Use(h.installed, h.accessHolder)
	g.GET("", h.accessLog)
	g.GET("/log", h.accessList)
	g.GET("/people", h.accessPeople)
	g.POST("", h.openAccess)
	g.POST("/:id/end", h.endAccess)
}

func (h *handler) accessHolder(c *gin.Context) {
	if !auth.GetUserFromContext(c).Can(auth.PermMailAccess) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": SentenceNeedsAccess})
		return
	}
	c.Next()
}

func (h *handler) accessLog(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.AccessLog(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not read the access log.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"sessions": out})
}

func (h *handler) accessList(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.AccessList(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not read the access log.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"entries": out})
}

func (h *handler) accessPeople(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.AccessPeople(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not list the mailboxes.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"people": out})
}

func (h *handler) openAccess(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var body struct {
		UserID uuid.UUID `json:"userId"`
		Reason string    `json:"reason"`
		Hours  int       `json:"hours"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.OpenAccess(c.Request.Context(), org, user, body.UserID, body.Reason, body.Hours)
	if err != nil {
		httpx.Error(c, err, "Could not open the mailbox.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) endAccess(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c, SentenceAccessNotFound)
	if !ok {
		return
	}
	if err := h.s.EndAccess(c.Request.Context(), org, user, id); err != nil {
		httpx.Error(c, err, "Could not end the access.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ended": true})
}
