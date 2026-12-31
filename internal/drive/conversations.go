package drive

// Drive and conversations (stage 6): Shared in conversations, the files a
// person sent in chats, task comments and meetings, which count against them.
//
// These are not Drive items. They are rows of attachments (chat and task
// comments) and call_message_files (a meeting's chat), read here only for
// their sender, so no /items route ever reaches one, and a sender can still
// fetch their own file after leaving the conversation it was sent in.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/callname"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// The kinds of conversation a file can be sent in.
const (
	KindChat     = "chat"
	KindTasks    = "tasks"
	KindMeetings = "meetings"
)

// Ways Shared in conversations is sorted.
const (
	SortDate = "date"
	SortSize = "size"
)

// Meetings is what Drive needs from the calls service for files sent in a
// meeting's chat: whether somebody may read that chat, which is who may open
// its files and the meeting's page. *calls.Service satisfies it.
type Meetings interface {
	MayReadMeetingChat(ctx context.Context, orgID, callID, userID uuid.UUID, isOrgAdmin bool) (bool, error)
}

// SetMeetings wires the calls service. Without it a meeting file is still
// listed for its sender, but nobody can save one into Drive.
func (s *Service) SetMeetings(m Meetings) { s.meetings = m }

// Powers are what the caller's roles let them do beyond their own
// memberships, which the session knows and the service cannot see.
type Powers struct {
	// ChannelsAll may post in any channel, announcements included.
	ChannelsAll bool
	// MeetingsAll may open any meeting.
	MeetingsAll bool
}

// ConversationFile is one file the caller sent, as Shared in conversations
// lists it.
type ConversationFile struct {
	ID            uuid.UUID  `json:"id"`
	Kind          string     `json:"kind"`
	Name          string     `json:"name"`
	SizeBytes     int64      `json:"sizeBytes"`
	ContentType   string     `json:"contentType"`
	SentAt        time.Time  `json:"sentAt"`
	Where         string     `json:"where"`
	CanOpenSource bool       `json:"canOpenSource"`
	ChannelID     *uuid.UUID `json:"channelId"`
	MessageID     *uuid.UUID `json:"messageId"`
	TaskID        *uuid.UUID `json:"taskId"`
	CommentID     *uuid.UUID `json:"commentId"`
	CallID        *uuid.UUID `json:"callId"`
	// Scan is what the virus scanner said of it: clean, too_large or off;
	// null for a file from before stage 11.
	Scan *string `json:"scan"`

	objectKey string
}

func validKind(kind string) bool {
	return kind == KindChat || kind == KindTasks || kind == KindMeetings
}

// The sources, each narrowed to the caller ($2) in the organization ($1).
// They list exactly what counts against the caller in internal/quota, apart
// from uploads not sent yet: a file deleted, removed by its sender, whose
// message was deleted or whose task was, is in neither.
const (
	sentChatFiles = `
	SELECT a.id, 'chat', a.filename, a.size_bytes, a.content_type, COALESCE(m.created_at, a.created_at, NOW()),
	       CASE WHEN c.type = 'dm' THEN 'Direct message with ' || COALESCE((
	                SELECT u.name FROM channel_members cm JOIN users u ON u.id = cm.user_id
	                WHERE cm.channel_id = c.id AND cm.user_id <> $2
	                ORDER BY LOWER(u.name), u.id LIMIT 1), 'somebody')
	            WHEN c.type = 'self' THEN 'Your own chat'
	            ELSE COALESCE(NULLIF(BTRIM(c.name), ''), 'A conversation') END,
	       c.deleted_at IS NULL AND (
	           EXISTS (SELECT 1 FROM channel_members cm WHERE cm.channel_id = c.id AND cm.user_id = $2)
	           OR (c.type IN ('public', 'announcement') AND NOT EXISTS (
	               SELECT 1 FROM channel_departures d WHERE d.channel_id = c.id AND d.user_id = $2))),
	       c.id, m.id, NULL::uuid, NULL::uuid, NULL::uuid, a.object_key, a.scan
	FROM attachments a
	JOIN messages m ON m.id = a.message_id
	JOIN channels c ON c.id = m.channel_id
	WHERE a.org_id = $1 AND a.uploaded_by = $2 AND a.category = 'chat' AND a.drive_item_id IS NULL
	  AND a.deleted_at IS NULL AND a.removed_at IS NULL AND m.deleted_at IS NULL`

	sentTaskFiles = `
	SELECT a.id, 'tasks', a.filename, a.size_bytes, a.content_type, COALESCE(tc.created_at, a.created_at, NOW()),
	       COALESCE(NULLIF(BTRIM(t.title), ''), 'A task'),
	       t.deleted_at IS NULL,
	       NULL::uuid, NULL::uuid, t.id, tc.id, NULL::uuid, a.object_key, a.scan
	FROM attachments a
	JOIN task_comments tc ON tc.id = a.comment_id
	JOIN tasks t ON t.id = tc.task_id AND t.org_id = a.org_id
	WHERE a.org_id = $1 AND a.uploaded_by = $2 AND a.category = 'tasks'
	  AND a.deleted_at IS NULL AND a.removed_at IS NULL AND t.deleted_at IS NULL`

	// Whether the sender may still open the meeting is the calls service's
	// rule; without it, somebody who was in the call or made it.
	sentMeetingFiles = `
	SELECT f.id, 'meetings', f.filename, f.size_bytes, f.content_type, COALESCE(cm.created_at, f.created_at),
	       'Meeting',
	       COALESCE(ca.created_by = $2, false) OR EXISTS (SELECT 1 FROM call_participants p WHERE p.call_id = ca.id AND p.user_id = $2),
	       NULL::uuid, NULL::uuid, NULL::uuid, NULL::uuid, ca.id, f.object_key, f.scan
	FROM call_message_files f
	JOIN call_messages cm ON cm.id = f.message_id
	JOIN calls ca ON ca.id = f.call_id AND ca.org_id = f.org_id
	WHERE f.org_id = $1 AND f.uploaded_by_user = $2 AND f.removed_at IS NULL`
)

func sourcesFor(kind string) []string {
	switch kind {
	case KindChat:
		return []string{sentChatFiles}
	case KindTasks:
		return []string{sentTaskFiles}
	case KindMeetings:
		return []string{sentMeetingFiles}
	}
	return []string{sentChatFiles, sentTaskFiles, sentMeetingFiles}
}

// Conversations lists the files the caller sent in conversations, of one kind
// or ("") every kind, newest first or largest first.
func (s *Service) Conversations(ctx context.Context, orgID, userID uuid.UUID, kind, sortBy string, p Powers) ([]ConversationFile, error) {
	if kind != "" && !validKind(kind) {
		return nil, badRequest("Choose chat, tasks or meetings.")
	}
	if sortBy == "" {
		sortBy = SortDate
	}
	if sortBy != SortDate && sortBy != SortSize {
		return nil, badRequest("Sort by date or size.")
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	out, err := s.sentFiles(ctx, orgID, userID, kind, nil)
	if err != nil {
		return nil, err
	}
	if err := s.describeMeetings(ctx, orgID, userID, out, p); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if sortBy == SortSize && out[i].SizeBytes != out[j].SizeBytes {
			return out[i].SizeBytes > out[j].SizeBytes
		}
		if !out[i].SentAt.Equal(out[j].SentAt) {
			return out[i].SentAt.After(out[j].SentAt)
		}
		return out[i].ID.String() < out[j].ID.String()
	})
	return out, nil
}

// sentFiles reads the caller's sent files of a kind ("" for all), or only the
// one with id when id is given.
func (s *Service) sentFiles(ctx context.Context, orgID, userID uuid.UUID, kind string, id *uuid.UUID) ([]ConversationFile, error) {
	sql := ""
	for i, src := range sourcesFor(kind) {
		if i > 0 {
			sql += "\n\tUNION ALL\n"
		}
		sql += src
	}
	// The sources' own columns repeat names (a.id, c.id, m.id), so the
	// subquery names its columns, or "s.id" would be ambiguous.
	sql = `SELECT * FROM (` + sql + `) s(id, kind, name, size_bytes, content_type, sent_at, sent_where, can_open_source,
		channel_id, message_id, task_id, comment_id, call_id, object_key, scan)`
	args := []any{orgID, userID}
	if id != nil {
		sql += ` WHERE s.id = $3`
		args = append(args, *id)
	}
	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("drive: list sent files: %w", err)
	}
	defer rows.Close()
	out := []ConversationFile{}
	for rows.Next() {
		var f ConversationFile
		if err := rows.Scan(&f.ID, &f.Kind, &f.Name, &f.SizeBytes, &f.ContentType, &f.SentAt, &f.Where, &f.CanOpenSource,
			&f.ChannelID, &f.MessageID, &f.TaskID, &f.CommentID, &f.CallID, &f.objectKey, &f.Scan); err != nil {
			return nil, fmt.Errorf("drive: list sent files: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// describeMeetings names each meeting as the caller sees it on the calls
// page, and asks the calls service whether they may still open it.
func (s *Service) describeMeetings(ctx context.Context, orgID, userID uuid.UUID, list []ConversationFile, p Powers) error {
	var calls []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, f := range list {
		if f.CallID != nil && !seen[*f.CallID] {
			seen[*f.CallID] = true
			calls = append(calls, *f.CallID)
		}
	}
	if len(calls) == 0 {
		return nil
	}
	names, err := callname.Names(ctx, s.db, orgID, userID, calls)
	if err != nil {
		return err
	}
	may := map[uuid.UUID]bool{}
	if s.meetings != nil {
		for _, id := range calls {
			ok, err := s.meetings.MayReadMeetingChat(ctx, orgID, id, userID, p.MeetingsAll)
			if err != nil {
				return err
			}
			may[id] = ok
		}
	}
	for i := range list {
		id := list[i].CallID
		if id == nil {
			continue
		}
		if n := names[*id]; n != "" {
			list[i].Where = n
		}
		if s.meetings != nil {
			list[i].CanOpenSource = may[*id]
		}
	}
	return nil
}

// ConversationLink is a presigned link to one file the caller sent, for
// Preview and Download in Shared in conversations: their own file, listed
// there, and nothing else, whether or not they are still in the conversation.
func (s *Service) ConversationLink(ctx context.Context, orgID, userID uuid.UUID, kind string, id uuid.UUID, inline bool) (*Link, error) {
	if !validKind(kind) {
		return nil, errNotFound
	}
	if err := s.requireActive(ctx, orgID, userID); err != nil {
		return nil, err
	}
	list, err := s.sentFiles(ctx, orgID, userID, kind, &id)
	if err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, errNotFound
	}
	f := list[0]
	url, err := s.store.PresignDriveRead(ctx, f.objectKey, f.Name, inline, LinkExpiry)
	if err != nil {
		return nil, err
	}
	return &Link{URL: url, ExpiresAt: time.Now().Add(LinkExpiry)}, nil
}

// source is a file in a conversation as saving it needs it.
type source struct {
	key         string
	name        string
	contentType string
	size        int64
	removed     bool
	// scan is the file's scan mark, which its copy in Drive keeps.
	scan *string
}

// openSource reads a file in a conversation that the caller may open where
// it is, with the same checks as downloading it there. Anything else is
// errNotFound, without its name; a file its sender removed is
// files.ErrFileRemoved for everybody who could have opened it.
func (s *Service) openSource(ctx context.Context, orgID, userID uuid.UUID, kind string, id uuid.UUID, p Powers) (*source, error) {
	var src source
	switch kind {
	case KindChat, KindTasks:
		var ref string
		err := s.db.QueryRow(ctx, `
			SELECT a.object_key, a.filename, a.content_type, a.size_bytes, a.ref_id, a.removed_at IS NOT NULL, a.scan
			FROM attachments a
			LEFT JOIN messages m ON m.id = a.message_id
			LEFT JOIN tasks t ON a.category = 'tasks' AND t.org_id = a.org_id AND t.id::text = a.ref_id
			WHERE a.id = $1 AND a.org_id = $2 AND a.category = $3 AND a.deleted_at IS NULL
			  AND (a.message_id IS NOT NULL OR a.comment_id IS NOT NULL)
			  AND (m.id IS NULL OR m.deleted_at IS NULL)
			  AND (a.category <> 'tasks' OR (t.id IS NOT NULL AND t.deleted_at IS NULL))`,
			id, orgID, kind).Scan(&src.key, &src.name, &src.contentType, &src.size, &ref, &src.removed, &src.scan)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("drive: read conversation file: %w", err)
		}
		if err := s.store.RequireParentAccess(ctx, orgID, userID.String(), kind, ref); err != nil {
			if apperrors.HTTPStatus(err) >= 500 {
				return nil, err
			}
			return nil, errNotFound
		}
	case KindMeetings:
		var call uuid.UUID
		err := s.db.QueryRow(ctx, `
			SELECT object_key, filename, content_type, size_bytes, call_id, removed_at IS NOT NULL, scan
			FROM call_message_files
			WHERE id = $1 AND org_id = $2 AND message_id IS NOT NULL`, id, orgID).
			Scan(&src.key, &src.name, &src.contentType, &src.size, &call, &src.removed, &src.scan)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("drive: read meeting file: %w", err)
		}
		if s.meetings == nil {
			return nil, errNotFound
		}
		ok, err := s.meetings.MayReadMeetingChat(ctx, orgID, call, userID, p.MeetingsAll)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errNotFound
		}
	default:
		return nil, badRequest("Choose chat, tasks or meetings.")
	}
	if src.removed {
		return nil, errFileRemoved
	}
	return &src, nil
}
