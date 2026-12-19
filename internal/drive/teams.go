package drive

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
)

// Team folders (stage 5).
//
// Every team that is not deleted has a folder, its space's root made the
// first time somebody on the team lists their spaces. The team's direct
// members and its manager are editors of everything in it (access.go). The
// root is called whatever the team is called now (rowColumns), so renaming the
// team renames the folder at once.
//
// Deleting a team hands its folder over (HandOverTeamFolder): internal/org
// calls it inside the transaction that deletes the team, so the two commit or
// roll back together.

// NotifyHandover is the kind of the notification a person gets when a folder
// is handed over to them: a deleted team's folder, or a leaver's files.
const NotifyHandover = "drive.handover"

// ActionTeamFolderHandedOver is the audit action of a team folder hand-over.
const ActionTeamFolderHandedOver = "drive.team_folder_handed_over"

// handoverSuffix ends the name of a handed-over team folder.
const handoverSuffix = " (team folder)"

// teamSpaces lists the folders of the teams userID is on or runs, making the
// roots of those never listed before. Two first visits at once make one root:
// the unique index drive_root_team decides.
func teamSpaces(ctx context.Context, q querier, orgID, userID uuid.UUID) ([]TeamSpace, error) {
	if _, err := q.Exec(ctx, `
		INSERT INTO drive_items (org_id, space_kind, space_team_id, parent_id, kind, name)
		SELECT t.org_id, 'team', t.id, NULL, 'folder', left(t.name, 255)
		FROM teams t
		WHERE t.org_id = $1 AND t.id IN (`+teamsOf("$2")+`)
		  AND NOT EXISTS (SELECT 1 FROM drive_items d
		                  WHERE d.space_team_id = t.id AND d.space_kind = 'team' AND d.parent_id IS NULL)
		ON CONFLICT (space_team_id) WHERE parent_id IS NULL AND space_kind = 'team' DO NOTHING`,
		orgID, userID); err != nil {
		return nil, fmt.Errorf("drive: make team folders: %w", err)
	}
	rows, err := q.Query(ctx, `
		SELECT t.id, t.name, d.id
		FROM teams t
		JOIN drive_items d ON d.space_team_id = t.id AND d.space_kind = 'team' AND d.parent_id IS NULL
		WHERE t.org_id = $1 AND t.id IN (`+teamsOf("$2")+`)
		ORDER BY lower(t.name), t.name, t.id`, orgID, userID)
	if err != nil {
		return nil, fmt.Errorf("drive: list team folders: %w", err)
	}
	defer rows.Close()
	out := []TeamSpace{}
	for rows.Next() {
		var s TeamSpace
		if err := rows.Scan(&s.TeamID, &s.Name, &s.RootID); err != nil {
			return nil, fmt.Errorf("drive: list team folders: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// TeamFolderContents is what a team's folder holds: its files, the trash
// included, and their bytes. It makes nothing, so a team whose folder was
// never made answers 0, 0.
func (s *Service) TeamFolderContents(ctx context.Context, orgID, teamID uuid.UUID) (int, int64, error) {
	return teamFolderContents(ctx, s.db, orgID, teamID)
}

func teamFolderContents(ctx context.Context, q querier, orgID, teamID uuid.UUID) (int, int64, error) {
	var n int
	var bytes int64
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(size_bytes), 0)::bigint FROM drive_items
		WHERE org_id = $1 AND space_kind = 'team' AND space_team_id = $2 AND kind = 'file'`,
		orgID, teamID).Scan(&n, &bytes); err != nil {
		return 0, 0, fmt.Errorf("drive: read team folder: %w", err)
	}
	return n, bytes, nil
}

// handedOverName is "<team> (team folder)", numbered at its very end while
// that is taken in the folder, among items not in the trash.
func handedOverName(ctx context.Context, q querier, folderID uuid.UUID, team string) (string, error) {
	return numberedAtEnd(ctx, q, folderID, team+handoverSuffix)
}

// numberedAtEnd is base, cut to the longest name allowed, or while that is
// taken in the folder (ignoring case and the trash) base numbered at its very
// end: "Asha Patel (2)", then "(3)". Unlike freeName it never numbers before
// what looks like an extension, since a person's or a team's name has none.
func numberedAtEnd(ctx context.Context, q querier, folderID uuid.UUID, base string) (string, error) {
	if r := []rune(base); len(r) > maxNameRunes {
		base = string(r[:maxNameRunes])
	}
	candidate := base
	for n := 2; n <= 10000; n++ {
		taken, err := nameTaken(ctx, q, folderID, candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
		suffix := fmt.Sprintf(" (%d)", n)
		head := base
		if room := maxNameRunes - utf8.RuneCountInString(suffix); utf8.RuneCountInString(head) > room {
			head = string([]rune(head)[:room])
		}
		candidate = head + suffix
	}
	return "", clash(base)
}

// HandOverTeamFolder hands a team's folder to receiverID inside tx, the
// transaction that deletes the team.
//
// A folder holding no file, the trash included, or never made, is removed with
// whatever empty folders are in it, and nothing is made anywhere. Otherwise
// the whole tree, trash included, moves into the receiver's My files: the root
// keeps its id and becomes "<team> (team folder)", every item is marked as
// handed over from the team, every folder becomes the receiver's, files keep
// their owners, and grants, link access, the trash and object keys stay as
// they were. One audit row is written in tx.
//
// The answered function, nil when there is nobody to tell, sends the receiver
// a notification; the caller runs it once tx has committed, and never when it
// rolls back.
func (s *Service) HandOverTeamFolder(ctx context.Context, tx pgx.Tx, orgID, actorID, teamID, receiverID uuid.UUID) (func(context.Context), error) {
	var root uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id FROM drive_items
		WHERE org_id = $1 AND space_kind = 'team' AND space_team_id = $2 AND parent_id IS NULL
		FOR UPDATE`, orgID, teamID).Scan(&root)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil // never made: nothing to hand over
	}
	if err != nil {
		return nil, fmt.Errorf("drive: hand over a team folder: %w", err)
	}
	// Everything in the folder holds still until the delete commits.
	if _, err := tx.Exec(ctx, `
		SELECT 1 FROM drive_items WHERE org_id = $1 AND space_kind = 'team' AND space_team_id = $2 FOR UPDATE`,
		orgID, teamID); err != nil {
		return nil, fmt.Errorf("drive: hand over a team folder: %w", err)
	}
	files, bytes, err := teamFolderContents(ctx, tx, orgID, teamID)
	if err != nil {
		return nil, err
	}
	if files == 0 {
		return s.removeEmptyTeamFolder(ctx, tx, orgID, teamID)
	}

	var team string
	if err := tx.QueryRow(ctx, `SELECT name FROM teams WHERE id = $1 AND org_id = $2`, teamID, orgID).Scan(&team); err != nil {
		return nil, fmt.Errorf("drive: read the team: %w", err)
	}
	home, err := myFilesRoot(ctx, tx, orgID, receiverID)
	if err != nil {
		return nil, err
	}
	if err := lockRow(ctx, tx, home); err != nil {
		return nil, err
	}
	name, err := handedOverName(ctx, tx, home, team)
	if err != nil {
		return nil, err
	}
	// One statement, so the root is never a second root of the receiver's
	// space on the way.
	if _, err := tx.Exec(ctx, `
		UPDATE drive_items
		SET space_kind = 'personal', space_user_id = $3, space_team_id = NULL,
		    handed_over_from_team = $2,
		    owner_id = CASE WHEN kind = 'folder' THEN $3 ELSE owner_id END,
		    parent_id = CASE WHEN id = $4 THEN $5 ELSE parent_id END,
		    name = CASE WHEN id = $4 THEN $6 ELSE name END
		WHERE org_id = $1 AND space_kind = 'team' AND space_team_id = $2`,
		orgID, teamID, receiverID, root, home, name); err != nil {
		if isUniqueViolation(err) {
			return nil, clash(name)
		}
		return nil, fmt.Errorf("drive: hand over a team folder: %w", err)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		OrgID:        orgID,
		ActorID:      actorID,
		Action:       ActionTeamFolderHandedOver,
		ResourceType: "team",
		ResourceID:   &teamID,
		New: map[string]any{
			"teamId":     teamID,
			"teamName":   team,
			"receiverId": receiverID,
			"folderId":   root,
			"fileCount":  files,
			"bytes":      bytes,
		},
	}); err != nil {
		return nil, err
	}

	if s.notifier == nil {
		return nil, nil
	}
	title := fmt.Sprintf("The %s team's folder is now in your Drive, in the folder %s.", team, name)
	body := "Its files keep their owners. Open it to see what the team kept there."
	data := map[string]any{"itemId": root.String(), "itemKind": "folder"}
	return func(ctx context.Context) {
		if err := s.notifier.Notify(ctx, orgID, receiverID, NotifyHandover, title, body, data); err != nil {
			s.logger.Warn().Err(err).Str("team", teamID.String()).Msg("could not tell somebody a team folder was handed to them")
		}
	}, nil
}

// removeEmptyTeamFolder deletes a team folder holding no file: its root and
// any empty folders under it. Uploads still on their way into it go too, and
// their bytes, if any arrived, are removed once the delete has committed.
func (s *Service) removeEmptyTeamFolder(ctx context.Context, tx pgx.Tx, orgID, teamID uuid.UUID) (func(context.Context), error) {
	type upload struct {
		key       string
		multipart *uuid.UUID
	}
	rows, err := tx.Query(ctx, `
		DELETE FROM drive_uploads u USING drive_items d
		WHERE u.parent_id = d.id AND d.org_id = $1 AND d.space_kind = 'team' AND d.space_team_id = $2
		RETURNING u.object_key, u.multipart_id`, orgID, teamID)
	if err != nil {
		return nil, fmt.Errorf("drive: remove a team folder: %w", err)
	}
	var pending []upload
	for rows.Next() {
		var u upload
		if err := rows.Scan(&u.key, &u.multipart); err != nil {
			rows.Close()
			return nil, fmt.Errorf("drive: remove a team folder: %w", err)
		}
		pending = append(pending, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("drive: remove a team folder: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM drive_items WHERE org_id = $1 AND space_kind = 'team' AND space_team_id = $2`,
		orgID, teamID); err != nil {
		return nil, fmt.Errorf("drive: remove a team folder: %w", err)
	}
	if len(pending) == 0 {
		return nil, nil
	}
	return func(ctx context.Context) {
		for _, u := range pending {
			if u.multipart != nil {
				s.store.AbortDriveMultipart(ctx, orgID, *u.multipart)
			}
			s.removeBytes(ctx, u.key)
		}
	}, nil
}
