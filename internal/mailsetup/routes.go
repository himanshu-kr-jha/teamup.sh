package mailsetup

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/mailhost"
)

// RegisterRoutes mounts the mail setup routes under /mail/admin on rg (/api,
// behind the session middleware). Every one answers 404 on a server without
// the engine, and 403 without mail.manage.
func RegisterRoutes(rg *gin.RouterGroup, s *Service) {
	h := &handler{s: s}
	// The virus scanner covers chat and Drive too, so its card is there on
	// a server without the mail engine.
	rg.GET("/mail/virus-scanning", h.virusScanning)
	g := rg.Group("/mail/admin")
	g.Use(h.guard)
	g.GET("/settings", h.settings)
	g.PUT("/settings", h.updateSettings)
	g.POST("/port25-test", h.port25)
	g.PUT("/relay", h.relay)
	g.POST("/relay/test", h.relayTest)
	g.GET("/domains", h.domains)
	g.POST("/domains", h.addDomain)
	g.POST("/domains/:id/verify", h.verify)
	g.POST("/domains/:id/check", h.check)
	g.PUT("/domains/:id/primary", h.makePrimary)
	g.DELETE("/domains/:id", h.removeDomain)
	g.PUT("/domains/:id/bimi", h.setBIMI)
	g.DELETE("/domains/:id/bimi", h.removeBIMI)
	g.PUT("/noreply", h.noreply)
}

// RegisterEvents mounts the engine's signed events at /internal/mail/events
// on the router itself, outside /api: nginx refuses /internal/ from outside,
// and the signature is the credential.
func RegisterEvents(r *gin.Engine, s *Service, secret string) {
	if !s.Installed() || secret == "" {
		return
	}
	r.POST("/internal/mail/events", gin.WrapH(mailhost.EventHandler(secret, s.HandleEvents)))
}

// AbortMailOff answers a mail route on a server that does not run Mail: 404,
// the sentence above, the code, and installed false for the screens that key
// off it. The routes of the mail packages share it so they all say it alike.
func AbortMailOff(c *gin.Context) {
	c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": SentenceNotInstalled, "code": CodeMailOff, "installed": false})
}

type handler struct{ s *Service }

func (h *handler) guard(c *gin.Context) {
	if !h.s.Installed() {
		AbortMailOff(c)
		return
	}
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
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Sign in to change mail settings."})
		return uuid.Nil, uuid.Nil, false
	}
	return org, user, true
}

func idParam(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "That mail domain was not found."})
		return uuid.Nil, false
	}
	return id, true
}

func (h *handler) settings(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.GetSettings(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not load the mail settings.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) updateSettings(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var body Limits
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.UpdateLimits(c.Request.Context(), org, user, body)
	if err != nil {
		httpx.Error(c, err, "Could not save the mail limits.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) port25(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.Port25Test(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not test sending.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) relay(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var body RelayInput
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.SetRelay(c.Request.Context(), org, user, body)
	if err != nil {
		httpx.Error(c, err, "Could not save the relay.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) relayTest(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	email := auth.GetUserFromContext(c).Email
	if email == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Your account has no email address to send the test to."})
		return
	}
	msg, err := h.s.RelayTest(c.Request.Context(), org, email)
	if err != nil {
		httpx.Error(c, err, "The test message could not be sent. Check the relay's settings.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"sent": true, "to": email, "message": msg})
}

func (h *handler) domains(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.Domains(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not load the mail domains.")
		return
	}
	if out == nil {
		out = []*Domain{}
	}
	c.JSON(http.StatusOK, gin.H{"domains": out})
}

func (h *handler) addDomain(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.AddDomain(c.Request.Context(), org, user, body.Name)
	if err != nil {
		httpx.Error(c, err, "Could not add the domain.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) verify(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	out, err := h.s.Verify(c.Request.Context(), org, user, id)
	if err != nil {
		httpx.Error(c, err, "Could not look up the domain's TXT record.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) check(c *gin.Context) {
	org, _, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	out, err := h.s.CheckDomain(c.Request.Context(), org, id)
	if err != nil {
		httpx.Error(c, err, "Could not check the domain's records.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) makePrimary(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	out, err := h.s.MakePrimary(c.Request.Context(), org, user, id)
	if err != nil {
		httpx.Error(c, err, "Could not make it the primary domain.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) removeDomain(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.s.RemoveDomain(c.Request.Context(), org, user, id); err != nil {
		httpx.Error(c, err, "Could not remove the domain.")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handler) noreply(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var body struct {
		On bool `json:"on"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.SetNoreply(c.Request.Context(), org, user, body.On)
	if err != nil {
		httpx.Error(c, err, "Could not change where TeamUp's own messages come from.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) setBIMI(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	var body BIMIInput
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.SetBIMI(c.Request.Context(), org, user, id, body)
	if err != nil {
		httpx.Error(c, err, "Could not save the logo.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) removeBIMI(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.s.RemoveBIMI(c.Request.Context(), org, user, id); err != nil {
		httpx.Error(c, err, "Could not remove the logo.")
		return
	}
	c.Status(http.StatusNoContent)
}
