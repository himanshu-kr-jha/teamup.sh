package org

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// TeamFolders is Drive's side of deleting a team: every team has a folder in
// Drive, and deleting the team hands the folder to a receiver. An interface,
// so this package does not depend on Drive; *drive.Service satisfies it.
type TeamFolders interface {
	// TeamFolderContents is what the team's folder holds: its files, trash
	// included, and their bytes. It makes nothing: a team whose folder was
	// never made answers 0, 0.
	TeamFolderContents(ctx context.Context, orgID, teamID uuid.UUID) (fileCount int, bytes int64, err error)
	// HandOverTeamFolder hands the team's folder to receiverID inside tx, the
	// transaction that deletes the team. The answered function (nil allowed)
	// runs once the transaction has committed, and never when it rolls back:
	// Drive tells the receiver there.
	HandOverTeamFolder(ctx context.Context, tx pgx.Tx, orgID, actorID, teamID, receiverID uuid.UUID) (func(context.Context), error)
}

// SetTeamFolders wires Drive. Without it a team has no folder to hand over:
// the folder-handover route answers nothing to move, and deleting a team
// works as it did before Drive.
func (s *Service) SetTeamFolders(f TeamFolders) { s.folders = f }

// FolderHandover is what deleting a team would do with its Drive folder: who
// receives it unless somebody else is chosen, and what it holds.
type FolderHandover struct {
	DefaultReceiverID uuid.UUID `json:"defaultReceiverId"`
	FileCount         int       `json:"fileCount"`
	Bytes             int64     `json:"bytes"`
}

// errBadReceiver refuses a receiver who is not an active member of the
// caller's organization, or not a person at all.
var errBadReceiver = apperrors.New(apperrors.CodeBadRequest,
	"Choose an active member of your organization to receive the team's folder.")

// defaultReceiver is who receives a team's folder when nobody is chosen: the
// team's manager while they are an active member of the organization,
// otherwise the person deleting the team. It answers ErrNotFound for a team
// that does not exist, is deleted or is another organization's.
func defaultReceiver(ctx context.Context, q querier, orgID, teamID, actorID uuid.UUID) (uuid.UUID, error) {
	var manager *uuid.UUID
	err := q.QueryRow(ctx, `
		SELECT u.id FROM teams t
		LEFT JOIN users u ON u.id = t.manager_id AND u.org_id = t.org_id
		                 AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
		WHERE t.id = $1 AND t.org_id = $2 AND t.deleted_at IS NULL`, teamID, orgID).Scan(&manager)
	if err == pgx.ErrNoRows {
		return uuid.Nil, apperrors.ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("read team manager: %w", err)
	}
	if manager != nil {
		return *manager, nil
	}
	return actorID, nil
}

// FolderHandover answers what deleting the team would hand over, and to whom
// by default. It makes and moves nothing.
func (s *Service) FolderHandover(ctx context.Context, orgID, teamID, actorID uuid.UUID) (*FolderHandover, error) {
	receiver, err := defaultReceiver(ctx, s.db, orgID, teamID, actorID)
	if err != nil {
		return nil, err
	}
	out := &FolderHandover{DefaultReceiverID: receiver}
	if s.folders != nil {
		out.FileCount, out.Bytes, err = s.folders.TeamFolderContents(ctx, orgID, teamID)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ParseReceiver reads a folderTo as given in a request: empty is no choice
// (nil); anything that is not an id is refused as no active member is.
func ParseReceiver(raw string) (*uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, errBadReceiver
	}
	return &id, nil
}

// requireActiveMember refuses anybody who is not an active member of the
// organization.
func (s *Service) requireActiveMember(ctx context.Context, orgID, userID uuid.UUID) error {
	var ok bool
	if err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM users
		               WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL AND COALESCE(is_active, true))`,
		userID, orgID).Scan(&ok); err != nil {
		return fmt.Errorf("check receiver: %w", err)
	}
	if !ok {
		return errBadReceiver
	}
	return nil
}
