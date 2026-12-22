package webmail

import (
	"context"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Read and unread, moves, and emptying the trash. Each acts on messages by
// id, or on whole conversations by thread id; a conversation's messages in
// Sent and Drafts stay where they are when the rest of it moves.

// Selection is the messages a change acts on.
type Selection struct {
	IDs       []string `json:"ids"`
	ThreadIDs []string `json:"threadIds"`
}

// maxSelection bounds one change.
const maxSelection = 1000

// resolve answers the message ids a selection names in the account.
func (s *Service) resolve(ctx context.Context, accountID string, byRole map[string]mailhost.Folder, sel Selection, keepSent bool) ([]string, error) {
	if len(sel.IDs)+len(sel.ThreadIDs) == 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceNoIDs)
	}
	if len(sel.IDs)+len(sel.ThreadIDs) > maxSelection {
		return nil, apperrors.New(apperrors.CodeBadRequest, "Choose at most 1000 messages at once.")
	}
	ids := append([]string{}, sel.IDs...)
	if len(sel.ThreadIDs) > 0 {
		members, err := s.engine.ThreadEmailIDs(ctx, accountID, sel.ThreadIDs)
		if err != nil {
			return nil, engineErr(err, errThreadNotFound)
		}
		var all []string
		for _, t := range sel.ThreadIDs {
			if len(members[t]) == 0 {
				return nil, errThreadNotFound
			}
			all = append(all, members[t]...)
		}
		if keepSent {
			heads, err := s.engine.EmailHeads(ctx, accountID, all)
			if err != nil {
				return nil, engineErr(err, errThreadNotFound)
			}
			all = all[:0]
			for _, e := range heads {
				if e.MailboxIDs[byRole["sent"].ID] || e.MailboxIDs[byRole["drafts"].ID] {
					continue
				}
				all = append(all, e.ID)
			}
		}
		ids = append(ids, all...)
	}
	return ids, nil
}

// SetRead marks messages read or unread.
func (s *Service) SetRead(ctx context.Context, orgID, userID, boxID uuid.UUID, sel Selection, read bool) (int, error) {
	o, err := s.open(ctx, orgID, userID, boxID)
	if err != nil {
		return 0, err
	}
	ids, err := s.resolve(ctx, o.EngineID, nil, sel, false)
	if err != nil {
		return 0, err
	}
	var seen any
	if read {
		seen = true
	}
	if err := s.engine.UpdateEmails(ctx, o.EngineID, ids, map[string]any{"keywords/$seen": seen}); err != nil {
		return 0, engineErr(err, errMessageNotFound)
	}
	return len(ids), nil
}

// Move targets.
const (
	ToArchive = "archive"
	ToInbox   = "inbox"
	ToTrash   = "trash"
	ToJunk    = "junk"
	ToNotJunk = "notjunk"
)

// Move moves messages to a folder. Junk and notjunk also set the $junk and
// $notjunk keywords, which train the engine's spam filter for the account.
func (s *Service) Move(ctx context.Context, orgID, userID, boxID uuid.UUID, sel Selection, to string) (int, error) {
	patch := map[string]any{}
	role := to
	switch to {
	case ToArchive, ToInbox, ToTrash:
	case ToJunk:
		patch["keywords/$junk"] = true
		patch["keywords/$notjunk"] = nil
	case ToNotJunk:
		role = "inbox"
		patch["keywords/$notjunk"] = true
		patch["keywords/$junk"] = nil
	default:
		return 0, apperrors.New(apperrors.CodeBadRequest, SentenceBadTarget)
	}
	o, err := s.open(ctx, orgID, userID, boxID)
	if err != nil {
		return 0, err
	}
	byRole, err := s.folders(ctx, o.EngineID)
	if err != nil {
		return 0, engineErr(err, errFolderNotFound)
	}
	target, ok := byRole[role]
	if !ok {
		return 0, errFolderNotFound
	}
	ids, err := s.resolve(ctx, o.EngineID, byRole, sel, true)
	if err != nil {
		return 0, err
	}
	patch["mailboxIds"] = map[string]bool{target.ID: true}
	if err := s.engine.UpdateEmails(ctx, o.EngineID, ids, patch); err != nil {
		return 0, engineErr(err, errMessageNotFound)
	}
	return len(ids), nil
}

// EmptyTrash deletes everything in the mailbox's Trash for good.
func (s *Service) EmptyTrash(ctx context.Context, orgID, userID, boxID uuid.UUID) (int, error) {
	o, err := s.open(ctx, orgID, userID, boxID)
	if err != nil {
		return 0, err
	}
	byRole, err := s.folders(ctx, o.EngineID)
	if err != nil {
		return 0, engineErr(err, errFolderNotFound)
	}
	trash := byRole["trash"].ID
	deleted := 0
	for range 100 {
		ids, err := s.engine.EmailIDs(ctx, o.EngineID, map[string]any{"inMailbox": trash}, 500)
		if err != nil {
			return deleted, engineErr(err, errFolderNotFound)
		}
		if len(ids) == 0 {
			break
		}
		if err := s.engine.DestroyEmails(ctx, o.EngineID, ids); err != nil {
			return deleted, engineErr(err, errMessageNotFound)
		}
		deleted += len(ids)
	}
	if err := s.boxes.RefreshUsage(ctx, []uuid.UUID{o.ID}); err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not measure a mailbox after emptying its trash")
	}
	return deleted, nil
}
