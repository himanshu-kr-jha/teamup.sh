package recurrence

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Querier is the part of a pool or a transaction this reads with.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Stored is one row of meeting_series, with its rule ready to use.
type Stored struct {
	ID        uuid.UUID
	OrgID     uuid.UUID
	CreatedBy uuid.UUID
	Title     string
	NotesOn   *bool
	// GeneratedFrom and GeneratedUntil bound the occurrences made so far.
	GeneratedFrom, GeneratedUntil time.Time
	Cancelled                     bool
	Series
}

// Columns is what Scan reads, in order, from meeting_series.
const Columns = `id, org_id, created_by, title, notes_on, generated_from, generated_until, cancelled_at IS NOT NULL,
	time_zone, first_date::text, time_of_day, duration_minutes, freq, interval_count, weekdays, monthly_by,
	until_date::text, COALESCE(occurrence_count, 0)`

// Scan reads one row selected with Columns.
func Scan(row pgx.Row) (*Stored, error) {
	var (
		st                 Stored
		zone, first, clock string
		minutes            int
		freq, monthlyBy    string
		weekdays           []int16
		until              *string
	)
	if err := row.Scan(&st.ID, &st.OrgID, &st.CreatedBy, &st.Title, &st.NotesOn, &st.GeneratedFrom, &st.GeneratedUntil, &st.Cancelled,
		&zone, &first, &clock, &minutes, &freq, &st.Interval, &weekdays, &monthlyBy, &until, &st.Count); err != nil {
		return nil, err
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, fmt.Errorf("series zone: %w", err)
	}
	st.Zone = loc
	if st.First, err = ParseDate(first); err != nil {
		return nil, err
	}
	at, err := time.Parse("15:04", clock)
	if err != nil {
		return nil, fmt.Errorf("series time: %w", err)
	}
	st.Hour, st.Minute = at.Hour(), at.Minute()
	st.Duration = time.Duration(minutes) * time.Minute
	st.Freq, st.MonthlyBy = Freq(freq), monthlyBy
	for _, d := range weekdays {
		st.Weekdays = append(st.Weekdays, time.Weekday(d%7))
	}
	if until != nil {
		u, err := ParseDate(*until)
		if err != nil {
			return nil, err
		}
		st.Until = &u
	}
	return &st, nil
}

// Load reads these series, by id.
func Load(ctx context.Context, q Querier, ids []uuid.UUID) (map[uuid.UUID]*Stored, error) {
	out := map[uuid.UUID]*Stored{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT `+Columns+` FROM meeting_series WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("load series: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		st, err := Scan(rows)
		if err != nil {
			return nil, fmt.Errorf("scan series: %w", err)
		}
		out[st.ID] = st
	}
	return out, rows.Err()
}

// ISOWeekdays is a weekly rule's days as stored: Monday 1 to Sunday 7.
func (r Rule) ISOWeekdays() []int16 {
	out := make([]int16, 0, len(r.Weekdays))
	for _, d := range r.weekdaysSorted() {
		out = append(out, int16(isoDay(d)))
	}
	return out
}

// Clock is the series' time of day as stored, "16:00".
func (s Series) Clock() string { return fmt.Sprintf("%02d:%02d", s.Hour, s.Minute) }
