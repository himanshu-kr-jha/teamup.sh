package tasks

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/httpx"
)

// TaskHit is a task as a search result shows it: what it is called, its key,
// where it stands and who holds it.
type TaskHit struct {
	ID           uuid.UUID `json:"id"`
	Key          string    `json:"key,omitempty"`
	Title        string    `json:"title"`
	Status       string    `json:"status"`
	AssigneeName string    `json:"assigneeName,omitempty"`
	ProjectName  string    `json:"projectName,omitempty"`
}

// Tasks found per search: the default, and the most a caller may ask for.
const (
	defaultFoundTasks = 10
	maxFoundTasks     = 25
)

// FindTasks finds tasks by title or key for a search box: every word, in any
// order, the board's own rule (filterWhere). Open work comes first, the
// caller's own first among it, then the most recently changed.
//
// It is one statement that reads what a result row shows. The search box
// used to ask the board's query, which numbers every matching task within its
// column and then loads labels and abilities for each, and at 1,000 users that
// was one of the two most expensive requests the box made (load test, 28 Dec
// 2026).
func (s *Service) FindTasks(ctx context.Context, orgID, viewer uuid.UUID, text string, limit int) ([]TaskHit, error) {
	hits := []TaskHit{}
	if strings.TrimSpace(text) == "" {
		return hits, nil
	}
	query, args := findTasksQuery(orgID, viewer, text, limit)
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("find tasks: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var h TaskHit
		if err := rows.Scan(&h.ID, &h.Key, &h.Title, &h.Status, &h.AssigneeName, &h.ProjectName); err != nil {
			return nil, fmt.Errorf("scan found task: %w", err)
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// findTasksQuery is the statement FindTasks runs and its arguments.
func findTasksQuery(orgID, viewer uuid.UUID, text string, limit int) (string, []any) {
	where, args := filterWhere(orgID, Filters{Search: text})
	args = append(args, viewer, limit)
	return `
		SELECT t.id, COALESCE(t.task_key, ''), t.title, t.status,
		       COALESCE(asg.name, ''), COALESCE(prj.name, '')
		FROM tasks t
		LEFT JOIN users asg ON asg.id = t.assignee_id
		LEFT JOIN projects prj ON prj.id = t.project_id
		WHERE ` + strings.Join(where, " AND ") + fmt.Sprintf(`
		ORDER BY t.status = 'done', t.assignee_id IS DISTINCT FROM $%d, t.updated_at DESC, t.id
		LIMIT $%d`, len(args)-1, len(args)), args
}

// FindTasks answers GET /tasks/find?q=...&limit=...
func (h *Handler) FindTasks(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	limit := defaultFoundTasks
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid limit"})
			return
		}
		limit = min(n, maxFoundTasks)
	}
	hits, err := h.service.FindTasks(c.Request.Context(), cl.OrgID, cl.UserID, c.Query("q"), limit)
	if err != nil {
		httpx.Error(c, err, "failed to find tasks")
		return
	}
	c.JSON(http.StatusOK, gin.H{"tasks": hits})
}
