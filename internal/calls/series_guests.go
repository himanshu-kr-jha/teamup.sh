package calls

// Guests of a recurring meeting (docs/adr/0001-recurring-meetings.md). Its
// guest link and its email invitations belong to the series, not to any one
// occurrence: a guest is sent one invitation, with the rule in it, and one
// link, which opens whichever occurrence is on or next. The link is shared by
// the series that carry it on when "this and the following" meetings change.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/recurrence"
)

// guestHome is where a meeting's guest link and email invitations are kept:
// with the meeting, or, for an occurrence of a recurring meeting, with its
// series.
type guestHome struct {
	callID   uuid.UUID
	seriesID *uuid.UUID
	// linkID is the series' guest link, once one is made.
	linkID *uuid.UUID
}

func (s *Service) guestHomeOf(ctx context.Context, call *CallModel) (guestHome, error) {
	h := guestHome{callID: call.ID}
	if call.SeriesID == nil {
		return h, nil
	}
	h.seriesID = call.SeriesID
	if err := s.db.QueryRow(ctx, `SELECT guest_link_id FROM meeting_series WHERE id = $1`, *call.SeriesID).Scan(&h.linkID); err != nil {
		return h, fmt.Errorf("read series: %w", err)
	}
	return h, nil
}

// invites is the table the home's email invitations are in, its key column,
// and the key. Both are names written here, never taken from a request.
func (h guestHome) invites() (table, column string, key uuid.UUID) {
	if h.seriesID != nil {
		return "meeting_series_guest_invites", "series_id", *h.seriesID
	}
	return "call_guest_invites", "call_id", h.callID
}

// linkRow is a guest link as stored.
type linkRow struct {
	token            string
	direct, passcode *string
	enabled          bool
}

// readLink is the home's guest link; found is false when none was ever made.
func (s *Service) readLink(ctx context.Context, h guestHome) (l linkRow, found bool, err error) {
	if h.seriesID != nil && h.linkID == nil {
		return l, false, nil
	}
	q, key := `SELECT token, direct_token, passcode, enabled FROM call_guest_links WHERE call_id = $1`, h.callID
	if h.linkID != nil {
		q, key = `SELECT token, direct_token, passcode, enabled FROM meeting_series_guest_links WHERE id = $1`, *h.linkID
	}
	err = s.db.QueryRow(ctx, q, key).Scan(&l.token, &l.direct, &l.passcode, &l.enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, false, nil
	}
	if err != nil {
		return l, false, fmt.Errorf("read guest link: %w", err)
	}
	return l, true, nil
}

// giveDirect gives a link made before direct links existed one now.
func (s *Service) giveDirect(ctx context.Context, h guestHome, fresh string) (string, error) {
	q, key := `UPDATE call_guest_links SET direct_token = COALESCE(direct_token, $2) WHERE call_id = $1 RETURNING direct_token`, h.callID
	if h.linkID != nil {
		q, key = `UPDATE meeting_series_guest_links SET direct_token = COALESCE(direct_token, $2) WHERE id = $1 RETURNING direct_token`, *h.linkID
	}
	var direct string
	if err := s.db.QueryRow(ctx, q, key, fresh).Scan(&direct); err != nil {
		return "", fmt.Errorf("make direct link: %w", err)
	}
	return direct, nil
}

// saveSeriesLink makes or changes a series' guest link, as SetGuestLink does a
// meeting's.
func (s *Service) saveSeriesLink(ctx context.Context, orgID, userID uuid.UUID, h guestHome, token, direct string, passcode *string, change GuestLinkChange) error {
	if h.linkID == nil {
		tx, err := s.db.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		// Two people turning it on at once make one link.
		var existing *uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT guest_link_id FROM meeting_series WHERE id = $1 FOR UPDATE`, *h.seriesID).Scan(&existing); err != nil {
			return fmt.Errorf("read series: %w", err)
		}
		if existing == nil {
			id := uuid.New()
			if _, err := tx.Exec(ctx, `
				INSERT INTO meeting_series_guest_links (id, org_id, token, direct_token, passcode, enabled, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, orgID, token, direct, passcode, change.Enabled, userID); err != nil {
				return fmt.Errorf("save guest link: %w", err)
			}
			if _, err := tx.Exec(ctx, `UPDATE meeting_series SET guest_link_id = $2 WHERE id = $1`, *h.seriesID, id); err != nil {
				return fmt.Errorf("save guest link: %w", err)
			}
			return tx.Commit(ctx)
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		h.linkID = existing
	}
	_, err := s.db.Exec(ctx, `
		UPDATE meeting_series_guest_links SET
		    enabled = $2,
		    token = CASE WHEN $5 THEN $3 ELSE token END,
		    direct_token = CASE WHEN $5 OR direct_token IS NULL THEN $4 ELSE direct_token END,
		    passcode = CASE WHEN $7 THEN $6 ELSE passcode END,
		    updated_at = NOW()
		WHERE id = $1`, *h.linkID, change.Enabled, token, direct, change.NewLink, passcode, change.Passcode != nil)
	if err != nil {
		return fmt.Errorf("save guest link: %w", err)
	}
	return nil
}

// putOutSeriesGuests takes every guest out of every occurrence on now of the
// series sharing this link.
func (s *Service) putOutSeriesGuests(ctx context.Context, linkID uuid.UUID) {
	rows, err := s.db.Query(ctx, `
		SELECT c.id, c.room_name FROM calls c JOIN meeting_series ms ON ms.id = c.series_id
		WHERE ms.guest_link_id = $1 AND c.status = 'active'`, linkID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not find the occurrences on now")
		return
	}
	on, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (CallModel, error) {
		var c CallModel
		return c, r.Scan(&c.ID, &c.RoomName)
	})
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not find the occurrences on now")
		return
	}
	for i := range on {
		s.putOutGuests(ctx, &on[i])
	}
}

// seriesLink finds the series guest link a token belongs to, and the
// occurrence it opens: the one on now, or else the next one still in its time,
// or else the last one, so the page can say it is over.
func (s *Service) seriesLink(ctx context.Context, token string) (*guestLinkRow, error) {
	var r guestLinkRow
	var linkID uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT id, org_id, passcode, direct_token IS NOT DISTINCT FROM $1
		FROM meeting_series_guest_links WHERE (token = $1 OR direct_token = $1) AND enabled`, token).
		Scan(&linkID, &r.orgID, &r.passcode, &r.direct)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoGuestLink
	}
	if err != nil {
		return nil, fmt.Errorf("read guest link: %w", err)
	}
	err = s.db.QueryRow(ctx, `
		SELECT c.id FROM calls c JOIN meeting_series ms ON ms.id = c.series_id
		WHERE ms.guest_link_id = $1 AND c.org_id = $2
		ORDER BY c.status = 'active' DESC,
		         (c.status <> 'cancelled' AND c.scheduled_end > $3) DESC,
		         CASE WHEN c.status <> 'cancelled' AND c.scheduled_end > $3 THEN c.scheduled_start END ASC NULLS LAST,
		         c.status <> 'cancelled' DESC,
		         c.scheduled_start DESC
		LIMIT 1`, linkID, r.orgID, s.clock()).Scan(&r.callID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoGuestLink
	}
	if err != nil {
		return nil, fmt.Errorf("find occurrence: %w", err)
	}
	return &r, nil
}

// seriesOccurrenceFor is the occurrence a series-wide email is about: the next
// one still in its time; else, for a series cancelled from now on, the first
// one that was to come; else the last.
func (s *Service) seriesOccurrenceFor(ctx context.Context, seriesID uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT id FROM calls WHERE series_id = $1
		ORDER BY (status <> 'cancelled' AND scheduled_end > $2) DESC,
		         CASE WHEN status <> 'cancelled' AND scheduled_end > $2 THEN scheduled_start END ASC NULLS LAST,
		         (scheduled_end > $2) DESC,
		         CASE WHEN scheduled_end > $2 THEN scheduled_start END ASC NULLS LAST,
		         scheduled_start DESC
		LIMIT 1`, seriesID, s.clock()).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("find occurrence: %w", err)
	}
	return id, nil
}

// GuestsSeriesChanged emails everybody invited to a series from outside its
// new version: the rule, the occurrences cancelled, the ones moved. Cancelled,
// it is taken off their calendars altogether.
func (s *Service) GuestsSeriesChanged(ctx context.Context, orgID, seriesID uuid.UUID, cancelled bool) {
	callID, err := s.seriesOccurrenceFor(ctx, seriesID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not read a series to tell its guests")
		return
	}
	kind := mailUpdated
	if cancelled {
		kind = mailCancelled
	}
	s.tellGuests(ctx, orgID, guestHome{callID: callID, seriesID: &seriesID}, kind, nil)
}

// GuestsSeriesSplit invites a series' guests to the series that carries it on,
// with its guest list hidden or shown as it was, and sends them the old one
// ending.
func (s *Service) GuestsSeriesSplit(ctx context.Context, orgID, from, to uuid.UUID) {
	if _, err := s.db.Exec(ctx, `
		UPDATE meeting_series SET hide_guest_list = (SELECT hide_guest_list FROM meeting_series WHERE id = $1)
		WHERE id = $2`, from, to); err != nil {
		s.logger.Warn().Err(err).Msg("could not carry a series' guest list choice on")
		return
	}
	if _, err := s.db.Exec(ctx, `
		INSERT INTO meeting_series_guest_invites (series_id, email, time_zone, invited_by, created_at)
		SELECT $2, email, time_zone, invited_by, created_at FROM meeting_series_guest_invites WHERE series_id = $1
		ON CONFLICT DO NOTHING`, from, to); err != nil {
		s.logger.Warn().Err(err).Msg("could not carry a series' guests on")
		return
	}
	s.GuestsSeriesChanged(ctx, orgID, from, false)
	callID, err := s.seriesOccurrenceFor(ctx, to)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not read a series to invite its guests")
		return
	}
	rows, err := s.db.Query(ctx, `
		UPDATE meeting_series_guest_invites SET last_emailed_at = NOW() WHERE series_id = $1
		RETURNING email, created_at`, to)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not read a series' guests")
		return
	}
	emails := inOrder(rows)
	s.emailGuests(ctx, orgID, guestHome{callID: callID, seriesID: &to}, emails, mailInvited, nil)
}

// tellGuests bumps every invitation's version and emails each guest this kind
// of email.
func (s *Service) tellGuests(ctx context.Context, orgID uuid.UUID, h guestHome, kind guestMailKind, occ *occurrenceNews) {
	table, column, key := h.invites()
	rows, err := s.db.Query(ctx, fmt.Sprintf(`
		UPDATE %s SET ics_sequence = ics_sequence + 1
		WHERE %s = $1 RETURNING email, created_at`, table, column), key)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not read a meeting's guests to tell them")
		return
	}
	s.emailGuests(ctx, orgID, h, inOrder(rows), kind, occ)
}

// inOrder is the addresses of invitations read with their created_at, in the
// order they were invited.
func inOrder(rows pgx.Rows) []string {
	type invite struct {
		email string
		at    time.Time
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (invite, error) {
		var i invite
		return i, r.Scan(&i.email, &i.at)
	})
	if err != nil {
		return nil
	}
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].at.Before(list[j-1].at); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
	emails := make([]string, len(list))
	for i, l := range list {
		emails[i] = l.email
	}
	return emails
}

// occurrenceNews is one occurrence of a series changed on its own: the guest
// is sent that occurrence alone, by its RECURRENCE-ID.
type occurrenceNews struct {
	recurrenceID time.Time
}

// seriesFacts is what a series' emails say beyond one meeting's.
type seriesFacts struct {
	stored *recurrence.Stored
	// start and end are the first occurrence by the rule, the event's DTSTART.
	start, end time.Time
	// cancelled are the rule's occurrences called off on their own; moved, the
	// ones changed on their own.
	cancelled []time.Time
	moved     []movedOccurrence
}

type movedOccurrence struct {
	recurrenceID, start, end time.Time
	title                    string
}

// seriesFactsFor reads a series for its guests' emails. Only occurrences from
// a day ago on are listed as exceptions: the past is not news.
func (s *Service) seriesFactsFor(ctx context.Context, seriesID uuid.UUID) (*seriesFacts, error) {
	all, err := recurrence.Load(ctx, s.db, []uuid.UUID{seriesID})
	if err != nil {
		return nil, err
	}
	st := all[seriesID]
	if st == nil {
		return nil, fmt.Errorf("series %s not found", seriesID)
	}
	f := &seriesFacts{stored: st, start: st.StartOf(st.First)}
	f.end = f.start.Add(st.Duration)
	var lastStart *time.Time
	if st.Until != nil {
		l := st.StartOf(*st.Until).Add(time.Minute)
		lastStart = &l
	}
	rows, err := s.db.Query(ctx, `
		SELECT recurrence_id, scheduled_start, scheduled_end, COALESCE(title, ''), status = 'cancelled'
		FROM calls WHERE series_id = $1 AND recurrence_id > $2
		  AND ($3::timestamptz IS NULL OR recurrence_id < $3)
		ORDER BY recurrence_id`, seriesID, s.clock().Add(-24*time.Hour), lastStart)
	if err != nil {
		return nil, fmt.Errorf("read occurrences: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var m movedOccurrence
		var off bool
		if err := rows.Scan(&m.recurrenceID, &m.start, &m.end, &m.title, &off); err != nil {
			return nil, err
		}
		switch {
		case off:
			f.cancelled = append(f.cancelled, m.recurrenceID)
		case !m.start.Equal(m.recurrenceID) || m.end.Sub(m.start) != st.Duration || (m.title != "" && m.title != st.Title):
			f.moved = append(f.moved, m)
		}
	}
	return f, rows.Err()
}
