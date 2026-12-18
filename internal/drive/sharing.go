package drive

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Sharing (stage 4): who an item is shared with, changing that, and what has
// been shared with the caller.

// NotifyShared is the kind of the notification a person gets when something
// is shared with them.
const NotifyShared = "drive.shared"

// Named is a person, team or folder by name.
type Named struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Grant is one person or team with access to an item: given on the item
// itself, or inherited from a folder above it.
type Grant struct {
	ID         uuid.UUID `json:"id"`
	User       *Named    `json:"user"`
	Team       *Named    `json:"team"`
	Role       string    `json:"role"`
	Inherited  bool      `json:"inherited"`
	FromFolder *Named    `json:"fromFolder"`
}

// Sharing is who has access to an item besides its owner.
type Sharing struct {
	Owner      Named   `json:"owner"`
	LinkAccess string  `json:"linkAccess"`
	Grants     []Grant `json:"grants"`
}

// GrantInput is one grant as PUT /sharing takes it: a person or a team, and
// a role.
type GrantInput struct {
	UserID *uuid.UUID `json:"userId"`
	TeamID *uuid.UUID `json:"teamId"`
	Role   string     `json:"role"`
}

// SharedItem is an item in Shared with me: who shared it with the caller,
// and when.
type SharedItem struct {
	Item
	SharedByName string    `json:"sharedByName"`
	SharedAt     time.Time `json:"sharedAt"`
}

func badRequest(msg string) error { return apperrors.New(apperrors.CodeBadRequest, msg) }

// Sharing answers who has access to an item the caller may see.
func (s *Service) Sharing(ctx context.Context, orgID, userID, id uuid.UUID) (*Sharing, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	it, err := visible(ctx, s.db, orgID, userID, id, false)
	if err != nil {
		return nil, err
	}
	return sharingOf(ctx, s.db, orgID, it)
}

// ownerOf is who owns an item: its owner, or for a root with none, the
// person whose My files it is.
func ownerOf(it *row) *uuid.UUID {
	if it.OwnerID != nil {
		return it.OwnerID
	}
	if it.SpaceKind == "personal" {
		return it.SpaceUserID
	}
	return nil
}

// sharingOf reads an item's own grants and those of every folder above it,
// nearest first, leaving out the owner, deactivated people and deleted teams.
func sharingOf(ctx context.Context, q querier, orgID uuid.UUID, it *row) (*Sharing, error) {
	out := &Sharing{LinkAccess: it.LinkAccess, Grants: []Grant{}}
	owner := ownerOf(it)
	if owner != nil {
		out.Owner.ID = *owner
		if err := q.QueryRow(ctx, `SELECT name FROM users WHERE id = $1`, *owner).Scan(&out.Owner.Name); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("drive: read owner: %w", err)
		}
	}
	rows, err := q.Query(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id, name, 0 AS n FROM drive_items WHERE id = $1 AND org_id = $2
			UNION ALL
			SELECT d.id, d.parent_id, d.name, up.n + 1 FROM drive_items d JOIN up ON d.id = up.parent_id
			WHERE up.n < 1000
		)
		SELECT g.id, g.role, up.n, up.id, up.name,
		       u.id, COALESCE(u.name, ''), t.id, COALESCE(t.name, '')
		FROM drive_grants g
		JOIN up ON up.id = g.item_id
		LEFT JOIN users u ON u.id = g.user_id AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
		LEFT JOIN teams t ON t.id = g.team_id AND t.deleted_at IS NULL
		WHERE (u.id IS NOT NULL OR t.id IS NOT NULL)
		ORDER BY up.n, g.created_at, COALESCE(u.name, t.name), g.id`, it.ID, orgID)
	if err != nil {
		return nil, fmt.Errorf("drive: read sharing: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			g                  Grant
			depth              int
			folderID           uuid.UUID
			folderName         string
			uid, tid           *uuid.UUID
			userName, teamName string
		)
		if err := rows.Scan(&g.ID, &g.Role, &depth, &folderID, &folderName, &uid, &userName, &tid, &teamName); err != nil {
			return nil, fmt.Errorf("drive: read sharing: %w", err)
		}
		if uid != nil {
			if owner != nil && *uid == *owner {
				continue
			}
			g.User = &Named{ID: *uid, Name: userName}
		} else {
			g.Team = &Named{ID: *tid, Name: teamName}
		}
		if depth > 0 {
			g.Inherited = true
			g.FromFolder = &Named{ID: folderID, Name: folderName}
		}
		out.Grants = append(out.Grants, g)
	}
	return out, rows.Err()
}

// SetSharing replaces an item's own grants and sets its own link access, in
// one transaction, for an editor or the owner; the grants of the folders
// above it are never touched. Anything that is not a grant to an active
// member or a team of the organization refuses the whole request. A grant
// to the owner is dropped; the same person or team twice is one grant with
// the higher role. Somebody given access who had no grant of their own on
// the item is told.
func (s *Service) SetSharing(ctx context.Context, orgID, userID, id uuid.UUID, grants []GrantInput, linkAccess *string) (*Sharing, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	var (
		out   *Sharing
		it    *row
		added []uuid.UUID
	)
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		it, err = editable(ctx, tx, orgID, userID, id, true)
		if err != nil {
			return err
		}
		if linkAccess == nil || (*linkAccess != linkNone && *linkAccess != linkViewer) {
			return badRequest("Link access is none or viewer.")
		}
		if it.isRoot() {
			if it.SpaceKind == "personal" && len(grants) > 0 {
				return badRequest("My files cannot be shared. Share the folders and files in it.")
			}
			if *linkAccess != linkNone {
				return badRequest("The top of a space cannot be shared with a link.")
			}
		}

		users := map[uuid.UUID]string{}
		teams := map[uuid.UUID]string{}
		for _, g := range grants {
			if g.Role != RoleViewer && g.Role != RoleEditor {
				return badRequest("Each person or team is a viewer or an editor.")
			}
			switch {
			case g.UserID != nil && g.TeamID == nil:
				if rank(g.Role) > rank(users[*g.UserID]) {
					users[*g.UserID] = g.Role
				}
			case g.TeamID != nil && g.UserID == nil:
				if rank(g.Role) > rank(teams[*g.TeamID]) {
					teams[*g.TeamID] = g.Role
				}
			default:
				return badRequest("Each grant names one person or one team.")
			}
		}
		if owner := ownerOf(it); owner != nil {
			delete(users, *owner)
		}
		if err := checkGrantees(ctx, tx, orgID, users, teams); err != nil {
			return err
		}

		had := map[uuid.UUID]bool{}
		rows, err := tx.Query(ctx, `SELECT user_id FROM drive_grants WHERE item_id = $1 AND user_id IS NOT NULL`, it.ID)
		if err != nil {
			return fmt.Errorf("drive: read sharing: %w", err)
		}
		for rows.Next() {
			var u uuid.UUID
			if err := rows.Scan(&u); err != nil {
				rows.Close()
				return fmt.Errorf("drive: read sharing: %w", err)
			}
			had[u] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("drive: read sharing: %w", err)
		}

		userIDs, teamIDs := keys(users), keys(teams)
		// What is no longer granted goes; what stays keeps when and by whom
		// it was first given, so Shared with me keeps its order.
		if _, err := tx.Exec(ctx, `
			DELETE FROM drive_grants WHERE item_id = $1
			AND NOT (COALESCE(user_id = ANY($2), false) OR COALESCE(team_id = ANY($3), false))`, it.ID, userIDs, teamIDs); err != nil {
			return fmt.Errorf("drive: save sharing: %w", err)
		}
		for _, u := range userIDs {
			if _, err := tx.Exec(ctx, `
				INSERT INTO drive_grants (org_id, item_id, user_id, role, granted_by)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (item_id, user_id) WHERE user_id IS NOT NULL DO UPDATE SET role = EXCLUDED.role`,
				orgID, it.ID, u, users[u], userID); err != nil {
				return fmt.Errorf("drive: save sharing: %w", err)
			}
			if !had[u] {
				added = append(added, u)
			}
		}
		for _, t := range teamIDs {
			if _, err := tx.Exec(ctx, `
				INSERT INTO drive_grants (org_id, item_id, team_id, role, granted_by)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (item_id, team_id) WHERE team_id IS NOT NULL DO UPDATE SET role = EXCLUDED.role`,
				orgID, it.ID, t, teams[t], userID); err != nil {
				return fmt.Errorf("drive: save sharing: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE drive_items SET link_access = $2 WHERE id = $1`, it.ID, *linkAccess); err != nil {
			return fmt.Errorf("drive: save link access: %w", err)
		}
		it.LinkAccess = *linkAccess
		out, err = sharingOf(ctx, tx, orgID, it)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.tellShared(ctx, orgID, userID, it, added)
	return out, nil
}

// checkGrantees refuses unless every person is an active member and every
// team a team of the organization that is not deleted.
func checkGrantees(ctx context.Context, q querier, orgID uuid.UUID, users, teams map[uuid.UUID]string) error {
	if len(users) > 0 {
		var n int
		if err := q.QueryRow(ctx, `
			SELECT COUNT(*) FROM users
			WHERE id = ANY($1) AND org_id = $2 AND deleted_at IS NULL AND COALESCE(is_active, true)`,
			keys(users), orgID).Scan(&n); err != nil {
			return fmt.Errorf("drive: check people: %w", err)
		}
		if n != len(users) {
			return badRequest("Files can only be shared with active members of your organization.")
		}
	}
	if len(teams) > 0 {
		var n int
		if err := q.QueryRow(ctx, `
			SELECT COUNT(*) FROM teams WHERE id = ANY($1) AND org_id = $2 AND deleted_at IS NULL`,
			keys(teams), orgID).Scan(&n); err != nil {
			return fmt.Errorf("drive: check teams: %w", err)
		}
		if n != len(teams) {
			return badRequest("Files can only be shared with teams of your organization.")
		}
	}
	return nil
}

// tellShared sends each person newly given an item a notification that opens
// it. A failure is logged; the sharing is saved either way.
func (s *Service) tellShared(ctx context.Context, orgID, sharer uuid.UUID, it *row, to []uuid.UUID) {
	if s.notifier == nil || len(to) == 0 {
		return
	}
	var name string
	if err := s.db.QueryRow(ctx, `SELECT name FROM users WHERE id = $1`, sharer).Scan(&name); err != nil || name == "" {
		name = "Somebody"
	}
	roles := map[uuid.UUID]string{}
	rows, err := s.db.Query(ctx, `SELECT user_id, role FROM drive_grants WHERE item_id = $1 AND user_id = ANY($2)`, it.ID, to)
	if err == nil {
		for rows.Next() {
			var u uuid.UUID
			var r string
			if rows.Scan(&u, &r) == nil {
				roles[u] = r
			}
		}
		rows.Close()
	}
	title := name + " shared " + it.Name + " with you"
	data := map[string]any{"itemId": it.ID.String(), "itemKind": it.Kind}
	for _, u := range to {
		body := "You can view it."
		if roles[u] == RoleEditor {
			body = "You can view and change it."
		}
		if err := s.notifier.Notify(ctx, orgID, u, NotifyShared, title, body, data); err != nil {
			s.logger.Warn().Err(err).Str("item", it.ID.String()).Msg("could not tell somebody a Drive item was shared with them")
		}
	}
}

// SharedWithMe lists what was shared with the caller directly or through a
// team they are a direct member of, that they do not own and that is not in
// the trash, each once, newest grant first. Something only inside a shared
// folder is not listed on its own, and link access lists nothing.
func (s *Service) SharedWithMe(ctx context.Context, orgID, userID uuid.UUID) ([]SharedItem, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `
		WITH mine AS (
			SELECT DISTINCT ON (g.item_id) g.item_id, g.created_at, g.granted_by
			FROM drive_grants g
			WHERE g.org_id = $1 AND `+forCaller+`
			ORDER BY g.item_id, g.created_at DESC
		)
		SELECT`+rowColumns+`, m.created_at, COALESCE(sb.name, '')`+rowFrom+`
		JOIN mine m ON m.item_id = i.id
		LEFT JOIN users sb ON sb.id = m.granted_by
		WHERE i.org_id = $1 AND i.trashed_at IS NULL AND i.owner_id IS DISTINCT FROM $2
		ORDER BY m.created_at DESC, lower(i.name), i.id`, orgID, userID)
	if err != nil {
		return nil, fmt.Errorf("drive: shared with me: %w", err)
	}
	type found struct {
		it  *row
		at  time.Time
		who string
	}
	var list []found
	for rows.Next() {
		var f found
		var it row
		if err := rows.Scan(&it.ID, &it.OrgID, &it.SpaceKind, &it.SpaceUserID, &it.SpaceTeamID, &it.ParentID, &it.Kind, &it.Name,
			&it.OwnerID, &it.ObjectKey, &it.ContentType, &it.SizeBytes, &it.LinkAccess, &it.UpdatedAt,
			&it.TrashedAt, &it.TrashedBy, &it.TrashRootID, &it.TrashedFromID,
			&it.OwnerName, &it.UpdatedByName, &it.TrashedByName, &it.HasGrants, &f.at, &f.who); err != nil {
			rows.Close()
			return nil, fmt.Errorf("drive: shared with me: %w", err)
		}
		f.it = &it
		list = append(list, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("drive: shared with me: %w", err)
	}
	out := make([]SharedItem, 0, len(list))
	for _, f := range list {
		if err := resolve(ctx, s.db, userID, f.it); err != nil {
			return nil, err
		}
		if roleOf(f.it, userID) == "" {
			continue
		}
		out = append(out, SharedItem{Item: f.it.item(userID), SharedByName: f.who, SharedAt: f.at})
	}
	return out, nil
}

// keys are a map's keys, in a stable order.
func keys(m map[uuid.UUID]string) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}
