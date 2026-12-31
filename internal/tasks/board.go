package tasks

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The board's columns, in the order it draws them. Every board answer carries
// a total for each, zero included, so a column never has to guess.
var boardStatuses = []string{"todo", "in_progress", "in_review", "blocked", "done"}

const (
	// MaxBoardPage bounds one column of one answer, however often "Show more"
	// was pressed: the old cap on the whole list.
	MaxBoardPage = maxListedTasks
	// MaxBoardIncluded bounds how many moved cards a board may ask to keep.
	MaxBoardIncluded = 100
)

// BoardPage says how much of each column to send.
type BoardPage struct {
	// PerStatus is how many tasks of each status, at most.
	PerStatus int
	// For overrides PerStatus for some statuses: a column shown further.
	For map[string]int
	// Include are tasks to send wherever they fall, as long as they match the
	// filters: cards the board just moved into a column it has not loaded to
	// the end, which would otherwise vanish from it on the next refresh.
	Include []uuid.UUID
}

// Board is one page of each column and how many tasks each column has in all.
type Board struct {
	Tasks  []Task         `json:"tasks"`
	Totals map[string]int `json:"totals"`
	// Updated is how many tasks of each column the viewer has unread news
	// about, loaded or not, so a column can say "2 updated" and the board can
	// tell when some are not in view at all.
	Updated map[string]int `json:"updated"`
}

// ownRank orders the viewer's own work first, as the board draws it on a board
// of everybody's work: assigned to them (or raised by them with nobody on it),
// then followed, then everybody else's. Empty when every task is theirs anyway.
func ownRank(f Filters, args []any) (string, []any) {
	if f.Viewer == nil || f.Mine != nil {
		return "", args
	}
	args = append(args, *f.Viewer)
	n := len(args)
	return fmt.Sprintf(`CASE
			WHEN t.assignee_id = $%d OR (t.reporter_id = $%d AND t.assignee_id IS NULL) THEN 0
			WHEN EXISTS (SELECT 1 FROM task_watchers tw WHERE tw.task_id = t.id AND tw.user_id = $%d) THEN 1
			ELSE 2 END, `, n, n, n), args
}

// ListBoard answers one page of each column of the board, in the order the
// board shows it, with each column's total over every task that matches the
// filters. A longer page always starts with the shorter one, so "Show more"
// only ever adds cards below the ones already shown.
func (s *Service) ListBoard(ctx context.Context, orgID uuid.UUID, f Filters, p BoardPage) (*Board, error) {
	where, args := filterWhere(orgID, f)
	// What the viewer has not read about comes first in every column, on any
	// page and in any order: news beyond "Show more" was news nobody found.
	news, updated := "", "0"
	if f.Viewer != nil {
		args = append(args, *f.Viewer)
		unread := unreadBy(len(args))
		news = "(" + unread + ") DESC, "
		updated = "COUNT(*) FILTER (WHERE " + unread + ") OVER (PARTITION BY t.status)"
	}
	rank, args := ownRank(f, args)

	// Each column's page size: the default, or what it was shown to.
	args = append(args, p.PerStatus)
	limit := fmt.Sprintf("$%d::int", len(args))
	if len(p.For) > 0 {
		cases := []string{}
		for _, status := range boardStatuses {
			if n, ok := p.For[status]; ok {
				args = append(args, status, n)
				cases = append(cases, fmt.Sprintf("WHEN $%d::text THEN $%d::int", len(args)-1, len(args)))
			}
		}
		limit = "CASE m.status " + strings.Join(cases, " ") + " ELSE " + limit + " END"
	}
	include := p.Include
	if include == nil {
		include = []uuid.UUID{}
	}
	args = append(args, include)
	included := len(args)
	args = append(args, boardStatuses)
	columnOrder := len(args)

	// One pass numbers every matching task within its column and counts the
	// column; only the page and the included cards are then joined to the rest
	// of what a card shows.
	query := `WITH matching AS (
		SELECT t.id, t.status,
		       ROW_NUMBER() OVER (PARTITION BY t.status
		                          ORDER BY ` + news + rank + sortOrder(f.Sort) + `COALESCE(t.position, 0), t.created_at DESC, t.id) AS rn,
		       COUNT(*) OVER (PARTITION BY t.status) AS total,
		       ` + updated + ` AS updated
		FROM tasks t WHERE ` + strings.Join(where, " AND ") + `
	)` + taskFields + `, m.total, m.updated` + taskJoins + `
	JOIN matching m ON m.id = t.id
	WHERE m.rn <= ` + limit + fmt.Sprintf(` OR t.id = ANY($%d)
	ORDER BY array_position($%d::text[], m.status), m.rn`, included, columnOrder)

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list board: %w", err)
	}
	defer rows.Close()

	board := &Board{Tasks: []Task{}, Totals: map[string]int{}, Updated: map[string]int{}}
	for _, status := range boardStatuses {
		board.Totals[status] = 0
		board.Updated[status] = 0
	}
	for rows.Next() {
		var total, updated int
		t, err := scanTask(withTotal{rows, []any{&total, &updated}})
		if err != nil {
			return nil, fmt.Errorf("scan board task: %w", err)
		}
		board.Totals[t.Status] = total
		board.Updated[t.Status] = updated
		board.Tasks = append(board.Tasks, *t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	board.Tasks, err = s.describe(ctx, orgID, f, board.Tasks)
	if err != nil {
		return nil, err
	}
	return board, nil
}

// withTotal reads a task row that ends in its column's counts.
type withTotal struct {
	pgx.Rows
	counts []any
}

func (w withTotal) Scan(dest ...any) error {
	return w.Rows.Scan(append(dest, w.counts...)...)
}
