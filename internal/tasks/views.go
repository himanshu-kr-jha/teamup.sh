package tasks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// A saved view is somebody's own named board: the filters and display choices
// they picked, kept so they come back with one click. Nobody else sees it.
// The config is the board's own JSON; the server only bounds it.

const (
	// MaxTaskViews is how many views one person may keep.
	MaxTaskViews = 20
	// MaxTaskViewName is the longest name, in characters.
	MaxTaskViewName = 60
	// MaxTaskViewConfig is the largest config, in bytes.
	MaxTaskViewConfig = 8 << 10
)

// The sentences a person is told when a view cannot be kept.
const (
	viewNameTaken = "You already have a view with that name."
	viewsFull     = "You can keep at most 20 views."
)

// TaskView is one saved view.
type TaskView struct {
	ID        uuid.UUID       `json:"id"`
	Name      string          `json:"name"`
	Config    json.RawMessage `json:"config"`
	Position  int             `json:"position"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

const taskViewColumns = `id, name, config, position, created_at, updated_at`

func scanTaskView(row pgx.Row) (*TaskView, error) {
	var v TaskView
	var config []byte
	if err := row.Scan(&v.ID, &v.Name, &config, &v.Position, &v.CreatedAt, &v.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperrors.ErrNotFound
		}
		return nil, err
	}
	v.Config = config
	return &v, nil
}

// cleanViewName trims a name and checks its length.
func cleanViewName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", apperrors.Field(apperrors.CodeValidation, "name", "Give the view a name.")
	}
	if utf8.RuneCountInString(name) > MaxTaskViewName {
		return "", apperrors.Field(apperrors.CodeValidation, "name",
			fmt.Sprintf("A view's name is at most %d characters.", MaxTaskViewName))
	}
	return name, nil
}

// checkViewConfig accepts a JSON object of bounded size.
func checkViewConfig(config json.RawMessage) error {
	if len(config) > MaxTaskViewConfig {
		return apperrors.Field(apperrors.CodeValidation, "config", "That view holds too much to save.")
	}
	trimmed := bytes.TrimSpace(config)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return apperrors.Field(apperrors.CodeValidation, "config", "A view's config must be a JSON object.")
	}
	return nil
}

// isNameTaken says whether err is the unique name index refusing a row.
func isNameTaken(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "idx_task_views_user_name"
}

// ListTaskViews is the caller's own views, in their order.
func (s *Service) ListTaskViews(ctx context.Context, orgID, userID uuid.UUID) ([]TaskView, error) {
	rows, err := s.db.Query(ctx, `SELECT `+taskViewColumns+` FROM task_views
		WHERE org_id = $1 AND user_id = $2 ORDER BY position, created_at, id`, orgID, userID)
	if err != nil {
		return nil, fmt.Errorf("list task views: %w", err)
	}
	defer rows.Close()
	views := []TaskView{}
	for rows.Next() {
		v, err := scanTaskView(rows)
		if err != nil {
			return nil, fmt.Errorf("scan task view: %w", err)
		}
		views = append(views, *v)
	}
	return views, rows.Err()
}

// CreateTaskView keeps a new view at the end of the caller's.
func (s *Service) CreateTaskView(ctx context.Context, orgID, userID uuid.UUID, name string, config json.RawMessage) (*TaskView, error) {
	name, err := cleanViewName(name)
	if err != nil {
		return nil, err
	}
	if err := checkViewConfig(config); err != nil {
		return nil, err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// One person's views are counted and added one at a time, so two saves at
	// once cannot both be the twentieth.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('task_views:' || $1::text, 0))`, userID); err != nil {
		return nil, fmt.Errorf("lock task views: %w", err)
	}
	var count, next int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*), COALESCE(MAX(position), 0) + 1 FROM task_views
		WHERE org_id = $1 AND user_id = $2`, orgID, userID).Scan(&count, &next); err != nil {
		return nil, fmt.Errorf("count task views: %w", err)
	}
	if count >= MaxTaskViews {
		return nil, apperrors.New(apperrors.CodeConflict, viewsFull)
	}
	v, err := scanTaskView(tx.QueryRow(ctx, `INSERT INTO task_views (org_id, user_id, name, config, position)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+taskViewColumns, orgID, userID, name, []byte(config), next))
	if isNameTaken(err) {
		return nil, apperrors.New(apperrors.CodeConflict, viewNameTaken)
	}
	if err != nil {
		return nil, fmt.Errorf("create task view: %w", err)
	}
	return v, tx.Commit(ctx)
}

// UpdateTaskView renames a view or replaces its config. Somebody else's view
// is not found.
func (s *Service) UpdateTaskView(ctx context.Context, orgID, userID, id uuid.UUID, name *string, config json.RawMessage) (*TaskView, error) {
	var newName any
	if name != nil {
		cleaned, err := cleanViewName(*name)
		if err != nil {
			return nil, err
		}
		newName = cleaned
	}
	var newConfig any
	if config != nil {
		if err := checkViewConfig(config); err != nil {
			return nil, err
		}
		newConfig = []byte(config)
	}
	v, err := scanTaskView(s.db.QueryRow(ctx, `UPDATE task_views
		SET name = COALESCE($4, name), config = COALESCE($5::jsonb, config), updated_at = NOW()
		WHERE id = $1 AND org_id = $2 AND user_id = $3 RETURNING `+taskViewColumns,
		id, orgID, userID, newName, newConfig))
	if isNameTaken(err) {
		return nil, apperrors.New(apperrors.CodeConflict, viewNameTaken)
	}
	return v, err
}

// DeleteTaskView forgets a view. Somebody else's view is not found.
func (s *Service) DeleteTaskView(ctx context.Context, orgID, userID, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM task_views WHERE id = $1 AND org_id = $2 AND user_id = $3`, id, orgID, userID)
	if err != nil {
		return fmt.Errorf("delete task view: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperrors.ErrNotFound
	}
	return nil
}

func registerViewRoutes(rg *gin.RouterGroup, h *Handler) {
	rg.GET("/tasks/views", h.ListTaskViews)
	rg.POST("/tasks/views", h.CreateTaskView)
	rg.PATCH("/tasks/views/:viewId", h.UpdateTaskView)
	rg.DELETE("/tasks/views/:viewId", h.DeleteTaskView)
}

func (h *Handler) ListTaskViews(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	views, err := h.service.ListTaskViews(c.Request.Context(), cl.OrgID, cl.UserID)
	if err != nil {
		httpx.Error(c, err, "failed to list views")
		return
	}
	c.JSON(http.StatusOK, gin.H{"views": views})
}

func (h *Handler) CreateTaskView(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	var req struct {
		Name   string          `json:"name"`
		Config json.RawMessage `json:"config"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	v, err := h.service.CreateTaskView(c.Request.Context(), cl.OrgID, cl.UserID, req.Name, req.Config)
	if err != nil {
		httpx.Error(c, err, "failed to save view")
		return
	}
	c.JSON(http.StatusCreated, v)
}

func (h *Handler) UpdateTaskView(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "viewId")
	if !ok {
		return
	}
	var req struct {
		Name   *string         `json:"name"`
		Config json.RawMessage `json:"config"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}
	// A config of null is no change, like a config left out.
	if bytes.Equal(bytes.TrimSpace(req.Config), []byte("null")) {
		req.Config = nil
	}
	v, err := h.service.UpdateTaskView(c.Request.Context(), cl.OrgID, cl.UserID, id, req.Name, req.Config)
	if err != nil {
		httpx.Error(c, err, "failed to save view")
		return
	}
	c.JSON(http.StatusOK, v)
}

func (h *Handler) DeleteTaskView(c *gin.Context) {
	cl, ok := callerFrom(c)
	if !ok {
		return
	}
	id, ok := pathUUID(c, "viewId")
	if !ok {
		return
	}
	if err := h.service.DeleteTaskView(c.Request.Context(), cl.OrgID, cl.UserID, id); err != nil {
		httpx.Error(c, err, "failed to delete view")
		return
	}
	c.Status(http.StatusNoContent)
}
