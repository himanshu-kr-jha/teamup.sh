package drive

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

const (
	// MaxTreeFolders is the most folders one folder upload makes, counting the
	// ones its paths imply.
	MaxTreeFolders = 1000
	// MaxTreeFiles is the most files one folder upload carries.
	MaxTreeFiles = 5000
)

var (
	errTooManyFolders = apperrors.New(apperrors.CodeValidation, "A folder upload can have at most 1,000 folders.")
	errTooManyFiles   = apperrors.New(apperrors.CodeValidation, "A folder upload can have at most 5,000 files.")
)

// Tree is what a folder upload asks for: the folders to make, as paths
// relative to the folder it goes into, and how many files, of how many bytes
// in all, will then go up into them.
type Tree struct {
	ParentID   uuid.UUID `json:"parentId"`
	Folders    []string  `json:"folders"`
	FileCount  int       `json:"fileCount"`
	TotalBytes int64     `json:"totalBytes"`
}

// treeFolder is one folder of a tree to make.
type treeFolder struct {
	name   string // its own name, checked
	parent string // the key of the folder it is in; "" for a top folder
	depth  int    // 1 for a top folder
	keys   []string
	id     uuid.UUID
}

// planTree reads the paths of a tree into the folders to make, keyed by their
// path ignoring case, in an order where each comes after the folder it is in.
func planTree(paths []string) (map[string]*treeFolder, []string, error) {
	if len(paths) == 0 {
		return nil, nil, apperrors.New(apperrors.CodeBadRequest, "Choose a folder to upload.")
	}
	folders := map[string]*treeFolder{}
	var order []string
	for _, p := range paths {
		segs := strings.Split(p, "/")
		key := ""
		for i, seg := range segs {
			name, err := ValidateName(seg)
			if err != nil {
				return nil, nil, err
			}
			parent := key
			if key == "" {
				key = strings.ToLower(name)
			} else {
				key += "/" + strings.ToLower(name)
			}
			// The path as sent, up to here, is what the answer is keyed by.
			sent := strings.Join(segs[:i+1], "/")
			f, ok := folders[key]
			if !ok {
				f = &treeFolder{name: name, parent: parent, depth: i + 1}
				folders[key] = f
				order = append(order, key)
				if len(order) > MaxTreeFolders {
					return nil, nil, errTooManyFolders
				}
			}
			if !has(f.keys, sent) {
				f.keys = append(f.keys, sent)
			}
		}
	}
	return folders, order, nil
}

func has(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// MakeTree makes a folder upload's folders in a folder the caller may edit,
// all in one transaction, and answers each path's new folder id. Every limit
// is checked before anything is made: the number of folders and files, the
// 20-deep rule counted from the space's root, and the whole upload's size
// against the caller's storage. A top folder whose name is taken takes the
// next numbered name; everything under it is new.
func (s *Service) MakeTree(ctx context.Context, orgID, userID uuid.UUID, t Tree) (map[string]uuid.UUID, error) {
	folders, order, err := planTree(t.Folders)
	if err != nil {
		return nil, err
	}
	if t.FileCount > MaxTreeFiles {
		return nil, errTooManyFiles
	}
	if t.FileCount < 0 || t.TotalBytes < 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "That request was not understood.")
	}
	deepest := 0
	for _, f := range folders {
		deepest = max(deepest, f.depth)
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}

	err = s.inTx(ctx, func(tx pgx.Tx) error {
		parent, err := lockFolder(ctx, tx, orgID, userID, t.ParentID)
		if err != nil {
			return err
		}
		depth, err := depthOf(ctx, tx, parent.ID)
		if err != nil {
			return err
		}
		if depth+deepest > MaxDepth {
			return errTooDeep
		}
		if s.quota != nil && t.TotalBytes > 0 {
			top := folders[order[0]]
			for top.parent != "" {
				top = folders[top.parent]
			}
			if err := s.quota.CheckTx(ctx, tx, orgID, userID, top.name, t.TotalBytes); err != nil {
				return err
			}
		}

		ids := make([]uuid.UUID, 0, len(order))
		parents := make([]uuid.UUID, 0, len(order))
		names := make([]string, 0, len(order))
		var tops []string // the top folders' names so far, lowered
		for _, key := range order {
			f := folders[key]
			f.id = uuid.New()
			if f.parent == "" {
				name, err := freeName(ctx, tx, parent.ID, f.name)
				if err != nil {
					return err
				}
				// Two tops dropped at once must not take the same name.
				if has(tops, strings.ToLower(name)) {
					name, err = nextFreeName(ctx, tx, parent.ID, f.name, tops)
					if err != nil {
						return err
					}
				}
				f.name = name
				tops = append(tops, strings.ToLower(name))
				parents = append(parents, parent.ID)
			} else {
				parents = append(parents, folders[f.parent].id)
			}
			ids = append(ids, f.id)
			names = append(names, f.name)
		}
		// One statement for the whole tree; a folder's parent row is checked
		// at the statement's end, so the order of rows does not matter.
		_, err = tx.Exec(ctx, `
			INSERT INTO drive_items (id, org_id, space_kind, space_user_id, space_team_id, parent_id, kind, name, owner_id, created_by, updated_by)
			SELECT t.id, $1, $2, $3, $4, t.parent_id, 'folder', t.name, $5, $5, $5
			FROM unnest($6::uuid[], $7::uuid[], $8::text[]) AS t(id, parent_id, name)`,
			orgID, parent.SpaceKind, parent.SpaceUserID, parent.SpaceTeamID, userID, ids, parents, names)
		if isUniqueViolation(err) {
			return clash(folders[order[0]].name)
		}
		if err != nil {
			return fmt.Errorf("drive: make folders: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]uuid.UUID, len(order))
	for _, key := range order {
		f := folders[key]
		for _, k := range f.keys {
			out[k] = f.id
		}
	}
	return out, nil
}

// nextFreeName is the first numbered name free in a folder that is not one of
// taken (lowered) either, for several new folders made in it at once.
func nextFreeName(ctx context.Context, q querier, folderID uuid.UUID, name string, taken []string) (string, error) {
	for n := 2; n <= 10000; n++ {
		candidate := NumberedName(name, n)
		if has(taken, strings.ToLower(candidate)) {
			continue
		}
		used, err := nameTaken(ctx, q, folderID, candidate)
		if err != nil {
			return "", err
		}
		if !used {
			return candidate, nil
		}
	}
	return "", clash(name)
}
