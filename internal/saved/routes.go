package saved

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
)

type handler struct{ svc *Service }

// RegisterRoutes adds the saved-for-later and pinned routes. Every one acts
// only on the caller's own entries in their own organization.
func RegisterRoutes(rg *gin.RouterGroup, svc *Service) {
	h := &handler{svc: svc}
	rg.GET("/saved", h.list)
	rg.POST("/saved", h.save)
	rg.PATCH("/saved/:id", h.remind)
	rg.DELETE("/saved/:id", h.unsave)
	rg.GET("/pins", h.pins)
	rg.POST("/pins", h.pin)
	rg.PUT("/pins/order", h.reorder)
	rg.DELETE("/pins/:id", h.unpin)
}

func who(c *gin.Context) (orgID, userID uuid.UUID, ok bool) {
	u := auth.GetUserFromContext(c)
	o, err1 := uuid.Parse(u.OrgID)
	p, err2 := uuid.Parse(u.UserID)
	if err1 != nil || err2 != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return uuid.Nil, uuid.Nil, false
	}
	return o, p, true
}

func idParam(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "that is not there"})
		return uuid.Nil, false
	}
	return id, true
}

func (h *handler) list(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	items, err := h.svc.List(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "could not list what you saved")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (h *handler) save(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var in SaveInput
	if !httpx.Bind(c, &in) {
		return
	}
	it, created, err := h.svc.Save(c.Request.Context(), org, user, in)
	if err != nil {
		httpx.Error(c, err, "could not save that for later")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, it)
}

func (h *handler) remind(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	var in map[string]json.RawMessage
	if !httpx.Bind(c, &in) {
		return
	}
	raw, present := in["remindAt"]
	if !present {
		c.JSON(http.StatusBadRequest, gin.H{"error": "say when to remind you, or null for never"})
		return
	}
	var at *time.Time
	if err := json.Unmarshal(raw, &at); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "remindAt is not a time"})
		return
	}
	it, err := h.svc.SetReminder(c.Request.Context(), org, user, id, at)
	if err != nil {
		httpx.Error(c, err, "could not set the reminder")
		return
	}
	c.JSON(http.StatusOK, it)
}

func (h *handler) unsave(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.svc.Unsave(c.Request.Context(), org, user, id); err != nil {
		httpx.Error(c, err, "could not remove that")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handler) pins(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	list, err := h.svc.Pins(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "could not list your pins")
		return
	}
	c.JSON(http.StatusOK, gin.H{"pins": list})
}

func (h *handler) pin(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var in struct {
		Kind   string `json:"kind"`
		ItemID string `json:"itemId"`
	}
	if !httpx.Bind(c, &in) {
		return
	}
	itemID, err := uuid.Parse(in.ItemID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "that is not there, or it is not yours to open"})
		return
	}
	p, created, err := h.svc.AddPin(c.Request.Context(), org, user, in.Kind, itemID)
	if err != nil {
		httpx.Error(c, err, "could not pin that")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c.JSON(status, p)
}

func (h *handler) reorder(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var in struct {
		IDs []uuid.UUID `json:"ids"`
	}
	if !httpx.Bind(c, &in) {
		return
	}
	if err := h.svc.ReorderPins(c.Request.Context(), org, user, in.IDs); err != nil {
		httpx.Error(c, err, "could not reorder your pins")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handler) unpin(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.svc.Unpin(c.Request.Context(), org, user, id); err != nil {
		httpx.Error(c, err, "could not unpin that")
		return
	}
	c.Status(http.StatusNoContent)
}
