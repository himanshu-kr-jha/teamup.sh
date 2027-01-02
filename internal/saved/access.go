package saved

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// conversationName is what a conversation is called for one reader: a
// channel's name with its mark, the other person in a direct message, or
// "Notes to self".
const conversationName = `
	CASE
		WHEN c.type = 'dm' THEN COALESCE((
			SELECT u.name FROM channel_members o JOIN users u ON u.id = o.user_id
			WHERE o.channel_id = c.id AND o.user_id <> $2 ORDER BY u.name LIMIT 1), 'Direct message')
		WHEN c.type = 'self' THEN 'Notes to self'
		ELSE COALESCE(c.name, 'a channel')
	END`

// checkMessage: a message is open to the members of its conversation while
// neither it nor the conversation is deleted.
func (s *Service) checkMessage(ctx context.Context, orgID, userID uuid.UUID, itemID, _ string) (*Live, error) {
	id, err := uuid.Parse(itemID)
	if err != nil {
		return nil, nil
	}
	var channelID uuid.UUID
	var text, name, kind string
	err = s.db.QueryRow(ctx, `
		SELECT m.channel_id, m.content, `+conversationName+`, c.type
		FROM messages m
		JOIN channels c ON c.id = m.channel_id AND c.deleted_at IS NULL
		JOIN channel_members cm ON cm.channel_id = c.id AND cm.user_id = $2
		WHERE m.id = $1 AND m.org_id = $3 AND m.deleted_at IS NULL`, id, userID, orgID).
		Scan(&channelID, &text, &name, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("check message: %w", err)
	}
	where := name
	if kind != "dm" && kind != "self" {
		where = "# " + name
	}
	return &Live{
		Label: clip(text, 300),
		Where: where,
		Place: channelID.String(),
		Extra: map[string]any{"channelId": channelID.String(), "messageId": id.String(), "channelName": where},
	}, nil
}

// checkTask: a task is open to everybody in its organization (the owner's
// decision of December 2026) until it is deleted.
func (s *Service) checkTask(ctx context.Context, orgID, _ uuid.UUID, itemID, _ string) (*Live, error) {
	id, err := uuid.Parse(itemID)
	if err != nil {
		return nil, nil
	}
	var title, key, project string
	err = s.db.QueryRow(ctx, `
		SELECT t.title, COALESCE(t.task_key, ''), COALESCE(p.name, '')
		FROM tasks t LEFT JOIN projects p ON p.id = t.project_id
		WHERE t.id = $1 AND t.org_id = $2 AND t.deleted_at IS NULL`, id, orgID).Scan(&title, &key, &project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("check task: %w", err)
	}
	label := title
	if key != "" {
		label = key + " " + title
	}
	where := "Tasks"
	if project != "" {
		where = "Tasks · " + project
	}
	return &Live{Label: label, Where: where, Extra: map[string]any{"taskId": id.String()}}, nil
}
