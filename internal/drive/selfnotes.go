package drive

// Files you send yourself (owner, 27 Dec 2026). A file sent in your own chat
// (internal/chat, self.go) is also a file in your Drive, in a folder
// "Sent to myself" in My files. It is one stored object, not a copy: the Drive
// item owns the bytes and counts against you as My files, and the chat's
// attachment points at the item (attachments.drive_item_id) and counts for
// nothing while it does (internal/quota).
//
// The two stay one file:
//   - deleted forever in Drive, by you, by emptying the trash or by the
//     sweep, it is removed from the chat too (a trigger on drive_items marks
//     the attachment removed, and its bytes as Drive's to delete);
//   - removed in the chat, or with its message deleted, the Drive item goes
//     (internal/files RemoveSentFile, internal/chat deleteMessage);
//   - in the trash it still opens from the chat, counted once, as trash, and
//     restoring it changes nothing there;
//   - renamed or moved in Drive, the chat still shows the name it was sent with.

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/files"
)

// SentToMyselfFolder is the folder in My files that files sent to yourself go into.
const SentToMyselfFolder = "Sent to myself"

// FilesSentToSelf makes each file just sent in userID's own chat a Drive file
// of theirs in "Sent to myself", over the same object, all or nothing. A
// file already in Drive, removed, or not theirs is left alone. Nothing is
// checked against their storage: the bytes counted as chat now count as My
// files, the same number.
func (s *Service) FilesSentToSelf(ctx context.Context, orgID, userID uuid.UUID, attachmentIDs []uuid.UUID) error {
	if len(attachmentIDs) == 0 {
		return nil
	}
	return s.inTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, filename, content_type, size_bytes, object_key, scan FROM attachments
			WHERE id = ANY($1) AND org_id = $2 AND uploaded_by = $3 AND category = 'chat'
			  AND message_id IS NOT NULL AND drive_item_id IS NULL
			  AND removed_at IS NULL AND deleted_at IS NULL
			ORDER BY created_at, id
			FOR UPDATE`, attachmentIDs, orgID, userID)
		if err != nil {
			return fmt.Errorf("drive: files sent to yourself: %w", err)
		}
		type sent struct {
			id                     uuid.UUID
			name, contentType, key string
			size                   int64
			// scan is what the virus scanner said of the chat file, kept on
			// the Drive file that is the same object.
			scan *string
		}
		var todo []sent
		for rows.Next() {
			var f sent
			if err := rows.Scan(&f.id, &f.name, &f.contentType, &f.size, &f.key, &f.scan); err != nil {
				rows.Close()
				return fmt.Errorf("drive: files sent to yourself: %w", err)
			}
			todo = append(todo, f)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return fmt.Errorf("drive: files sent to yourself: %w", err)
		}
		if len(todo) == 0 {
			return nil
		}

		folder, err := sentToMyself(ctx, tx, orgID, userID)
		if err != nil {
			return err
		}
		for _, f := range todo {
			name, err := freeName(ctx, tx, folder, driveNameFor(f.name))
			if err != nil {
				return err
			}
			id := uuid.New()
			if _, err := tx.Exec(ctx, `
				INSERT INTO drive_items (id, org_id, space_kind, space_user_id, parent_id, kind, name,
				                         owner_id, object_key, content_type, size_bytes, created_by, updated_by, scan)
				VALUES ($1, $2, 'personal', $3, $4, 'file', $5, $3, $6, $7, $8, $3, $3, $9)`,
				id, orgID, userID, folder, name, f.key, truncate(f.contentType, 128), f.size, f.scan); err != nil {
				return fmt.Errorf("drive: record a file sent to yourself: %w", err)
			}
			if _, err := tx.Exec(ctx, `UPDATE attachments SET drive_item_id = $2 WHERE id = $1`, f.id, id); err != nil {
				return fmt.Errorf("drive: link a file sent to yourself: %w", err)
			}
		}
		return nil
	})
}

// sentToMyself is the "Sent to myself" folder at the top of userID's My files,
// made when there is none. Renamed, moved away or in the trash, the next file
// makes a new one. The root is locked first, so two sends at once make one.
func sentToMyself(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID) (uuid.UUID, error) {
	root, err := myFilesRoot(ctx, tx, orgID, userID)
	if err != nil {
		return uuid.Nil, err
	}
	if err := lockRow(ctx, tx, root); err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = tx.QueryRow(ctx, `
		SELECT id FROM drive_items
		WHERE parent_id = $1 AND kind = 'folder' AND lower(name) = lower($2) AND trashed_at IS NULL`,
		root, SentToMyselfFolder).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != pgx.ErrNoRows {
		return uuid.Nil, fmt.Errorf("drive: find %s: %w", SentToMyselfFolder, err)
	}
	// Something else by that name sits there (a file): the folder takes the next free name.
	name, err := freeName(ctx, tx, root, SentToMyselfFolder)
	if err != nil {
		return uuid.Nil, err
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO drive_items (org_id, space_kind, space_user_id, parent_id, kind, name, owner_id, created_by, updated_by)
		VALUES ($1, 'personal', $2, $3, 'folder', $4, $2, $2, $2)
		RETURNING id`, orgID, userID, root, name).Scan(&id); err != nil {
		return uuid.Nil, fmt.Errorf("drive: make %s: %w", SentToMyselfFolder, err)
	}
	return id, nil
}

// chatFilesOf lists the chat files that are the Drive files about to be
// deleted forever with it, so their conversations can be told once they are.
func chatFilesOf(ctx context.Context, tx pgx.Tx, orgID, trashRoot uuid.UUID) ([]files.RemovedFile, error) {
	rows, err := tx.Query(ctx, `
		SELECT a.id, a.ref_id, a.message_id, d.owner_id
		FROM attachments a JOIN drive_items d ON d.id = a.drive_item_id
		WHERE d.trash_root_id = $1 AND a.removed_at IS NULL`, trashRoot)
	if err != nil {
		return nil, fmt.Errorf("drive: chat files: %w", err)
	}
	defer rows.Close()
	var out []files.RemovedFile
	for rows.Next() {
		f := files.RemovedFile{OrgID: orgID, Category: "chat"}
		var owner *uuid.UUID
		if err := rows.Scan(&f.ID, &f.RefID, &f.MessageID, &owner); err != nil {
			return nil, fmt.Errorf("drive: chat files: %w", err)
		}
		if owner != nil {
			f.RemovedBy = *owner
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
