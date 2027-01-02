package drive

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/files"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// The trash. Trashing an item marks it and everything under it that is not
// already in the trash with the same trashed_at, trashed_by and trash_root_id
// (the item trashed), so the trash lists the item once and restoring it
// brings all of it back. Trashed bytes still count against their owner until
// they are deleted forever: by the owner, by emptying the trash, or by the
// hourly sweep TrashDays after they were trashed.

// Trash moves items the caller may edit to the trash, all or nothing.
func (s *Service) Trash(ctx context.Context, orgID, userID uuid.UUID, ids []uuid.UUID) error {
	ids = unique(ids)
	if len(ids) == 0 {
		return apperrors.New(apperrors.CodeBadRequest, "Choose something to move to the trash.")
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return err
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		type placed struct {
			it    *row
			depth int
		}
		var items []placed
		for _, id := range ids {
			it, err := editable(ctx, tx, orgID, userID, id, true)
			if err != nil {
				return err
			}
			items = append(items, placed{it: it})
		}
		for i := range items {
			if items[i].it.isRoot() {
				return apperrors.New(apperrors.CodeBadRequest, "The top of a space cannot be moved to the trash.")
			}
			if err := editsFolderOf(ctx, tx, orgID, userID, items[i].it); err != nil {
				return err
			}
			d, err := depthOf(ctx, tx, items[i].it.ID)
			if err != nil {
				return err
			}
			items[i].depth = d
		}
		// A folder before what is inside it, so something chosen along with
		// the folder it is in goes to the trash with that folder.
		sort.SliceStable(items, func(i, j int) bool { return items[i].depth < items[j].depth })
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT NOW()`).Scan(&now); err != nil {
			return fmt.Errorf("drive: trash: %w", err)
		}
		for _, p := range items {
			if _, err := tx.Exec(ctx, `
				WITH RECURSIVE under AS (
					SELECT id FROM drive_items WHERE id = $1 AND trashed_at IS NULL
					UNION ALL
					SELECT d.id FROM drive_items d JOIN under u ON d.parent_id = u.id WHERE d.trashed_at IS NULL
				)
				UPDATE drive_items
				SET trashed_at = $2, trashed_by = $3, trash_root_id = $1,
				    trashed_from_id = CASE WHEN id = $1 THEN parent_id END
				WHERE id IN (SELECT id FROM under)`, p.it.ID, now, userID); err != nil {
				return fmt.Errorf("drive: trash: %w", err)
			}
			if err := record(ctx, tx, orgID, p.it.ID, userID, ActTrashed, ""); err != nil {
				return err
			}
		}
		return nil
	})
}

// TrashList is what the caller sees in their trash: everything they put
// there and everything of theirs somebody put there, once per thing trashed,
// newest first.
func (s *Service) TrashList(ctx context.Context, orgID, userID uuid.UUID) ([]Item, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `SELECT`+rowColumns+rowFrom+`
		WHERE i.org_id = $1 AND i.trashed_at IS NOT NULL AND i.trash_root_id = i.id
		  AND (i.trashed_by = $2 OR i.owner_id = $2)
		ORDER BY i.trashed_at DESC, lower(i.name), i.id`, orgID, userID)
	if err != nil {
		return nil, fmt.Errorf("drive: trash: %w", err)
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		it, err := scanRow(rows)
		if err != nil {
			return nil, fmt.Errorf("drive: trash: %w", err)
		}
		out = append(out, it.item(userID))
	}
	return out, rows.Err()
}

// inTrashFor reads a thing in the trash that the caller put there or owns,
// or errNotFound.
func inTrashFor(ctx context.Context, q querier, orgID, userID, id uuid.UUID) (*row, error) {
	it, err := loadRow(ctx, q, orgID, id, true)
	if err != nil {
		return nil, err
	}
	if !it.trashed() || !it.trashRoot() || (!same(it.OwnerID, userID) && !same(it.TrashedBy, userID)) {
		return nil, errNotFound
	}
	return it, nil
}

// Restore puts things back where they were trashed from, all or nothing, for
// their owner or whoever trashed them. Something whose folder is gone or in
// the trash goes to its owner's My files; a name now taken there is numbered.
func (s *Service) Restore(ctx context.Context, orgID, userID uuid.UUID, ids []uuid.UUID) ([]Item, error) {
	ids = unique(ids)
	if len(ids) == 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "Choose something to restore.")
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var items []*row
		for _, id := range ids {
			it, err := inTrashFor(ctx, tx, orgID, userID, id)
			if err != nil {
				return err
			}
			items = append(items, it)
		}
		for _, it := range items {
			dest, err := restoreTo(ctx, tx, orgID, userID, it)
			if err != nil {
				return err
			}
			if err := lockRow(ctx, tx, dest); err != nil {
				return err
			}
			name, err := freeName(ctx, tx, dest, it.Name)
			if err != nil {
				return err
			}
			// Placed and renamed first, while it is still in the trash and so
			// outside the unique name index: taken out of the trash under its
			// old name, it would clash with whatever now has that name there.
			if _, err := tx.Exec(ctx, `UPDATE drive_items SET parent_id = $2, name = $3 WHERE id = $1`, it.ID, dest, name); err != nil {
				if isUniqueViolation(err) {
					return clash(name)
				}
				return fmt.Errorf("drive: restore: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE drive_items SET trashed_at = NULL, trashed_by = NULL, trash_root_id = NULL, trashed_from_id = NULL
				WHERE trash_root_id = $1`, it.ID); err != nil {
				if isUniqueViolation(err) {
					return clash(name)
				}
				return fmt.Errorf("drive: restore: %w", err)
			}
			if err := record(ctx, tx, orgID, it.ID, userID, ActRestored, ""); err != nil {
				return err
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

// restoreTo is the folder a trashed thing goes back to: the one it was
// trashed from while that is still there, out of the trash and in its space,
// with room for it below; otherwise its owner's My files.
func restoreTo(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID, it *row) (uuid.UUID, error) {
	if it.TrashedFromID != nil {
		from, err := loadRow(ctx, tx, orgID, *it.TrashedFromID, false)
		if err == nil && !from.trashed() && from.isFolder() && sameSpace(from, it) {
			fits := true
			if it.isFolder() {
				depth, err := depthOf(ctx, tx, from.ID)
				if err != nil {
					return uuid.Nil, err
				}
				height, _, err := subtree(ctx, tx, it.ID, uuid.Nil)
				if err != nil {
					return uuid.Nil, err
				}
				fits = depth+1+height <= MaxDepth
			}
			if fits {
				return from.ID, nil
			}
		}
	}
	owner := userID
	if it.OwnerID != nil {
		owner = *it.OwnerID
	}
	root, err := myFilesRoot(ctx, tx, orgID, owner)
	if err != nil {
		return uuid.Nil, err
	}
	if root == it.ID {
		return uuid.Nil, apperrors.New(apperrors.CodeBadRequest, "The top of a space cannot be restored.")
	}
	if it.SpaceKind != "personal" || !same(it.SpaceUserID, owner) {
		if _, err := tx.Exec(ctx, `
			WITH RECURSIVE down AS (
				SELECT id FROM drive_items WHERE id = $1
				UNION ALL SELECT d.id FROM drive_items d JOIN down ON d.parent_id = down.id
			)
			UPDATE drive_items SET space_kind = 'personal', space_user_id = $2, space_team_id = NULL
			WHERE id IN (SELECT id FROM down)`, it.ID, owner); err != nil {
			return uuid.Nil, fmt.Errorf("drive: restore to My files: %w", err)
		}
	}
	return root, nil
}

// DeleteForever deletes things in the trash forever, rows and bytes, all or
// nothing. Only their owner may; somebody else who can see one is refused.
func (s *Service) DeleteForever(ctx context.Context, orgID, userID uuid.UUID, ids []uuid.UUID) error {
	ids = unique(ids)
	if len(ids) == 0 {
		return apperrors.New(apperrors.CodeBadRequest, "Choose something to delete forever.")
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return err
	}
	var gone []*leftovers
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var items []*row
		for _, id := range ids {
			it, err := loadFor(ctx, tx, orgID, userID, id, true)
			if err != nil {
				return err
			}
			if roleOf(it, userID) == "" && !same(it.TrashedBy, userID) {
				return errNotFound
			}
			if it.trashed() && !it.trashRoot() {
				// Inside something trashed with it: that is what is in the trash.
				return errNotFound
			}
			items = append(items, it)
		}
		for _, it := range items {
			if !it.trashed() {
				return apperrors.New(apperrors.CodeBadRequest, "Only something in the trash can be deleted forever.")
			}
			if !same(it.OwnerID, userID) {
				return apperrors.New(apperrors.CodeForbidden, fmt.Sprintf("Only the owner of %s can delete it forever.", it.Name))
			}
		}
		for _, it := range items {
			l, err := s.purge(ctx, tx, orgID, it)
			if err != nil {
				return err
			}
			gone = append(gone, l)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, l := range gone {
		s.removeLeftovers(ctx, l)
	}
	return nil
}

// EmptyTrash deletes forever every thing in the trash the caller owns, and
// answers how many.
func (s *Service) EmptyTrash(ctx context.Context, orgID, userID uuid.UUID) (int, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return 0, err
	}
	return s.purgeWhere(ctx, `i.org_id = $1 AND i.owner_id = $2`, orgID, userID)
}

// SweepTrash deletes forever, rows and bytes, everything trashed more than
// TrashDays before now, and answers how many things in the trash it deleted.
// cmd/teamup runs it hourly.
func (s *Service) SweepTrash(ctx context.Context, now time.Time) (int, error) {
	return s.purgeWhere(ctx, `i.trashed_at < $1`, now.Add(-trashFor))
}

// purgeWhere deletes forever each thing in the trash that cond (on i) picks,
// one transaction each, so one failure leaves the rest done.
func (s *Service) purgeWhere(ctx context.Context, cond string, args ...any) (int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT i.id, i.org_id FROM drive_items i
		WHERE i.trashed_at IS NOT NULL AND i.trash_root_id = i.id AND `+cond+`
		ORDER BY i.trashed_at`, args...)
	if err != nil {
		return 0, fmt.Errorf("drive: find trash: %w", err)
	}
	type target struct{ id, org uuid.UUID }
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.org); err != nil {
			rows.Close()
			return 0, fmt.Errorf("drive: find trash: %w", err)
		}
		targets = append(targets, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("drive: find trash: %w", err)
	}
	done := 0
	var firstErr error
	for _, t := range targets {
		var gone *leftovers
		err := s.inTx(ctx, func(tx pgx.Tx) error {
			it, err := loadRow(ctx, tx, t.org, t.id, true)
			if err != nil {
				return err
			}
			if !it.trashed() || !it.trashRoot() {
				return errNotFound // restored meanwhile
			}
			gone, err = s.purge(ctx, tx, t.org, it)
			return err
		})
		if err != nil {
			if apperrors.IsCode(err, apperrors.CodeNotFound) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		s.removeLeftovers(ctx, gone)
		done++
	}
	return done, firstErr
}

// purge deletes one thing in the trash and what was trashed with it, and
// answers the keys whose bytes are to go once the transaction commits.
//
// What else sits below it is kept, as its own thing in the trash in its
// owner's My files: something trashed on its own from inside it earlier, and
// a file somebody else owns, which is theirs to delete.
func (s *Service) purge(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, it *row) (*leftovers, error) {
	if it.isFolder() {
		keep, err := tx.Query(ctx, `
			WITH RECURSIVE grp AS (
				SELECT id FROM drive_items WHERE id = $1
				UNION ALL
				SELECT d.id FROM drive_items d JOIN grp g ON d.parent_id = g.id WHERE d.trash_root_id = $1
			)
			SELECT d.id, d.owner_id, d.trashed_at IS NULL FROM drive_items d
			WHERE (d.parent_id IN (SELECT id FROM grp) AND d.trash_root_id IS DISTINCT FROM $1)
			   OR (d.id IN (SELECT id FROM grp) AND d.kind = 'file' AND d.owner_id IS NOT NULL
			       AND d.owner_id IS DISTINCT FROM $2)`, it.ID, it.OwnerID)
		if err != nil {
			return nil, fmt.Errorf("drive: delete forever: %w", err)
		}
		type kept struct {
			id    uuid.UUID
			owner *uuid.UUID
			live  bool
		}
		var keeps []kept
		for keep.Next() {
			var k kept
			if err := keep.Scan(&k.id, &k.owner, &k.live); err != nil {
				keep.Close()
				return nil, fmt.Errorf("drive: delete forever: %w", err)
			}
			keeps = append(keeps, k)
		}
		keep.Close()
		if err := keep.Err(); err != nil {
			return nil, fmt.Errorf("drive: delete forever: %w", err)
		}
		for _, k := range keeps {
			owner := it.OwnerID
			if k.owner != nil {
				owner = k.owner
			}
			if owner == nil {
				continue // nobody to keep it for: it goes with the folder
			}
			root, err := myFilesRoot(ctx, tx, orgID, *owner)
			if err != nil {
				return nil, err
			}
			// Kept in the trash, as its own thing there, until its owner
			// restores it (to their My files) or it is swept in its turn.
			if _, err := tx.Exec(ctx, `
				WITH RECURSIVE down AS (
					SELECT id FROM drive_items WHERE id = $1
					UNION ALL SELECT d.id FROM drive_items d JOIN down ON d.parent_id = down.id
				)
				UPDATE drive_items
				SET space_kind = 'personal', space_user_id = $2, space_team_id = NULL,
				    trashed_at = COALESCE(trashed_at, $3), trashed_by = COALESCE(trashed_by, $4),
				    trash_root_id = CASE WHEN id = $1 THEN $1 WHEN trash_root_id = $5 THEN $1 ELSE trash_root_id END
				WHERE id IN (SELECT id FROM down)`,
				k.id, *owner, it.TrashedAt, it.TrashedBy, it.ID); err != nil {
				return nil, fmt.Errorf("drive: keep %s: %w", k.id, err)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE drive_items SET parent_id = $2, trashed_from_id = NULL WHERE id = $1`, k.id, root); err != nil {
				return nil, fmt.Errorf("drive: keep %s: %w", k.id, err)
			}
		}
	}

	var keys []string
	rows, err := tx.Query(ctx, `
		SELECT object_key FROM drive_items WHERE trash_root_id = $1 AND object_key IS NOT NULL
		UNION ALL
		SELECT u.object_key FROM drive_uploads u JOIN drive_items d ON d.id = u.parent_id WHERE d.trash_root_id = $1`, it.ID)
	if err != nil {
		return nil, fmt.Errorf("drive: delete forever: %w", err)
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return nil, fmt.Errorf("drive: delete forever: %w", err)
		}
		keys = append(keys, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("drive: delete forever: %w", err)
	}
	// Uploads still going into these folders can never finish; their parts go
	// too, once the rows are gone.
	parts, err := tx.Query(ctx, `
		SELECT u.multipart_id FROM drive_uploads u JOIN drive_items d ON d.id = u.parent_id
		WHERE d.trash_root_id = $1 AND u.multipart_id IS NOT NULL`, it.ID)
	if err != nil {
		return nil, fmt.Errorf("drive: delete forever: %w", err)
	}
	var multiparts []uuid.UUID
	for parts.Next() {
		var id uuid.UUID
		if err := parts.Scan(&id); err != nil {
			parts.Close()
			return nil, fmt.Errorf("drive: delete forever: %w", err)
		}
		multiparts = append(multiparts, id)
	}
	parts.Close()
	if err := parts.Err(); err != nil {
		return nil, fmt.Errorf("drive: delete forever: %w", err)
	}
	// Files sent to yourself go out of your chat with it (the trigger on
	// drive_items marks them removed); their conversations are told after.
	chatFiles, err := chatFilesOf(ctx, tx, orgID, it.ID)
	if err != nil {
		return nil, err
	}
	// Everything trashed with it goes with it (trash_root_id and parent_id
	// both cascade).
	if _, err := tx.Exec(ctx, `DELETE FROM drive_items WHERE id = $1`, it.ID); err != nil {
		return nil, fmt.Errorf("drive: delete forever: %w", err)
	}
	return &leftovers{orgID: orgID, keys: keys, multiparts: multiparts, chatFiles: chatFiles}, nil
}

// leftovers are what storage holds for things deleted forever, removed once
// their rows are gone.
type leftovers struct {
	orgID      uuid.UUID
	keys       []string
	multiparts []uuid.UUID
	// chatFiles are files sent to yourself that went with them.
	chatFiles []files.RemovedFile
}

func (s *Service) removeLeftovers(ctx context.Context, l *leftovers) {
	if l == nil {
		return
	}
	for _, id := range l.multiparts {
		s.store.AbortDriveMultipart(ctx, l.orgID, id)
	}
	for _, k := range l.keys {
		s.removeBytes(ctx, k)
	}
	for _, f := range l.chatFiles {
		s.store.TellRemoved(ctx, f)
	}
}
