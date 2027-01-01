package calendar

// Recurring meetings (docs/adr/0001-recurring-meetings.md).
//
// A series keeps the rule in meeting_series; every occurrence is an ordinary
// scheduled meeting, a row in calls, made ahead up to SeriesHorizon and kept
// that far ahead by SweepSeries. So an occurrence is reminded, joined, logged
// and synced to Google Calendar exactly like a meeting scheduled once.
//
// Changing one occurrence changes its row alone. Changing all of them changes
// the series and every occurrence still to come; a new time or rule makes the
// occurrences to come again from the new rule, which, as in Google Calendar,
// undoes any one of them moved or cancelled on its own. Changing this and the
// following ends the series the day before and starts a new one from there.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/recurrence"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// SeriesHorizon is how far ahead occurrences are made: as far as anybody
// looks at a calendar, and further than Google Calendar is kept in step.
const SeriesHorizon = 365 * 24 * time.Hour

// Which meetings of a series an edit or a cancellation is for.
const (
	ScopeOne       = "one"
	ScopeFollowing = "following"
	ScopeAll       = "all"
)

func checkScope(scope string) error {
	switch scope {
	case "", ScopeOne, ScopeFollowing, ScopeAll:
		return nil
	}
	return apperrors.New(apperrors.CodeBadRequest, "scope must be one, following or all")
}

// Repeat is how a meeting repeats, as the dialog sends it and reads it back.
type Repeat struct {
	// Freq is daily, weekly or monthly.
	Freq     string `json:"freq"`
	Interval int    `json:"interval,omitempty"`
	// Weekdays are ISO days, Monday 1 to Sunday 7, for weekly.
	Weekdays []int `json:"weekdays,omitempty"`
	// MonthlyBy is day (the 14th), weekday (the second Tuesday) or lastweekday.
	MonthlyBy string `json:"monthlyBy,omitempty"`
	// Until is the last date, "2027-03-31"; Count the number of meetings.
	Until string `json:"until,omitempty"`
	Count int    `json:"count,omitempty"`
}

func badRequest(msg string) error { return apperrors.New(apperrors.CodeBadRequest, msg) }

func (r Repeat) rule() (recurrence.Rule, error) {
	rule := recurrence.Rule{Freq: recurrence.Freq(r.Freq), Interval: r.Interval, MonthlyBy: r.MonthlyBy, Count: r.Count}
	if rule.Interval == 0 {
		rule.Interval = 1
	}
	if rule.Freq == recurrence.Monthly && rule.MonthlyBy == "" {
		rule.MonthlyBy = recurrence.ByDay
	}
	for _, d := range r.Weekdays {
		if d < 1 || d > 7 {
			return rule, badRequest("the days of the week are not right")
		}
		rule.Weekdays = append(rule.Weekdays, time.Weekday(d%7))
	}
	if r.Until != "" {
		until, err := recurrence.ParseDate(r.Until)
		if err != nil {
			return rule, badRequest("until must be a date")
		}
		rule.Until = &until
	}
	if err := rule.Validate(); err != nil {
		return rule, badRequest(err.Error())
	}
	return rule, nil
}

func repeatOf(s recurrence.Series) Repeat {
	r := Repeat{Freq: string(s.Freq), Interval: s.Interval, Count: s.Count}
	if s.Freq == recurrence.Weekly {
		for _, d := range s.ISOWeekdays() {
			r.Weekdays = append(r.Weekdays, int(d))
		}
	}
	if s.Freq == recurrence.Monthly {
		r.MonthlyBy = s.MonthlyBy
	}
	if s.Until != nil {
		r.Until = s.Until.String()
	}
	return r
}

// seriesFrom is the series a meeting at start..end repeating by repeat makes,
// in the zone, moved to the first date the rule really falls on.
func seriesFrom(start, end time.Time, repeat Repeat, zone string) (recurrence.Series, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" || zone == "Local" {
		return recurrence.Series{}, badRequest("timeZone must be a time zone, such as Asia/Kolkata")
	}
	rule, err := repeat.rule()
	if err != nil {
		return recurrence.Series{}, err
	}
	local := start.In(loc)
	ser := recurrence.Series{Rule: rule, Zone: loc, First: recurrence.DateOf(local),
		Hour: local.Hour(), Minute: local.Minute(), Duration: end.Sub(start).Round(time.Minute)}
	if ser.Until != nil && ser.Until.Before(ser.First) {
		return ser, badRequest("the last date is before the first meeting")
	}
	ser, ok := ser.Normalize()
	if !ok {
		return ser, badRequest("that never happens: no date matches how it repeats")
	}
	return ser, nil
}

// lowerFirst is "every Tuesday" from "Every Tuesday".
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// ScheduleSeries puts a recurring meeting on everybody's calendar: the series,
// and its occurrences for the year ahead. Conflicts are those of the first
// occurrence; they warn and never refuse. zone is the organizer's, which the
// series keeps its local time in. notes is the note-taker switch for every
// occurrence, nil for the organization's default.
func (s *Service) ScheduleSeries(ctx context.Context, orgID, organizer uuid.UUID, title string, start, end time.Time,
	inviteeIDs []uuid.UUID, repeat Repeat, zone string, notes *bool) (*Meeting, []Conflict, error) {
	title = strings.TrimSpace(title)
	if err := validateMeeting(title, start, end); err != nil {
		return nil, nil, err
	}
	ser, err := seriesFrom(start, end, repeat, zone)
	if err != nil {
		return nil, nil, err
	}
	invitees, err := s.resolveInvitees(ctx, orgID, organizer, inviteeIDs)
	if err != nil {
		return nil, nil, err
	}
	firstStart := ser.StartOf(ser.First)
	conflicts, err := s.conflicts(ctx, orgID, append([]uuid.UUID{organizer}, invitees...), firstStart, firstStart.Add(ser.Duration), uuid.Nil)
	if err != nil {
		return nil, nil, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	st := &recurrence.Stored{ID: uuid.New(), OrgID: orgID, CreatedBy: organizer, Title: title, NotesOn: notes,
		GeneratedFrom: firstStart, GeneratedUntil: firstStart, Series: ser}
	if err := insertSeries(ctx, tx, st, invitees); err != nil {
		return nil, nil, err
	}
	if _, err := s.generate(ctx, tx, st, s.clock().Add(SeriesHorizon)); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, err
	}

	m, err := s.nextOccurrence(ctx, st.ID, time.Time{})
	if err != nil {
		return nil, nil, err
	}
	m.Repeats = ser.Summary()
	s.notify(ctx, orgID, invitees, organizer, "meeting.invited", "You were invited to "+title+", "+lowerFirst(ser.Pattern()), m)
	s.meetingsChanged([]uuid.UUID{organizer}, invitees)
	return m, conflicts, nil
}

func insertSeries(ctx context.Context, tx pgx.Tx, st *recurrence.Stored, invitees []uuid.UUID) error {
	var until *string
	if st.Until != nil {
		u := st.Until.String()
		until = &u
	}
	var count *int
	if st.Count > 0 {
		count = &st.Count
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO meeting_series (id, org_id, created_by, title, time_zone, first_date, time_of_day, duration_minutes,
		    freq, interval_count, weekdays, monthly_by, until_date, occurrence_count, notes_on, generated_from, generated_until)
		VALUES ($1, $2, $3, $4, $5, $6::date, $7, $8, $9, $10, $11, $12, $13::date, $14, $15, $16, $17)
	`, st.ID, st.OrgID, st.CreatedBy, st.Title, st.Zone.String(), st.First.String(), st.Clock(), int(st.Duration/time.Minute),
		string(st.Freq), st.Interval, st.ISOWeekdays(), monthlyBy(st.Series), until, count, st.NotesOn, st.GeneratedFrom, st.GeneratedUntil); err != nil {
		return fmt.Errorf("create series: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO meeting_series_invitees (series_id, user_id) SELECT $1, i FROM UNNEST($2::uuid[]) AS i ON CONFLICT DO NOTHING
	`, st.ID, invitees); err != nil {
		return fmt.Errorf("add series invitees: %w", err)
	}
	return nil
}

func monthlyBy(s recurrence.Series) string {
	if s.Freq == recurrence.Monthly {
		return s.MonthlyBy
	}
	return recurrence.ByDay
}

// saveRule writes a series' rule, title and times back.
func saveRule(ctx context.Context, tx pgx.Tx, st *recurrence.Stored) error {
	var until *string
	if st.Until != nil {
		u := st.Until.String()
		until = &u
	}
	var count *int
	if st.Count > 0 {
		count = &st.Count
	}
	_, err := tx.Exec(ctx, `
		UPDATE meeting_series SET title = $2, first_date = $3::date, time_of_day = $4, duration_minutes = $5,
		    freq = $6, interval_count = $7, weekdays = $8, monthly_by = $9, until_date = $10::date, occurrence_count = $11,
		    generated_from = $12, updated_at = NOW()
		WHERE id = $1
	`, st.ID, st.Title, st.First.String(), st.Clock(), int(st.Duration/time.Minute), string(st.Freq), st.Interval,
		st.ISOWeekdays(), monthlyBy(st.Series), until, count, st.GeneratedFrom)
	if err != nil {
		return fmt.Errorf("save series: %w", err)
	}
	return nil
}

// generate makes the series' occurrences from its GeneratedFrom up to upTo
// that are not there yet, each with the organizer as host and the series'
// invitees, and returns how many it made. Running it twice makes nothing
// twice: an occurrence is one row per series and rule start.
func (s *Service) generate(ctx context.Context, tx pgx.Tx, st *recurrence.Stored, upTo time.Time) (int, error) {
	var ids []uuid.UUID
	var rooms []string
	var starts, ends []time.Time
	st.Each(upTo, func(o recurrence.Occurrence) bool {
		if o.Start.Before(st.GeneratedFrom) {
			return true
		}
		ids = append(ids, uuid.New())
		rooms = append(rooms, "call-"+uuid.NewString())
		starts, ends = append(starts, o.Start), append(ends, o.End)
		return true
	})
	made := 0
	if len(ids) > 0 {
		rows, err := tx.Query(ctx, `
			INSERT INTO calls (id, org_id, room_name, title, call_type, status, created_by, scheduled_start, scheduled_end, series_id, recurrence_id, notes_on)
			SELECT t.id, $1, t.room, $2, 'video', 'scheduled', $3, t.s, t.e, $4, t.s, $5
			FROM UNNEST($6::uuid[], $7::text[], $8::timestamptz[], $9::timestamptz[]) AS t(id, room, s, e)
			ON CONFLICT (series_id, recurrence_id) WHERE series_id IS NOT NULL DO NOTHING
			RETURNING id
		`, st.OrgID, st.Title, st.CreatedBy, st.ID, st.NotesOn, ids, rooms, starts, ends)
		if err != nil {
			return 0, fmt.Errorf("make occurrences: %w", err)
		}
		fresh, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return 0, fmt.Errorf("make occurrences: %w", err)
		}
		if len(fresh) > 0 {
			if _, err := tx.Exec(ctx, `
				INSERT INTO call_participants (call_id, user_id, role)
				SELECT c, $2, 'host' FROM UNNEST($1::uuid[]) AS c
				UNION ALL
				SELECT c, i.user_id, 'participant' FROM UNNEST($1::uuid[]) AS c
				CROSS JOIN meeting_series_invitees i JOIN users u ON u.id = i.user_id AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
				WHERE i.series_id = $3 AND i.user_id <> $2
				ON CONFLICT (call_id, user_id) DO NOTHING
			`, fresh, st.CreatedBy, st.ID); err != nil {
				return 0, fmt.Errorf("invite to occurrences: %w", err)
			}
		}
		made = len(fresh)
	}
	if _, err := tx.Exec(ctx, `UPDATE meeting_series SET generated_until = GREATEST(generated_until, $2) WHERE id = $1`, st.ID, upTo); err != nil {
		return 0, fmt.Errorf("record occurrences made: %w", err)
	}
	return made, nil
}

// lockSeries reads a series for changing it, holding it until tx ends, so two
// changes, or a change and the sweep, take turns.
func lockSeries(ctx context.Context, tx pgx.Tx, orgID, id uuid.UUID) (*recurrence.Stored, error) {
	st, err := recurrence.Scan(tx.QueryRow(ctx, `SELECT `+recurrence.Columns+` FROM meeting_series WHERE id = $1 AND org_id = $2 FOR UPDATE`, id, orgID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperrors.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load series: %w", err)
	}
	if st.Cancelled {
		return nil, apperrors.New(apperrors.CodeConflict, "this series was cancelled")
	}
	return st, nil
}

// nextOccurrence is the first occurrence still in its time, starting after
// after, of a series; with no such one, the last.
func (s *Service) nextOccurrence(ctx context.Context, seriesID uuid.UUID, after time.Time) (*Meeting, error) {
	m := &Meeting{}
	err := s.db.QueryRow(ctx, `
		SELECT id, COALESCE(title, ''), scheduled_start, scheduled_end, status, created_by, series_id, recurrence_id
		FROM calls WHERE series_id = $1 AND status <> 'cancelled'
		ORDER BY (scheduled_end > $2 AND scheduled_start >= $3) DESC,
		         CASE WHEN scheduled_end > $2 THEN scheduled_start END ASC NULLS LAST, scheduled_start DESC
		LIMIT 1
	`, seriesID, s.clock(), after).Scan(&m.ID, &m.Title, &m.StartsAt, &m.EndsAt, &m.Status, &m.OrganizerID, &m.SeriesID, &m.RecurrenceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperrors.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find occurrence: %w", err)
	}
	rows, err := s.db.Query(ctx, `SELECT user_id FROM call_participants WHERE call_id = $1 AND user_id <> $2 ORDER BY user_id`, m.ID, m.OrganizerID)
	if err != nil {
		return nil, fmt.Errorf("load invitees: %w", err)
	}
	if m.InviteeIDs, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
		return nil, fmt.Errorf("load invitees: %w", err)
	}
	return m, nil
}

// seriesInvitees is who a series invites, active or not.
func seriesInvitees(ctx context.Context, tx pgx.Tx, id uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT user_id FROM meeting_series_invitees WHERE series_id = $1 ORDER BY user_id`, id)
	if err != nil {
		return nil, fmt.Errorf("load series invitees: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// occurrenceName is "Design review" for a meeting scheduled once, and "Design
// review on Tuesday 15 December" for one occurrence of a series, in the
// series' own zone, so a notification says which.
func (s *Service) occurrenceName(ctx context.Context, m *Meeting, title string) string {
	if m.SeriesID == nil {
		return title
	}
	series, err := recurrence.Load(ctx, s.db, []uuid.UUID{*m.SeriesID})
	if err != nil || series[*m.SeriesID] == nil {
		return title
	}
	return title + " on " + m.StartsAt.In(series[*m.SeriesID].Zone).Format("Monday 2 January")
}

// stillToCome is the SQL condition for occurrences that have not happened and
// are not happening: nobody opened them and their time is ahead.
const stillToCome = `started_at IS NULL AND scheduled_start > $2`

// updateSeries changes this and the following meetings of a series, or all of
// them, from the dialog for one occurrence of it, m.
func (s *Service) updateSeries(ctx context.Context, orgID uuid.UUID, m *Meeting, actor uuid.UUID, isOrgAdmin bool, p MeetingPatch) (*Meeting, []Conflict, error) {
	now := s.clock()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	old, err := lockSeries(ctx, tx, orgID, *m.SeriesID)
	if err != nil {
		return nil, nil, err
	}
	// The guest list as the guests will be told of it, before they are; a
	// series that carries this one on copies it. Every edit of a series tells
	// its guests, so hiding it needs no update of its own.
	if _, err := saveGuestListChoice(ctx, tx, m.ID, m.SeriesID, p.HideGuestList); err != nil {
		return nil, nil, err
	}

	start, end := m.StartsAt, m.EndsAt
	if p.StartsAt != nil {
		start = *p.StartsAt
	}
	if p.EndsAt != nil {
		end = *p.EndsAt
	}
	title := old.Title
	if p.Title != nil {
		title = strings.TrimSpace(*p.Title)
	}
	if err := validateMeeting(title, start, end); err != nil {
		return nil, nil, err
	}
	rule := old.Rule
	if p.Repeat != nil {
		if rule, err = p.Repeat.rule(); err != nil {
			return nil, nil, err
		}
	}
	loc := old.Zone
	ruleDate := recurrence.DateOf(m.RecurrenceID.In(loc))
	index := old.IndexOf(ruleDate)
	splitting := p.Scope == ScopeFollowing && index > 0
	oldLocal, local := m.StartsAt.In(loc), start.In(loc)
	var next recurrence.Series
	if splitting {
		// A new series from this meeting as the dialog has it now; a weekly
		// one moved to another day moves its days with it, as Google
		// Calendar's does.
		days := ruleDate.DaysUntil(recurrence.DateOf(local))
		next = recurrence.Series{Rule: shiftDays(rule, days, p.Repeat == nil), Zone: loc, First: recurrence.DateOf(local),
			Hour: local.Hour(), Minute: local.Minute(), Duration: end.Sub(start).Round(time.Minute)}
	} else {
		// All of them, changed as this one was: by as many days and minutes
		// as it moved, as much longer or shorter as it became. So one moved
		// on its own before does not drag the rest to where it is.
		days := recurrence.DateOf(oldLocal).DaysUntil(recurrence.DateOf(local))
		minutes := old.Hour*60 + old.Minute + (local.Hour()*60 + local.Minute()) - (oldLocal.Hour()*60 + oldLocal.Minute())
		for minutes < 0 {
			minutes, days = minutes+24*60, days-1
		}
		for minutes >= 24*60 {
			minutes, days = minutes-24*60, days+1
		}
		duration := old.Duration + end.Sub(start).Round(time.Minute) - m.EndsAt.Sub(m.StartsAt).Round(time.Minute)
		if duration < time.Minute || duration > maxMeeting {
			duration = end.Sub(start).Round(time.Minute)
		}
		next = recurrence.Series{Rule: shiftDays(rule, days, p.Repeat == nil), Zone: loc, First: old.First.AddDays(days),
			Hour: minutes / 60, Minute: minutes % 60, Duration: duration}
	}

	// The people: what the dialog showed was this occurrence's, and what it
	// sent back is applied to the series as a change.
	before, err := seriesInvitees(ctx, tx, old.ID)
	if err != nil {
		return nil, nil, err
	}
	invitees := before
	var added, removed []uuid.UUID
	if p.InviteeIDs != nil {
		edited, err := s.resolveEditedInvitees(ctx, orgID, m, *p.InviteeIDs)
		if err != nil {
			return nil, nil, err
		}
		added, _, removed = diffPeople(m.InviteeIDs, edited)
		invitees = applyDiff(before, added, removed)
	}

	var st *recurrence.Stored
	if splitting {
		// The old series ends the day before; a new one carries on from the
		// edited occurrence, as many times as were left.
		if p.Repeat == nil && old.Count > 0 {
			next.Count = max(old.Count-index, 1)
		}
		if next.Until != nil && next.Until.Before(next.First) {
			return nil, nil, badRequest("the last date is before this meeting")
		}
		var ok bool
		if next, ok = next.Normalize(); !ok {
			return nil, nil, badRequest("that never happens: no date matches how it repeats")
		}
		ended := ruleDate.AddDays(-1)
		old.Until, old.Count = &ended, 0
		if err := saveRule(ctx, tx, old); err != nil {
			return nil, nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM calls WHERE series_id = $1 AND recurrence_id >= $3 AND `+stillToCome,
			old.ID, now, *m.RecurrenceID); err != nil {
			return nil, nil, fmt.Errorf("end series: %w", err)
		}
		st = &recurrence.Stored{ID: uuid.New(), OrgID: orgID, CreatedBy: old.CreatedBy, Title: title, NotesOn: old.NotesOn,
			GeneratedFrom: now, GeneratedUntil: now, Series: next}
		if err := insertSeries(ctx, tx, st, invitees); err != nil {
			return nil, nil, err
		}
		// The guest link carries on with it, so a link a guest has still works.
		if _, err := tx.Exec(ctx, `UPDATE meeting_series SET guest_link_id = (SELECT guest_link_id FROM meeting_series WHERE id = $2) WHERE id = $1`,
			st.ID, old.ID); err != nil {
			return nil, nil, fmt.Errorf("share guest link: %w", err)
		}
		if _, err := s.generate(ctx, tx, st, now.Add(SeriesHorizon)); err != nil {
			return nil, nil, err
		}
	} else {
		if next.Until != nil && next.Until.Before(next.First) {
			return nil, nil, badRequest("the last date is before the first meeting")
		}
		var ok bool
		if next, ok = next.Normalize(); !ok {
			return nil, nil, badRequest("that never happens: no date matches how it repeats")
		}
		replan := next.RRULE() != old.RRULE() || next.First != old.First || next.Clock() != old.Clock() || next.Duration != old.Duration
		st = old
		st.Title, st.Series = title, next
		if replan {
			st.GeneratedFrom = now
		}
		if err := saveRule(ctx, tx, st); err != nil {
			return nil, nil, err
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM meeting_series_invitees WHERE series_id = $1 AND user_id = ANY($2)
		`, st.ID, removed); err != nil {
			return nil, nil, fmt.Errorf("remove series invitees: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO meeting_series_invitees (series_id, user_id) SELECT $1, i FROM UNNEST($2::uuid[]) AS i ON CONFLICT DO NOTHING
		`, st.ID, added); err != nil {
			return nil, nil, fmt.Errorf("add series invitees: %w", err)
		}
		if replan {
			// A new time or rule asks the guests again: their answers were to
			// the old one.
			if _, err := tx.Exec(ctx, `UPDATE meeting_series_guest_invites SET response = NULL, responded_at = NULL WHERE series_id = $1`, st.ID); err != nil {
				return nil, nil, fmt.Errorf("clear the guests' answers: %w", err)
			}
			// The occurrences to come are made again from the new rule.
			if _, err := tx.Exec(ctx, `DELETE FROM calls WHERE series_id = $1 AND recurrence_id > $2 AND `+stillToCome, st.ID, now); err != nil {
				return nil, nil, fmt.Errorf("replan series: %w", err)
			}
			if _, err := s.generate(ctx, tx, st, now.Add(SeriesHorizon)); err != nil {
				return nil, nil, err
			}
		} else {
			if _, err := tx.Exec(ctx, `UPDATE calls SET title = $3, updated_at = NOW() WHERE series_id = $1 AND status = 'scheduled' AND `+stillToCome,
				st.ID, now, title); err != nil {
				return nil, nil, fmt.Errorf("rename occurrences: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				DELETE FROM call_participants p USING calls c
				WHERE p.call_id = c.id AND c.series_id = $1 AND c.status = 'scheduled' AND c.started_at IS NULL AND c.scheduled_start > $2
				  AND p.user_id = ANY($3)
			`, st.ID, now, removed); err != nil {
				return nil, nil, fmt.Errorf("take people off occurrences: %w", err)
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO call_participants (call_id, user_id, role)
				SELECT c.id, i, 'participant' FROM calls c CROSS JOIN UNNEST($3::uuid[]) AS i
				WHERE c.series_id = $1 AND c.status = 'scheduled' AND c.started_at IS NULL AND c.scheduled_start > $2
				ON CONFLICT (call_id, user_id) DO NOTHING
			`, st.ID, now, added); err != nil {
				return nil, nil, fmt.Errorf("add people to occurrences: %w", err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, err
	}

	result, err := s.nextOccurrence(ctx, st.ID, time.Time{})
	if err != nil {
		return nil, nil, err
	}
	result.Repeats = st.Summary()
	everybody := append([]uuid.UUID{st.CreatedBy}, invitees...)
	conflicts, err := s.conflicts(ctx, orgID, everybody, result.StartsAt, result.EndsAt, result.ID)
	if err != nil {
		return nil, nil, err
	}

	stayed := without(invitees, added)
	s.meetingsChanged([]uuid.UUID{st.CreatedBy}, invitees, removed)
	s.notify(ctx, orgID, added, actor, "meeting.invited", "You were invited to "+title+", "+lowerFirst(st.Pattern()), result)
	s.notify(ctx, orgID, removed, actor, "meeting.cancelled", title+" is off your calendar", result)
	what := title + " changed"
	if splitting {
		what = title + " changed from " + result.StartsAt.In(loc).Format("Monday 2 January")
	}
	s.notify(ctx, orgID, append(stayed, st.CreatedBy), actor, "meeting.moved", what, result)
	if s.guests != nil {
		if splitting {
			s.guests.GuestsSeriesSplit(ctx, orgID, old.ID, st.ID)
		} else {
			s.guests.GuestsSeriesChanged(ctx, orgID, st.ID, false)
		}
	}
	return result, conflicts, nil
}

// cancelSeries cancels this and the following meetings of a series, or all of
// them. The occurrences to come stay, cancelled, so a link to one says so.
func (s *Service) cancelSeries(ctx context.Context, orgID uuid.UUID, m *Meeting, actor uuid.UUID, scope string) error {
	now := s.clock()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	st, err := lockSeries(ctx, tx, orgID, *m.SeriesID)
	if err != nil {
		return err
	}
	ruleDate := recurrence.DateOf(m.RecurrenceID.In(st.Zone))
	all := scope == ScopeAll || st.IndexOf(ruleDate) <= 0
	from := *m.RecurrenceID
	if all {
		if _, err := tx.Exec(ctx, `UPDATE meeting_series SET cancelled_at = $2, updated_at = NOW() WHERE id = $1`, st.ID, now); err != nil {
			return fmt.Errorf("cancel series: %w", err)
		}
		from = time.Time{}
	} else {
		ended := ruleDate.AddDays(-1)
		st.Until, st.Count = &ended, 0
		if err := saveRule(ctx, tx, st); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `
		UPDATE calls SET status = 'cancelled', updated_at = NOW()
		WHERE series_id = $1 AND status = 'scheduled' AND recurrence_id >= $3 AND `+stillToCome+`
		RETURNING id`, st.ID, now, from)
	if err != nil {
		return fmt.Errorf("cancel occurrences: %w", err)
	}
	cancelled, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return fmt.Errorf("cancel occurrences: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE call_knock_requests SET status = 'ended', answered_at = $2
		WHERE call_id = ANY($1) AND status = 'pending'
	`, cancelled, now); err != nil {
		return fmt.Errorf("end requests: %w", err)
	}
	invitees, err := seriesInvitees(ctx, tx, st.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}

	what := st.Title + " was cancelled"
	if !all {
		what = st.Title + " was cancelled from " + m.StartsAt.In(st.Zone).Format("Monday 2 January")
	}
	s.notify(ctx, orgID, append(invitees, st.CreatedBy), actor, "meeting.cancelled", what, m)
	s.meetingsChanged(invitees, []uuid.UUID{st.CreatedBy})
	if s.guests != nil {
		s.guests.GuestsSeriesChanged(ctx, orgID, st.ID, all)
	}
	return nil
}

// shiftDays moves a weekly rule's days by as many as its meeting moved, unless
// the rule was given anew.
func shiftDays(rule recurrence.Rule, days int, apply bool) recurrence.Rule {
	if !apply || rule.Freq != recurrence.Weekly || days%7 == 0 {
		return rule
	}
	shifted := make([]time.Weekday, len(rule.Weekdays))
	for i, d := range rule.Weekdays {
		shifted[i] = time.Weekday(((int(d)+days)%7 + 7) % 7)
	}
	rule.Weekdays = shifted
	return rule
}

// applyDiff is a list with some people added and some taken off.
func applyDiff(list, added, removed []uuid.UUID) []uuid.UUID {
	gone := map[uuid.UUID]bool{}
	for _, id := range removed {
		gone[id] = true
	}
	out := []uuid.UUID{}
	seen := map[uuid.UUID]bool{}
	for _, id := range append(append([]uuid.UUID{}, list...), added...) {
		if !gone[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// without is a list less some people.
func without(list, drop []uuid.UUID) []uuid.UUID {
	gone := map[uuid.UUID]bool{}
	for _, id := range drop {
		gone[id] = true
	}
	var out []uuid.UUID
	for _, id := range list {
		if !gone[id] {
			out = append(out, id)
		}
	}
	return out
}

// SweepSeries keeps a year of occurrences ahead of every series still running,
// and returns how many it made. Each series is extended once a day or so, and
// replicas running it at once take turns on the series' row.
func (s *Service) SweepSeries(ctx context.Context, now time.Time) (int, error) {
	horizon := now.Add(SeriesHorizon)
	rows, err := s.db.Query(ctx, `
		SELECT id, org_id FROM meeting_series
		WHERE cancelled_at IS NULL AND generated_until < $1
		  AND (until_date IS NULL OR until_date >= ($2::timestamptz AT TIME ZONE time_zone)::date - 1)
	`, horizon.Add(-24*time.Hour), now)
	if err != nil {
		return 0, fmt.Errorf("list series: %w", err)
	}
	type due struct{ id, org uuid.UUID }
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (due, error) {
		var d due
		return d, r.Scan(&d.id, &d.org)
	})
	if err != nil {
		return 0, fmt.Errorf("list series: %w", err)
	}
	total := 0
	for _, d := range list {
		made, people, err := s.extendSeries(ctx, d.org, d.id, horizon)
		if err != nil {
			if errors.Is(err, apperrors.ErrNotFound) || ctx.Err() != nil {
				continue
			}
			return total, err
		}
		total += made
		if made > 0 {
			s.meetingsChanged(people)
		}
	}
	return total, nil
}

func (s *Service) extendSeries(ctx context.Context, orgID, id uuid.UUID, horizon time.Time) (int, []uuid.UUID, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	st, err := lockSeries(ctx, tx, orgID, id)
	if err != nil {
		return 0, nil, apperrors.ErrNotFound
	}
	made, err := s.generate(ctx, tx, st, horizon)
	if err != nil {
		return 0, nil, err
	}
	people, err := seriesInvitees(ctx, tx, id)
	if err != nil {
		return 0, nil, err
	}
	return made, append(people, st.CreatedBy), tx.Commit(ctx)
}

// RunSeries sweeps until ctx ends.
func (s *Service) RunSeries(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if _, err := s.SweepSeries(ctx, s.clock()); err != nil && ctx.Err() == nil {
			s.logger.Warn().Err(err).Msg("could not make the occurrences of recurring meetings")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
