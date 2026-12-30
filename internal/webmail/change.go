package webmail

import (
	"context"
	"sort"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Read and unread, moves, Undo, and emptying the trash. Each acts on
// messages by id, or on whole conversations by thread id.
//
// A move never touches a message in Sent or Drafts, however it is named: the
// person's own replies and drafts stay where they are when the conversation
// around them is archived, trashed or reported. A move takes a message out of
// the folders it is leaving (Inbox, Archive, Spam, Trash) and into the one it
// goes to, so any other folder a mail app put it in is kept. Each move answers
// where every message was before, so Undo puts them back exactly.

// Selection is the messages a change acts on. From, the folder the person is
// looking at (a role), narrows a conversation to its messages there.
type Selection struct {
	IDs       []string `json:"ids"`
	ThreadIDs []string `json:"threadIds"`
	From      string   `json:"from"`
}

// maxSelection bounds one change.
const maxSelection = 1000

// placeRoles are the folders a move takes a message out of.
var placeRoles = []string{"inbox", "archive", "junk", "trash"}

func checkSize(n int) error {
	if n == 0 {
		return apperrors.New(apperrors.CodeBadRequest, SentenceNoIDs)
	}
	if n > maxSelection {
		return apperrors.New(apperrors.CodeBadRequest, "Choose at most 1000 messages at once.")
	}
	return nil
}

// resolve answers the messages a selection names in the account, as the
// engine has them. With forMove, messages in Sent or Drafts are left out.
func (s *Service) resolve(ctx context.Context, accountID string, byRole map[string]mailhost.Folder, sel Selection, forMove bool) ([]mailhost.Email, error) {
	if err := checkSize(len(sel.IDs) + len(sel.ThreadIDs)); err != nil {
		return nil, err
	}
	fromThreads := map[string]bool{}
	ids := append([]string{}, sel.IDs...)
	if len(sel.ThreadIDs) > 0 {
		members, err := s.engine.ThreadEmailIDs(ctx, accountID, sel.ThreadIDs)
		if err != nil {
			return nil, engineErr(err, errThreadNotFound)
		}
		for _, t := range sel.ThreadIDs {
			if len(members[t]) == 0 {
				return nil, errThreadNotFound
			}
			for _, id := range members[t] {
				fromThreads[id] = true
				ids = append(ids, id)
			}
		}
	}
	heads, err := s.engine.EmailHeads(ctx, accountID, ids)
	if err != nil {
		return nil, engineErr(err, errMessageNotFound)
	}
	if len(heads) == 0 {
		return nil, errMessageNotFound
	}
	from, hasFrom := mailhost.Folder{}, false
	if sel.From != "" {
		if from, hasFrom = resolveFolder(byRole, sel.From); !hasFrom {
			return nil, errFolderNotFound
		}
	}
	seen := map[string]bool{}
	out := make([]mailhost.Email, 0, len(heads))
	for _, e := range heads {
		if seen[e.ID] {
			continue
		}
		seen[e.ID] = true
		if forMove && (e.MailboxIDs[byRole["sent"].ID] || e.MailboxIDs[byRole["drafts"].ID]) {
			continue
		}
		if fromThreads[e.ID] {
			// A conversation's messages where the person is looking, or,
			// without a folder, everywhere but Spam and Trash.
			if hasFrom && !e.MailboxIDs[from.ID] {
				continue
			}
			if !hasFrom && !visible(&e, byRole, "") {
				continue
			}
		}
		out = append(out, e)
	}
	return out, nil
}

// SetRead marks messages read or unread, and answers how many changed.
func (s *Service) SetRead(ctx context.Context, orgID, userID, boxID uuid.UUID, sel Selection, read bool) (int, error) {
	o, err := s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeChange)
	if err != nil {
		return 0, err
	}
	change := "unread"
	if read {
		change = "read"
	}
	// A receiver's change to a leaver's mailbox is in the trail first.
	if err := s.boxes.Record(ctx, o, userID, mailbox.ActionAccessChanged,
		map[string]any{"change": change, "ids": sel.IDs, "threadIds": sel.ThreadIDs}); err != nil {
		return 0, err
	}
	byRole, err := s.folders(ctx, o.EngineID)
	if err != nil {
		return 0, engineErr(err, errFolderNotFound)
	}
	emails, err := s.resolve(ctx, o.EngineID, byRole, sel, false)
	if err != nil {
		return 0, err
	}
	var seen any
	if read {
		seen = true
	}
	patches := map[string]map[string]any{}
	for _, e := range emails {
		patches[e.ID] = map[string]any{"keywords/$seen": seen}
	}
	done, err := s.engine.UpdateEach(ctx, o.EngineID, patches)
	if err != nil {
		return len(done), engineErr(err, errMessageNotFound)
	}
	return len(done), nil
}

// Move targets.
const (
	ToArchive = "archive"
	ToInbox   = "inbox"
	ToTrash   = "trash"
	ToJunk    = "junk"
	ToNotJunk = "notjunk"
)

// Previous is where a message was before a move, and its spam keywords:
// what Undo puts back.
type Previous struct {
	ID         string   `json:"id"`
	MailboxIDs []string `json:"mailboxIds"`
	Junk       bool     `json:"junk"`
	NotJunk    bool     `json:"notjunk"`
}

// MoveResult is what a move did: how many messages moved, and how to put
// each back.
type MoveResult struct {
	Moved   int        `json:"moved"`
	Restore []Previous `json:"restore"`
}

// Move moves messages to a folder. Junk and notjunk also set the $junk and
// $notjunk keywords, which train the engine's spam filter for the account.
func (s *Service) Move(ctx context.Context, orgID, userID, boxID uuid.UUID, sel Selection, to string) (*MoveResult, error) {
	keywords := map[string]any{}
	role := to
	switch to {
	case ToArchive, ToInbox, ToTrash:
	case ToJunk:
		keywords["keywords/$junk"] = true
		keywords["keywords/$notjunk"] = nil
	case ToNotJunk:
		role = "inbox"
		keywords["keywords/$notjunk"] = true
		keywords["keywords/$junk"] = nil
	default:
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceBadTarget)
	}
	o, err := s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeChange)
	if err != nil {
		return nil, err
	}
	if err := s.boxes.Record(ctx, o, userID, mailbox.ActionAccessChanged,
		map[string]any{"change": "move:" + to, "ids": sel.IDs, "threadIds": sel.ThreadIDs}); err != nil {
		return nil, err
	}
	byRole, err := s.folders(ctx, o.EngineID)
	if err != nil {
		return nil, engineErr(err, errFolderNotFound)
	}
	target, ok := byRole[role]
	if !ok {
		return nil, errFolderNotFound
	}
	emails, err := s.resolve(ctx, o.EngineID, byRole, sel, true)
	if err != nil {
		return nil, err
	}
	patches := map[string]map[string]any{}
	before := map[string]Previous{}
	junk, inJunk := byRole["junk"]
	outOfSpam := map[string]bool{}
	for _, e := range emails {
		p := map[string]any{}
		for k, v := range keywords {
			p[k] = v
		}
		wasSpam := e.Keywords["$junk"] || (inJunk && e.MailboxIDs[junk.ID])
		if wasSpam && (to == ToInbox || to == ToNotJunk) {
			// Moved out of Spam into the Inbox, a message is not spam: Move to
			// Inbox there is Not spam, so the engine learns it and an
			// invitation in it is read as a fresh arrival would be.
			p["keywords/$notjunk"] = true
			p["keywords/$junk"] = nil
			outOfSpam[e.ID] = true
		}
		for _, r := range placeRoles {
			if f, ok := byRole[r]; ok && f.ID != target.ID && e.MailboxIDs[f.ID] {
				p["mailboxIds/"+f.ID] = nil
			}
		}
		// Moved out of one of the other folders it was looked at in.
		if f, ok := byRole[otherPrefix+sel.From]; ok && f.ID != target.ID && e.MailboxIDs[f.ID] {
			p["mailboxIds/"+f.ID] = nil
		}
		p["mailboxIds/"+target.ID] = true
		patches[e.ID] = p
		prev := Previous{ID: e.ID, Junk: e.Keywords["$junk"], NotJunk: e.Keywords["$notjunk"]}
		for id, in := range e.MailboxIDs {
			if in {
				prev.MailboxIDs = append(prev.MailboxIDs, id)
			}
		}
		sort.Strings(prev.MailboxIDs)
		before[e.ID] = prev
	}
	done, err := s.engine.UpdateEach(ctx, o.EngineID, patches)
	out := &MoveResult{Moved: len(done), Restore: make([]Previous, 0, len(done))}
	sort.Strings(done)
	var invitations []string
	for _, id := range done {
		out.Restore = append(out.Restore, before[id])
		if outOfSpam[id] {
			invitations = append(invitations, id)
		}
	}
	s.outOfSpam(o, userID, invitations)
	if err != nil {
		return out, engineErr(err, errMessageNotFound)
	}
	return out, nil
}

// Restore puts messages back where a move found them, spam keywords and
// all: Undo.
func (s *Service) Restore(ctx context.Context, orgID, userID, boxID uuid.UUID, items []Previous) (int, error) {
	if err := checkSize(len(items)); err != nil {
		return 0, err
	}
	o, err := s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeChange)
	if err != nil {
		return 0, err
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	if err := s.boxes.Record(ctx, o, userID, mailbox.ActionAccessChanged, map[string]any{"change": "restore", "ids": ids}); err != nil {
		return 0, err
	}
	patches := map[string]map[string]any{}
	for _, it := range items {
		if it.ID == "" || len(it.MailboxIDs) == 0 {
			return 0, apperrors.New(apperrors.CodeBadRequest, "Say where each message goes back to.")
		}
		boxes := map[string]bool{}
		for _, id := range it.MailboxIDs {
			boxes[id] = true
		}
		var junk, notJunk any
		if it.Junk {
			junk = true
		}
		if it.NotJunk {
			notJunk = true
		}
		patches[it.ID] = map[string]any{"mailboxIds": boxes, "keywords/$junk": junk, "keywords/$notjunk": notJunk}
	}
	done, err := s.engine.UpdateEach(ctx, o.EngineID, patches)
	if err != nil {
		return len(done), engineErr(err, errMessageNotFound)
	}
	return len(done), nil
}

// EmptyTrash deletes everything in the mailbox's Trash for good.
func (s *Service) EmptyTrash(ctx context.Context, orgID, userID, boxID uuid.UUID) (int, error) {
	// Deleting for good: in a shared inbox only with the reply grant.
	o, err := s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeDelete)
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
