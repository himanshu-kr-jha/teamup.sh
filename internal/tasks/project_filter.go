package tasks

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/httpx"
)

// MaxProjectFilter bounds how many projects one request may narrow to.
const MaxProjectFilter = 50

// projectNone is the projectId value that means tasks in no project.
const projectNone = "none"

// ProjectFilter narrows tasks to some projects, to tasks in no project, or
// both. The zero value narrows nothing.
type ProjectFilter struct {
	IDs       []uuid.UUID
	NoProject bool
}

// Active says whether the filter narrows anything.
func (p ProjectFilter) Active() bool { return len(p.IDs) > 0 || p.NoProject }

// where is the condition on col for this filter, its arguments numbered from
// next, with the arguments to append. Empty when the filter narrows nothing.
func (p ProjectFilter) where(col string, next int) (string, []any) {
	switch {
	case len(p.IDs) > 0 && p.NoProject:
		return fmt.Sprintf("(%s = ANY($%d::uuid[]) OR %s IS NULL)", col, next, col), []any{p.IDs}
	case len(p.IDs) > 0:
		return fmt.Sprintf("%s = ANY($%d::uuid[])", col, next), []any{p.IDs}
	case p.NoProject:
		return col + " IS NULL", nil
	}
	return "", nil
}

// and is where as a clause to add after other conditions: " AND ..." or empty.
func (p ProjectFilter) and(col string, next int) (string, []any) {
	clause, args := p.where(col, next)
	if clause == "" {
		return "", nil
	}
	return " AND " + clause, args
}

// readProjectFilter reads projectId, which may repeat, and whose value none
// means tasks in no project. Every id must be a live project of the caller's
// organization: a filter that quietly matched nothing would hide the mistake
// behind an empty board.
func readProjectFilter(c *gin.Context, svc *Service, orgID uuid.UUID) (ProjectFilter, bool) {
	var f ProjectFilter
	values := c.QueryArray("projectId")
	bad := func(msg string) (ProjectFilter, bool) {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return ProjectFilter{}, false
	}
	if len(values) > MaxProjectFilter {
		return bad(fmt.Sprintf("at most %d projects", MaxProjectFilter))
	}
	seen := map[uuid.UUID]bool{}
	for _, raw := range values {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if raw == projectNone {
			f.NoProject = true
			continue
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			return bad("invalid projectId")
		}
		if !seen[id] {
			seen[id] = true
			f.IDs = append(f.IDs, id)
		}
	}
	if len(f.IDs) > 0 {
		known, err := svc.countProjects(c.Request.Context(), orgID, f.IDs)
		if err != nil {
			httpx.Error(c, err, "failed to read projects")
			return ProjectFilter{}, false
		}
		if known != len(f.IDs) {
			return bad("unknown project")
		}
	}
	return f, true
}

// countProjects is how many of ids are live projects of the organization.
func (s *Service) countProjects(ctx context.Context, orgID uuid.UUID, ids []uuid.UUID) (int, error) {
	var n int
	err := s.db.QueryRow(ctx,
		`SELECT COUNT(*) FROM projects WHERE org_id = $1 AND id = ANY($2) AND deleted_at IS NULL`,
		orgID, ids).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count projects: %w", err)
	}
	return n, nil
}
