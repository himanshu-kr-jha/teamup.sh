package leave

import (
	"context"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
)

// Handler is the HTTP face of leave and holidays.
type Handler struct {
	service *Service
}

// RegisterRoutes mounts everything on the signed-in group.
func RegisterRoutes(rg *gin.RouterGroup, service *Service) {
	h := &Handler{service: service}
	rg.GET("/leave/people", h.People)
	rg.GET("/leave", h.List)
	rg.POST("/leave", h.Add)
	rg.PATCH("/leave/:id", h.Change)
	rg.DELETE("/leave/:id", h.Remove)
	rg.GET("/leave/:id/history", h.History)
	rg.POST("/leave/:id/approve", h.Approve)
	rg.POST("/leave/:id/reject", h.Reject)
	rg.GET("/leave/requests", h.Requests)
	rg.GET("/leave/requests/count", h.RequestCount)
	rg.POST("/leave/quote", h.Quote)
	rg.GET("/leave/balance", h.Balance)
	rg.GET("/leave/balances", h.AllBalances)
	rg.GET("/leave/types", h.Types)
	rg.POST("/leave/types", h.AddType)
	rg.PATCH("/leave/types/:id", h.ChangeType)
	rg.PUT("/leave/working-days", h.SetWorkingDays)
	rg.GET("/leave/allowances", h.AllowanceHistory)
	rg.GET("/leave/joining", h.Joining)
	rg.PUT("/leave/joining", h.SetJoining)
	rg.POST("/leave/allowances/rate", h.SetRate)
	rg.POST("/leave/allowances/adjust", h.Adjust)
	rg.GET("/holidays", h.Holidays)
	rg.POST("/holidays", h.AddHoliday)
	rg.DELETE("/holidays/:id", h.RemoveHoliday)
}

func caller(c *gin.Context) (uuid.UUID, Actor, bool) {
	user := auth.GetUserFromContext(c)
	orgID, orgErr := uuid.Parse(user.OrgID)
	userID, userErr := uuid.Parse(user.UserID)
	if orgErr != nil || userErr != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return uuid.Nil, Actor{}, false
	}
	return orgID, Actor{ID: userID, Admin: user.Can(auth.PermMembers), Approver: user.Can(auth.PermLeaveApprove)}, true
}

func pathID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return uuid.Nil, false
	}
	return id, true
}

// People is whose leave the caller may see and write, themself first.
func (h *Handler) People(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	people, err := h.service.People(c.Request.Context(), orgID, a)
	if err != nil {
		httpx.Error(c, err, "failed to list people")
		return
	}
	c.JSON(http.StatusOK, gin.H{"people": people})
}

// List is leave touching ?from=&to=, optionally for ?userId= alone.
func (h *Handler) List(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	var only *uuid.UUID
	if raw := c.Query("userId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
			return
		}
		only = &id
	}
	list, err := h.service.List(c.Request.Context(), orgID, a, c.Query("from"), c.Query("to"), only)
	if err != nil {
		httpx.Error(c, err, "failed to list leave")
		return
	}
	c.JSON(http.StatusOK, gin.H{"leave": list})
}

type leaveBody struct {
	UserID   *string `json:"userId"`
	StartsOn string  `json:"startsOn" binding:"required"`
	EndsOn   *string `json:"endsOn"`
	Part     string  `json:"part"`
	Note     string  `json:"note"`
	TypeID   *string `json:"typeId"`
}

func (b leaveBody) input(c *gin.Context) (Input, bool) {
	in := Input{StartsOn: b.StartsOn, EndsOn: b.EndsOn, Part: b.Part, Note: b.Note}
	id, ok := optionalID(c, b.TypeID, "typeId")
	in.TypeID = id
	return in, ok
}

// optionalID is an id the body may leave out or send empty.
func optionalID(c *gin.Context, raw *string, name string) (*uuid.UUID, bool) {
	if raw == nil || *raw == "" {
		return nil, true
	}
	id, err := uuid.Parse(*raw)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + name})
		return nil, false
	}
	return &id, true
}

// Add records leave, for the caller unless userId names somebody else.
func (h *Handler) Add(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	var body leaveBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "startsOn is required"})
		return
	}
	in, ok := body.input(c)
	if !ok {
		return
	}
	in.UserID = a.ID
	if body.UserID != nil && *body.UserID != "" {
		id, err := uuid.Parse(*body.UserID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
			return
		}
		in.UserID = id
	}
	l, err := h.service.Add(c.Request.Context(), orgID, a, in)
	if err != nil {
		httpx.Error(c, err, "failed to add leave")
		return
	}
	c.JSON(http.StatusCreated, l)
}

// Change rewrites a record.
func (h *Handler) Change(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body leaveBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "startsOn is required"})
		return
	}
	in, ok := body.input(c)
	if !ok {
		return
	}
	l, err := h.service.Change(c.Request.Context(), orgID, a, id, in)
	if err != nil {
		httpx.Error(c, err, "failed to change leave")
		return
	}
	c.JSON(http.StatusOK, l)
}

// Remove takes a record away, keeping its history: for its owner, withdrawing
// a request or cancelling leave that has not started, by their ?today=.
func (h *Handler) Remove(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.service.Remove(c.Request.Context(), orgID, a, id, Today(c.Query("today"), h.service.clock())); err != nil {
		httpx.Error(c, err, "failed to remove leave")
		return
	}
	c.Status(http.StatusNoContent)
}

// History is every change to a record.
func (h *Handler) History(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	changes, err := h.service.History(c.Request.Context(), orgID, a, id)
	if err != nil {
		httpx.Error(c, err, "failed to read the history")
		return
	}
	c.JSON(http.StatusOK, gin.H{"changes": changes})
}

// ── approvals ─────────────────────────────────────────────────────────────

// Approve and Reject decide a request, with an optional note.
func (h *Handler) Approve(c *gin.Context) { h.decide(c, true) }

// Reject turns a request down.
func (h *Handler) Reject(c *gin.Context) { h.decide(c, false) }

func (h *Handler) decide(c *gin.Context, approve bool) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&body)
	l, err := h.service.Decide(c.Request.Context(), orgID, a, id, approve, body.Note)
	if err != nil {
		httpx.Error(c, err, "failed to decide the request")
		return
	}
	c.JSON(http.StatusOK, l)
}

// Requests is what the caller may decide, waiting and lately decided.
func (h *Handler) Requests(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	pending, recent, err := h.service.Requests(c.Request.Context(), orgID, a)
	if err != nil {
		httpx.Error(c, err, "failed to list requests")
		return
	}
	c.JSON(http.StatusOK, gin.H{"pending": pending, "recent": recent})
}

// RequestCount is how many requests wait for the caller, and whether they
// decide anybody's at all.
func (h *Handler) RequestCount(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	n, approver, err := h.service.PendingCount(c.Request.Context(), orgID, a)
	if err != nil {
		httpx.Error(c, err, "failed to count requests")
		return
	}
	c.JSON(http.StatusOK, gin.H{"pending": n, "approver": approver})
}

// ── allowances ────────────────────────────────────────────────────────────

// Quote is what leave would do to an allowance, for the form asking for it.
func (h *Handler) Quote(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	var body struct {
		leaveBody
		LeaveID *string `json:"leaveId"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "startsOn is required"})
		return
	}
	in := QuoteInput{UserID: a.ID, StartsOn: body.StartsOn, EndsOn: body.EndsOn, Part: body.Part}
	user, ok := optionalID(c, body.UserID, "userId")
	if !ok {
		return
	}
	if user != nil {
		in.UserID = *user
	}
	if in.TypeID, ok = optionalID(c, body.TypeID, "typeId"); !ok {
		return
	}
	if in.Except, ok = optionalID(c, body.LeaveID, "leaveId"); !ok {
		return
	}
	q, err := h.service.QuoteFor(c.Request.Context(), orgID, a, in)
	if err != nil {
		httpx.Error(c, err, "failed to count the leave")
		return
	}
	c.JSON(http.StatusOK, q)
}

func (h *Handler) year(c *gin.Context) (int, bool) {
	raw := c.Query("year")
	if raw == "" {
		return h.service.thisYear(), true
	}
	y, err := strconv.Atoi(raw)
	if err != nil || y < 2000 || y > 2100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid year"})
		return 0, false
	}
	return y, true
}

// Balance is somebody's balances, the caller's own unless ?userId= names
// somebody whose leave they may see.
func (h *Handler) Balance(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	year, ok := h.year(c)
	if !ok {
		return
	}
	user := a.ID
	if raw := c.Query("userId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
			return
		}
		user = id
	}
	list, err := h.service.Balances(c.Request.Context(), orgID, a, user, year)
	if err != nil {
		httpx.Error(c, err, "failed to read the balance")
		return
	}
	c.JSON(http.StatusOK, gin.H{"year": year, "balances": list})
}

// keepsAllowances is whoever sets people's allowances and reads everybody's:
// whoever approves anybody's leave, or manages members. Both already reach
// everybody's leave.
func keepsAllowances(c *gin.Context) bool {
	u := auth.GetUserFromContext(c)
	if !u.Can(auth.PermMembers) && !u.Can(auth.PermLeaveApprove) {
		c.JSON(http.StatusForbidden, gin.H{"error": "only an administrator or somebody who approves leave keeps allowances"})
		return false
	}
	return true
}

// AllBalances is everybody's, for the organization's table.
func (h *Handler) AllBalances(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok || !keepsAllowances(c) {
		return
	}
	year, ok := h.year(c)
	if !ok {
		return
	}
	people, err := h.service.AllBalances(c.Request.Context(), orgID, year)
	if err != nil {
		httpx.Error(c, err, "failed to read the balances")
		return
	}
	c.JSON(http.StatusOK, gin.H{"year": year, "people": people})
}

// Types is the organization's leave types and working days, which everybody
// reads to ask for leave.
func (h *Handler) Types(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok {
		return
	}
	types, err := h.service.Types(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "failed to list leave types")
		return
	}
	days, err := h.service.WorkingDays(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "failed to read working days")
		return
	}
	c.JSON(http.StatusOK, gin.H{"types": types, "workingDays": days})
}

type typeBody struct {
	Name         string   `json:"name"`
	DaysPerYear  *float64 `json:"daysPerYear"`
	CarryOverMax float64  `json:"carryOverMax"`
	Archived     bool     `json:"archived"`
}

func (b typeBody) input() TypeInput {
	return TypeInput(b)
}

func mayKeepTypes(c *gin.Context) bool {
	if !auth.GetUserFromContext(c).Can(auth.PermOrgSettings) {
		c.JSON(http.StatusForbidden, gin.H{"error": "only an administrator keeps the leave types"})
		return false
	}
	return true
}

// AddType makes a leave type.
func (h *Handler) AddType(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok || !mayKeepTypes(c) {
		return
	}
	var body typeBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid leave type"})
		return
	}
	t, err := h.service.AddType(c.Request.Context(), orgID, a.ID, body.input())
	if err != nil {
		httpx.Error(c, err, "failed to add the leave type")
		return
	}
	c.JSON(http.StatusCreated, t)
}

// ChangeType changes one, or archives it.
func (h *Handler) ChangeType(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok || !mayKeepTypes(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body typeBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid leave type"})
		return
	}
	t, err := h.service.ChangeType(c.Request.Context(), orgID, id, body.input())
	if err != nil {
		httpx.Error(c, err, "failed to change the leave type")
		return
	}
	c.JSON(http.StatusOK, t)
}

// SetWorkingDays sets the days of the week leave counts on.
func (h *Handler) SetWorkingDays(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok || !mayKeepTypes(c) {
		return
	}
	var body struct {
		Days []int `json:"days"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "days is required"})
		return
	}
	days, err := h.service.SetWorkingDays(c.Request.Context(), orgID, a.ID, body.Days)
	if err != nil {
		httpx.Error(c, err, "failed to set the working days")
		return
	}
	c.JSON(http.StatusOK, gin.H{"workingDays": days})
}

// AllowanceHistory is every change to ?userId='s allowances.
func (h *Handler) AllowanceHistory(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	user := a.ID
	if raw := c.Query("userId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
			return
		}
		user = id
	}
	changes, err := h.service.AllowanceHistory(c.Request.Context(), orgID, a, user)
	if err != nil {
		httpx.Error(c, err, "failed to read the allowance changes")
		return
	}
	c.JSON(http.StatusOK, gin.H{"changes": changes})
}

type allowanceBody struct {
	UserID string   `json:"userId" binding:"required"`
	TypeID string   `json:"typeId" binding:"required"`
	Days   *float64 `json:"days"`
	Year   int      `json:"year"`
	Reason string   `json:"reason"`
}

func (b allowanceBody) input(c *gin.Context) (AllowanceInput, bool) {
	user, err := uuid.Parse(b.UserID)
	typ, err2 := uuid.Parse(b.TypeID)
	if err != nil || err2 != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId or typeId"})
		return AllowanceInput{}, false
	}
	return AllowanceInput{UserID: user, TypeID: typ, Days: b.Days, Year: b.Year, Reason: b.Reason}, true
}

// SetRate gives somebody their own yearly days for a type; null days puts them
// back on the type's.
func (h *Handler) SetRate(c *gin.Context) { h.allowance(c, h.service.SetRate) }

// Adjust adds or takes away days, with a reason.
func (h *Handler) Adjust(c *gin.Context) { h.allowance(c, h.service.Adjust) }

func (h *Handler) allowance(c *gin.Context, change func(ctx context.Context, orgID, actor uuid.UUID, in AllowanceInput) error) {
	orgID, a, ok := caller(c)
	if !ok || !keepsAllowances(c) {
		return
	}
	var body allowanceBody
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "userId and typeId are required"})
		return
	}
	in, ok := body.input(c)
	if !ok {
		return
	}
	if err := change(c.Request.Context(), orgID, a.ID, in); err != nil {
		httpx.Error(c, err, "failed to change the allowance")
		return
	}
	c.Status(http.StatusNoContent)
}

// Joining is ?userId='s joining date, the caller's own without one, for whoever
// may see their leave.
func (h *Handler) Joining(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok {
		return
	}
	user := a.ID
	if raw := c.Query("userId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
			return
		}
		user = id
	}
	j, err := h.service.JoiningOf(c.Request.Context(), orgID, a, user)
	if err != nil {
		httpx.Error(c, err, "failed to read the joining date")
		return
	}
	c.JSON(http.StatusOK, j)
}

// SetJoining sets somebody's joining date; a null joinedOn clears it. Whoever
// keeps allowances may.
func (h *Handler) SetJoining(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok || !keepsAllowances(c) {
		return
	}
	var body struct {
		UserID   string  `json:"userId" binding:"required"`
		JoinedOn *string `json:"joinedOn"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "userId is required"})
		return
	}
	user, err := uuid.Parse(body.UserID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
		return
	}
	if body.JoinedOn != nil && *body.JoinedOn == "" {
		body.JoinedOn = nil
	}
	j, err := h.service.SetJoining(c.Request.Context(), orgID, user, body.JoinedOn)
	if err != nil {
		httpx.Error(c, err, "failed to set the joining date")
		return
	}
	c.JSON(http.StatusOK, j)
}

// Holidays lists ?from=&to=.
func (h *Handler) Holidays(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok {
		return
	}
	list, err := h.service.Holidays(c.Request.Context(), orgID, c.Query("from"), c.Query("to"))
	if err != nil {
		httpx.Error(c, err, "failed to list holidays")
		return
	}
	c.JSON(http.StatusOK, gin.H{"holidays": list})
}

func mayKeepHolidays(c *gin.Context) bool {
	if !auth.GetUserFromContext(c).Can(auth.PermOrgSettings) {
		c.JSON(http.StatusForbidden, gin.H{"error": "only an administrator keeps the holidays"})
		return false
	}
	return true
}

// AddHoliday marks a date off for the whole organization.
func (h *Handler) AddHoliday(c *gin.Context) {
	orgID, a, ok := caller(c)
	if !ok || !mayKeepHolidays(c) {
		return
	}
	var body struct {
		Date string `json:"date" binding:"required"`
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "date is required"})
		return
	}
	holiday, err := h.service.AddHoliday(c.Request.Context(), orgID, a.ID, body.Date, body.Name)
	if err != nil {
		httpx.Error(c, err, "failed to add the holiday")
		return
	}
	c.JSON(http.StatusCreated, holiday)
}

// RemoveHoliday takes one off.
func (h *Handler) RemoveHoliday(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok || !mayKeepHolidays(c) {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := h.service.RemoveHoliday(c.Request.Context(), orgID, id); err != nil {
		httpx.Error(c, err, "failed to remove the holiday")
		return
	}
	c.Status(http.StatusNoContent)
}
