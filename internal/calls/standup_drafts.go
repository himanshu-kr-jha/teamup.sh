package calls

// A stand-up that writes itself (Idea 14 of the revamp's boards).
//
// Shortly before each day's call, everybody a stand-up is for gets a draft
// "Yesterday / Today / Blocked" update, written from their own activity since
// their last stand-up: the tasks they moved, finished or commented on, the
// tasks assigned to them that are in hand or due, the pull requests and
// branches of their tasks, and their own messages in conversations they are
// still in. The note-taker's model writes it when the organization has one
// switched on (notetaker/ask.go); otherwise, or when the model fails, it is a
// plain list of the same things.
//
// A draft is theirs alone. They edit it and post it, or skip the day. A posted
// update is read by the stand-up's audience: on the stand-up's page, beside
// them in the call, and in the attendance. Updates are kept per day. Whoever
// manages a stand-up can switch the drafts off for it (draftsOn).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/leave"
	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

const (
	// standupDraftLead is how long before the start the drafts are written
	// and everybody is told.
	standupDraftLead = 30 * time.Minute
	// standupLookBack is the furthest back a draft looks, for somebody who has
	// not posted for a long time.
	standupLookBack = 7 * 24 * time.Hour
	// standupModelTimeout is how long the model may take over one draft
	// before the plain list is used instead.
	standupModelTimeout = 90 * time.Second
	// standupTextMax is the longest each of the three parts may be.
	standupTextMax = 4000
	// NotifyStandupDraft is the notification that somebody's draft is ready.
	NotifyStandupDraft = "standup.draft"
	// TypeStandupUpdated tells a stand-up's audience that somebody posted,
	// changed or skipped their update.
	TypeStandupUpdated = "standup.updated"
)

// StandupModel is the note-taker's model, asked for the drafts.
type StandupModel interface {
	AskModel(ctx context.Context, orgID uuid.UUID, system, prompt string) (string, error)
	ModelAvailable(ctx context.Context, orgID uuid.UUID) bool
}

// SetStandupModel hands over the model that writes the drafts. Without one
// they are plain lists.
func (s *Service) SetStandupModel(m StandupModel) { s.standupModel = m }

// StandupSource is one thing a draft was built from.
type StandupSource struct {
	// Kind is task, comment, pr, branch or message.
	Kind string     `json:"kind"`
	Text string     `json:"text"`
	At   *time.Time `json:"at,omitempty"`
	Link string     `json:"link,omitempty"`
	// Part is which part of the update it belongs to: yesterday, today or blocked.
	Part string `json:"part"`
}

// StandupUpdate is one person's update for one day of a stand-up.
type StandupUpdate struct {
	ID        uuid.UUID       `json:"id"`
	Date      string          `json:"date"`
	UserID    uuid.UUID       `json:"userId"`
	Name      string          `json:"name,omitempty"`
	Yesterday string          `json:"yesterday"`
	Today     string          `json:"today"`
	Blocked   string          `json:"blocked"`
	Sources   []StandupSource `json:"sources,omitempty"`
	// WrittenBy is ai when the model wrote the draft, list when it is the plain list.
	WrittenBy string     `json:"writtenBy,omitempty"`
	State     string     `json:"state"`
	Since     *time.Time `json:"since,omitempty"`
	DraftedAt *time.Time `json:"draftedAt,omitempty"`
	PostedAt  *time.Time `json:"postedAt,omitempty"`
}

// StandupPerson is somebody a stand-up is for, as the rest of it sees them on
// a day: whether they posted, skipped, are away or have not yet, and what they
// posted. Nothing of a draft is in it.
type StandupPerson struct {
	UserID uuid.UUID `json:"userId"`
	Name   string    `json:"name"`
	// Status is posted, skipped, onLeave or notYet.
	Status string         `json:"status"`
	Update *StandupUpdate `json:"update,omitempty"`
}

// StandupDay is one day of a stand-up, for whoever asked.
type StandupDay struct {
	MeetingID uuid.UUID `json:"meetingId"`
	Name      string    `json:"name"`
	Date      string    `json:"date"`
	StartsAt  time.Time `json:"startsAt"`
	DraftsOn  bool      `json:"draftsOn"`
	// CanPost is whether whoever asked may write their update for this day:
	// they are in the stand-up, its drafts are on, and it is the day in hand.
	CanPost bool `json:"canPost"`
	// AIAvailable is whether the note-taker's model writes the drafts.
	AIAvailable bool            `json:"aiAvailable"`
	Mine        *StandupUpdate  `json:"mine"`
	Team        []StandupPerson `json:"team"`
	Holiday     string          `json:"holiday,omitempty"`
}

// standupDate is the day a stand-up's updates are for at this moment: the day
// of its slot now, or the next day it runs when it does not run on that one.
func (m *StandingMeeting) standupDate(now time.Time) (time.Time, error) {
	day, err := m.occurrenceDay(now)
	if err != nil {
		return time.Time{}, err
	}
	for i := 0; i < 8; i++ {
		d := day.AddDate(0, 0, i)
		if m.runsOn(d.Weekday()) {
			return d, nil
		}
	}
	return day, nil
}

// standupSince is where the activity a draft is written from starts: when the
// person last posted an update to this stand-up, or else the start of the day
// it last ran; never more than a week back.
func (s *Service) standupSince(ctx context.Context, m *StandingMeeting, userID uuid.UUID, day time.Time, start time.Time) (time.Time, error) {
	floor := start.Add(-standupLookBack)
	var posted *time.Time
	err := s.db.QueryRow(ctx, `
		SELECT max(posted_at) FROM standup_updates
		WHERE standing_meeting_id = $1 AND user_id = $2 AND state = 'posted' AND occurrence_date < $3::date
	`, m.ID, userID, day.Format("2006-01-02")).Scan(&posted)
	if err != nil {
		return time.Time{}, fmt.Errorf("read the last update: %w", err)
	}
	if posted != nil && posted.After(floor) {
		return *posted, nil
	}
	for i := 1; i <= 7; i++ {
		prev := day.AddDate(0, 0, -i)
		if !m.runsOn(prev.Weekday()) {
			continue
		}
		prevStart, _, err := m.slotOn(prev)
		if err != nil {
			return time.Time{}, err
		}
		return prevStart, nil
	}
	return floor, nil
}

// standupAudience is everybody a stand-up is for, by name.
func (s *Service) standupAudience(ctx context.Context, orgID uuid.UUID, m *StandingMeeting) ([]StandupPerson, error) {
	rows, err := s.db.Query(ctx, `
		SELECT u.id, COALESCE(NULLIF(u.name, ''), u.email) FROM users u
		WHERE u.org_id = $1 AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
		  AND ($3 OR standing_audience_includes($2, u.id))
		ORDER BY lower(COALESCE(NULLIF(u.name, ''), u.email)), u.id
	`, orgID, m.ID, m.audienceKind == "everyone")
	if err != nil {
		return nil, fmt.Errorf("list who a stand-up is for: %w", err)
	}
	defer rows.Close()
	out := []StandupPerson{}
	for rows.Next() {
		var p StandupPerson
		if err := rows.Scan(&p.UserID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const standupUpdateColumns = `u.id, u.occurrence_date::text, u.user_id, u.yesterday, u.today, u.blocked, u.sources, u.written_by, u.state, u.since, u.drafted_at, u.posted_at`

func scanStandupUpdate(row pgx.Row) (*StandupUpdate, error) {
	var up StandupUpdate
	var sources []byte
	var since time.Time
	if err := row.Scan(&up.ID, &up.Date, &up.UserID, &up.Yesterday, &up.Today, &up.Blocked, &sources, &up.WrittenBy, &up.State, &since, &up.DraftedAt, &up.PostedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan stand-up update: %w", err)
	}
	up.Since = &since
	if len(sources) > 0 {
		_ = json.Unmarshal(sources, &up.Sources)
	}
	return &up, nil
}

func (s *Service) standupUpdate(ctx context.Context, meetingID uuid.UUID, date string, userID uuid.UUID) (*StandupUpdate, error) {
	return scanStandupUpdate(s.db.QueryRow(ctx, `
		SELECT `+standupUpdateColumns+` FROM standup_updates u
		WHERE u.standing_meeting_id = $1 AND u.occurrence_date = $2::date AND u.user_id = $3
	`, meetingID, date, userID))
}

// StandupDayFor is one day of a stand-up as whoever asked sees it. An empty
// date is the day in hand.
func (s *Service) StandupDayFor(ctx context.Context, orgID, meetingID uuid.UUID, a Actor, date string) (*StandupDay, error) {
	m, err := s.visibleStanding(ctx, orgID, meetingID, a)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	current, err := m.standupDate(now)
	if err != nil {
		return nil, err
	}
	day := current
	if date != "" {
		loc, err := time.LoadLocation(m.TimeZone)
		if err != nil {
			return nil, err
		}
		day, err = time.ParseInLocation("2006-01-02", date, loc)
		if err != nil {
			return nil, badRequest("date must be YYYY-MM-DD")
		}
	}
	dateText := day.Format("2006-01-02")
	start, _, err := m.slotOn(day)
	if err != nil {
		return nil, err
	}
	in, err := s.inStandingAudience(ctx, m.ID, a.ID)
	if err != nil {
		return nil, err
	}
	out := &StandupDay{MeetingID: m.ID, Name: m.Name, Date: dateText, StartsAt: start, DraftsOn: m.DraftsOn,
		CanPost:     in && m.DraftsOn && m.ArchivedAt == nil && dateText == current.Format("2006-01-02"),
		AIAvailable: s.standupModel != nil && s.standupModel.ModelAvailable(ctx, orgID)}
	if in && m.DraftsOn {
		if out.Mine, err = s.standupUpdate(ctx, m.ID, dateText, a.ID); err != nil {
			return nil, err
		}
		// A draft still being written reads as none yet.
		if out.Mine != nil && out.Mine.State == "drafting" {
			out.Mine = nil
		}
	}

	team, err := s.standupAudience(ctx, orgID, m)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(team))
	for i, p := range team {
		ids[i] = p.UserID
	}
	book, err := leave.Load(ctx, s.db, orgID, ids, dateText, dateText)
	if err != nil {
		return nil, err
	}
	if name, off := book.Holiday(dateText); off {
		out.Holiday = name
	}
	rows, err := s.db.Query(ctx, `
		SELECT `+standupUpdateColumns+` FROM standup_updates u
		WHERE u.standing_meeting_id = $1 AND u.occurrence_date = $2::date AND u.state IN ('posted', 'skipped')
	`, m.ID, dateText)
	if err != nil {
		return nil, fmt.Errorf("read the day's updates: %w", err)
	}
	byUser := map[uuid.UUID]*StandupUpdate{}
	for rows.Next() {
		up, err := scanStandupUpdate(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		byUser[up.UserID] = up
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	loc, _ := time.LoadLocation(m.TimeZone)
	for i := range team {
		p := &team[i]
		up := byUser[p.UserID]
		switch {
		case up != nil && up.State == "posted":
			p.Status = "posted"
			p.Update = publicUpdate(up)
		case up != nil && up.State == "skipped":
			p.Status = "skipped"
		default:
			if _, away := book.On(p.UserID, dateText, start.In(loc)); away {
				p.Status = "onLeave"
			} else {
				p.Status = "notYet"
			}
		}
	}
	out.Team = team
	return out, nil
}

// publicUpdate is what the audience reads of a posted update: its three parts
// and when, never what it was built from.
func publicUpdate(up *StandupUpdate) *StandupUpdate {
	return &StandupUpdate{ID: up.ID, Date: up.Date, UserID: up.UserID, Name: up.Name, Yesterday: up.Yesterday,
		Today: up.Today, Blocked: up.Blocked, State: up.State, PostedAt: up.PostedAt}
}

// standupForWriting is a stand-up its caller writes their own update to for
// the day in hand: they must be in it, and its drafts on. A date sent must be
// that day.
func (s *Service) standupForWriting(ctx context.Context, orgID, meetingID uuid.UUID, a Actor, date string) (*StandingMeeting, time.Time, error) {
	m, err := s.visibleStanding(ctx, orgID, meetingID, a)
	if err != nil {
		return nil, time.Time{}, err
	}
	if m.ArchivedAt != nil {
		return nil, time.Time{}, apperrors.ErrNotFound
	}
	in, err := s.inStandingAudience(ctx, m.ID, a.ID)
	if err != nil {
		return nil, time.Time{}, err
	}
	if !in {
		return nil, time.Time{}, apperrors.New(apperrors.CodeForbidden, "only somebody this stand-up is for writes an update to it")
	}
	if !m.DraftsOn {
		return nil, time.Time{}, apperrors.New(apperrors.CodeConflict, "updates are switched off for this stand-up")
	}
	day, err := m.standupDate(s.clock())
	if err != nil {
		return nil, time.Time{}, err
	}
	if date != "" && date != day.Format("2006-01-02") {
		return nil, time.Time{}, badRequest("only the update for " + day.Format("Monday 2 January") + " can be written now")
	}
	return m, day, nil
}

// WriteMyStandupDraft writes the caller's draft for the day in hand, if it is
// not written yet; again writes it afresh unless it was posted.
func (s *Service) WriteMyStandupDraft(ctx context.Context, orgID, meetingID uuid.UUID, a Actor, again bool) (*StandupUpdate, error) {
	m, day, err := s.standupForWriting(ctx, orgID, meetingID, a, "")
	if err != nil {
		return nil, err
	}
	date := day.Format("2006-01-02")
	existing, err := s.standupUpdate(ctx, m.ID, date, a.ID)
	if err != nil {
		return nil, err
	}
	if existing != nil && existing.State != "drafting" && (!again || existing.State == "posted") {
		return existing, nil
	}
	start, _, err := m.slotOn(day)
	if err != nil {
		return nil, err
	}
	since, err := s.standupSince(ctx, m, a.ID, day, start)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(ctx, `
		INSERT INTO standup_updates (org_id, standing_meeting_id, occurrence_date, user_id, state, since)
		VALUES ($1, $2, $3::date, $4, 'drafting', $5)
		ON CONFLICT (standing_meeting_id, occurrence_date, user_id)
		DO UPDATE SET state = 'drafting', since = EXCLUDED.since, updated_at = NOW()
		WHERE standup_updates.state <> 'posted'
	`, orgID, m.ID, date, a.ID, since); err != nil {
		return nil, fmt.Errorf("start the draft: %w", err)
	}
	if _, err := s.writeStandupDraft(ctx, orgID, m, a.ID, date, since, true); err != nil {
		return nil, err
	}
	return s.standupUpdate(ctx, m.ID, date, a.ID)
}

// writeStandupDraft writes a draft claimed as drafting: from the model when
// there is one and askModel is set, else, or when it fails, as the plain list.
// It says whether the model failed to answer, so a sweep stops asking it.
func (s *Service) writeStandupDraft(ctx context.Context, orgID uuid.UUID, m *StandingMeeting, userID uuid.UUID, date string, since time.Time, askModel bool) (modelFailed bool, err error) {
	until := s.clock()
	facts, err := s.standupFacts(ctx, orgID, m, userID, since, until)
	if err != nil {
		return false, err
	}
	draft := facts.plainDraft()
	writtenBy := "list"
	if askModel && s.standupModel != nil && len(facts.all()) > 0 {
		askCtx, cancel := context.WithTimeout(ctx, standupModelTimeout)
		answer, err := s.standupModel.AskModel(askCtx, orgID, standupSystemPrompt, facts.prompt(m.Name, since, until))
		cancel()
		if err == nil {
			if d, ok := parseStandupDraft(answer); ok {
				draft, writtenBy = d, "ai"
			}
		}
		if err != nil && ctx.Err() == nil {
			modelFailed = true
			s.logger.Debug().Err(err).Msg("stand-up draft written as a plain list: the model did not answer")
		}
	}
	sources, _ := json.Marshal(facts.all())
	if _, err := s.db.Exec(ctx, `
		UPDATE standup_updates
		SET yesterday = $4, today = $5, blocked = $6, sources = $7, written_by = $8, state = 'draft',
		    drafted_at = $9, updated_at = NOW()
		WHERE standing_meeting_id = $1 AND occurrence_date = $2::date AND user_id = $3 AND state = 'drafting'
	`, m.ID, date, userID, clip(draft.Yesterday), clip(draft.Today), clip(draft.Blocked), sources, writtenBy, until); err != nil {
		return modelFailed, fmt.Errorf("save the draft: %w", err)
	}
	return modelFailed, nil
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= standupTextMax {
		return s
	}
	return string([]rune(s)[:standupTextMax])
}

// standupText is what somebody sends of their update.
type standupText struct {
	Date      string `json:"date"`
	Yesterday string `json:"yesterday"`
	Today     string `json:"today"`
	Blocked   string `json:"blocked"`
}

func (t standupText) check(posting bool) error {
	for _, part := range []string{t.Yesterday, t.Today, t.Blocked} {
		if utf8.RuneCountInString(part) > standupTextMax {
			return badRequest(fmt.Sprintf("each part of an update is at most %d characters", standupTextMax))
		}
	}
	if posting && strings.TrimSpace(t.Yesterday) == "" && strings.TrimSpace(t.Today) == "" {
		return badRequest("write what you did or what you will do before posting")
	}
	return nil
}

// SaveMyStandup writes the caller's update for the day in hand. state is
// draft (an edit that stays theirs, or changes a posted one in place), posted
// or skipped.
func (s *Service) SaveMyStandup(ctx context.Context, orgID, meetingID uuid.UUID, a Actor, t standupText, state string) (*StandupUpdate, error) {
	m, day, err := s.standupForWriting(ctx, orgID, meetingID, a, t.Date)
	if err != nil {
		return nil, err
	}
	if err := t.check(state == "posted"); err != nil {
		return nil, err
	}
	date := day.Format("2006-01-02")
	start, _, err := m.slotOn(day)
	if err != nil {
		return nil, err
	}
	since, err := s.standupSince(ctx, m, a.ID, day, start)
	if err != nil {
		return nil, err
	}
	now := s.clock()
	var query string
	switch state {
	case "posted":
		query = `
		INSERT INTO standup_updates (org_id, standing_meeting_id, occurrence_date, user_id, yesterday, today, blocked, state, since, posted_at)
		VALUES ($1, $2, $3::date, $4, $5, $6, $7, 'posted', $8, $9)
		ON CONFLICT (standing_meeting_id, occurrence_date, user_id) DO UPDATE
		SET yesterday = EXCLUDED.yesterday, today = EXCLUDED.today, blocked = EXCLUDED.blocked, state = 'posted',
		    posted_at = COALESCE(standup_updates.posted_at, EXCLUDED.posted_at), updated_at = NOW()`
	case "skipped":
		query = `
		INSERT INTO standup_updates (org_id, standing_meeting_id, occurrence_date, user_id, state, since)
		VALUES ($1, $2, $3::date, $4, 'skipped', $5)
		ON CONFLICT (standing_meeting_id, occurrence_date, user_id) DO UPDATE
		SET state = 'skipped', posted_at = NULL, updated_at = NOW()`
	default:
		// An edit: a draft stays a draft, a skipped day becomes a draft again,
		// and a posted update is changed where everybody reads it.
		query = `
		INSERT INTO standup_updates (org_id, standing_meeting_id, occurrence_date, user_id, yesterday, today, blocked, state, since, drafted_at)
		VALUES ($1, $2, $3::date, $4, $5, $6, $7, 'draft', $8, $9)
		ON CONFLICT (standing_meeting_id, occurrence_date, user_id) DO UPDATE
		SET yesterday = EXCLUDED.yesterday, today = EXCLUDED.today, blocked = EXCLUDED.blocked,
		    state = CASE WHEN standup_updates.state = 'posted' THEN 'posted' ELSE 'draft' END, updated_at = NOW()`
	}
	args := []any{orgID, m.ID, date, a.ID, strings.TrimSpace(t.Yesterday), strings.TrimSpace(t.Today), strings.TrimSpace(t.Blocked), since, now}
	if state == "skipped" {
		args = []any{orgID, m.ID, date, a.ID, since}
	}
	if _, err := s.db.Exec(ctx, query, args...); err != nil {
		return nil, fmt.Errorf("save the update: %w", err)
	}
	up, err := s.standupUpdate(ctx, m.ID, date, a.ID)
	if err != nil {
		return nil, err
	}
	if up != nil && (up.State == "posted" || up.State == "skipped") {
		s.tellStandupAudience(ctx, orgID, m, date, a.ID)
	}
	return up, nil
}

// tellStandupAudience tells everybody a stand-up is for that somebody's update
// changed, so the page and the call read it again. It carries no words of it.
func (s *Service) tellStandupAudience(ctx context.Context, orgID uuid.UUID, m *StandingMeeting, date string, who uuid.UUID) {
	if s.broadcaster == nil {
		return
	}
	people, err := s.standupAudience(ctx, orgID, m)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not tell a stand-up of an update")
		return
	}
	msg := protocol.NewMessage(TypeStandupUpdated, map[string]string{
		"standingMeetingId": m.ID.String(), "date": date, "userId": who.String(),
	})
	for _, p := range people {
		s.broadcaster.BroadcastToUser(p.UserID.String(), msg)
	}
}

// PostedStandups is the posted updates of a stand-up over a range of days,
// for the attendance.
func (s *Service) PostedStandups(ctx context.Context, orgID, meetingID uuid.UUID, a Actor, from, to string) ([]StandupUpdate, error) {
	m, err := s.visibleStanding(ctx, orgID, meetingID, a)
	if err != nil {
		return nil, err
	}
	return s.postedStandups(ctx, m.ID, from, to)
}

func (s *Service) postedStandups(ctx context.Context, meetingID uuid.UUID, from, to string) ([]StandupUpdate, error) {
	rows, err := s.db.Query(ctx, `
		SELECT `+standupUpdateColumns+`, COALESCE(NULLIF(p.name, ''), p.email) FROM standup_updates u
		JOIN users p ON p.id = u.user_id
		WHERE u.standing_meeting_id = $1 AND u.occurrence_date BETWEEN $2::date AND $3::date AND u.state = 'posted'
		ORDER BY u.occurrence_date, lower(COALESCE(NULLIF(p.name, ''), p.email))
	`, meetingID, from, to)
	if err != nil {
		return nil, fmt.Errorf("read posted updates: %w", err)
	}
	defer rows.Close()
	out := []StandupUpdate{}
	for rows.Next() {
		var up StandupUpdate
		var sources []byte
		var since time.Time
		if err := rows.Scan(&up.ID, &up.Date, &up.UserID, &up.Yesterday, &up.Today, &up.Blocked, &sources, &up.WrittenBy, &up.State, &since, &up.DraftedAt, &up.PostedAt, &up.Name); err != nil {
			return nil, err
		}
		out = append(out, *publicUpdate(&up))
	}
	return out, rows.Err()
}

// CallStandups is the updates posted for the day of the stand-up a call is,
// for its People panel. A call that is not a stand-up has none.
func (s *Service) CallStandups(ctx context.Context, orgID, callID uuid.UUID, a Actor) ([]StandupUpdate, error) {
	var meetingID *uuid.UUID
	var date *string
	err := s.db.QueryRow(ctx, `SELECT standing_meeting_id, occurrence_date::text FROM calls WHERE id = $1 AND org_id = $2`, callID, orgID).Scan(&meetingID, &date)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperrors.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read the call: %w", err)
	}
	if meetingID == nil || date == nil {
		return []StandupUpdate{}, nil
	}
	if _, err := s.visibleStanding(ctx, orgID, *meetingID, a); err != nil {
		if errors.Is(err, apperrors.ErrNotFound) {
			return []StandupUpdate{}, nil
		}
		return nil, err
	}
	return s.postedStandups(ctx, *meetingID, *date, *date)
}

// SweepStandupDrafts writes the drafts of every stand-up starting within
// standupDraftLead, once a day for each person, and tells them. It returns how
// many drafts it wrote. The row each draft is written into is its claim, so
// several servers sweeping at once write each one once; a claim a server took
// and never finished is taken over after ten minutes.
func (s *Service) SweepStandupDrafts(ctx context.Context, now time.Time) (int, error) {
	rows, err := s.db.Query(ctx, `SELECT org_id, `+standingColumns+` FROM standing_meetings WHERE archived_at IS NULL AND drafts_on`)
	if err != nil {
		return 0, fmt.Errorf("list standing meetings: %w", err)
	}
	type due struct {
		orgID uuid.UUID
		m     *StandingMeeting
	}
	var meetings []due
	for rows.Next() {
		var orgID uuid.UUID
		var m StandingMeeting
		if err := rows.Scan(&orgID, &m.ID, &m.Name, &m.TimeOfDay, &m.TimeZone, &m.Weekdays, &m.DurationMinutes,
			&m.CreatedBy, &m.ArchivedAt, &m.CreatedAt, &m.audienceKind, &m.CameraRequired, &m.AttendBeforeMinutes, &m.AttendAfterMinutes, &m.TakeNotes, &m.TakeAttendance, &m.DraftsOn); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan standing meeting: %w", err)
		}
		meetings = append(meetings, due{orgID, &m})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	written := 0
	for _, d := range meetings {
		n, err := s.draftStandup(ctx, d.orgID, d.m, now)
		if err != nil {
			s.logger.Warn().Err(err).Str("meeting", d.m.ID.String()).Msg("could not write a stand-up's drafts")
		}
		written += n
	}
	return written, nil
}

func (s *Service) draftStandup(ctx context.Context, orgID uuid.UUID, m *StandingMeeting, now time.Time) (int, error) {
	day, err := m.standupDate(now)
	if err != nil {
		return 0, err
	}
	if !m.runsOn(day.Weekday()) {
		return 0, nil
	}
	start, _, err := m.slotOn(day)
	if err != nil {
		return 0, err
	}
	if now.Before(start.Add(-standupDraftLead)) || !now.Before(start) || start.Before(m.CreatedAt) {
		return 0, nil
	}
	date := day.Format("2006-01-02")
	people, err := s.standupAudience(ctx, orgID, m)
	if err != nil {
		return 0, err
	}
	ids := make([]uuid.UUID, len(people))
	for i, p := range people {
		ids[i] = p.UserID
	}
	book, err := leave.Load(ctx, s.db, orgID, ids, date, date)
	if err != nil {
		return 0, err
	}
	if _, off := book.Holiday(date); off {
		return 0, nil
	}
	loc, err := time.LoadLocation(m.TimeZone)
	if err != nil {
		return 0, err
	}
	// Whoever already has a row for the day is drafted, posted or skipped, or
	// being drafted by another server: every sweep in the half hour before the
	// call passes over them with one query.
	rows, err := s.db.Query(ctx, `
		SELECT user_id FROM standup_updates
		WHERE standing_meeting_id = $1 AND occurrence_date = $2::date
		  AND NOT (state = 'drafting' AND updated_at < NOW() - interval '10 minutes')
	`, m.ID, date)
	if err != nil {
		return 0, fmt.Errorf("read the day's drafts: %w", err)
	}
	had, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, fmt.Errorf("read the day's drafts: %w", err)
	}
	done := make(map[uuid.UUID]bool, len(had))
	for _, id := range had {
		done[id] = true
	}
	written := 0
	// Once the model fails for somebody, everybody after them in this sweep
	// gets the plain list at once: a model that is down or slow must not hold
	// every other stand-up's drafts back past their calls.
	askModel := true
	for _, p := range people {
		if ctx.Err() != nil {
			return written, ctx.Err()
		}
		if done[p.UserID] {
			continue
		}
		if _, away := book.On(p.UserID, date, start.In(loc)); away {
			continue
		}
		since, err := s.standupSince(ctx, m, p.UserID, day, start)
		if err != nil {
			return written, err
		}
		claimed, err := s.claimStandupDraft(ctx, orgID, m.ID, date, p.UserID, since)
		if err != nil {
			return written, err
		}
		if !claimed {
			continue
		}
		failed, err := s.writeStandupDraft(ctx, orgID, m, p.UserID, date, since, askModel)
		if err != nil {
			return written, err
		}
		if failed {
			askModel = false
		}
		written++
		s.tellDraftReady(ctx, orgID, m, date, p.UserID)
	}
	return written, nil
}

// claimStandupDraft takes the day's draft for one person to write: a new row,
// or one another server claimed and never finished.
func (s *Service) claimStandupDraft(ctx context.Context, orgID, meetingID uuid.UUID, date string, userID uuid.UUID, since time.Time) (bool, error) {
	var id uuid.UUID
	err := s.db.QueryRow(ctx, `
		INSERT INTO standup_updates (org_id, standing_meeting_id, occurrence_date, user_id, state, since)
		VALUES ($1, $2, $3::date, $4, 'drafting', $5)
		ON CONFLICT (standing_meeting_id, occurrence_date, user_id) DO UPDATE SET updated_at = NOW()
		WHERE standup_updates.state = 'drafting' AND standup_updates.updated_at < NOW() - interval '10 minutes'
		RETURNING id
	`, orgID, meetingID, date, userID, since).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim the draft: %w", err)
	}
	return true, nil
}

// tellDraftReady tells somebody their draft is ready, once.
func (s *Service) tellDraftReady(ctx context.Context, orgID uuid.UUID, m *StandingMeeting, date string, userID uuid.UUID) {
	var id uuid.UUID
	err := s.db.QueryRow(ctx, `
		UPDATE standup_updates SET notified_at = NOW()
		WHERE standing_meeting_id = $1 AND occurrence_date = $2::date AND user_id = $3 AND notified_at IS NULL AND state = 'draft'
		RETURNING id
	`, m.ID, date, userID).Scan(&id)
	if err != nil {
		return
	}
	if s.notifier == nil {
		return
	}
	body := fmt.Sprintf("%s starts at %s. Check it, then post it or skip.", m.Name, m.TimeOfDay)
	// url is where a tap on the push opens (web/public/push-sw.js).
	if err := s.notifier.Notify(ctx, orgID, userID, NotifyStandupDraft, "Your stand-up update is ready", body,
		map[string]any{"standingMeetingId": m.ID.String(), "date": date, "url": "/meetings/standups/" + m.ID.String()}); err != nil {
		s.logger.Warn().Err(err).Msg("could not tell somebody their stand-up draft is ready")
	}
}

// RunStandupDrafts sweeps until ctx ends. Every server runs it; the claims
// keep them from writing a draft twice.
func (s *Service) RunStandupDrafts(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.SweepStandupDrafts(ctx, s.clock()); err != nil && ctx.Err() == nil {
				s.logger.Warn().Err(err).Msg("could not write the stand-up drafts")
			}
		}
	}
}

// ── handlers ────────────────────────────────────────────────────────────────

func (h *Handler) StandupDay(c *gin.Context) {
	orgID, a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	day, err := h.service.StandupDayFor(c.Request.Context(), orgID, id, a, c.Query("date"))
	if err != nil {
		httpx.Error(c, err, "failed to read the stand-up's updates")
		return
	}
	c.JSON(http.StatusOK, day)
}

func (h *Handler) WriteMyStandupDraft(c *gin.Context) {
	orgID, a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	var body struct {
		Again bool `json:"again"`
	}
	if c.Request.ContentLength > 0 && !httpx.Bind(c, &body) {
		return
	}
	up, err := h.service.WriteMyStandupDraft(c.Request.Context(), orgID, id, a, body.Again)
	if err != nil {
		httpx.Error(c, err, "failed to write the draft")
		return
	}
	c.JSON(http.StatusOK, gin.H{"update": up})
}

func (h *Handler) saveMyStandup(state string) gin.HandlerFunc {
	return func(c *gin.Context) {
		orgID, a, ok := actor(c)
		if !ok {
			return
		}
		id, ok := pathID(c, "id")
		if !ok {
			return
		}
		var body standupText
		if !httpx.Bind(c, &body) {
			return
		}
		up, err := h.service.SaveMyStandup(c.Request.Context(), orgID, id, a, body, state)
		if err != nil {
			httpx.Error(c, err, "failed to save the update")
			return
		}
		c.JSON(http.StatusOK, gin.H{"update": up})
	}
}

func (h *Handler) PostedStandups(c *gin.Context) {
	orgID, a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	from, to := c.Query("from"), c.Query("to")
	f, errF := time.Parse("2006-01-02", from)
	t, errT := time.Parse("2006-01-02", to)
	if errF != nil || errT != nil || t.Before(f) || t.Sub(f) > maxAttendanceDays*24*time.Hour {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("from and to are dates, YYYY-MM-DD, at most %d days apart", maxAttendanceDays)})
		return
	}
	ups, err := h.service.PostedStandups(c.Request.Context(), orgID, id, a, from, to)
	if err != nil {
		httpx.Error(c, err, "failed to read the posted updates")
		return
	}
	c.JSON(http.StatusOK, gin.H{"updates": ups})
}

func (h *Handler) CallStandups(c *gin.Context) {
	orgID, a, ok := actor(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	ups, err := h.service.CallStandups(c.Request.Context(), orgID, id, a)
	if err != nil {
		httpx.Error(c, err, "failed to read the stand-up's updates")
		return
	}
	c.JSON(http.StatusOK, gin.H{"updates": ups})
}
