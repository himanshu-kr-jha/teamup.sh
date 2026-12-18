package drive

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
)

// Access beyond what the row alone says (spaceRole).
//
// A person may also hold a role on an item through:
//   - their teams (stage 5): the direct members of a team that is not
//     deleted, and its manager, are editors of everything in the team's
//     folder; nobody else gets anything from it, not a sub-team's or a parent
//     team's members or managers, not the organization's owner, and not
//     holders of storage.manage;
//   - storage.manage (stage 5): its holders, read from the session, are
//     editors of everything in the organization folder;
//   - a grant on the item or on any folder above it, to them or to a team
//     they are a direct member of (not a sub-team's member, and not a
//     deleted team's);
//   - link access "viewer" on the item or any folder above it, which makes
//     every active member of the organization a viewer.
//
// Membership and managers are read from team_members and teams on every
// request and never cached, so somebody taken off a team, or no longer running
// it, loses what the team gave them at once.
//
// What this adds up to for one item is row.granted, a rank as rank() gives
// it; roleOf takes the higher of it and spaceRole.

// Link access values.
const (
	linkNone   = "none"
	linkViewer = "viewer"
)

// roleName is the role of a rank, or "" for none.
func roleName(r int) string {
	switch r {
	case 3:
		return RoleOwner
	case 2:
		return RoleEditor
	case 1:
		return RoleViewer
	}
	return ""
}

// grantRank turns a grant's role into a rank, in SQL.
const grantRank = `CASE g.role WHEN 'editor' THEN 2 WHEN 'viewer' THEN 1 ELSE 0 END`

// forCaller is the SQL condition that a grant g reaches the person in
// parameter $2: given to them, or to a team they are a direct member of that
// is not deleted.
const forCaller = `(g.user_id = $2 OR g.team_id IN (
	SELECT tm.team_id FROM team_members tm JOIN teams t ON t.id = tm.team_id
	WHERE tm.user_id = $2 AND t.deleted_at IS NULL))`

// teamsOf is the SQL list of the teams whose folders user (a parameter such
// as "$2") is an editor of: every team, not deleted, they are a direct member
// of or manage.
func teamsOf(user string) string {
	return fmt.Sprintf(`SELECT t.id FROM teams t
		WHERE t.deleted_at IS NULL AND (t.manager_id = %[1]s
		   OR EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = t.id AND tm.user_id = %[1]s))`, user)
}

// spaceRank is the SQL rank item i's space gives user beyond spaceRole: an
// editor of a team folder of theirs, and, when orgEditor (a boolean
// parameter) holds, of the organization folder.
func spaceRank(i, user, orgEditor string) string {
	return fmt.Sprintf(`CASE
		WHEN %[1]s.space_kind = 'team' AND %[1]s.space_team_id IN (%[2]s) THEN 2
		WHEN %[1]s.space_kind = 'org' AND %[3]s::boolean THEN 2
		ELSE 0 END`, i, teamsOf(user), orgEditor)
}

// isOrgEditor is whether the caller's session, carried on ctx by
// auth.CarrySession, holds storage.manage ("*" included), which makes them
// an editor of the organization folder. Without a session on ctx, nobody is.
func isOrgEditor(ctx context.Context) bool {
	u := auth.SessionFrom(ctx)
	return u != nil && u.Can(auth.PermStorage)
}

// resolve works out what userID's teams, grants and link access give them on
// an item, through it and every folder above it.
func resolve(ctx context.Context, q querier, userID uuid.UUID, it *row) error {
	var r int
	err := q.QueryRow(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id, link_access, 0 AS n FROM drive_items WHERE id = $1
			UNION ALL
			SELECT d.id, d.parent_id, d.link_access, up.n + 1 FROM drive_items d JOIN up ON d.id = up.parent_id
			WHERE up.n < 1000
		)
		SELECT GREATEST(
			COALESCE((SELECT MAX(`+grantRank+`) FROM drive_grants g
			          WHERE g.item_id IN (SELECT id FROM up) AND `+forCaller+`), 0),
			CASE WHEN EXISTS (SELECT 1 FROM up WHERE link_access = 'viewer') THEN 1 ELSE 0 END,
			COALESCE((SELECT `+spaceRank("i", "$2", "$3")+` FROM drive_items i WHERE i.id = $1), 0))`,
		it.ID, userID, isOrgEditor(ctx)).Scan(&r)
	if err != nil {
		return fmt.Errorf("drive: check access: %w", err)
	}
	it.granted = r
	return nil
}

// ownAccess is what userID's teams, and grants and link access on each of
// these items themselves, give them, leaving out the folders above.
func ownAccess(ctx context.Context, q querier, userID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]int, error) {
	out := make(map[uuid.UUID]int, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `
		SELECT i.id, GREATEST(
			COALESCE(MAX(`+grantRank+`), 0),
			CASE WHEN i.link_access = 'viewer' THEN 1 ELSE 0 END,
			`+spaceRank("i", "$2", "$3")+`)
		FROM drive_items i
		LEFT JOIN drive_grants g ON g.item_id = i.id AND `+forCaller+`
		WHERE i.id = ANY($1)
		GROUP BY i.id, i.link_access, i.space_kind, i.space_team_id`, ids, userID, isOrgEditor(ctx))
	if err != nil {
		return nil, fmt.Errorf("drive: check access: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var r int
		if err := rows.Scan(&id, &r); err != nil {
			return nil, fmt.Errorf("drive: check access: %w", err)
		}
		out[id] = r
	}
	return out, rows.Err()
}

// resolveDown resolves a chain of folders listed from the top down, each the
// parent of the next, the first of them sitting under what gives `above`.
func resolveDown(ctx context.Context, q querier, userID uuid.UUID, above int, chain []*row) error {
	own, err := ownAccess(ctx, q, userID, idsOf(chain))
	if err != nil {
		return err
	}
	for _, r := range chain {
		above = max(above, own[r.ID])
		r.granted = above
	}
	return nil
}

// resolveUnder resolves the items directly inside a resolved folder.
func resolveUnder(ctx context.Context, q querier, userID uuid.UUID, parent *row, kids []*row) error {
	own, err := ownAccess(ctx, q, userID, idsOf(kids))
	if err != nil {
		return err
	}
	for _, k := range kids {
		k.granted = max(parent.granted, own[k.ID])
	}
	return nil
}

func idsOf(rows []*row) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}
