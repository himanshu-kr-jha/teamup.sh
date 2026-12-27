package mailbox

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/mailsetup"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// RegisterRoutes mounts the mailbox routes on rg (/api, behind the session
// middleware): the administrator's under /mail/admin, needing mail.manage,
// and each person's own under /mail/me. Every one answers 404 on a server
// without the engine.
func RegisterRoutes(rg *gin.RouterGroup, s *Service) {
	h := &handler{s: s}
	admin := rg.Group("/mail/admin")
	admin.Use(h.installed, h.manager)
	admin.POST("/mailboxes/preview", h.preview)
	admin.POST("/mailboxes/turn-on", h.turnOn)
	admin.POST("/mailboxes/turn-off", h.turnOff)
	admin.GET("/mailboxes", h.mailboxes)
	admin.GET("/addresses", h.addresses)
	admin.PUT("/people/:id/address", h.changeAddress)
	admin.POST("/addresses/:id/release", h.release)
	registerListRoutes(admin, h)
	h.sharedRoutes(admin)

	h.accessRoutes(rg)

	// The work address the Add member dialog proposes (stage 9): for whoever
	// adds members, and {on: false} without the engine or with mailboxes off,
	// so the dialog asks for nothing more there.
	rg.POST("/mail/new-member-address", h.newMemberAddress)

	me := rg.Group("/mail/me")
	me.Use(h.installed)
	me.GET("", h.me)
	me.POST("/app-passwords", h.makePassword)
	me.DELETE("/app-passwords/:id", h.revokePassword)
}

type handler struct{ s *Service }

func (h *handler) installed(c *gin.Context) {
	if !h.s.Installed() {
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": mailsetup.SentenceNotInstalled, "installed": false})
		return
	}
	c.Next()
}

func (h *handler) manager(c *gin.Context) {
	if !auth.GetUserFromContext(c).Can(auth.PermMail) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "Only people who manage mail can change mail settings."})
		return
	}
	c.Next()
}

func who(c *gin.Context) (org, user uuid.UUID, ok bool) {
	u := auth.GetUserFromContext(c)
	org, err1 := uuid.Parse(u.OrgID)
	user, err2 := uuid.Parse(u.UserID)
	if err1 != nil || err2 != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Sign in first."})
		return uuid.Nil, uuid.Nil, false
	}
	return org, user, true
}

func idParam(c *gin.Context, notFound string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": notFound})
		return uuid.Nil, false
	}
	return id, true
}

func (h *handler) newMemberAddress(c *gin.Context) {
	if !auth.GetUserFromContext(c).Can(auth.PermMembers) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only people who add members can see the address a new member gets."})
		return
	}
	org, _, ok := who(c)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name" binding:"max=255"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.NewMemberAddress(c.Request.Context(), org, body.Name)
	if err != nil {
		httpx.Error(c, err, "Could not work out the new member's address.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) preview(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.Preview(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not work out everybody's address.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) turnOn(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var body struct {
		Overrides []Override `json:"overrides"`
	}
	if c.Request.ContentLength != 0 && !httpx.Bind(c, &body) {
		return
	}
	n, err := h.s.TurnOn(c.Request.Context(), org, user, body.Overrides)
	if err != nil {
		httpx.Error(c, err, "Could not turn mailboxes on.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"mailboxes": n})
}

func (h *handler) turnOff(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	if err := h.s.TurnOff(c.Request.Context(), org, user); err != nil {
		httpx.Error(c, err, SentenceEngineDown)
		return
	}
	c.JSON(http.StatusOK, gin.H{"mailboxesOn": false})
}

func (h *handler) mailboxes(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.Mailboxes(c.Request.Context(), org, c.Query("q"))
	if err != nil {
		httpx.Error(c, err, "Could not load the mailboxes.")
		return
	}
	// Who could not be told where they sign in now (stage 9).
	notTold, err := h.s.NotToldPeople(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not load the mailboxes.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"mailboxes": out, "notTold": notTold})
}

func (h *handler) addresses(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.Addresses(c.Request.Context(), org, c.Query("q"))
	if err != nil {
		httpx.Error(c, err, "Could not load the addresses.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"addresses": out})
}

func (h *handler) changeAddress(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	userID, ok := idParam(c, SentenceNotPerson)
	if !ok {
		return
	}
	var body struct {
		LocalPart string    `json:"localPart"`
		DomainID  uuid.UUID `json:"domainId"`
		Confirm   bool      `json:"confirm"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.ChangeAddress(c.Request.Context(), org, actor, userID, body.LocalPart, body.DomainID, body.Confirm)
	if err != nil {
		// A reserved address says so, so the screen offers the box to tick.
		if reserved, _ := apperrors.GetDetails(err)["reserved"].(bool); reserved {
			c.JSON(http.StatusConflict, gin.H{"error": apperrors.PublicMessage(err, ""), "fields": apperrors.GetFields(err), "reserved": true})
			return
		}
		httpx.Error(c, err, "Could not change the address.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) release(c *gin.Context) {
	org, actor, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "That address was not found.")
	if !ok {
		return
	}
	var body struct {
		Confirm bool `json:"confirm"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	if err := h.s.Release(c.Request.Context(), org, actor, id, body.Confirm); err != nil {
		httpx.Error(c, err, "Could not give the address up.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"released": true})
}

func (h *handler) me(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.Me(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not load your mail.")
		return
	}
	if !out.On {
		c.JSON(http.StatusOK, gin.H{"on": false})
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) makePassword(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var body struct {
		Label string `json:"label"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.MakeAppPassword(c.Request.Context(), org, user, body.Label)
	if err != nil {
		httpx.Error(c, err, SentenceEngineDown)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) revokePassword(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c, "That app password was not found.")
	if !ok {
		return
	}
	if err := h.s.RevokeAppPassword(c.Request.Context(), org, user, id); err != nil {
		httpx.Error(c, err, "Could not revoke the app password.")
		return
	}
	c.Status(http.StatusNoContent)
}
