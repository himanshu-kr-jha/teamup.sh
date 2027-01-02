package tasks

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func RegisterRoutes(rg *gin.RouterGroup, service *Service) {
	h := NewHandler(service)

	rg.GET("/tasks", h.ListTasks)
	rg.GET("/tasks/find", h.FindTasks)
	rg.GET("/tasks/managed-teams", h.ManagedTeams)
	rg.GET("/tasks/assignable-users", h.AssignableUsers)
	rg.GET("/tasks/dashboard", h.Dashboard)
	rg.GET("/tasks/due", h.DueTasks)
	rg.GET("/tasks/contributions", h.Contributions)
	rg.GET("/tasks/contributions/:userId", h.ContributionDetail)
	rg.POST("/tasks", h.CreateTask)
	rg.GET("/tasks/:id", h.GetTask)
	rg.PATCH("/tasks/:id", h.UpdateTask)
	rg.POST("/tasks/:id/project", h.MoveToProject)
	rg.DELETE("/tasks/:id", h.DeleteTask)
	rg.POST("/tasks/:id/restore", h.RestoreTask)
	rg.GET("/tasks/:id/comments", h.ListComments)
	rg.POST("/tasks/:id/comments", h.AddComment)
	rg.POST("/tasks/:id/labels", h.AddLabel)
	rg.DELETE("/tasks/:id/labels/:labelId", h.RemoveLabel)
	rg.GET("/tasks/:id/activities", h.GetActivities)
	rg.GET("/tasks/:id/watchers", h.ListWatchers)
	rg.POST("/tasks/:id/watchers", h.AddWatcher)
	rg.DELETE("/tasks/:id/watchers/:userId", h.RemoveWatcher)
	rg.GET("/labels", h.ListLabels)
	rg.POST("/labels", h.CreateLabel)
	rg.POST("/scrums", h.SaveScrum)
	rg.GET("/scrums", h.ListScrums)
	rg.GET("/scrums/order", h.ScrumOrder)
	rg.PUT("/scrums/order", h.SetScrumPeopleOrder)
	rg.PUT("/scrums/order/tasks/:personId", h.SetScrumTaskOrder)
	rg.GET("/scrums/:id", h.GetScrum)
	registerProjectRoutes(rg, h)
	registerViewRoutes(rg, h)
}

type caller struct {
	OrgID  uuid.UUID
	UserID uuid.UUID
}

func callerFrom(c *gin.Context) (caller, bool) {
	u := auth.GetUserFromContext(c)
	orgID, err := uuid.Parse(u.OrgID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return caller{}, false
	}
	userID, err := uuid.Parse(u.UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return caller{}, false
	}
	return caller{OrgID: orgID, UserID: userID}, true
}

// DueTasks is the caller's work due between from and to, for their calendar.
func (h *Handler) DueTasks(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	from, err1 := time.Parse(time.RFC3339, c.Query("from"))
	to, err2 := time.Parse(time.RFC3339, c.Query("to"))
	if err1 != nil || err2 != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "from and to must be RFC 3339 times"})
		return
	}
	tasks, err := h.service.DueTasks(c.Request.Context(), cl.OrgID, cl.UserID, from, to)
	if err != nil {
		httpx.Error(c, err, "failed to list due tasks")
		return
	}
	c.JSON(http.StatusOK, gin.H{"tasks": tasks})
}

func pathUUID(c *gin.Context, param string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(param))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + param})
		return uuid.Nil, false
	}
	return id, true
}

func (h *Handler) ListTasks(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	assigneeID, ok := optionalQueryUUID(c, "assigneeId")
	if !ok {
		return
	}
	projects, ok := readProjectFilter(c, h.service, cl.OrgID)
	if !ok {
		return
	}
	labelID, ok := optionalQueryUUID(c, "labelId")
	if !ok {
		return
	}
	teamID, ok := optionalQueryUUID(c, "teamId")
	if !ok {
		return
	}
	filters := Filters{
		Status:     c.Query("status"),
		AssigneeID: assigneeID,
		Projects:   projects,
		LabelID:    labelID,
		Search:     c.Query("search"),
		TeamID:     teamID,
		// Every card comes back saying what this caller may do to it. A board
		// that shows work somebody cannot act on is the product decision; a
		// board that does not say so is the bug.
		Viewer:           &cl.UserID,
		ViewerIsOrgAdmin: auth.GetUserFromContext(c).Can(auth.PermTasksAll),
	}
	// scope=team asks for the work of the people this caller manages. It is
	// always the caller — you cannot ask to see somebody else's reports.
	switch c.Query("scope") {
	case "team":
		filters.ManagedBy = &cl.UserID
	case "mine":
		// Of your own tasks, which: assigned (the default), created, added,
		// or all of them.
		filters.Mine = &cl.UserID
		switch c.Query("as") {
		case "", "assigned":
		case MineCreated, MineAdded, MineAll:
			filters.MineAs = c.Query("as")
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid as"})
			return
		}
	case "":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid scope"})
		return
	}

	if !readListFilters(c, &filters) {
		return
	}

	// limit asks for the board: that many tasks of each status, with every
	// status's total. Without it the answer is what it always was, every task
	// up to the cap, for the scripts and API keys that read it that way.
	page, paged, ok := readBoardPage(c)
	if !ok {
		return
	}
	if paged {
		board, err := h.service.ListBoard(c.Request.Context(), cl.OrgID, filters, page)
		if err != nil {
			httpx.Error(c, err, "failed to list tasks")
			return
		}
		c.JSON(http.StatusOK, board)
		return
	}

	tasks, err := h.service.ListTasks(c.Request.Context(), cl.OrgID, filters)
	if err != nil {
		httpx.Error(c, err, "failed to list tasks")
		return
	}
	c.JSON(http.StatusOK, gin.H{"tasks": tasks})
}

// readListFilters reads the board's own filters, answering 400 for one it
// cannot read rather than quietly listing more than was asked for.
func readListFilters(c *gin.Context, f *Filters) bool {
	switch c.Query("updated") {
	case "":
	case "1", "true":
		// Only what the caller has unread news about: whose news is always the
		// caller's own, never somebody named in the request.
		f.Updated = true
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid updated"})
		return false
	}
	switch sort := c.Query("sort"); sort {
	case "", SortManual:
	case SortPriority, SortDue, SortUpdated, SortCreated:
		f.Sort = sort
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid sort"})
		return false
	}
	if p := c.Query("priority"); p != "" {
		if !allowedPriorities[p] {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid priority"})
			return false
		}
		f.Priority = p
	}
	switch due := c.Query("due"); due {
	case "":
	case DueOverdue, DueNone:
		f.Due = due
	case DueWeek:
		// The end of the caller's week is in their time zone, which only their
		// browser knows, so it says when that is.
		by, err := time.Parse(time.RFC3339, c.Query("dueBy"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "due=week needs dueBy, an RFC 3339 time"})
			return false
		}
		f.Due, f.DueBy = due, by
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid due"})
		return false
	}
	return true
}

// readBoardPage reads limit, limit.<status> and include. paged is false when
// none of them was given.
func readBoardPage(c *gin.Context) (page BoardPage, paged bool, ok bool) {
	bad := func(msg string) (BoardPage, bool, bool) {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return BoardPage{}, false, false
	}
	size := func(v string) (int, bool) {
		n, err := strconv.Atoi(v)
		return n, err == nil && n >= 1 && n <= MaxBoardPage
	}
	query := c.Request.URL.Query()
	raw, limited := query["limit"]
	for key, values := range query {
		status, isFor := strings.CutPrefix(key, "limit.")
		if !isFor {
			continue
		}
		if !limited {
			return bad("limit." + status + " needs limit")
		}
		if !slices.Contains(boardStatuses, status) {
			return bad("invalid " + key)
		}
		n, good := size(values[0])
		if !good {
			return bad(fmt.Sprintf("%s must be from 1 to %d", key, MaxBoardPage))
		}
		if page.For == nil {
			page.For = map[string]int{}
		}
		page.For[status] = n
	}
	if include := c.Query("include"); include != "" {
		if !limited {
			return bad("include needs limit")
		}
		ids := strings.Split(include, ",")
		if len(ids) > MaxBoardIncluded {
			return bad(fmt.Sprintf("include at most %d tasks", MaxBoardIncluded))
		}
		for _, id := range ids {
			parsed, err := uuid.Parse(strings.TrimSpace(id))
			if err != nil {
				return bad("invalid include")
			}
			page.Include = append(page.Include, parsed)
		}
	}
	if !limited {
		return BoardPage{}, false, true
	}
	n, good := size(raw[0])
	if !good {
		return bad(fmt.Sprintf("limit must be from 1 to %d", MaxBoardPage))
	}
	page.PerStatus = n
	return page, true, true
}

// ManagedTeams answers with the teams the caller runs and who is on them, so
// the team view can offer a filter per person.
func (h *Handler) ManagedTeams(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	teams, err := h.service.ManagedTeams(c.Request.Context(), cl.OrgID, cl.UserID)
	if err != nil {
		httpx.Error(c, err, "failed to list managed teams")
		return
	}
	c.JSON(http.StatusOK, gin.H{"teams": teams})
}

// AssignableUsers answers with the people this caller may assign work to, so
// the create form only offers names that will be accepted.
func (h *Handler) AssignableUsers(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	people, err := h.service.AssignableUsers(c.Request.Context(), cl.OrgID, cl.UserID,
		auth.GetUserFromContext(c).Can(auth.PermTasksAll))
	if err != nil {
		httpx.Error(c, err, "failed to list assignable users")
		return
	}
	c.JSON(http.StatusOK, gin.H{"users": people})
}

func (h *Handler) CreateTask(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	var req struct {
		Title       string   `json:"title"`
		Description string   `json:"description"`
		ProjectID   *string  `json:"projectId"`
		AssigneeID  *string  `json:"assigneeId"`
		Status      string   `json:"status" binding:"omitempty,oneof=todo in_progress in_review done blocked"`
		Priority    string   `json:"priority" binding:"omitempty,oneof=low medium high urgent"`
		TaskType    string   `json:"taskType" binding:"omitempty,oneof=task bug story epic subtask"`
		DueDate     *string  `json:"dueDate"`
		StartDate   *string  `json:"startDate"`
		Labels      []string `json:"labels"`
		// What a task created as blocked is blocked on. Optional.
		BlockedOn map[string]any `json:"blockedOn"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	var blocked blockedInput
	if req.BlockedOn != nil {
		if req.Status != "blocked" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "only a blocked task is blocked on something"})
			return
		}
		var err error
		if blocked, err = parseBlockedOn(req.BlockedOn); err != nil {
			httpx.Error(c, err, "invalid blockedOn")
			return
		}
		if err := h.service.checkBlockedOn(c.Request.Context(), cl.OrgID, uuid.Nil, blocked); err != nil {
			httpx.Error(c, err, "invalid blockedOn")
			return
		}
	}

	// Every field that is wrong is said at once, so a form can mark each.
	bad := map[string]string{}
	projectID, err := optionalUUID(req.ProjectID)
	if err != nil {
		bad["projectId"] = "Choose a project of this organization."
	}
	assigneeID, err := optionalUUID(req.AssigneeID)
	if err != nil {
		bad["assigneeId"] = "Choose somebody from this organization."
	}
	dueDate, err := optionalTime(req.DueDate)
	if err != nil {
		bad["dueDate"] = "Enter a date."
	}
	startDate, err := optionalTime(req.StartDate)
	if err != nil {
		bad["startDate"] = "Enter a date."
	}
	if bad["dueDate"] == "" && bad["startDate"] == "" && dueDate != nil && startDate != nil && dueDate.Before(*startDate) {
		bad["dueDate"] = "Choose a date on or after the start date."
	}
	if err := checkTitle(strings.TrimSpace(req.Title)); err != nil {
		bad["title"] = apperrors.GetMessage(err)
	}
	if len(bad) > 0 {
		httpx.Error(c, apperrors.Fields(apperrors.CodeValidation, bad), "")
		return
	}

	task, err := h.service.CreateTask(c.Request.Context(), cl.OrgID, cl.UserID,
		req.Title, req.Description, req.Status, req.Priority, req.TaskType,
		projectID, assigneeID, dueDate, startDate, req.Labels,
		auth.GetUserFromContext(c).Can(auth.PermTasksAll))
	if err != nil {
		httpx.Error(c, err, "failed to create task")
		return
	}
	if task.Status == "blocked" {
		if err := h.service.setBlockedOn(c.Request.Context(), cl.OrgID, task.ID, blocked); err != nil {
			httpx.Error(c, err, "failed to create task")
			return
		}
		if task, err = h.service.GetTaskFor(c.Request.Context(), cl.OrgID, task.ID, cl.UserID,
			auth.GetUserFromContext(c).Can(auth.PermTasksAll)); err != nil {
			httpx.Error(c, err, "failed to create task")
			return
		}
	}
	c.JSON(http.StatusCreated, task)
}

func optionalUUID(s *string) (*uuid.UUID, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

func optionalTime(s *string) (*time.Time, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, *s)
	if err != nil {
		// A calendar day on its own is a date too, taken as midnight UTC.
		t, err = time.Parse(time.DateOnly, *s)
		if err != nil {
			return nil, err
		}
	}
	return &t, nil
}

func (h *Handler) GetTask(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	// A task can be opened by its key too, as in a link written PHO-12.
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		byKey, keyErr := h.service.TaskByKey(c.Request.Context(), cl.OrgID, c.Param("id"))
		if keyErr != nil {
			httpx.Error(c, keyErr, "task not found")
			return
		}
		id = byKey.ID
	}
	task, err := h.service.GetTaskFor(c.Request.Context(), cl.OrgID, id, cl.UserID,
		auth.GetUserFromContext(c).Can(auth.PermTasksAll))
	if err != nil {
		httpx.Error(c, err, "task not found")
		return
	}
	c.JSON(http.StatusOK, task)
}

func (h *Handler) UpdateTask(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req map[string]interface{}
	if !httpx.Bind(c, &req) {
		return
	}
	task, err := h.service.UpdateTask(c.Request.Context(), cl.OrgID, id, cl.UserID, req,
		auth.GetUserFromContext(c).Can(auth.PermTasksAll))
	if err != nil {
		httpx.Error(c, err, "failed to update task")
		return
	}
	c.JSON(http.StatusOK, task)
}

// MoveToProject puts a task in a project and gives it that project's key.
func (h *Handler) MoveToProject(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		ProjectID string `json:"projectId" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a project is required"})
		return
	}
	projectID, err := uuid.Parse(req.ProjectID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid projectId"})
		return
	}
	task, err := h.service.MoveToProject(c.Request.Context(), cl.OrgID, id, cl.UserID, projectID)
	if err != nil {
		httpx.Error(c, err, "failed to move the task")
		return
	}
	c.JSON(http.StatusOK, task)
}

func (h *Handler) DeleteTask(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	if err := h.service.DeleteTask(c.Request.Context(), cl.OrgID, id, cl.UserID,
		auth.GetUserFromContext(c).Can(auth.PermTasksAll)); err != nil {
		httpx.Error(c, err, "failed to delete task")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// RestoreTask is Undo after a delete: POST /tasks/:id/restore answers the
// task as it is back on the board.
func (h *Handler) RestoreTask(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	if err := h.service.RestoreTask(c.Request.Context(), cl.OrgID, id, cl.UserID,
		auth.GetUserFromContext(c).Can(auth.PermTasksAll)); err != nil {
		httpx.Error(c, err, "failed to restore task")
		return
	}
	task, err := h.service.GetTask(c.Request.Context(), cl.OrgID, id)
	if err != nil {
		httpx.Error(c, err, "failed to load task")
		return
	}
	c.JSON(http.StatusOK, task)
}

func (h *Handler) ListComments(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	comments, err := h.service.ListComments(c.Request.Context(), cl.OrgID, id)
	if err != nil {
		httpx.Error(c, err, "failed to list comments")
		return
	}
	c.JSON(http.StatusOK, gin.H{"comments": comments})
}

func (h *Handler) AddComment(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		// Not required: a file on its own is a comment.
		Content       string   `json:"content"`
		AttachmentIDs []string `json:"attachmentIds"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	attachmentIDs := make([]uuid.UUID, 0, len(req.AttachmentIDs))
	for _, raw := range req.AttachmentIDs {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid attachmentIds"})
			return
		}
		attachmentIDs = append(attachmentIDs, parsed)
	}

	comment, err := h.service.AddComment(c.Request.Context(), cl.OrgID, id, cl.UserID,
		req.Content, attachmentIDs)
	if err != nil {
		httpx.Error(c, err, "failed to add comment")
		return
	}
	c.JSON(http.StatusCreated, comment)
}

func (h *Handler) AddLabel(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		LabelID string `json:"labelId" binding:"required,uuid"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	labelID, err := uuid.Parse(req.LabelID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid labelId"})
		return
	}
	if err := h.service.AddLabel(c.Request.Context(), cl.OrgID, id, labelID); err != nil {
		httpx.Error(c, err, "failed to add label")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "label added"})
}

func (h *Handler) RemoveLabel(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	labelID, ok := pathUUID(c, "labelId")
	if !ok {
		return
	}
	if err := h.service.RemoveLabel(c.Request.Context(), cl.OrgID, id, labelID); err != nil {
		httpx.Error(c, err, "failed to remove label")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "label removed"})
}

func (h *Handler) GetActivities(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	activities, err := h.service.GetActivities(c.Request.Context(), cl.OrgID, id)
	if err != nil {
		httpx.Error(c, err, "failed to get activities")
		return
	}
	c.JSON(http.StatusOK, gin.H{"activities": activities})
}

func (h *Handler) ListLabels(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	labels, err := h.service.ListLabels(c.Request.Context(), cl.OrgID)
	if err != nil {
		httpx.Error(c, err, "failed to list labels")
		return
	}
	c.JSON(http.StatusOK, gin.H{"labels": labels})
}

func (h *Handler) CreateLabel(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	var req struct {
		Name  string `json:"name" binding:"required"`
		Color string `json:"color"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	label, err := h.service.CreateLabel(c.Request.Context(), cl.OrgID, req.Name, req.Color)
	if err != nil {
		httpx.Error(c, err, "failed to create label")
		return
	}
	c.JSON(http.StatusCreated, label)
}

func (h *Handler) ListWatchers(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	watchers, err := h.service.ListWatchers(c.Request.Context(), cl.OrgID, id)
	if err != nil {
		httpx.Error(c, err, "failed to list watchers")
		return
	}
	c.JSON(http.StatusOK, gin.H{"users": watchers})
}

// AddWatcher defaults to the caller, so "follow this task" needs no body.
func (h *Handler) AddWatcher(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	// Following yourself is always allowed. Putting somebody else on a task
	// follows the org chart, exactly like assigning work to them — otherwise
	// any member could sign anybody up for every notification on any task.
	target := cl.UserID
	var req struct {
		UserID string `json:"userId" binding:"omitempty,uuid"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.UserID != "" {
		parsed, err := uuid.Parse(req.UserID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
			return
		}
		target = parsed
	}

	ctx := c.Request.Context()
	if target != cl.UserID {
		mayAdd, err := h.service.MayAssign(ctx, cl.OrgID, cl.UserID, target,
			auth.GetUserFromContext(c).Can(auth.PermTasksAll))
		if err != nil {
			httpx.Error(c, err, "failed to add watcher")
			return
		}
		if !mayAdd {
			httpx.Error(c, apperrors.New(apperrors.CodeForbidden,
				"you can only add yourself or somebody on a team you manage"), "access denied")
			return
		}
	}

	added, err := h.service.AddWatcher(ctx, cl.OrgID, id, target, cl.UserID)
	if err != nil {
		httpx.Error(c, err, "failed to add watcher")
		return
	}
	if added {
		h.service.NotifyAddedToTask(ctx, cl.OrgID, id, target, cl.UserID)
	}
	c.JSON(http.StatusOK, gin.H{"message": "watching"})
}

func (h *Handler) RemoveWatcher(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	userID, ok := pathUUID(c, "userId")
	if !ok {
		return
	}
	// Symmetric with adding: you can always take yourself off, and you can take
	// off anybody you could have put on. Leaving this self-service only meant
	// somebody could be added to a task and then nobody but themselves could
	// undo it.
	ctx := c.Request.Context()
	if userID != cl.UserID {
		mayRemove, err := h.service.MayAssign(ctx, cl.OrgID, cl.UserID, userID,
			auth.GetUserFromContext(c).Can(auth.PermTasksAll))
		if err != nil {
			httpx.Error(c, err, "failed to remove watcher")
			return
		}
		if !mayRemove {
			c.JSON(http.StatusForbidden, gin.H{
				"error": "you can only take yourself off, or somebody on a team you manage",
			})
			return
		}
	}
	if err := h.service.RemoveWatcher(ctx, cl.OrgID, id, userID); err != nil {
		httpx.Error(c, err, "failed to remove watcher")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "no longer watching"})
}
