package calendar

// Yes / Maybe / No to a TeamUp meeting (the owner's decisions of 2 January
// 2027). Each invitee's answer is kept on their row of the call
// (call_participants.rsvp). Everybody on the meeting sees the counts ("3
// going"); the organizer is going unless they answer otherwise. The organizer
// gets an Activity item only when somebody answers No or Maybe, and the answer
// reaches the person's Google Calendar through the copy kept there
// (internal/gcal).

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
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// RsvpCounts is how many answered each way. The organizer counts as Yes until
// they answer.
type RsvpCounts struct {
	Yes   int `json:"yes"`
	Maybe int `json:"maybe"`
	No    int `json:"no"`
}

// NotesDefault says whether the note-taker is there at all, and whether it
// takes notes in every call unless somebody turns them off.
type NotesDefault func(ctx context.Context, orgID uuid.UUID) (available, everyCall bool)

// SetNotesDefault connects the organization's note-taker default, which
// decides "Notes on" for a meeting nobody chose for.
func (s *Service) SetNotesDefault(f NotesDefault) { s.notesDefault = f }

// notesOnByDefault is the organization's default for a meeting nobody chose
// notes for. Without a note-taker there are none.
func (s *Service) notesOnByDefault(ctx context.Context, orgID uuid.UUID) bool {
	if s.notesDefault == nil {
		return false
	}
	available, every := s.notesDefault(ctx, orgID)
	return available && every
}

// keepReadableNotes leaves "Notes ready" only where the viewer may open those
// minutes, by the rule the minutes themselves are given out by
// (internal/notetaker): every meeting's with notes.read_all, else those of
// their own meetings they were in. Anybody else would be shown a badge that
// leads nowhere.
func keepReadableNotes(items []Item, readAll, readOwn, ownCalendar bool) {
	for i := range items {
		if items[i].NotesReady && !readAll {
			items[i].NotesReady = readOwn && ownCalendar && items[i].attended
		}
	}
}

var (
	errNoMeeting  = apperrors.New(apperrors.CodeNotFound, "meeting not found")
	errBadAnswer  = apperrors.New(apperrors.CodeBadRequest, "answer yes, maybe or no")
	errMeetingOff = apperrors.New(apperrors.CodeConflict, "that meeting was cancelled")
)

// rsvpCountsSQL counts one call's answers; $1 is the call.
const rsvpCountsSQL = `
	SELECT count(*) FILTER (WHERE COALESCE(p.rsvp, CASE WHEN p.user_id = c.created_by THEN 'yes' END) = 'yes'),
	       count(*) FILTER (WHERE p.rsvp = 'maybe'),
	       count(*) FILTER (WHERE p.rsvp = 'no')
	FROM call_participants p JOIN calls c ON c.id = p.call_id
	WHERE p.call_id = $1`

// Respond keeps somebody's answer to a meeting they are invited to, and
// returns the counts as they now are. An empty answer takes it back.
func (s *Service) Respond(ctx context.Context, orgID, callID, userID uuid.UUID, answer string) (RsvpCounts, error) {
	switch answer {
	case "", "yes", "maybe", "no":
	default:
		return RsvpCounts{}, errBadAnswer
	}
	var (
		title     string
		status    string
		organizer uuid.UUID
		start     *time.Time
		end       *time.Time
		before    *string
	)
	// The person's row is locked while their answer changes, so two answers at
	// once (a double press, two servers) each see the one before them, and
	// only the first that changes anything tells the organizer.
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return RsvpCounts{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Only a scheduled meeting, of this organization, that this person is on.
	err = tx.QueryRow(ctx, `
		SELECT COALESCE(c.title, ''), c.status, c.created_by, c.scheduled_start, c.scheduled_end, p.rsvp
		FROM calls c JOIN call_participants p ON p.call_id = c.id AND p.user_id = $3
		WHERE c.id = $1 AND c.org_id = $2 AND c.scheduled_start IS NOT NULL AND c.standing_meeting_id IS NULL
		FOR UPDATE OF p
	`, callID, orgID, userID).Scan(&title, &status, &organizer, &start, &end, &before)
	if errors.Is(err, pgx.ErrNoRows) {
		return RsvpCounts{}, errNoMeeting
	}
	if err != nil {
		return RsvpCounts{}, fmt.Errorf("load meeting: %w", err)
	}
	if status == "cancelled" {
		return RsvpCounts{}, errMeetingOff
	}
	var next *string
	if answer != "" {
		next = &answer
	}
	if _, err := tx.Exec(ctx, `
		UPDATE call_participants SET rsvp = $3, rsvp_at = CASE WHEN $3::text IS NULL THEN NULL ELSE NOW() END
		WHERE call_id = $1 AND user_id = $2
	`, callID, userID, next); err != nil {
		return RsvpCounts{}, fmt.Errorf("save answer: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return RsvpCounts{}, fmt.Errorf("save answer: %w", err)
	}
	counts, err := s.rsvpCounts(ctx, callID)
	if err != nil {
		return RsvpCounts{}, err
	}

	changed := (before == nil) != (next == nil) || (before != nil && next != nil && *before != *next)
	if !changed {
		return counts, nil
	}
	// Their Google Calendar copy says what they answered.
	s.meetingsChanged([]uuid.UUID{userID})
	if userID != organizer && (answer == "no" || answer == "maybe") {
		s.tellOrganizer(ctx, orgID, callID, organizer, userID, answer, title, start, end)
	}
	return counts, nil
}

func (s *Service) rsvpCounts(ctx context.Context, callID uuid.UUID) (RsvpCounts, error) {
	var c RsvpCounts
	if err := s.db.QueryRow(ctx, rsvpCountsSQL, callID).Scan(&c.Yes, &c.Maybe, &c.No); err != nil {
		return RsvpCounts{}, fmt.Errorf("count answers: %w", err)
	}
	return c, nil
}

// tellOrganizer puts "Asha can't come to Release check" in the organizer's
// Activity. Best effort: the answer stands either way.
func (s *Service) tellOrganizer(ctx context.Context, orgID, callID, organizer, who uuid.UUID, answer, title string, start, end *time.Time) {
	if s.notifier == nil {
		return
	}
	active, err := s.activePeople(ctx, orgID, []uuid.UUID{organizer})
	if err != nil || len(active) == 0 {
		return
	}
	var name string
	if err := s.db.QueryRow(ctx, `SELECT COALESCE(NULLIF(name, ''), email) FROM users WHERE id = $1 AND org_id = $2`, who, orgID).Scan(&name); err != nil {
		s.logger.Warn().Err(err).Msg("could not name who answered a meeting")
		return
	}
	if title == "" {
		title = "your meeting"
	}
	verb, body := "can't come to", "Answered No."
	if answer == "maybe" {
		verb, body = "might come to", "Answered Maybe."
	}
	data := map[string]any{"callId": callID.String(), "title": title, "answer": answer, "userId": who.String()}
	if start != nil && end != nil {
		data["startsAt"] = start.Format(time.RFC3339)
		data["endsAt"] = end.Format(time.RFC3339)
	}
	if err := s.notifier.Notify(ctx, orgID, organizer, "meeting.rsvp", name+" "+verb+" "+title, body, data); err != nil {
		s.logger.Warn().Err(err).Msg("could not tell an organizer about an answer")
	}
}

// Respond is PUT /meetings/:id/rsvp with {"answer": "yes" | "maybe" | "no" | ""}.
func (h *Handler) Respond(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req struct {
		Answer *string `json:"answer"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Answer == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "answer yes, maybe or no"})
		return
	}
	counts, err := h.service.Respond(c.Request.Context(), orgID, id, userID, *req.Answer)
	if err != nil {
		httpx.Error(c, err, "failed to answer the meeting")
		return
	}
	c.JSON(http.StatusOK, gin.H{"answer": *req.Answer, "going": counts})
}
