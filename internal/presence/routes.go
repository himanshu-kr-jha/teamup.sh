package presence

import (
	"time"

	"github.com/google/uuid"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/leave"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func RegisterRoutes(rg *gin.RouterGroup, service *Service) {
	h := NewHandler(service)

	rg.GET("/presence/:userId", h.GetPresence)
	rg.PATCH("/presence", h.UpdatePresence)
	rg.GET("/presence/org/online", h.ListOnline)
	rg.GET("/presence/availability", h.ListAvailability)
	rg.POST("/presence/availability/lookup", h.LookupAvailability)
	rg.PUT("/presence/availability", h.SetAvailability)
	rg.PUT("/presence/zone", h.SetZone)
}

// SetZone records the time zone somebody's browser is in, which is what "on leave
// today" and "this afternoon" mean for them when a call or a ring decides whether
// to reach them.
func (h *Handler) SetZone(c *gin.Context) {
	userID, err := uuid.Parse(auth.GetUserFromContext(c).UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	var req struct {
		TimeZone string `json:"timeZone"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !leave.ValidZone(req.TimeZone) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "timeZone must be a time zone such as Asia/Kolkata"})
		return
	}
	if err := h.service.SetZone(c.Request.Context(), userID, req.TimeZone); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to record the time zone"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) GetPresence(c *gin.Context) {
	userID := c.Param("userId")
	user := auth.GetUserFromContext(c)
	orgID := user.OrgID

	presence, err := h.service.GetPresence(userID, orgID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get presence"})
		return
	}
	if presence == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "presence not found"})
		return
	}
	c.JSON(http.StatusOK, presence)
}

func (h *Handler) UpdatePresence(c *gin.Context) {
	user := auth.GetUserFromContext(c)
	orgID := user.OrgID
	userID := user.UserID

	var req struct {
		Status            string `json:"status" binding:"required,oneof=online away busy in_call offline"`
		CustomStatus      string `json:"customStatus"`
		CustomStatusEmoji string `json:"customStatusEmoji"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := validCustomStatus(req.CustomStatus, req.CustomStatusEmoji); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.service.UpdateStatus(userID, orgID, req.Status, req.CustomStatus, req.CustomStatusEmoji); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update presence"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "presence updated"})
}

func (h *Handler) ListOnline(c *gin.Context) {
	user := auth.GetUserFromContext(c)
	orgID := user.OrgID

	presences, err := h.service.GetAllOnline(orgID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list online users"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"users": presences})
}

// ListAvailability answers for everybody in the organization, which is what
// the chat sidebar shows beside each name.
func (h *Handler) ListAvailability(c *gin.Context) {
	orgID, err := uuid.Parse(auth.GetUserFromContext(c).OrgID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}

	people, err := h.service.CachedOrgAvailability(c.Request.Context(), orgID, leave.Today(c.Query("today"), time.Now()))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list availability"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"people": people})
}

// maxLookup is the most people one lookup answers for, the same bound as a
// socket's subscription.
const maxLookup = 5000

// LookupAvailability answers for the people named only: what a page showing a
// conversation list or a board reads, instead of the whole organization.
// A POST because a long list of ids does not fit in an address.
func (h *Handler) LookupAvailability(c *gin.Context) {
	orgID, err := uuid.Parse(auth.GetUserFromContext(c).OrgID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	var req struct {
		IDs   []string `json:"ids"`
		Today string   `json:"today"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.IDs) > maxLookup {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ask for at most 5000 people at once"})
		return
	}
	ids := make([]uuid.UUID, 0, len(req.IDs))
	for _, raw := range req.IDs {
		if id, err := uuid.Parse(raw); err == nil {
			ids = append(ids, id)
		}
	}
	people, err := h.service.LookupAvailability(c.Request.Context(), orgID, leave.Today(req.Today, time.Now()), ids)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list availability"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"people": people})
}

// SetAvailability records what somebody has chosen to say about themselves.
// Always about the caller: nobody sets anybody else's status.
func (h *Handler) SetAvailability(c *gin.Context) {
	user := auth.GetUserFromContext(c)
	userID, err := uuid.Parse(user.UserID)
	orgID, orgErr := uuid.Parse(user.OrgID)
	if err != nil || orgErr != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}

	var req struct {
		Status string     `json:"status" binding:"required,oneof=available away busy on_leave"`
		Note   string     `json:"note"`
		Until  *time.Time `json:"until"`
		// Today is the person's own date, which is what "on leave from today"
		// and "back today" mean.
		Today string `json:"today"`
		// LeaveTypeID is the type of leave choosing on leave asks for.
		LeaveTypeID string `json:"leaveTypeId"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(req.Note) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "keep the note under 200 characters"})
		return
	}

	chosen := Availability{Status: req.Status, Note: req.Note, Until: req.Until}
	if req.LeaveTypeID != "" {
		id, err := uuid.Parse(req.LeaveTypeID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid leaveTypeId"})
			return
		}
		chosen.LeaveType = &id
	}
	if err := h.service.ChooseAvailability(c.Request.Context(), orgID, userID, chosen, leave.Today(req.Today, time.Now())); err != nil {
		httpx.Error(c, err, "failed to set availability")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "availability updated"})
}
