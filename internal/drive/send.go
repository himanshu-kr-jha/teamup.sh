package drive

// Sending a Drive file into conversations and onto a task (stage 6).
//
// A file in chat is opened by whoever is in its conversation, and a file on a
// task by whoever can open the task, decided by the storage key's category
// and reference. So, as forwarding does, a Drive file goes as a copy filed
// under the channel's or the task's own key: an ordinary attachment uploaded
// by the sender, counted against them, which everybody there can open
// whatever the Drive file's sharing, and which outlives the Drive file.
//
// Chat and tasks know nothing of Drive; Drive is given them through SetChat
// and SetTasks and uses only what any sender uses: the right to post, an
// attachment recorded as an upload is, and a message or comment claiming it.

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/chat"
	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/tasks"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// MaxSendFiles is how many Drive files go into one message, as a chat message
// carries.
const MaxSendFiles = 10

// Chat is what Drive needs from chat to send a file into channels: whether the
// caller may post in each, and posting a message that claims attachments they
// already recorded. *chat.Service satisfies it.
type Chat interface {
	AuthorizePost(ctx context.Context, orgID, channelID, userID uuid.UUID, isOrgAdmin bool) error
	SendMessage(ctx context.Context, orgID, channelID, userID uuid.UUID, content string, replyTo *uuid.UUID, attachmentIDs []uuid.UUID, isOrgAdmin bool) (*chat.Message, error)
}

// Tasks is what Drive needs from tasks to attach a file: the task, and a
// comment that claims an attachment the caller already recorded, written as
// any comment is so the task's followers hear of it. *tasks.Service
// satisfies it.
type Tasks interface {
	GetTask(ctx context.Context, orgID, id uuid.UUID) (*tasks.Task, error)
	AddComment(ctx context.Context, orgID, taskID, userID uuid.UUID, content string, attachmentIDs []uuid.UUID) (*tasks.TaskComment, error)
}

// SetChat wires chat. Without it nothing can be sent from Drive (503).
func (s *Service) SetChat(c Chat) { s.chat = c }

// SetTasks wires tasks. Without it nothing can be attached from Drive (503).
func (s *Service) SetTasks(t Tasks) { s.tasks = t }

var (
	errNoChat  = apperrors.New(apperrors.CodeUnavailable, "Sending from Drive is not available on this server.")
	errNoTasks = apperrors.New(apperrors.CodeUnavailable, "Attaching from Drive is not available on this server.")
)

// sendable reads Drive files the caller may view, out of the trash, each a
// file, in the order asked for. Viewing is the same check as opening the file
// (visible, through roleOf): their own, a team folder's, the organization
// folder's, or one shared with them, as a viewer or more. A copy goes, so a
// viewer may send it.
func (s *Service) sendable(ctx context.Context, orgID, userID uuid.UUID, ids []uuid.UUID) ([]*row, error) {
	out := make([]*row, 0, len(ids))
	for _, id := range ids {
		it, err := visible(ctx, s.db, orgID, userID, id, false)
		if err != nil {
			return nil, err
		}
		if it.isFolder() || it.ObjectKey == nil {
			return nil, badRequest(fmt.Sprintf("%s is a folder. Only files can be sent.", it.Name))
		}
		out = append(out, it)
	}
	return out, nil
}

// Send posts Drive files into channels as copies, one message in each with
// message as its words. Everything is checked first, every file, every
// channel and the quota for every copy together, so a refusal sends nothing
// anywhere.
func (s *Service) Send(ctx context.Context, orgID, userID uuid.UUID, itemIDs, channelIDs []uuid.UUID, message string, p Powers) ([]*chat.Message, error) {
	itemIDs, channelIDs = distinct(itemIDs), distinct(channelIDs)
	if len(itemIDs) == 0 {
		return nil, badRequest("Choose a file to send.")
	}
	if len(itemIDs) > MaxSendFiles {
		return nil, badRequest(fmt.Sprintf("At most %d files can be sent at once.", MaxSendFiles))
	}
	if len(channelIDs) == 0 {
		return nil, badRequest("Choose where to send it.")
	}
	if len(channelIDs) > chat.MaxForwardTargets {
		return nil, badRequest(fmt.Sprintf("A file can be sent to at most %d conversations at once.", chat.MaxForwardTargets))
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	items, err := s.sendable(ctx, orgID, userID, itemIDs)
	if err != nil {
		return nil, err
	}
	if s.chat == nil {
		return nil, errNoChat
	}
	for _, ch := range channelIDs {
		if err := s.chat.AuthorizePost(ctx, orgID, ch, userID, p.ChannelsAll); err != nil {
			return nil, err
		}
	}
	name := "This send"
	if len(items) == 1 && len(channelIDs) == 1 {
		name = items[0].Name
	}
	if err := s.checkCopiesFit(ctx, orgID, userID, items, len(channelIDs), name); err != nil {
		return nil, err
	}

	sent := make([]*chat.Message, 0, len(channelIDs))
	for _, ch := range channelIDs {
		ids, err := s.copyInto(ctx, orgID, userID, items, "chat", ch)
		if err != nil {
			return sent, err
		}
		msg, err := s.chat.SendMessage(ctx, orgID, ch, userID, message, nil, ids, p.ChannelsAll)
		if err != nil {
			s.dropCopies(ctx, ids)
			return sent, err
		}
		sent = append(sent, msg)
		s.recordSent(ctx, orgID, userID, items, ch)
	}
	return sent, nil
}

// recordSent notes in each file's history where it was sent. Anybody who
// can see the file reads its history, so only a public channel is named
// ("# release"); a private channel is "a private channel" and a direct or
// group message "a conversation". Best effort.
func (s *Service) recordSent(ctx context.Context, orgID, userID uuid.UUID, items []*row, channelID uuid.UUID) {
	where := "a conversation"
	var name *string
	var kind string
	if err := s.db.QueryRow(ctx, `SELECT name, type FROM channels WHERE id = $1 AND org_id = $2`,
		channelID, orgID).Scan(&name, &kind); err == nil && name != nil && *name != "" {
		switch kind {
		case "public", "announcement":
			where = "# " + *name
		case "dm", "self":
		default:
			where = "a private channel"
		}
	}
	for _, it := range items {
		if err := record(ctx, s.db, orgID, it.ID, userID, ActSent, where); err != nil {
			s.logger.Warn().Err(err).Msg("drive: could not note a file sent")
		}
	}
}

// Attach puts a copy of a Drive file onto a task, in a new comment from the
// caller with no words.
func (s *Service) Attach(ctx context.Context, orgID, userID, itemID, taskID uuid.UUID) (*tasks.TaskComment, error) {
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	items, err := s.sendable(ctx, orgID, userID, []uuid.UUID{itemID})
	if err != nil {
		return nil, err
	}
	if s.tasks == nil {
		return nil, errNoTasks
	}
	if _, err := s.tasks.GetTask(ctx, orgID, taskID); err != nil {
		if apperrors.HTTPStatus(err) >= 500 {
			return nil, err
		}
		return nil, errNotFound
	}
	if err := s.checkCopiesFit(ctx, orgID, userID, items, 1, items[0].Name); err != nil {
		return nil, err
	}
	ids, err := s.copyInto(ctx, orgID, userID, items, "tasks", taskID)
	if err != nil {
		return nil, err
	}
	comment, err := s.tasks.AddComment(ctx, orgID, taskID, userID, "", ids)
	if err != nil {
		s.dropCopies(ctx, ids)
		return nil, err
	}
	return comment, nil
}

// checkCopiesFit checks every copy a send makes, together, against the
// sender's storage before the first is made.
func (s *Service) checkCopiesFit(ctx context.Context, orgID, userID uuid.UUID, items []*row, times int, name string) error {
	if s.quota == nil {
		return nil
	}
	var total int64
	for _, it := range items {
		total += it.SizeBytes
	}
	return s.quota.Check(ctx, orgID, userID, name, total*int64(times))
}

// copyInto copies each file inside the bucket to the conversation's own key
// and records it as an upload of the caller's, not yet sent. It answers the
// attachments' ids; on a failure nothing it made is left behind.
func (s *Service) copyInto(ctx context.Context, orgID, userID uuid.UUID, items []*row, category string, ref uuid.UUID) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, len(items))
	for _, it := range items {
		key := s.store.AttachmentObjectKey(orgID, category, ref.String(), it.Name)
		if err := s.store.CopyObject(ctx, *it.ObjectKey, key); err != nil {
			s.dropCopies(ctx, ids)
			return nil, err
		}
		a, err := s.store.RecordAttachment(ctx, files.AttachmentRecord{
			OrgID:       orgID,
			UploadedBy:  userID,
			Category:    category,
			RefID:       ref.String(),
			ObjectKey:   key,
			Filename:    it.Name,
			ContentType: it.ContentType,
			SizeBytes:   it.SizeBytes,
			// A copy of a Drive file keeps its scan mark; it is not
			// scanned again.
			Copy: true,
			Mark: it.Scan,
		})
		if err != nil {
			s.removeBytes(ctx, key)
			s.dropCopies(ctx, ids)
			return nil, err
		}
		ids = append(ids, a.ID)
	}
	return ids, nil
}

// dropCopies throws away copies recorded and never sent, with their bytes.
func (s *Service) dropCopies(ctx context.Context, ids []uuid.UUID) {
	if len(ids) == 0 {
		return
	}
	rows, err := s.db.Query(ctx, `
		DELETE FROM attachments
		WHERE id = ANY($1) AND message_id IS NULL AND comment_id IS NULL
		RETURNING object_key`, ids)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not forget copies of Drive files that were not sent; the sweep will")
		return
	}
	var keys []string
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			keys = append(keys, k)
		}
	}
	rows.Close()
	for _, k := range keys {
		s.removeBytes(ctx, k)
	}
}

func distinct(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
