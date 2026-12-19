package drive

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
)

// The leaver hand-over (stage 7).
//
// Deactivating somebody hands their Drive to a receiver: internal/org calls
// HandOverLeaverFiles inside the transaction that deactivates them, so the two
// commit or roll back together. Their My files moves, tree and trash and all,
// into a folder named after them in the receiver's My files; what they owned
// anywhere else (a team folder, the organization folder, somebody else's
// folder) stays where it is and becomes the receiver's. Nothing is copied and
// no object key changes (ADR 0004).

// ActionLeaverHandedOver is the audit action of a leaver's hand-over.
const ActionLeaverHandedOver = "storage.handover"

// LeaverFilesContents is what deactivating somebody would hand over: the Drive
// files they own, wherever they are, the trash included, and their bytes. A
// file somebody else owns in their My files moves with it but is not counted,
// since nobody's usage changes for it. It makes nothing, so somebody who never
// used Drive answers 0, 0.
func (s *Service) LeaverFilesContents(ctx context.Context, orgID, userID uuid.UUID) (int, int64, error) {
	return leaverFilesContents(ctx, s.db, orgID, userID)
}

func leaverFilesContents(ctx context.Context, q querier, orgID, userID uuid.UUID) (int, int64, error) {
	var n int
	var bytes int64
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(size_bytes), 0)::bigint FROM drive_items
		WHERE org_id = $1 AND owner_id = $2 AND kind = 'file'`,
		orgID, userID).Scan(&n, &bytes); err != nil {
		return 0, 0, fmt.Errorf("drive: read a leaver's files: %w", err)
	}
	return n, bytes, nil
}

// HandOverLeaverFiles hands leaverID's Drive to receiverID inside tx, the
// transaction that deactivates the leaver.
//
// When the leaver owns no file and their My files holds no file, the trash
// included, nothing is made anywhere: no folder, no audit row, no
// notification. Otherwise:
//   - everything below the leaver's My files root moves, keeping its tree and
//     its ids, into one folder in the receiver's My files named after the
//     leaver (numbered at its end while that is taken). That folder is the
//     leaver's old root, renamed and moved, so trashed items whose parent was
//     the root, or which were trashed from it, now restore into it;
//   - every item the leaver owned, there or anywhere else, becomes the
//     receiver's; an item somebody else owns moves and keeps its owner;
//   - every item moved or re-owned names the leaver in handed_over_from;
//   - the trash, link access and grants the leaver gave stay as they were;
//   - one audit row is written in tx.
//
// Grants to the leaver are deleted in every case. The receiver's usage rises
// by what they now own, even past their quota: nothing is refused or deleted.
//
// The answered function, nil when there is nobody to tell, sends the receiver
// a notification; the caller runs it once tx has committed, and never when it
// rolls back.
func (s *Service) HandOverLeaverFiles(ctx context.Context, tx pgx.Tx, orgID, actorID, leaverID, receiverID uuid.UUID) (func(context.Context), error) {
	if leaverID == receiverID {
		return nil, errors.New("drive: a leaver's files cannot be handed to the leaver")
	}
	// Everything of the leaver's, in their My files and owned elsewhere, holds
	// still until the deactivation commits.
	if _, err := tx.Exec(ctx, `
		SELECT 1 FROM drive_items
		WHERE org_id = $1 AND ((space_kind = 'personal' AND space_user_id = $2) OR owner_id = $2)
		FOR UPDATE`, orgID, leaverID); err != nil {
		return nil, fmt.Errorf("drive: hand over a leaver's files: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM drive_grants WHERE org_id = $1 AND user_id = $2`, orgID, leaverID); err != nil {
		return nil, fmt.Errorf("drive: remove a leaver's grants: %w", err)
	}

	files, bytes, err := leaverFilesContents(ctx, tx, orgID, leaverID)
	if err != nil {
		return nil, err
	}
	var root *uuid.UUID
	var below, filesBelow int
	if err := tx.QueryRow(ctx, `
		SELECT (SELECT id FROM drive_items
		        WHERE org_id = $1 AND space_kind = 'personal' AND space_user_id = $2 AND parent_id IS NULL),
		       COUNT(*) FILTER (WHERE parent_id IS NOT NULL),
		       COUNT(*) FILTER (WHERE parent_id IS NOT NULL AND kind = 'file')
		FROM drive_items
		WHERE org_id = $1 AND space_kind = 'personal' AND space_user_id = $2`,
		orgID, leaverID).Scan(&root, &below, &filesBelow); err != nil {
		return nil, fmt.Errorf("drive: read a leaver's My files: %w", err)
	}

	if files == 0 && filesBelow == 0 {
		// Nothing to hand over. A folder the leaver made elsewhere, empty,
		// is still not left owned by somebody who has gone.
		if _, err := tx.Exec(ctx, `
			UPDATE drive_items SET owner_id = $3, handed_over_from = $2
			WHERE org_id = $1 AND owner_id = $2
			  AND NOT (space_kind = 'personal' AND space_user_id = $2)`,
			orgID, leaverID, receiverID); err != nil {
			return nil, fmt.Errorf("drive: hand over a leaver's folders: %w", err)
		}
		return nil, nil
	}

	var leaver string
	if err := tx.QueryRow(ctx, `SELECT name FROM users WHERE id = $1 AND org_id = $2`, leaverID, orgID).Scan(&leaver); err != nil {
		return nil, fmt.Errorf("drive: read the leaver: %w", err)
	}

	var folder *uuid.UUID
	var name string
	if root != nil && below > 0 {
		home, err := myFilesRoot(ctx, tx, orgID, receiverID)
		if err != nil {
			return nil, err
		}
		if err := lockRow(ctx, tx, home); err != nil {
			return nil, err
		}
		if name, err = numberedAtEnd(ctx, tx, home, leaver); err != nil {
			return nil, err
		}
		// One statement, so the old root is never a second root of the
		// receiver's space on the way.
		if _, err := tx.Exec(ctx, `
			UPDATE drive_items
			SET space_user_id = $3, handed_over_from = $2,
			    owner_id = CASE WHEN id = $4 OR owner_id = $2 THEN $3 ELSE owner_id END,
			    parent_id = CASE WHEN id = $4 THEN $5 ELSE parent_id END,
			    name = CASE WHEN id = $4 THEN $6 ELSE name END,
			    updated_at = CASE WHEN id = $4 THEN NOW() ELSE updated_at END
			WHERE org_id = $1 AND space_kind = 'personal' AND space_user_id = $2`,
			orgID, leaverID, receiverID, *root, home, name); err != nil {
			if isUniqueViolation(err) {
				return nil, clash(name)
			}
			return nil, fmt.Errorf("drive: hand over a leaver's My files: %w", err)
		}
		folder = root
	}

	// What the leaver owned anywhere else stays where it is.
	if _, err := tx.Exec(ctx, `
		UPDATE drive_items SET owner_id = $3, handed_over_from = $2
		WHERE org_id = $1 AND owner_id = $2`,
		orgID, leaverID, receiverID); err != nil {
		return nil, fmt.Errorf("drive: hand over a leaver's files: %w", err)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		OrgID:        orgID,
		ActorID:      actorID,
		Action:       ActionLeaverHandedOver,
		ResourceType: "user",
		ResourceID:   &leaverID,
		New: map[string]any{
			"leaverId":   leaverID,
			"leaverName": leaver,
			"receiverId": receiverID,
			"folderId":   folder,
			"fileCount":  files,
			"bytes":      bytes,
		},
	}); err != nil {
		return nil, err
	}

	if s.notifier == nil {
		return nil, nil
	}
	var title, body string
	data := map[string]any{}
	if folder != nil {
		title = fmt.Sprintf("%s's files are now in your Drive, in the folder %s.", leaver, name)
		body = "Files other people own keep their owners. Open the folder to see what they kept there."
		data["itemId"] = folder.String()
		data["itemKind"] = "folder"
	} else {
		title = fmt.Sprintf("%s's files are now yours in Drive.", leaver)
		body = "They stay in the team and shared folders they were in."
	}
	return func(ctx context.Context) {
		if err := s.notifier.Notify(ctx, orgID, receiverID, NotifyHandover, title, body, data); err != nil {
			s.logger.Warn().Err(err).Str("leaver", leaverID.String()).Msg("could not tell somebody a leaver's files were handed to them")
		}
	}, nil
}
