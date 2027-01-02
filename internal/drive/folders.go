package drive

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Spaces is where a person's Drive starts.
type Spaces struct {
	MyFiles uuid.UUID `json:"myFiles"`
	// Teams are the folders of the teams the person is directly on or runs,
	// by name ignoring case; never null.
	Teams        []TeamSpace `json:"teams"`
	Organization uuid.UUID   `json:"organization"`
}

// TeamSpace is one team's folder.
type TeamSpace struct {
	TeamID uuid.UUID `json:"teamId"`
	Name   string    `json:"name"`
	RootID uuid.UUID `json:"rootId"`
}

// Folder is a folder's page: the folder, the way to it, what the caller may
// do in it, and what is in it.
type Folder struct {
	Folder Item    `json:"folder"`
	Path   []Crumb `json:"path"`
	Role   string  `json:"role"`
	Items  []Item  `json:"items"`
}

// ItemPage is an item on its own, as a link to it opens it.
type ItemPage struct {
	Item Item    `json:"item"`
	Path []Crumb `json:"path"`
}

// myFilesRoot is userID's My files root, made the first time it is needed.
// Two first visits at once make one: the unique index decides.
func myFilesRoot(ctx context.Context, q querier, orgID, userID uuid.UUID) (uuid.UUID, error) {
	if _, err := q.Exec(ctx, `
		INSERT INTO drive_items (org_id, space_kind, space_user_id, parent_id, kind, name, owner_id, created_by, updated_by)
		VALUES ($1, 'personal', $2, NULL, 'folder', $3, $2, $2, $2)
		ON CONFLICT (space_user_id) WHERE parent_id IS NULL AND space_kind = 'personal' DO NOTHING`,
		orgID, userID, myFilesName); err != nil {
		return uuid.Nil, fmt.Errorf("drive: make My files: %w", err)
	}
	var id uuid.UUID
	if err := q.QueryRow(ctx, `
		SELECT id FROM drive_items
		WHERE space_user_id = $1 AND space_kind = 'personal' AND parent_id IS NULL AND org_id = $2`,
		userID, orgID).Scan(&id); err != nil {
		return uuid.Nil, fmt.Errorf("drive: find My files: %w", err)
	}
	return id, nil
}

// orgRoot is the organization folder's root, named after the organization.
func orgRoot(ctx context.Context, q querier, orgID uuid.UUID) (uuid.UUID, error) {
	if _, err := q.Exec(ctx, `
		INSERT INTO drive_items (org_id, space_kind, parent_id, kind, name)
		SELECT o.id, 'org', NULL, 'folder', left(COALESCE(NULLIF(trim(o.name), ''), 'Organization'), 255)
		FROM organizations o WHERE o.id = $1
		ON CONFLICT (org_id) WHERE parent_id IS NULL AND space_kind = 'org' DO NOTHING`, orgID); err != nil {
		return uuid.Nil, fmt.Errorf("drive: make the organization folder: %w", err)
	}
	var id uuid.UUID
	if err := q.QueryRow(ctx, `
		SELECT id FROM drive_items WHERE org_id = $1 AND space_kind = 'org' AND parent_id IS NULL`, orgID).Scan(&id); err != nil {
		return uuid.Nil, fmt.Errorf("drive: find the organization folder: %w", err)
	}
	return id, nil
}

// Spaces answers the caller's spaces, making their roots the first time.
func (s *Service) Spaces(ctx context.Context, orgID, userID uuid.UUID) (*Spaces, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	mine, err := myFilesRoot(ctx, s.db, orgID, userID)
	if err != nil {
		return nil, err
	}
	teams, err := teamSpaces(ctx, s.db, orgID, userID)
	if err != nil {
		return nil, err
	}
	org, err := orgRoot(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	return &Spaces{MyFiles: mine, Teams: teams, Organization: org}, nil
}

// Folder answers a folder the caller may see, with what is in it.
func (s *Service) Folder(ctx context.Context, orgID, userID, id uuid.UUID) (*Folder, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	f, err := visible(ctx, s.db, orgID, userID, id, false)
	if err != nil {
		return nil, err
	}
	if !f.isFolder() {
		return nil, errNotFound
	}
	path, err := pathOf(ctx, s.db, orgID, userID, f)
	if err != nil {
		return nil, err
	}
	path = append(path, Crumb{ID: f.ID, Name: f.Name})
	list, err := children(ctx, s.db, orgID, f.ID)
	if err != nil {
		return nil, err
	}
	if err := resolveUnder(ctx, s.db, userID, f, list); err != nil {
		return nil, err
	}
	if err := s.decorate(ctx, userID, list); err != nil {
		return nil, err
	}
	out := &Folder{Folder: f.item(userID), Path: path, Role: roleOf(f, userID), Items: make([]Item, 0, len(list))}
	for _, c := range list {
		if roleOf(c, userID) == "" {
			continue
		}
		out.Items = append(out.Items, c.item(userID))
	}
	return out, nil
}

// ItemPage answers one item and the folders above it. Its owner gets it from
// the trash too, so a link to it can say where it is; everybody else gets 404.
func (s *Service) ItemPage(ctx context.Context, orgID, userID, id uuid.UUID) (*ItemPage, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	it, err := loadFor(ctx, s.db, orgID, userID, id, false)
	if err != nil {
		return nil, err
	}
	role := roleOf(it, userID)
	if role == "" || (it.trashed() && role != RoleOwner) {
		return nil, errNotFound
	}
	path, err := pathOf(ctx, s.db, orgID, userID, it)
	if err != nil {
		return nil, err
	}
	if err := s.decorate(ctx, userID, []*row{it}); err != nil {
		return nil, err
	}
	return &ItemPage{Item: it.item(userID), Path: path}, nil
}

// lockFolder reads a folder the caller may put things in and locks it, so
// names in it are checked and taken one change at a time.
func lockFolder(ctx context.Context, tx pgx.Tx, orgID, userID, id uuid.UUID) (*row, error) {
	f, err := editable(ctx, tx, orgID, userID, id, true)
	if err != nil {
		return nil, err
	}
	if !f.isFolder() {
		return nil, errNotFound
	}
	return f, nil
}

// CreateFolder makes a folder in a folder the caller may edit.
func (s *Service) CreateFolder(ctx context.Context, orgID, userID, parentID uuid.UUID, name string) (*Item, error) {
	name, err := ValidateName(name)
	if err != nil {
		return nil, err
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	var id uuid.UUID
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		parent, err := lockFolder(ctx, tx, orgID, userID, parentID)
		if err != nil {
			return err
		}
		depth, err := depthOf(ctx, tx, parent.ID)
		if err != nil {
			return err
		}
		if depth+1 > MaxDepth {
			return errTooDeep
		}
		taken, err := nameTaken(ctx, tx, parent.ID, name)
		if err != nil {
			return err
		}
		if taken {
			return clash(name)
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO drive_items (org_id, space_kind, space_user_id, space_team_id, parent_id, kind, name, owner_id, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, 'folder', $6, $7, $7, $7)
			RETURNING id`, orgID, parent.SpaceKind, parent.SpaceUserID, parent.SpaceTeamID, parent.ID, name, userID).Scan(&id)
		if isUniqueViolation(err) {
			return clash(name)
		}
		if err != nil {
			return fmt.Errorf("drive: make folder: %w", err)
		}
		return record(ctx, tx, orgID, id, userID, ActCreated, "")
	})
	if err != nil {
		return nil, err
	}
	return s.itemFor(ctx, orgID, userID, id)
}

// itemFor reads one item as the caller sees it.
func (s *Service) itemFor(ctx context.Context, orgID, userID, id uuid.UUID) (*Item, error) {
	it, err := loadFor(ctx, s.db, orgID, userID, id, false)
	if err != nil {
		return nil, err
	}
	out := it.item(userID)
	return &out, nil
}

// Rename gives an item the caller may edit a new name, unique in its folder.
func (s *Service) Rename(ctx context.Context, orgID, userID, id uuid.UUID, name string) (*Item, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		it, err := editable(ctx, tx, orgID, userID, id, false)
		if err != nil {
			return err
		}
		if it.isRoot() {
			return apperrors.New(apperrors.CodeBadRequest, "The top of a space cannot be renamed.")
		}
		name, err = ValidateName(name)
		if err != nil {
			return err
		}
		if err := lockRow(ctx, tx, *it.ParentID); err != nil {
			return err
		}
		taken, err := nameTaken(ctx, tx, *it.ParentID, name, it.ID)
		if err != nil {
			return err
		}
		if taken {
			return clash(name)
		}
		_, err = tx.Exec(ctx, `UPDATE drive_items SET name = $2, updated_by = $3, updated_at = NOW() WHERE id = $1`, it.ID, name, userID)
		if isUniqueViolation(err) {
			return clash(name)
		}
		if err != nil {
			return fmt.Errorf("drive: rename: %w", err)
		}
		if it.Name == name {
			return nil
		}
		return record(ctx, tx, orgID, it.ID, userID, ActRenamed, it.Name)
	})
	if err != nil {
		return nil, err
	}
	return s.itemFor(ctx, orgID, userID, id)
}

// subtree says how many folder levels lie below an item (0 for a file or an
// empty folder) and whether target is the item or anything under it.
func subtree(ctx context.Context, q querier, id, target uuid.UUID) (height int, contains bool, err error) {
	err = q.QueryRow(ctx, `
		WITH RECURSIVE down AS (
			SELECT id, kind, 0 AS lvl FROM drive_items WHERE id = $1
			UNION ALL
			SELECT d.id, d.kind, down.lvl + 1 FROM drive_items d JOIN down ON d.parent_id = down.id
			WHERE down.lvl < 1000
		)
		SELECT COALESCE(MAX(lvl) FILTER (WHERE kind = 'folder'), 0), COALESCE(bool_or(id = $2), false) FROM down`,
		id, target).Scan(&height, &contains)
	if err != nil {
		return 0, false, fmt.Errorf("drive: look below: %w", err)
	}
	return height, contains, nil
}

// spaceName is what the space an item is in is called, for a sentence: a
// person's My files is "Ann Archer's My files".
func spaceName(ctx context.Context, q querier, orgID uuid.UUID, it *row) string {
	if it.SpaceKind == "personal" && it.SpaceUserID != nil {
		var name string
		if err := q.QueryRow(ctx, `SELECT name FROM users WHERE id = $1`, *it.SpaceUserID).Scan(&name); err == nil && name != "" {
			return name + "'s " + myFilesName
		}
	}
	up, err := ancestors(ctx, q, orgID, it)
	if err != nil || len(up) == 0 {
		return it.Name
	}
	return up[0].Name
}

// Move puts items the caller may edit into a folder they may edit, all or
// nothing, and answers them where they now are.
func (s *Service) Move(ctx context.Context, orgID, userID uuid.UUID, ids []uuid.UUID, parentID uuid.UUID) ([]Item, error) {
	ids = unique(ids)
	if len(ids) == 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "Choose something to move.")
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		dest, err := lockFolder(ctx, tx, orgID, userID, parentID)
		if err != nil {
			return err
		}
		destDepth, err := depthOf(ctx, tx, dest.ID)
		if err != nil {
			return err
		}
		var items []*row
		for _, id := range ids {
			it, err := editable(ctx, tx, orgID, userID, id, true)
			if err != nil {
				return err
			}
			items = append(items, it)
		}
		for _, it := range items {
			if it.isRoot() {
				return apperrors.New(apperrors.CodeBadRequest, "The top of a space cannot be moved.")
			}
			if err := editsFolderOf(ctx, tx, orgID, userID, it); err != nil {
				return err
			}
		}
		// Names already in the destination among the moving items, which
		// stay where they are.
		placed := map[string]bool{}
		for _, it := range items {
			if same(it.ParentID, dest.ID) {
				placed[lowerName(it.Name)] = true
			}
		}
		for _, it := range items {
			height, inside, err := subtree(ctx, tx, it.ID, dest.ID)
			if err != nil {
				return err
			}
			if inside {
				return apperrors.New(apperrors.CodeBadRequest, "A folder cannot be moved into itself or a folder inside it.")
			}
			if it.isFolder() && destDepth+1+height > MaxDepth {
				return errTooDeep
			}
			if !sameSpace(it, dest) {
				if err := ownsAllOf(ctx, tx, userID, it); err != nil {
					return apperrors.New(apperrors.CodeForbidden, fmt.Sprintf(
						"Only the owner of %s can move it out of %s.", it.Name, spaceName(ctx, tx, orgID, it)))
				}
			}
			if same(it.ParentID, dest.ID) {
				continue
			}
			key := lowerName(it.Name)
			taken, err := nameTaken(ctx, tx, dest.ID, it.Name, ids...)
			if err != nil {
				return err
			}
			if taken || placed[key] {
				return clash(it.Name)
			}
			placed[key] = true
		}
		for _, it := range items {
			if same(it.ParentID, dest.ID) {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE drive_items SET parent_id = $2 WHERE id = $1`, it.ID, dest.ID); err != nil {
				if isUniqueViolation(err) {
					return clash(it.Name)
				}
				return fmt.Errorf("drive: move: %w", err)
			}
			if err := record(ctx, tx, orgID, it.ID, userID, ActMoved, dest.Name); err != nil {
				return err
			}
			if !sameSpace(it, dest) {
				if _, err := tx.Exec(ctx, `
					WITH RECURSIVE down AS (
						SELECT id FROM drive_items WHERE id = $1
						UNION ALL SELECT d.id FROM drive_items d JOIN down ON d.parent_id = down.id
					)
					UPDATE drive_items SET space_kind = $2, space_user_id = $3, space_team_id = $4
					WHERE id IN (SELECT id FROM down)`, it.ID, dest.SpaceKind, dest.SpaceUserID, dest.SpaceTeamID); err != nil {
					return fmt.Errorf("drive: move between spaces: %w", err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(ids))
	for _, id := range ids {
		it, err := s.itemFor(ctx, orgID, userID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, *it)
	}
	return out, nil
}

// editsFolderOf refuses unless the caller may edit the folder an item is in:
// taking something out of a folder, by moving it or trashing it, changes that
// folder. An item the caller sees but whose folder they may not change is 403.
func editsFolderOf(ctx context.Context, q querier, orgID, userID uuid.UUID, it *row) error {
	if it.ParentID == nil {
		return nil
	}
	parent, err := loadFor(ctx, q, orgID, userID, *it.ParentID, false)
	if err != nil {
		return err
	}
	if rank(roleOf(parent, userID)) < rank(RoleEditor) {
		return errReadOnly
	}
	return nil
}

func sameSpace(a, b *row) bool {
	if a.SpaceKind != b.SpaceKind {
		return false
	}
	eq := func(x, y *uuid.UUID) bool { return (x == nil && y == nil) || (x != nil && y != nil && *x == *y) }
	return eq(a.SpaceUserID, b.SpaceUserID) && eq(a.SpaceTeamID, b.SpaceTeamID)
}

// ownsAllOf refuses unless userID owns the item and, for a folder, every file
// inside it: only an owner takes something into another space.
func ownsAllOf(ctx context.Context, q querier, userID uuid.UUID, it *row) error {
	if !same(it.OwnerID, userID) {
		return errNotFound
	}
	var foreign bool
	if err := q.QueryRow(ctx, `
		WITH RECURSIVE down AS (
			SELECT id FROM drive_items WHERE id = $1
			UNION ALL SELECT d.id FROM drive_items d JOIN down ON d.parent_id = down.id
		)
		SELECT EXISTS (
			SELECT 1 FROM drive_items WHERE id IN (SELECT id FROM down) AND kind = 'file'
			AND owner_id IS DISTINCT FROM $2
		)`, it.ID, userID).Scan(&foreign); err != nil {
		return fmt.Errorf("drive: check owners: %w", err)
	}
	if foreign {
		return errNotFound
	}
	return nil
}

func lowerName(name string) string { return strings.ToLower(name) }

// lockRow locks an item until the transaction ends: a folder, while names in
// it are checked and taken one change at a time.
func lockRow(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM drive_items WHERE id = $1 FOR UPDATE`, id); err != nil {
		return fmt.Errorf("drive: lock folder: %w", err)
	}
	return nil
}

func unique(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
