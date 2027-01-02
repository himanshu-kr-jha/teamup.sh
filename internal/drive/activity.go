package drive

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// What was done to a file or folder, by whom (drive_activity, migration
// 0120). A person's Recent is the files they did any of it to lately; a
// file's details pane shows its history.

// Activity actions.
const (
	ActUploaded = "uploaded"
	ActCreated  = "created"
	ActRenamed  = "renamed"
	ActMoved    = "moved"
	ActShared   = "shared"
	ActSent     = "sent"
	ActTrashed  = "trashed"
	ActRestored = "restored"
	ActOpened   = "opened"
)

// openedAgainAfter is how long after opening a file opening it again is a
// new line in its history; opening it again sooner only moves it up Recent.
const openedAgainAfter = 10 * time.Minute

// MaxRecent is the most Recent and Starred list.
const MaxRecent = 50

// recentFor is how far back Recent looks.
const recentFor = 30 * 24 * time.Hour

// MaxActivity is the most lines a file's history answers.
const MaxActivity = 50

// Event is one line of an item's history.
type Event struct {
	Action    string    `json:"action"`
	ActorName string    `json:"actorName"`
	Detail    string    `json:"detail"`
	At        time.Time `json:"at"`
}

// record writes one line of an item's history in the transaction of the
// change it describes.
func record(ctx context.Context, q querier, orgID, itemID, actorID uuid.UUID, action, detail string) error {
	if len(detail) > 255 {
		detail = detail[:255]
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO drive_activity (org_id, item_id, actor_id, action, detail) VALUES ($1, $2, $3, $4, $5)`,
		orgID, itemID, actorID, action, detail); err != nil {
		return fmt.Errorf("drive: record activity: %w", err)
	}
	return nil
}

// recordOpened notes that somebody opened a file: a new line unless they
// opened it in the last few minutes, when that line is only moved up. It is
// best effort; opening the file never fails for it.
func (s *Service) recordOpened(ctx context.Context, orgID, itemID, userID uuid.UUID) {
	tag, err := s.db.Exec(ctx, `
		UPDATE drive_activity SET created_at = NOW()
		WHERE id = (SELECT id FROM drive_activity
		            WHERE item_id = $1 AND actor_id = $2 AND action = 'opened' AND created_at > NOW() - $3::interval
		            ORDER BY created_at DESC LIMIT 1)`, itemID, userID, openedAgainAfter.String())
	if err == nil && tag.RowsAffected() == 0 {
		err = record(ctx, s.db, orgID, itemID, userID, ActOpened, "")
	}
	if err != nil {
		s.logger.Warn().Err(err).Msg("drive: could not note a file opened")
	}
}

// Activity answers the history of an item the caller may see, newest first.
func (s *Service) Activity(ctx context.Context, orgID, userID, id uuid.UUID) ([]Event, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	if _, err := visible(ctx, s.db, orgID, userID, id, false); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `
		SELECT a.action, COALESCE(u.name, ''), a.detail, a.created_at
		FROM drive_activity a LEFT JOIN users u ON u.id = a.actor_id
		WHERE a.item_id = $1 AND a.org_id = $2
		ORDER BY a.created_at DESC, a.id DESC LIMIT $3`, id, orgID, MaxActivity)
	if err != nil {
		return nil, fmt.Errorf("drive: read activity: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
		var e Event
		err := r.Scan(&e.Action, &e.ActorName, &e.Detail, &e.At)
		return e, err
	})
	if err != nil {
		return nil, fmt.Errorf("drive: read activity: %w", err)
	}
	return out, nil
}

// PlaceItem is an item in Recent or Starred, with the folders it is in.
type PlaceItem = SearchItem

// Recent answers the files the caller opened or changed in the last 30
// days that they may still see and are not in the trash, newest first.
func (s *Service) Recent(ctx context.Context, orgID, userID uuid.UUID) ([]PlaceItem, error) {
	return s.place(ctx, orgID, userID, `
		JOIN (SELECT item_id, MAX(created_at) AS at FROM drive_activity
		      WHERE actor_id = $2 AND org_id = $1 AND created_at > $3
		      GROUP BY item_id) mine ON mine.item_id = i.id
		WHERE i.kind = 'file'`, "mine.at DESC", time.Now().Add(-recentFor))
}

// Starred answers the caller's starred files and folders that they may
// still see and are not in the trash, the latest starred first.
func (s *Service) Starred(ctx context.Context, orgID, userID uuid.UUID) ([]PlaceItem, error) {
	return s.place(ctx, orgID, userID, `
		JOIN drive_stars st ON st.item_id = i.id AND st.user_id = $2
		WHERE true`, "st.created_at DESC")
}

// place lists items joined as join says, kept to what the caller may see.
// join may use $1 (the organization), $2 (the caller) and $3 on, the extra
// arguments.
func (s *Service) place(ctx context.Context, orgID, userID uuid.UUID, join, order string, extra ...any) ([]PlaceItem, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	sql := `SELECT` + rowColumns + rowFrom + join + `
		AND i.org_id = $1 AND i.parent_id IS NOT NULL AND i.trashed_at IS NULL
		AND ` + seenBy("i", "$2") + `
		ORDER BY ` + order + `, i.id LIMIT ` + fmt.Sprintf("$%d", 3+len(extra))
	args := append(append([]any{orgID, userID}, extra...), MaxRecent)
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("drive: list place: %w", err)
	}
	var found []*row
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("drive: list place: %w", err)
		}
		found = append(found, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("drive: list place: %w", err)
	}
	paths, err := resolvePaths(ctx, s.db, orgID, userID, found)
	if err != nil {
		return nil, err
	}
	if err := s.decorate(ctx, userID, found); err != nil {
		return nil, err
	}
	out := make([]PlaceItem, 0, len(found))
	for _, r := range found {
		if roleOf(r, userID) == "" {
			continue
		}
		out = append(out, SearchItem{Item: r.item(userID), Path: paths[r.ID]})
	}
	return out, nil
}

// SetStar stars or unstars an item for the caller alone. Only an item they
// may see can be starred; anything else is not found.
func (s *Service) SetStar(ctx context.Context, orgID, userID, id uuid.UUID, on bool) error {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return err
	}
	if !on {
		_, err := s.db.Exec(ctx, `DELETE FROM drive_stars WHERE user_id = $1 AND item_id = $2 AND org_id = $3`, userID, id, orgID)
		if err != nil {
			return fmt.Errorf("drive: unstar: %w", err)
		}
		return nil
	}
	it, err := visible(ctx, s.db, orgID, userID, id, false)
	if err != nil {
		return err
	}
	if it.isRoot() {
		return errNotFound
	}
	if _, err := s.db.Exec(ctx, `
		INSERT INTO drive_stars (user_id, item_id, org_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		userID, id, orgID); err != nil {
		return fmt.Errorf("drive: star: %w", err)
	}
	return nil
}

// decorate fills what a list shows beside each item for the caller: whether
// they starred it, and how many files a folder holds.
func (s *Service) decorate(ctx context.Context, userID uuid.UUID, items []*row) error {
	if len(items) == 0 {
		return nil
	}
	ids := idsOf(items)
	rows, err := s.db.Query(ctx, `
		SELECT i.id,
		       EXISTS (SELECT 1 FROM drive_stars st WHERE st.item_id = i.id AND st.user_id = $2),
		       CASE WHEN i.kind = 'folder'
		            THEN (SELECT COUNT(*) FROM drive_items f WHERE f.parent_id = i.id AND f.kind = 'file' AND f.trashed_at IS NULL)
		       END
		FROM drive_items i WHERE i.id = ANY($1)`, ids, userID)
	if err != nil {
		return fmt.Errorf("drive: read stars and counts: %w", err)
	}
	type extra struct {
		starred bool
		count   *int
	}
	got := map[uuid.UUID]extra{}
	for rows.Next() {
		var id uuid.UUID
		var e extra
		if err := rows.Scan(&id, &e.starred, &e.count); err != nil {
			rows.Close()
			return fmt.Errorf("drive: read stars and counts: %w", err)
		}
		got[id] = e
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("drive: read stars and counts: %w", err)
	}
	for _, it := range items {
		e := got[it.ID]
		it.Starred, it.FileCount = e.starred, e.count
	}
	return nil
}
