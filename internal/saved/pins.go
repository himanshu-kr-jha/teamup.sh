package saved

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// Kinds of thing that can be pinned to the sidebar.
var pinKinds = map[string]bool{"conversation": true, "channel": true, "project": true, "view": true}

// MaxPins bounds the sidebar's list: it is a short list at the top of it.
const MaxPins = 50

// Pin is one pinned thing, as its owner's sidebar shows it.
type Pin struct {
	ID     uuid.UUID `json:"id"`
	Kind   string    `json:"kind"`
	ItemID uuid.UUID `json:"itemId"`
	Label  string    `json:"label"`
	// ChannelType is a conversation's kind (group, dm, self, announcement...),
	// for the mark beside it.
	ChannelType string `json:"channelType,omitempty"`
	// Key is a project's key (PHO), which the task board's address names it by.
	Key       string    `json:"key,omitempty"`
	Position  int       `json:"position"`
	CreatedAt time.Time `json:"createdAt"`
}

// pinnedLabel says what the caller calls a pinned thing, and whether they may
// open it at all.
func (s *Service) pinnedLabel(ctx context.Context, orgID, userID uuid.UUID, kind string, id uuid.UUID) (label, channelType string, ok bool, err error) {
	var q string
	switch kind {
	case "conversation", "channel":
		// A direct message or notes to self is a conversation, anything else a
		// channel, so one place is never pinned twice under two kinds.
		which := `c.type IN ('dm', 'self')`
		if kind == "channel" {
			which = `c.type NOT IN ('dm', 'self')`
		}
		q = `SELECT ` + conversationName + `, c.type FROM channels c
			JOIN channel_members cm ON cm.channel_id = c.id AND cm.user_id = $2
			WHERE c.id = $1 AND c.org_id = $3 AND c.deleted_at IS NULL AND ` + which
	case "project":
		q = `SELECT name, key FROM projects WHERE id = $1 AND org_id = $3 AND deleted_at IS NULL AND $2::uuid IS NOT NULL`
	case "view":
		q = `SELECT name, '' FROM task_views WHERE id = $1 AND user_id = $2 AND org_id = $3`
	default:
		return "", "", false, nil
	}
	err = s.db.QueryRow(ctx, q, id, userID, orgID).Scan(&label, &channelType)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("check pin: %w", err)
	}
	return label, channelType, true, nil
}

// setExtra files what pinnedLabel read beside the name: a conversation's
// type or a project's key.
func (p *Pin) setExtra(extra string) {
	if p.Kind == "project" {
		p.Key = extra
	} else {
		p.ChannelType = extra
	}
}

// AddPin pins something to the end of the caller's list, or returns the pin
// already there. created says which.
func (s *Service) AddPin(ctx context.Context, orgID, userID uuid.UUID, kind string, itemID uuid.UUID) (*Pin, bool, error) {
	kind = strings.TrimSpace(kind)
	if !pinKinds[kind] {
		return nil, false, apperrors.New(apperrors.CodeBadRequest, "only a conversation, a channel, a project or a saved view can be pinned")
	}
	label, chType, ok, err := s.pinnedLabel(ctx, orgID, userID, kind, itemID)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, errNotFound
	}
	p := &Pin{Kind: kind, ItemID: itemID, Label: label}
	p.setExtra(chType)
	var created bool
	err = s.db.QueryRow(ctx, `
		WITH mine AS (
			SELECT COUNT(*) AS n, COALESCE(MAX(position), 0) AS last FROM pins WHERE org_id = $1 AND user_id = $2
		), ins AS (
			INSERT INTO pins (org_id, user_id, kind, item_id, position)
			SELECT $1, $2, $3, $4, mine.last + 1 FROM mine WHERE mine.n < $5
			ON CONFLICT (user_id, kind, item_id) DO NOTHING
			RETURNING id, position, created_at, true AS created
		)
		SELECT id, position, created_at, created FROM ins
		UNION ALL
		SELECT id, position, created_at, false FROM pins
		WHERE org_id = $1 AND user_id = $2 AND kind = $3 AND item_id = $4 AND NOT EXISTS (SELECT 1 FROM ins)
	`, orgID, userID, kind, itemID, MaxPins).Scan(&p.ID, &p.Position, &p.CreatedAt, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, apperrors.New(apperrors.CodeValidation, fmt.Sprintf("you can pin at most %d things: unpin some first", MaxPins))
	}
	if err != nil {
		return nil, false, fmt.Errorf("pin: %w", err)
	}
	if created {
		s.changed(userID, protocol.TypePinsChanged)
	}
	return p, created, nil
}

// Pins is the caller's pinned things in their order, leaving out anything
// they can no longer open.
func (s *Service) Pins(ctx context.Context, orgID, userID uuid.UUID) ([]Pin, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, kind, item_id, position, created_at FROM pins
		WHERE org_id = $1 AND user_id = $2 ORDER BY position, created_at, id`, orgID, userID)
	if err != nil {
		return nil, fmt.Errorf("list pins: %w", err)
	}
	var all []Pin
	for rows.Next() {
		var p Pin
		if err := rows.Scan(&p.ID, &p.Kind, &p.ItemID, &p.Position, &p.CreatedAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan pin: %w", err)
		}
		all = append(all, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list pins: %w", err)
	}
	out := make([]Pin, 0, len(all))
	for _, p := range all {
		label, chType, ok, err := s.pinnedLabel(ctx, orgID, userID, p.Kind, p.ItemID)
		if err != nil {
			s.logger.Warn().Err(err).Msg("could not check a pin")
			continue
		}
		if !ok {
			continue
		}
		p.Label = label
		p.setExtra(chType)
		out = append(out, p)
	}
	return out, nil
}

// Unpin takes something off the caller's list.
func (s *Service) Unpin(ctx context.Context, orgID, userID, id uuid.UUID) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM pins WHERE id = $1 AND org_id = $2 AND user_id = $3`, id, orgID, userID)
	if err != nil {
		return fmt.Errorf("unpin: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	s.changed(userID, protocol.TypePinsChanged)
	return nil
}

// ReorderPins puts the caller's pins in the order given. Every id must be one
// of theirs; those left out keep their place after the ones named.
func (s *Service) ReorderPins(ctx context.Context, orgID, userID uuid.UUID, ids []uuid.UUID) error {
	// A pin named twice keeps the first place it is named in.
	ids = dedupe(ids)
	if len(ids) == 0 || len(ids) > MaxPins {
		return apperrors.New(apperrors.CodeBadRequest, "say the order of your pins")
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("reorder pins: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op once committed

	var mine int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM pins WHERE org_id = $1 AND user_id = $2 AND id = ANY($3)`,
		orgID, userID, ids).Scan(&mine); err != nil {
		return fmt.Errorf("reorder pins: %w", err)
	}
	if mine != len(ids) {
		return errNotFound
	}
	if _, err := tx.Exec(ctx, `
		WITH wanted AS (SELECT id, ord FROM UNNEST($3::uuid[]) WITH ORDINALITY AS w(id, ord)),
		ranked AS (
			SELECT p.id, ROW_NUMBER() OVER (ORDER BY COALESCE(w.ord, 1000000 + p.position), p.created_at) AS n
			FROM pins p LEFT JOIN wanted w ON w.id = p.id
			WHERE p.org_id = $1 AND p.user_id = $2
		)
		UPDATE pins SET position = ranked.n FROM ranked WHERE pins.id = ranked.id`, orgID, userID, ids); err != nil {
		return fmt.Errorf("reorder pins: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("reorder pins: %w", err)
	}
	s.changed(userID, protocol.TypePinsChanged)
	return nil
}

func dedupe(ids []uuid.UUID) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	out := ids[:0:0]
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
