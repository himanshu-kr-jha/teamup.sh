package webmail

// Mail and the rest of TeamUp (.scratch/mail/spec.md, section 6): a task made
// from a message, a message shared into chat as a card, and attachments saved
// to Drive. Each opens the mailbox for reading only (none of them sends
// mail), reads the message live from the engine, and takes only attachments
// that are the message's own and the account's (Blob/lookup, as stage 4
// checks a message's attachments). A copied attachment is a new file of the
// person who copies it, counted against them; the mail keeps its own, so the
// bytes count twice (ADR 0004).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/teamup/teamup/internal/chat"
	"github.com/teamup/teamup/internal/drive"
	"github.com/teamup/teamup/internal/files"
	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/richtext"
	"github.com/teamup/teamup/internal/tasks"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Sentences the screens and the tests share.
const (
	SentenceAttachmentNotFound = "That attachment was not found."
	SentenceChooseAttachment   = "Choose at least one attachment."
	SentenceChooseFolder       = "Choose a folder to save into."
	SentenceChooseConversation = "Choose where to share it."
	// SentenceMailCannotOpen is the task page's line for a task made from a
	// mail in a mailbox the reader may not open.
	SentenceMailCannotOpen = "From a mail you cannot open"
)

// maxPicked is the most attachments one action takes, as many as one chat
// message carries.
const maxPicked = 10

// excerptChars is the longest a shared mail's excerpt is before "...".
const excerptChars = 300

// maxCardLine is the longest a card's sender or subject is.
const maxCardLine = 300

// maxTaskText is the most of a message's text that goes into a task's
// description.
const maxTaskText = 20000

// Tasks is what mail needs of tasks: making one without telling anybody yet,
// telling its assignee once it is whole, reading it as a viewer, and a
// comment that claims files the maker recorded on it. *tasks.Service
// satisfies it.
type Tasks interface {
	CreateTaskQuietly(ctx context.Context, orgID, reporterID uuid.UUID, title, description, status, priority, taskType string, projectID, assigneeID *uuid.UUID, dueDate, startDate *time.Time, labels []string, isOrgAdmin bool) (*tasks.Task, error)
	NotifyAssigned(ctx context.Context, orgID, actorID uuid.UUID, task *tasks.Task)
	GetTaskFor(ctx context.Context, orgID, id, viewerID uuid.UUID, isOrgAdmin bool) (*tasks.Task, error)
	AddComment(ctx context.Context, orgID, taskID, userID uuid.UUID, content string, attachmentIDs []uuid.UUID) (*tasks.TaskComment, error)
}

// Chat is what mail needs of chat to share a message: whether the caller
// may post in a conversation, and posting a mail's card. *chat.Service
// satisfies it.
type Chat interface {
	AuthorizePost(ctx context.Context, orgID, channelID, userID uuid.UUID, isOrgAdmin bool) error
	SendMailCard(ctx context.Context, orgID, channelID, userID uuid.UUID, card chat.MailCard, attachmentIDs []uuid.UUID, isOrgAdmin bool) (*chat.Message, error)
}

// Store is the object storage a copied attachment is kept in, recorded as an
// upload of the person who copies it. *files.Service satisfies it.
type Store interface {
	AttachmentObjectKey(orgID uuid.UUID, category, refID, filename string) string
	PutStored(ctx context.Context, key string, body io.Reader, size int64, contentType string) (int64, error)
	RecordAttachment(ctx context.Context, rec files.AttachmentRecord) (*files.Attachment, error)
	DeleteStored(ctx context.Context, key string) error
}

// Quota is the storage quota's check before any bytes move. *quota.Service
// satisfies it.
type Quota interface {
	Check(ctx context.Context, orgID, userID uuid.UUID, filename string, size int64) error
}

// SetTasks wires tasks, for "Make a task".
func (s *Service) SetTasks(t Tasks) { s.tasks = t }

// SetChat wires chat, for "Share to chat".
func (s *Service) SetChat(c Chat) { s.chat = c }

// SetStore wires the object storage and the quota copied attachments go
// through.
func (s *Service) SetStore(st Store, q Quota) {
	s.store = st
	s.quota = q
}

var (
	errPickedNotFound = apperrors.New(apperrors.CodeNotFound, SentenceAttachmentNotFound)
	errNoTasks        = apperrors.New(apperrors.CodeUnavailable, "Tasks cannot be made from mail on this server.")
	errNoChat         = apperrors.New(apperrors.CodeUnavailable, "Mail cannot be shared to chat on this server.")
	errNoDrive        = apperrors.New(apperrors.CodeUnavailable, "Mail cannot be saved to Drive on this server.")
	errNoStore        = apperrors.New(apperrors.CodeUnavailable, "File storage is not available, so attachments cannot be copied.")
)

// source is a message read for one of these actions.
type source struct {
	opened *mailbox.Opened
	email  *mailhost.Email
	msg    Message
	// text is the message's words as plain text.
	text string
}

// readSource opens the mailbox for reading and reads one message of it.
func (s *Service) readSource(ctx context.Context, orgID, userID, boxID uuid.UUID, messageID string) (*source, error) {
	o, err := s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeCopy)
	if err != nil {
		return nil, err
	}
	emails, err := s.engine.EmailBodies(ctx, o.EngineID, []string{messageID})
	if err != nil {
		return nil, engineErr(err, errMessageNotFound)
	}
	if len(emails) == 0 {
		return nil, errMessageNotFound
	}
	e := &emails[0]
	m := s.message(boxID, e, false, nil)
	text := m.Text
	if strings.TrimSpace(text) == "" && m.HTML != "" {
		text = TextOf(withoutHidden(rawHTML(e)))
	}
	return &source{opened: o, email: e, msg: m, text: strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))}, nil
}

// picked is the attachments of the message the caller ticked, each once, in
// the order ticked; an id the message does not show as an attachment, or
// whose bytes are not the account's own, is not found.
func (s *Service) picked(ctx context.Context, src *source, ids []string) ([]Attachment, error) {
	if len(ids) > maxPicked {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf("Choose at most %d attachments at once.", maxPicked))
	}
	byID := map[string]Attachment{}
	for _, a := range src.msg.Attachments {
		byID[a.ID] = a
	}
	seen := map[string]bool{}
	var out []Attachment
	var blobs []string
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		a, ok := byID[id]
		if !ok || a.blob == "" {
			return nil, errPickedNotFound
		}
		out = append(out, a)
		blobs = append(blobs, a.blob)
	}
	if len(blobs) == 0 {
		return out, nil
	}
	owned, err := s.engine.OwnedBlobs(ctx, src.opened.EngineID, blobs)
	if err != nil {
		return nil, engineErr(err, errPickedNotFound)
	}
	for _, b := range blobs {
		if !owned[b] {
			return nil, errPickedNotFound
		}
	}
	return out, nil
}

// totalSize is what copies of the attachments, times over, add up to.
func totalSize(list []Attachment, times int) int64 {
	var n int64
	for _, a := range list {
		n += a.Size
	}
	return n * int64(times)
}

// checkFits checks copies of the attachments, times over, against the
// caller's storage before the first byte moves.
func (s *Service) checkFits(ctx context.Context, orgID, userID uuid.UUID, list []Attachment, times int, what string) error {
	if s.quota == nil || len(list) == 0 {
		return nil
	}
	name := what
	if len(list) == 1 && times == 1 {
		name = list[0].Name
	}
	return s.quota.Check(ctx, orgID, userID, name, totalSize(list, times))
}

// download streams one attachment's bytes from the engine; the caller
// closes them.
func (s *Service) download(ctx context.Context, src *source, a Attachment) (*mailhost.Blob, error) {
	blob, err := s.engine.Download(ctx, src.opened.EngineID, a.blob, a.Name, "application/octet-stream")
	if err != nil {
		return nil, engineErr(err, errPickedNotFound)
	}
	return blob, nil
}

// copyInto copies attachments from the engine into the object store, filed
// under a channel ("chat") or a task ("tasks") as uploads of the caller's
// that are not yet sent, and answers their ids; on a failure nothing it made
// is left behind.
func (s *Service) copyInto(ctx context.Context, src *source, orgID, userID uuid.UUID, list []Attachment, category string, ref uuid.UUID) ([]uuid.UUID, error) {
	if len(list) == 0 {
		return nil, nil
	}
	if s.store == nil {
		return nil, errNoStore
	}
	ids := make([]uuid.UUID, 0, len(list))
	for _, a := range list {
		id, err := s.copyOne(ctx, src, orgID, userID, a, category, ref)
		if err != nil {
			s.dropCopies(ctx, ids)
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (s *Service) copyOne(ctx context.Context, src *source, orgID, userID uuid.UUID, a Attachment, category string, ref uuid.UUID) (uuid.UUID, error) {
	blob, err := s.download(ctx, src, a)
	if err != nil {
		return uuid.Nil, err
	}
	defer func() { _ = blob.Body.Close() }()
	contentType := a.Type
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	key := s.store.AttachmentObjectKey(orgID, category, ref.String(), a.Name)
	size := blob.Size
	if size < 0 {
		size = -1
	}
	stored, err := s.store.PutStored(ctx, key, blob.Body, size, contentType)
	if err != nil {
		return uuid.Nil, err
	}
	// Recording it checks, as any upload is checked, that the caller may
	// file it there, that its bytes are what its name says, and that it fits
	// their storage; a file refused is removed by it.
	rec, err := s.store.RecordAttachment(ctx, files.AttachmentRecord{
		OrgID: orgID, UploadedBy: userID, Category: category, RefID: ref.String(),
		ObjectKey: key, Filename: a.Name, ContentType: contentType, SizeBytes: stored,
	})
	if err != nil {
		_ = s.store.DeleteStored(context.WithoutCancel(ctx), key)
		return uuid.Nil, err
	}
	return rec.ID, nil
}

// dropCopies throws away copies recorded and never sent, with their bytes.
func (s *Service) dropCopies(ctx context.Context, ids []uuid.UUID) {
	if len(ids) == 0 || s.store == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	rows, err := s.db.Query(ctx, `
		DELETE FROM attachments
		WHERE id = ANY($1) AND message_id IS NULL AND comment_id IS NULL
		RETURNING object_key`, ids)
	if err != nil {
		s.logger.Warn().Err(err).Msg("mail: could not forget copies of attachments that were not used")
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
		if err := s.store.DeleteStored(ctx, k); err != nil {
			s.logger.Warn().Err(err).Str("object", k).Msg("mail: could not remove an unused copy of an attachment")
		}
	}
}

// fromLine is a sender as "Name <address>", or the address alone.
func fromLine(p Person) string {
	name := OneLine(strings.TrimSpace(p.Name))
	if name == "" || strings.EqualFold(name, p.Address) {
		return p.Address
	}
	if p.Address == "" {
		return name
	}
	return name + " <" + p.Address + ">"
}

// excerpt is the start of a text for a card: white space made single
// spaces, and when longer than 300 characters, cut at the last word boundary
// within them (or at 300 when one word is longer) with "..." after it, in
// place of any stop or comma the cut ends on.
func excerpt(text string) string {
	t := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(t) <= excerptChars {
		return t
	}
	r := []rune(t)
	cut := r[:excerptChars]
	if r[excerptChars] != ' ' {
		for i := len(cut) - 1; i > 0; i-- {
			if cut[i] == ' ' {
				cut = cut[:i]
				break
			}
		}
	}
	// "forecast...." reads as a slip: a stop or comma before the dots goes.
	return strings.TrimRight(string(cut), " .,;:") + "..."
}

// clip is at most n characters of s.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// ── Make a task ───────────────────────────────────────────────────────────

// TaskBody is what the task form sends. Title is the subject unless given;
// Description is the words below the first line, the message's text unless
// given. The first line, "From mail: <subject>, sent by <name> <address> on
// <date>", is always the server's. The rest are as POST /api/tasks takes them.
type TaskBody struct {
	Title         string     `json:"title"`
	Description   *string    `json:"description"`
	Status        string     `json:"status"`
	Priority      string     `json:"priority"`
	TaskType      string     `json:"taskType"`
	AssigneeID    *uuid.UUID `json:"assigneeId"`
	ProjectID     *uuid.UUID `json:"projectId"`
	DueDate       *string    `json:"dueDate"`
	AttachmentIDs []string   `json:"attachmentIds"`
}

// taskFirstLine is a task's description's first line.
func taskFirstLine(subject string, from Person, at time.Time, loc *time.Location) string {
	who := strings.TrimSpace(strings.TrimSpace(OneLine(from.Name)) + " " + from.Address)
	if who == "" {
		who = "an unknown sender"
	}
	return fmt.Sprintf("From mail: %s, sent by %s on %s", OneLine(subject), who, at.In(loc).Format("2 January 2006 at 15:04 MST"))
}

// timeZone is a person's time zone, UTC when they have none.
func (s *Service) timeZone(ctx context.Context, userID uuid.UUID) *time.Location {
	var tz *string
	if err := s.db.QueryRow(ctx, `SELECT timezone FROM users WHERE id = $1`, userID).Scan(&tz); err == nil && tz != nil && *tz != "" {
		if loc, err := time.LoadLocation(*tz); err == nil {
			return loc
		}
	}
	return time.UTC
}

// MakeTask makes a task from a message: titled with its subject, the sender
// and the date on the description's first line and the message's text below,
// remembering where it came from; ticked attachments become files on it, in
// a comment of the maker's, as Drive's "Attach to a task" puts one there.
func (s *Service) MakeTask(ctx context.Context, orgID, userID, boxID uuid.UUID, messageID string, body TaskBody, isOrgAdmin bool) (*tasks.Task, error) {
	// A mailbox the caller may not copy out of (audited access) is refused
	// before anything else is asked; a receiver's copy out of a leaver's
	// mailbox is in the trail first.
	o, err := s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeCopy)
	if err != nil {
		return nil, err
	}
	if err := s.boxes.Record(ctx, o, userID, mailbox.ActionAccessCopied, map[string]any{"copy": "task", "messageId": messageID}); err != nil {
		return nil, err
	}
	if s.tasks == nil {
		return nil, errNoTasks
	}
	src, err := s.readSource(ctx, orgID, userID, boxID, messageID)
	if err != nil {
		return nil, err
	}
	atts, err := s.picked(ctx, src, body.AttachmentIDs)
	if err != nil {
		return nil, err
	}
	if len(atts) > 0 && s.store == nil {
		return nil, errNoStore
	}
	if err := s.checkFits(ctx, orgID, userID, atts, 1, "These files"); err != nil {
		return nil, err
	}

	subject := strings.TrimSpace(src.msg.Subject)
	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = subject
	}
	if title == "" {
		title = "Mail from " + fromLine(src.msg.From)
	}
	title = clip(OneLine(title), 500)
	// A task's description is Markdown. The form sends the words it shows,
	// already written for it; the mail's own text, used when the form sends
	// none, and the first line, which carries its subject and sender, are
	// plain text and are escaped so they show as they are.
	below := richtext.EscapeMarkdown(src.text)
	if body.Description != nil {
		below = strings.TrimSpace(*body.Description)
	}
	description := richtext.EscapeMarkdown(taskFirstLine(subject, src.msg.From, src.msg.Date, s.timeZone(ctx, userID)))
	if below != "" {
		description += "\n\n" + clip(below, maxTaskText)
	}

	due, err := dueDate(body.DueDate)
	if err != nil {
		return nil, err
	}
	// Made quietly: its assignee hears of it only once it is whole, so a
	// task taken back after a failure was never announced.
	task, err := s.tasks.CreateTaskQuietly(ctx, orgID, userID, title, description, body.Status, body.Priority, body.TaskType,
		body.ProjectID, body.AssigneeID, due, nil, nil, isOrgAdmin)
	if err != nil {
		return nil, err
	}
	// What is left undone takes the task away again, so a failure makes
	// nothing.
	undo := func() {
		if _, err := s.db.Exec(context.WithoutCancel(ctx), `UPDATE tasks SET deleted_at = NOW() WHERE id = $1`, task.ID); err != nil {
			s.logger.Warn().Err(err).Str("task", task.ID.String()).Msg("mail: could not take back a task made from a mail")
		}
	}
	messageIDHeader := ""
	if len(src.email.MessageID) > 0 {
		messageIDHeader = src.email.MessageID[0]
	}
	if _, err := s.db.Exec(ctx, `
		INSERT INTO task_mail_sources (task_id, mailbox_id, email_id, message_id, subject, from_address, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		task.ID, src.opened.ID, src.email.ID, messageIDHeader, subject, clip(src.msg.From.Address, 320), userID); err != nil {
		undo()
		return nil, fmt.Errorf("webmail: remember the task's mail: %w", err)
	}
	if len(atts) > 0 {
		ids, err := s.copyInto(ctx, src, orgID, userID, atts, "tasks", task.ID)
		if err != nil {
			undo()
			return nil, err
		}
		if _, err := s.tasks.AddComment(ctx, orgID, task.ID, userID, "", ids); err != nil {
			s.dropCopies(ctx, ids)
			undo()
			return nil, err
		}
	}
	made, err := s.tasks.GetTaskFor(ctx, orgID, task.ID, userID, isOrgAdmin)
	if err != nil {
		return nil, err
	}
	s.tasks.NotifyAssigned(ctx, orgID, userID, made)
	return made, nil
}

// dueDate reads a due date as POST /api/tasks does: a time, or a calendar
// day on its own, taken as midnight UTC.
func dueDate(raw *string) (*time.Time, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, *raw)
	if err != nil {
		if t, err = time.Parse(time.DateOnly, *raw); err != nil {
			return nil, apperrors.Field(apperrors.CodeValidation, "dueDate", "Give the due date as a day, such as 2026-12-31.")
		}
	}
	return &t, nil
}

// MailSource is where a task came from, as a viewer may see it (the task
// page's line): nil for a task not made from a mail; for a viewer who may
// open the mailbox, its subject and where the message is now; for anybody
// else only that they cannot open it.
func (s *Service) MailSource(ctx context.Context, orgID, viewerID, taskID uuid.UUID) (*tasks.MailSource, error) {
	var boxID uuid.UUID
	var emailID, subject, from string
	err := s.db.QueryRow(ctx, `
		SELECT ms.mailbox_id, ms.email_id, ms.subject, ms.from_address
		FROM task_mail_sources ms JOIN tasks t ON t.id = ms.task_id
		WHERE ms.task_id = $1 AND t.org_id = $2`, taskID, orgID).Scan(&boxID, &emailID, &subject, &from)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("webmail: read a task's mail: %w", err)
	}
	if !s.Installed() {
		return &tasks.MailSource{}, nil
	}
	o, err := s.open(ctx, orgID, viewerID, boxID)
	if err != nil {
		if apperrors.HTTPStatus(err) < 500 {
			return &tasks.MailSource{}, nil
		}
		return nil, err
	}
	if o.ReadOnly() {
		// Audited access reads only through the mail screens, where it is
		// recorded; a task's link to the mail is not a way in.
		return &tasks.MailSource{}, nil
	}
	out := &tasks.MailSource{CanOpen: true, Subject: subject, From: from, BoxID: &o.ID}
	// Where the message is now; the engine being away only loses the
	// conversation from the link, not the line.
	heads, err := s.engine.EmailHeads(ctx, o.EngineID, []string{emailID})
	if err != nil || len(heads) == 0 {
		if err != nil {
			s.logger.Debug().Err(err).Msg("mail: could not find a task's mail just now")
		}
		return out, nil
	}
	byRole, err := s.folders(ctx, o.EngineID)
	if err != nil {
		return out, nil
	}
	out.ThreadID = heads[0].ThreadID
	out.Folder = folderOf(&heads[0], byRole, "")
	return out, nil
}

// ── Share to chat ─────────────────────────────────────────────────────────

// ShareBody is the conversations picked (channels and direct messages, as
// the forward picker offers them) and the attachments ticked.
type ShareBody struct {
	ChannelIDs    []uuid.UUID `json:"channelIds"`
	AttachmentIDs []string    `json:"attachmentIds"`
}

// Shared is the messages posted, one in each conversation.
type Shared struct {
	Messages []*chat.Message `json:"messages"`
}

// Share posts a message's card into each conversation picked, with copies
// of the ticked attachments. Everything is checked first, every
// conversation and the storage for every copy together, so a refusal posts
// nothing anywhere.
func (s *Service) Share(ctx context.Context, orgID, userID, boxID uuid.UUID, messageID string, body ShareBody, isOrgAdmin bool) (*Shared, error) {
	// A mailbox the caller may not copy out of (audited access) is refused
	// before anything else is asked; a receiver's copy out of a leaver's
	// mailbox is in the trail first.
	o, err := s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeCopy)
	if err != nil {
		return nil, err
	}
	if err := s.boxes.Record(ctx, o, userID, mailbox.ActionAccessCopied, map[string]any{"copy": "chat", "messageId": messageID}); err != nil {
		return nil, err
	}
	if s.chat == nil {
		return nil, errNoChat
	}
	channels := distinctIDs(body.ChannelIDs)
	if len(channels) == 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceChooseConversation)
	}
	if len(channels) > chat.MaxForwardTargets {
		return nil, apperrors.New(apperrors.CodeBadRequest, fmt.Sprintf("A mail can be shared to at most %d conversations at once.", chat.MaxForwardTargets))
	}
	src, err := s.readSource(ctx, orgID, userID, boxID, messageID)
	if err != nil {
		return nil, err
	}
	atts, err := s.picked(ctx, src, body.AttachmentIDs)
	if err != nil {
		return nil, err
	}
	if len(atts) > 0 && s.store == nil {
		return nil, errNoStore
	}
	for _, ch := range channels {
		if err := s.chat.AuthorizePost(ctx, orgID, ch, userID, isOrgAdmin); err != nil {
			return nil, err
		}
	}
	if err := s.checkFits(ctx, orgID, userID, atts, len(channels), "This share"); err != nil {
		return nil, err
	}
	card := chat.MailCard{
		From:    clip(fromLine(src.msg.From), maxCardLine),
		Subject: clip(OneLine(src.msg.Subject), maxCardLine),
		Date:    src.msg.Date.UTC().Format(time.RFC3339),
		Excerpt: excerpt(src.text),
	}
	// Each conversation's card goes with its files or not at all; a failure
	// part way says where it already went, so trying again need not post
	// twice.
	out := &Shared{Messages: make([]*chat.Message, 0, len(channels))}
	sharedTo := make([]uuid.UUID, 0, len(channels))
	for _, ch := range channels {
		ids, err := s.copyInto(ctx, src, orgID, userID, atts, "chat", ch)
		if err != nil {
			return nil, partial(err, "Could not share the mail.", "sharedTo", sharedTo)
		}
		msg, err := s.chat.SendMailCard(ctx, orgID, ch, userID, card, ids, isOrgAdmin)
		if err != nil {
			s.dropCopies(ctx, ids)
			return nil, partial(err, "Could not share the mail.", "sharedTo", sharedTo)
		}
		out.Messages = append(out.Messages, msg)
		sharedTo = append(sharedTo, ch)
	}
	return out, nil
}

// partial is a refusal of an action that did part of its work, as the
// screens are told it: the words and status of what went wrong, with its
// code and details, and what was already done under done.
func partial(err error, fallback, key string, done any) error {
	if apperrors.GetCode(err) == apperrors.CodeUnavailable {
		return &Refusal{Status: 503, Message: SentenceUnreachable, Details: map[string]any{key: done}}
	}
	details := map[string]any{key: done}
	var ae *apperrors.AppError
	if errors.As(err, &ae) {
		for k, v := range ae.Details {
			details[k] = v
		}
		details["code"] = ae.Code
	}
	status := apperrors.HTTPStatus(err)
	return &Refusal{Status: status, Message: apperrors.PublicMessage(err, fallback), Details: details}
}

func distinctIDs(ids []uuid.UUID) []uuid.UUID {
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

// ── Save to Drive ─────────────────────────────────────────────────────────

// SaveBody is the attachments to save and the Drive folder they go into.
type SaveBody struct {
	AttachmentIDs []string  `json:"attachmentIds"`
	FolderID      uuid.UUID `json:"folderId"`
}

// SavedToDrive is the Drive files made, in the order asked for.
type SavedToDrive struct {
	Items []*drive.Item `json:"items"`
}

// SaveToDrive copies attachments of a message into a Drive folder the caller
// may edit, each a new file they own, checked against their storage first
// all together and then each as Drive records it.
func (s *Service) SaveToDrive(ctx context.Context, orgID, userID, boxID uuid.UUID, messageID string, body SaveBody) (*SavedToDrive, error) {
	// A mailbox the caller may not copy out of (audited access) is refused
	// before anything else is asked; a receiver's copy out of a leaver's
	// mailbox is in the trail first.
	o, err := s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeCopy)
	if err != nil {
		return nil, err
	}
	if err := s.boxes.Record(ctx, o, userID, mailbox.ActionAccessCopied, map[string]any{"copy": "drive", "messageId": messageID}); err != nil {
		return nil, err
	}
	if s.drive == nil {
		return nil, errNoDrive
	}
	if len(body.AttachmentIDs) == 0 {
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceChooseAttachment)
	}
	if body.FolderID == uuid.Nil {
		return nil, apperrors.New(apperrors.CodeBadRequest, SentenceChooseFolder)
	}
	src, err := s.readSource(ctx, orgID, userID, boxID, messageID)
	if err != nil {
		return nil, err
	}
	atts, err := s.picked(ctx, src, body.AttachmentIDs)
	if err != nil {
		return nil, err
	}
	if err := s.checkFits(ctx, orgID, userID, atts, 1, "These files"); err != nil {
		return nil, err
	}
	// Each file is saved whole or not at all; a failure part way says what
	// was already saved.
	out := &SavedToDrive{Items: make([]*drive.Item, 0, len(atts))}
	for _, a := range atts {
		it, err := s.saveOne(ctx, src, orgID, userID, body.FolderID, a)
		if err != nil {
			return nil, partial(err, "Could not save to Drive.", "saved", out.Items)
		}
		out.Items = append(out.Items, it)
	}
	return out, nil
}

func (s *Service) saveOne(ctx context.Context, src *source, orgID, userID, folderID uuid.UUID, a Attachment) (*drive.Item, error) {
	blob, err := s.download(ctx, src, a)
	if err != nil {
		return nil, err
	}
	defer func() { _ = blob.Body.Close() }()
	size := blob.Size
	if size < 0 {
		size = -1
	}
	return s.drive.SaveFromMail(ctx, orgID, userID, folderID, a.Name, a.Type, size, blob.Body)
}

// rawHTML is a message's HTML parts as it arrived.
func rawHTML(e *mailhost.Email) string {
	var b strings.Builder
	for _, p := range e.HTMLBody {
		if strings.EqualFold(p.Type, "text/html") {
			b.WriteString(e.BodyValues[p.PartID].Value)
		}
	}
	return b.String()
}

// hiddenStyle is a style that hides an element: the preheader a newsletter
// puts first for the inbox's preview line, not for the reader.
var hiddenStyle = regexp.MustCompile(`(?i)(display\s*:\s*none|visibility\s*:\s*hidden|(max-height|font-size|opacity)\s*:\s*0+(\.0+)?(px|pt|em|rem|%)?\s*(!important)?\s*(;|$))`)

// withoutHidden is HTML without the elements it hides from its reader
// (hidden, or styled out of sight), and without its styles and scripts.
func withoutHidden(h string) string {
	doc, err := xhtml.Parse(strings.NewReader(h))
	if err != nil {
		return h
	}
	var prune func(n *xhtml.Node)
	prune = func(n *xhtml.Node) {
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			if c.Type == xhtml.ElementNode && (c.DataAtom == atom.Style || c.DataAtom == atom.Script || c.DataAtom == atom.Head ||
				hasAttr(c, "hidden") || hiddenStyle.MatchString(attr(c, "style"))) {
				n.RemoveChild(c)
			} else {
				prune(c)
			}
			c = next
		}
	}
	prune(doc)
	var b strings.Builder
	if err := xhtml.Render(&b, doc); err != nil {
		return h
	}
	return b.String()
}

func hasAttr(n *xhtml.Node, key string) bool {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return true
		}
	}
	return false
}
