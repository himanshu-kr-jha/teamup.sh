package drive

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Item is a file or folder as the page shows it.
type Item struct {
	ID            uuid.UUID  `json:"id"`
	Kind          string     `json:"kind"`
	Name          string     `json:"name"`
	ParentID      *uuid.UUID `json:"parentId"`
	SizeBytes     int64      `json:"sizeBytes"`
	ContentType   string     `json:"contentType"`
	OwnerName     string     `json:"ownerName"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	UpdatedByName string     `json:"updatedByName"`
	Role          string     `json:"role"`
	Shared        bool       `json:"shared"`
	LinkAccess    string     `json:"linkAccess"`
	TrashedAt     *time.Time `json:"trashedAt"`
	TrashedByName string     `json:"trashedByName"`
	DeletesOn     *time.Time `json:"deletesOn"`
	// HandedOverFromTeam is the team whose folder this came from when the
	// team was deleted, with the team's name then; null for everything else.
	HandedOverFromTeam *Named `json:"handedOverFromTeam"`
	// HandedOverFrom is the person whose Drive this came from when they were
	// deactivated, with their name; null for everything else.
	HandedOverFrom *Named `json:"handedOverFrom"`
	// Scan is what the virus scanner said of a file: clean, too_large or
	// off; null for a folder and for a file from before stage 11.
	Scan *string `json:"scan"`
	// Starred is whether the caller starred it (their stars are theirs alone).
	Starred bool `json:"starred"`
	// FileCount is how many files a folder holds directly, outside the
	// trash; null for a file, and where a list does not count.
	FileCount *int `json:"fileCount"`
}

// Crumb is one folder on the way to an item.
type Crumb struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// row is an item as it is stored, with the names the page shows beside it.
type row struct {
	ID            uuid.UUID
	OrgID         uuid.UUID
	SpaceKind     string
	SpaceUserID   *uuid.UUID
	SpaceTeamID   *uuid.UUID
	ParentID      *uuid.UUID
	Kind          string
	Name          string
	OwnerID       *uuid.UUID
	ObjectKey     *string
	ContentType   string
	SizeBytes     int64
	LinkAccess    string
	UpdatedAt     time.Time
	TrashedAt     *time.Time
	TrashedBy     *uuid.UUID
	TrashRootID   *uuid.UUID
	TrashedFromID *uuid.UUID
	OwnerName     string
	UpdatedByName string
	TrashedByName string
	// HasGrants is whether the item has a grant of its own.
	HasGrants bool
	// HandedOverFromTeam is the deleted team whose folder this came from.
	HandedOverFromTeam     *uuid.UUID
	HandedOverFromTeamName string
	// HandedOverFrom is the deactivated person whose Drive this came from.
	HandedOverFrom     *uuid.UUID
	HandedOverFromName string
	// Scan is the file's scan mark (migration 0102).
	Scan *string
	// Starred and FileCount are what decorate reads for the caller.
	Starred   bool
	FileCount *int
	// granted is the most the caller's grants, link access and teams give
	// them on the item, through it or any folder above it (a rank, 0 for
	// nothing), once resolved for them; see access.go.
	granted int
}

// rowColumns are a row's columns, as row.dest reads them. A team folder's
// root is called whatever its team is called now, so renaming the team
// renames the folder at once, wherever it shows.
const rowColumns = `
	i.id, i.org_id, i.space_kind, i.space_user_id, i.space_team_id, i.parent_id, i.kind,
	CASE WHEN i.space_kind = 'team' AND i.parent_id IS NULL
	     THEN COALESCE((SELECT left(t.name, 255) FROM teams t WHERE t.id = i.space_team_id), i.name)
	     ELSE i.name END,
	i.owner_id, i.object_key, i.content_type, i.size_bytes, i.link_access, i.updated_at,
	i.trashed_at, i.trashed_by, i.trash_root_id, i.trashed_from_id,
	COALESCE(o.name, ''), COALESCE(ub.name, ''), COALESCE(tb.name, ''),
	EXISTS (SELECT 1 FROM drive_grants g WHERE g.item_id = i.id),
	i.handed_over_from_team, COALESCE(hot.name, ''),
	i.handed_over_from, COALESCE(hof.name, ''), i.scan`

const rowFrom = `
	FROM drive_items i
	LEFT JOIN users o ON o.id = i.owner_id
	LEFT JOIN users ub ON ub.id = i.updated_by
	LEFT JOIN users tb ON tb.id = i.trashed_by
	LEFT JOIN teams hot ON hot.id = i.handed_over_from_team
	LEFT JOIN users hof ON hof.id = i.handed_over_from`

// dest is where a scan of rowColumns goes, in order.
func (it *row) dest() []any {
	return []any{&it.ID, &it.OrgID, &it.SpaceKind, &it.SpaceUserID, &it.SpaceTeamID, &it.ParentID, &it.Kind, &it.Name,
		&it.OwnerID, &it.ObjectKey, &it.ContentType, &it.SizeBytes, &it.LinkAccess, &it.UpdatedAt,
		&it.TrashedAt, &it.TrashedBy, &it.TrashRootID, &it.TrashedFromID,
		&it.OwnerName, &it.UpdatedByName, &it.TrashedByName, &it.HasGrants,
		&it.HandedOverFromTeam, &it.HandedOverFromTeamName,
		&it.HandedOverFrom, &it.HandedOverFromName, &it.Scan}
}

func scanRow(r pgx.Row) (*row, error) {
	var it row
	if err := r.Scan(it.dest()...); err != nil {
		return nil, err
	}
	return &it, nil
}

// loadRow reads one item of the organization, or errNotFound. forUpdate locks
// it until the transaction ends.
func loadRow(ctx context.Context, q querier, orgID, id uuid.UUID, forUpdate bool) (*row, error) {
	sql := `SELECT` + rowColumns + rowFrom + ` WHERE i.id = $1 AND i.org_id = $2`
	if forUpdate {
		sql += ` FOR UPDATE OF i`
	}
	it, err := scanRow(q.QueryRow(ctx, sql, id, orgID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("drive: read item: %w", err)
	}
	return it, nil
}

func (it *row) isRoot() bool    { return it.ParentID == nil }
func (it *row) trashed() bool   { return it.TrashedAt != nil }
func (it *row) isFolder() bool  { return it.Kind == "folder" }
func (it *row) trashRoot() bool { return it.TrashRootID != nil && *it.TrashRootID == it.ID }

func same(a *uuid.UUID, b uuid.UUID) bool { return a != nil && *a == b }

// roleOf is what userID may do with an item, or "" for nothing: the highest
// of what spaceRole gives them and what their grants, link access and teams
// give them (it.granted, which access.go resolves for the caller).
func roleOf(it *row, userID uuid.UUID) string {
	role := spaceRole(it, userID)
	if g := roleName(it.granted); rank(g) > rank(role) {
		return g
	}
	return role
}

// spaceRole is what the row alone says userID may do with an item:
//   - the owner of an item is its owner;
//   - a person is an editor of everything in their own My files;
//   - everybody in the organization is a viewer of the organization folder.
//
// What the database and the session add (a team folder's members and
// manager, the organization folder's editors) is in it.granted; see access.go.
func spaceRole(it *row, userID uuid.UUID) string {
	if same(it.OwnerID, userID) {
		return RoleOwner
	}
	switch it.SpaceKind {
	case "personal":
		if same(it.SpaceUserID, userID) {
			return RoleEditor
		}
	case "org":
		return RoleViewer
	}
	return ""
}

func (it *row) item(userID uuid.UUID) Item {
	out := Item{
		ID:            it.ID,
		Kind:          it.Kind,
		Name:          it.Name,
		ParentID:      it.ParentID,
		SizeBytes:     it.SizeBytes,
		ContentType:   it.ContentType,
		OwnerName:     it.OwnerName,
		UpdatedAt:     it.UpdatedAt,
		UpdatedByName: it.UpdatedByName,
		Role:          roleOf(it, userID),
		Shared:        it.HasGrants || it.LinkAccess == linkViewer,
		LinkAccess:    it.LinkAccess,
		TrashedAt:     it.TrashedAt,
		Scan:          it.Scan,
		Starred:       it.Starred,
		FileCount:     it.FileCount,
	}
	if it.HandedOverFromTeam != nil {
		out.HandedOverFromTeam = &Named{ID: *it.HandedOverFromTeam, Name: it.HandedOverFromTeamName}
	}
	if it.HandedOverFrom != nil {
		out.HandedOverFrom = &Named{ID: *it.HandedOverFrom, Name: it.HandedOverFromName}
	}
	if it.trashed() {
		out.TrashedByName = it.TrashedByName
		d := it.TrashedAt.Add(trashFor)
		out.DeletesOn = &d
	}
	return out
}

// loadFor is loadRow with the caller's grants and link access resolved, so
// roleOf answers for them.
func loadFor(ctx context.Context, q querier, orgID, userID, id uuid.UUID, forUpdate bool) (*row, error) {
	it, err := loadRow(ctx, q, orgID, id, forUpdate)
	if err != nil {
		return nil, err
	}
	if err := resolve(ctx, q, userID, it); err != nil {
		return nil, err
	}
	return it, nil
}

// visible reads an item the caller may see and that is not in the trash, or
// errNotFound.
func visible(ctx context.Context, q querier, orgID, userID, id uuid.UUID, forUpdate bool) (*row, error) {
	it, err := loadFor(ctx, q, orgID, userID, id, forUpdate)
	if err != nil {
		return nil, err
	}
	if it.trashed() || roleOf(it, userID) == "" {
		return nil, errNotFound
	}
	return it, nil
}

// editable is visible, for somebody who may change the item: a viewer is
// refused with 403, since they may know it is there, and somebody who cannot
// see it gets 404.
func editable(ctx context.Context, q querier, orgID, userID, id uuid.UUID, forUpdate bool) (*row, error) {
	it, err := visible(ctx, q, orgID, userID, id, forUpdate)
	if err != nil {
		return nil, err
	}
	if rank(roleOf(it, userID)) < rank(RoleEditor) {
		return nil, errReadOnly
	}
	return it, nil
}

// ancestors are the folders above an item, from its space's root down to its
// parent, with what the path needs to decide which of them the caller sees.
func ancestors(ctx context.Context, q querier, orgID uuid.UUID, it *row) ([]*row, error) {
	if it.ParentID == nil {
		return nil, nil
	}
	rows, err := q.Query(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id, 0 AS n FROM drive_items WHERE id = $1 AND org_id = $2
			UNION ALL
			SELECT d.id, d.parent_id, up.n + 1 FROM drive_items d JOIN up ON d.id = up.parent_id
			WHERE up.n < 1000
		)
		SELECT`+rowColumns+rowFrom+` JOIN up ON up.id = i.id ORDER BY up.n DESC`, *it.ParentID, orgID)
	if err != nil {
		return nil, fmt.Errorf("drive: path: %w", err)
	}
	defer rows.Close()
	var out []*row
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			return nil, fmt.Errorf("drive: path: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// depthOf is how many folders are above a folder: a space's root is 0.
func depthOf(ctx context.Context, q querier, id uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `
		WITH RECURSIVE up AS (
			SELECT id, parent_id, 0 AS n FROM drive_items WHERE id = $1
			UNION ALL
			SELECT d.id, d.parent_id, up.n + 1 FROM drive_items d JOIN up ON d.id = up.parent_id
			WHERE up.n < 1000
		)
		SELECT MAX(n) FROM up`, id).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("drive: depth: %w", err)
	}
	return n, nil
}

// pathOf is the crumbs to an item that the caller may see: the folders from
// its space's root to its parent, starting at the highest of them the caller
// may see, so somebody given a folder inside another person's My files starts
// at that folder.
func pathOf(ctx context.Context, q querier, orgID, userID uuid.UUID, it *row) ([]Crumb, error) {
	up, err := ancestors(ctx, q, orgID, it)
	if err != nil {
		return nil, err
	}
	if err := resolveDown(ctx, q, userID, 0, up); err != nil {
		return nil, err
	}
	return crumbsFor(up, userID), nil
}

// crumbsFor is the crumbs of the folders above an item, root first, cut where
// one of them is not the caller's to see. The folders must be resolved.
func crumbsFor(up []*row, userID uuid.UUID) []Crumb {
	out := []Crumb{}
	for _, a := range up {
		if roleOf(a, userID) == "" {
			out = out[:0]
			continue
		}
		out = append(out, Crumb{ID: a.ID, Name: a.Name})
	}
	return out
}

// children lists what is in a folder and not in the trash: folders first,
// then files, each by name ignoring case.
func children(ctx context.Context, q querier, orgID, folderID uuid.UUID) ([]*row, error) {
	rows, err := q.Query(ctx, `SELECT`+rowColumns+rowFrom+`
		WHERE i.parent_id = $1 AND i.org_id = $2 AND i.trashed_at IS NULL`, folderID, orgID)
	if err != nil {
		return nil, fmt.Errorf("drive: list folder: %w", err)
	}
	defer rows.Close()
	var out []*row
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			return nil, fmt.Errorf("drive: list folder: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].isFolder() != out[j].isFolder() {
			return out[i].isFolder()
		}
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// nameTaken says whether a folder already holds something of that name,
// ignoring case and the trash, apart from the items in except.
func nameTaken(ctx context.Context, q querier, folderID uuid.UUID, name string, except ...uuid.UUID) (bool, error) {
	if except == nil {
		except = []uuid.UUID{}
	}
	var taken bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM drive_items
			WHERE parent_id = $1 AND lower(name) = lower($2) AND trashed_at IS NULL AND NOT (id = ANY($3))
		)`, folderID, name, except).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("drive: check name: %w", err)
	}
	return taken, nil
}

// freeName is name, or the first numbered name that is free in the folder.
func freeName(ctx context.Context, q querier, folderID uuid.UUID, name string) (string, error) {
	candidate := name
	for n := 2; ; n++ {
		taken, err := nameTaken(ctx, q, folderID, candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
		if n > 10000 {
			return "", clash(name)
		}
		candidate = NumberedName(name, n)
	}
}
