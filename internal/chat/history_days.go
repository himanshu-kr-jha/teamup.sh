package chat

// History a day at a time.
//
// A conversation opens on the newest day that has anything in it, and scrolling
// up brings the day before that, whatever its date. A day is a day where the
// reader is, so the reader's time zone comes with the request. Asking again from
// a cursor inside a day returns the rest of that day, which is how a day busier
// than the cap is read in more than one go.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// MaxDayMessages is the most one read returns, however busy the day.
const MaxDayMessages = 300

// GetMessagesForDay returns the top-level messages of the newest day, in loc,
// that has any before the cursor (or at all, without one), oldest first, and
// whether anything older remains.
func (s *Service) GetMessagesForDay(ctx context.Context, channelID uuid.UUID, before *time.Time, beforeID *uuid.UUID, loc *time.Location) ([]Message, bool, error) {
	if loc == nil {
		loc = time.UTC
	}
	const cursor = `($2::timestamptz IS NULL
		       OR (m.created_at, m.id) < ($2, COALESCE($3, '00000000-0000-0000-0000-000000000000'::uuid)))`

	var newest time.Time
	err := s.db.QueryRow(ctx, `
		SELECT m.created_at FROM messages m
		WHERE m.channel_id = $1 AND m.reply_to IS NULL AND `+cursor+`
		ORDER BY m.created_at DESC, m.id DESC LIMIT 1
	`, channelID, before, beforeID).Scan(&newest)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return []Message{}, false, nil
		}
		return nil, false, fmt.Errorf("find the newest day: %w", err)
	}
	local := newest.In(loc)
	dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)

	rows, err := s.db.Query(ctx, `
		SELECT `+messageColumns+`
		FROM messages m
		LEFT JOIN users u ON u.id = m.user_id
		WHERE m.channel_id = $1
		  AND m.reply_to IS NULL
		  AND `+cursor+`
		  AND m.created_at >= $4
		ORDER BY m.created_at DESC, m.id DESC
		LIMIT $5
	`, channelID, before, beforeID, dayStart, MaxDayMessages)
	if err != nil {
		return nil, false, fmt.Errorf("get a day of messages: %w", err)
	}
	messages, err := scanMessages(rows)
	if err != nil {
		return nil, false, err
	}
	reverse(messages)

	more := false
	if len(messages) > 0 {
		oldest := messages[0]
		if err := s.db.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM messages m
			WHERE m.channel_id = $1 AND m.reply_to IS NULL AND (m.created_at, m.id) < ($2, $3))
		`, channelID, oldest.CreatedAt, oldest.ID).Scan(&more); err != nil {
			return nil, false, fmt.Errorf("check for older messages: %w", err)
		}
	}
	hydrated, err := s.hydrate(ctx, channelID, messages)
	return hydrated, more, err
}

// DayPage is a day of history with what lies on either side of it.
type DayPage struct {
	Messages []Message
	// HasMore is whether older messages exist, HasNewer whether newer ones do.
	HasMore  bool
	HasNewer bool
}

// dayBounds is the start of the day, in loc, that holds t, and the start of the next.
func dayBounds(t time.Time, loc *time.Location) (time.Time, time.Time) {
	local := t.In(loc)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 0, 1)
}

// GetMessagesAround returns the day, in loc, that holds a message, or the
// message's thread root when it is a reply, oldest first. A day busier than
// MaxDayMessages comes as a window of that many that holds the target, so the
// target is never cut off; paging older and newer from its ends reaches the rest.
//
// A message that is not in this channel, or is deleted, is not found, and says
// nothing about whether it exists anywhere else.
func (s *Service) GetMessagesAround(ctx context.Context, channelID, messageID uuid.UUID, loc *time.Location) (*DayPage, error) {
	if loc == nil {
		loc = time.UTC
	}
	var target time.Time
	var targetID uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(root.id, m.id), COALESCE(root.created_at, m.created_at)
		FROM messages m
		LEFT JOIN messages root ON root.id = m.reply_to AND root.channel_id = m.channel_id
		WHERE m.id = $1 AND m.channel_id = $2 AND m.deleted_at IS NULL
		  AND (m.reply_to IS NULL OR root.id IS NOT NULL)
	`, messageID, channelID).Scan(&targetID, &target)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperrors.ErrNotFound
		}
		return nil, fmt.Errorf("find the message: %w", err)
	}
	dayStart, dayEnd := dayBounds(target, loc)

	// Where the target stands in its day, to centre a busy day's window on it.
	var before, total int
	if err := s.db.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE (m.created_at, m.id) < ($4, $5)), COUNT(*)
		FROM messages m
		WHERE m.channel_id = $1 AND m.reply_to IS NULL AND m.created_at >= $2 AND m.created_at < $3
	`, channelID, dayStart, dayEnd, target, targetID).Scan(&before, &total); err != nil {
		return nil, fmt.Errorf("place the message in its day: %w", err)
	}
	skip := 0
	if total > MaxDayMessages {
		skip = max(0, min(before-MaxDayMessages/2, total-MaxDayMessages))
	}

	rows, err := s.db.Query(ctx, `
		SELECT `+messageColumns+`
		FROM messages m
		LEFT JOIN users u ON u.id = m.user_id
		WHERE m.channel_id = $1 AND m.reply_to IS NULL AND m.created_at >= $2 AND m.created_at < $3
		ORDER BY m.created_at, m.id
		OFFSET $4 LIMIT $5
	`, channelID, dayStart, dayEnd, skip, MaxDayMessages)
	if err != nil {
		return nil, fmt.Errorf("get the day around a message: %w", err)
	}
	messages, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	return s.dayPage(ctx, channelID, messages)
}

// GetMessagesAfter returns the next day, in loc, that has anything in it after
// the cursor, oldest first. Asked from a cursor inside a day it returns the rest
// of that day, which is how a day busier than the cap is read forward in more
// than one go.
func (s *Service) GetMessagesAfter(ctx context.Context, channelID uuid.UUID, after time.Time, afterID uuid.UUID, loc *time.Location) (*DayPage, error) {
	if loc == nil {
		loc = time.UTC
	}
	const cursor = `(m.created_at, m.id) > ($2, $3)`
	var next time.Time
	err := s.db.QueryRow(ctx, `
		SELECT m.created_at FROM messages m
		WHERE m.channel_id = $1 AND m.reply_to IS NULL AND `+cursor+`
		ORDER BY m.created_at, m.id LIMIT 1
	`, channelID, after, afterID).Scan(&next)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return &DayPage{Messages: []Message{}, HasMore: true}, nil
		}
		return nil, fmt.Errorf("find the next day: %w", err)
	}
	_, dayEnd := dayBounds(next, loc)

	rows, err := s.db.Query(ctx, `
		SELECT `+messageColumns+`
		FROM messages m
		LEFT JOIN users u ON u.id = m.user_id
		WHERE m.channel_id = $1 AND m.reply_to IS NULL AND `+cursor+` AND m.created_at < $4
		ORDER BY m.created_at, m.id
		LIMIT $5
	`, channelID, after, afterID, dayEnd, MaxDayMessages)
	if err != nil {
		return nil, fmt.Errorf("get the next day of messages: %w", err)
	}
	messages, err := scanMessages(rows)
	if err != nil {
		return nil, err
	}
	return s.dayPage(ctx, channelID, messages)
}

// dayPage adds what is on either side of messages, and their hydration.
func (s *Service) dayPage(ctx context.Context, channelID uuid.UUID, messages []Message) (*DayPage, error) {
	page := &DayPage{}
	if len(messages) > 0 {
		first, last := messages[0], messages[len(messages)-1]
		if err := s.db.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM messages m
			               WHERE m.channel_id = $1 AND m.reply_to IS NULL AND (m.created_at, m.id) < ($2, $3)),
			       EXISTS (SELECT 1 FROM messages m
			               WHERE m.channel_id = $1 AND m.reply_to IS NULL AND (m.created_at, m.id) > ($4, $5))
		`, channelID, first.CreatedAt, first.ID, last.CreatedAt, last.ID).Scan(&page.HasMore, &page.HasNewer); err != nil {
			return nil, fmt.Errorf("check for messages either side: %w", err)
		}
	}
	hydrated, err := s.hydrate(ctx, channelID, messages)
	if err != nil {
		return nil, err
	}
	page.Messages = hydrated
	return page, nil
}
