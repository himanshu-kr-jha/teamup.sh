package webmail

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/mailbox"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Who handled a conversation in a shared inbox (spec section 5), and who is
// told of new mail there: mail_handled records each reply sent from the
// inbox and each "Mark handled", and a conversation shows the newest of
// them; mail_inbox_watchers is who switched on "Notify me about new mail
// here".

// States of a conversation in a shared inbox.
const (
	StateReplied = "replied"
	StateHandled = "handled"
)

// Handled is the newest reply or mark of a conversation in a shared inbox.
type Handled struct {
	State  string     `json:"state"`
	ByID   *uuid.UUID `json:"byId"`
	ByName string     `json:"byName"`
	At     time.Time  `json:"at"`
	// Line is what the conversation shows: "Replied by Asha Patel, 14:05"
	// (the time in the reader's own time zone) or "Handled by Ravi Kumar".
	Line string `json:"line"`
}

// formerMember names somebody whose account is gone.
const formerMember = "a former member"

// HandledLine is the words a conversation shows for a reply or a mark.
func HandledLine(state, name string, at time.Time, loc *time.Location) string {
	if state == StateReplied {
		return fmt.Sprintf("Replied by %s, %s", name, at.In(loc).Format("15:04"))
	}
	return "Handled by " + name
}

// recordHandled records a reply or a mark by user, now.
func (s *Service) recordHandled(ctx context.Context, boxID uuid.UUID, threadID, state string, userID uuid.UUID) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO mail_handled (mailbox_id, thread_id, state, by_user, at) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT DO NOTHING`, boxID, threadID, state, userID, s.Now().UTC())
	return err
}

// lastHandled is a conversation's newest reply or mark, as the reader sees
// it, or nil.
func (s *Service) lastHandled(ctx context.Context, readerID, boxID uuid.UUID, threadID string) (*Handled, error) {
	var h Handled
	var name *string
	err := s.db.QueryRow(ctx, `
		SELECT h.state, h.by_user, u.name, h.at FROM mail_handled h LEFT JOIN users u ON u.id = h.by_user
		WHERE h.mailbox_id = $1 AND h.thread_id = $2
		ORDER BY h.at DESC, h.state = 'handled' DESC LIMIT 1`, boxID, threadID).Scan(&h.State, &h.ByID, &name, &h.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("webmail: read who handled a conversation: %w", err)
	}
	h.ByName = formerMember
	if name != nil && *name != "" && h.ByID != nil {
		h.ByName = *name
	}
	h.Line = HandledLine(h.State, h.ByName, h.At, s.zoneOf(ctx, readerID))
	return &h, nil
}

// zoneOf is a person's time zone, UTC when they set none.
func (s *Service) zoneOf(ctx context.Context, userID uuid.UUID) *time.Location {
	var tz *string
	if err := s.db.QueryRow(ctx, `SELECT timezone FROM users WHERE id = $1`, userID).Scan(&tz); err == nil && tz != nil && *tz != "" {
		if loc, err := time.LoadLocation(*tz); err == nil {
			return loc
		}
	}
	return time.UTC
}

var errOnlyShared = apperrors.New(apperrors.CodeBadRequest, mailbox.SentenceOnlySharedKept)

// MarkHandled records that the caller handled a conversation of a shared
// inbox they may open, and answers the line everybody there now sees.
func (s *Service) MarkHandled(ctx context.Context, orgID, userID, boxID uuid.UUID, threadID string) (*Handled, error) {
	o, err := s.boxes.Open(ctx, orgID, userID, boxID, mailbox.PurposeChange)
	if err != nil {
		return nil, err
	}
	if o.Kind != mailbox.KindShared {
		return nil, errOnlyShared
	}
	members, err := s.engine.ThreadEmailIDs(ctx, o.EngineID, []string{threadID})
	if err != nil {
		return nil, engineErr(err, errThreadNotFound)
	}
	if len(members[threadID]) == 0 {
		return nil, errThreadNotFound
	}
	if err := s.recordHandled(ctx, boxID, threadID, StateHandled, userID); err != nil {
		return nil, fmt.Errorf("webmail: record a conversation handled: %w", err)
	}
	h, err := s.lastHandled(ctx, userID, boxID, threadID)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, errThreadNotFound
	}
	return h, nil
}

func (h *handler) markHandled(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	out, err := h.s.MarkHandled(c.Request.Context(), org, user, box, c.Param("thread"))
	if err != nil {
		fail(c, err, "Could not mark the conversation handled.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) watch(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body struct {
		On *bool `json:"on"`
	}
	if !httpx.Bind(c, &body) {
		return
	}
	if body.On == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Say whether to switch notifications on or off."})
		return
	}
	if err := h.s.boxes.Watch(c.Request.Context(), org, user, box, *body.On); err != nil {
		fail(c, err, "Could not change your notifications for this inbox.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"watching": *body.On})
}
