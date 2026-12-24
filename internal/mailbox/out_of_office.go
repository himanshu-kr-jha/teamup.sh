package mailbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// The automatic reply (spec section 6): one a person writes by hand, or one
// approved leave makes. TeamUp keeps the words and the dates and the engine
// does the answering, as the account's vacation response, by its own clock;
// the engine sends at most one reply to a sender in 7 days and none to
// mailing lists or bulk mail.

// jobOutOfOffice brings an account's vacation response to a person's row.
const jobOutOfOffice = "mailbox.out_of_office"

// Where an automatic reply came from.
const (
	SourceManual = "manual"
	SourceLeave  = "leave"
)

const (
	dayLayout   = "2006-01-02"
	maxOOOWords = 5000
	maxSubject  = 200
)

// OutOfOffice is GET and PUT /api/mail/me/out-of-office. Dates are days
// ("2026-12-22") in the person's own time zone, and "" while the person has
// none.
type OutOfOffice struct {
	On       bool   `json:"on"`
	Source   string `json:"source"`
	StartsOn string `json:"startsOn"`
	EndsOn   string `json:"endsOn"`
	Subject  string `json:"subject"`
	Body     string `json:"body"`
}

// MarshalJSON writes a person who never had an automatic reply with source
// null, as the settings screen reads it.
func (o OutOfOffice) MarshalJSON() ([]byte, error) {
	type plain OutOfOffice
	out := struct {
		plain
		Source *string `json:"source"`
	}{plain: plain(o)}
	if o.Source != "" {
		out.Source = &o.Source
	}
	return json.Marshal(out)
}

type oooRow struct {
	OrgID    uuid.UUID
	Source   string
	LeaveID  *uuid.UUID
	StartsOn string
	EndsOn   string
	Subject  string
	Body     string
	Enabled  bool
}

const oooColumns = `org_id, source, leave_id, to_char(starts_on, 'YYYY-MM-DD'), to_char(ends_on, 'YYYY-MM-DD'), subject, body, enabled`

func scanOOO(row pgx.Row) (oooRow, error) {
	var r oooRow
	err := row.Scan(&r.OrgID, &r.Source, &r.LeaveID, &r.StartsOn, &r.EndsOn, &r.Subject, &r.Body, &r.Enabled)
	return r, err
}

func (r oooRow) view() OutOfOffice {
	return OutOfOffice{On: r.Enabled, Source: r.Source, StartsOn: r.StartsOn, EndsOn: r.EndsOn, Subject: r.Subject, Body: r.Body}
}

// hasPersonalMailbox is whether the person has a live mailbox of their own.
func hasPersonalMailbox(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, orgID, userID uuid.UUID) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM mailboxes WHERE org_id = $1 AND user_id = $2 AND kind = 'personal' AND state = 'active')`,
		orgID, userID).Scan(&ok)
	return ok, err
}

// OutOfOffice is the person's automatic reply; all empty and off when they
// have none.
func (s *Service) OutOfOffice(ctx context.Context, orgID, userID uuid.UUID) (OutOfOffice, error) {
	if !s.Installed() {
		return OutOfOffice{}, errNotInstalled
	}
	ok, err := hasPersonalMailbox(ctx, s.db, orgID, userID)
	if err != nil {
		return OutOfOffice{}, err
	}
	if !ok {
		return OutOfOffice{}, apperrors.New(apperrors.CodeNotFound, SentenceNoMailbox)
	}
	r, err := scanOOO(s.db.QueryRow(ctx, `SELECT `+oooColumns+` FROM mail_out_of_office WHERE user_id = $1`, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return OutOfOffice{}, nil
	}
	if err != nil {
		return OutOfOffice{}, err
	}
	return r.view(), nil
}

func parseDay(s, what string) (time.Time, error) {
	d, err := time.Parse(dayLayout, s)
	if err != nil {
		return time.Time{}, refuse("Choose " + what + " as a date.")
	}
	return d, nil
}

// SetOutOfOffice saves the person's automatic reply and has the engine
// follow. A reply made from leave stays the leave's while its dates are
// unchanged, so its words can be edited and cancelling the leave still
// removes it; with other dates it becomes the person's own.
func (s *Service) SetOutOfOffice(ctx context.Context, orgID, userID uuid.UUID, in OutOfOffice) (OutOfOffice, error) {
	if !s.Installed() {
		return OutOfOffice{}, errNotInstalled
	}
	in.Subject = strings.TrimSpace(in.Subject)
	in.Body = strings.TrimSpace(in.Body)
	if len([]rune(in.Subject)) > maxSubject {
		return OutOfOffice{}, refuse("Keep the subject to 200 characters.")
	}
	if utf8.RuneCountInString(in.Body) > maxOOOWords {
		return OutOfOffice{}, refuse("Keep the message to 5000 characters.")
	}
	var saved OutOfOffice
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		ok, err := hasPersonalMailbox(ctx, tx, orgID, userID)
		if err != nil {
			return err
		}
		if !ok {
			return apperrors.New(apperrors.CodeNotFound, SentenceNoMailbox)
		}
		cur, err := scanOOO(tx.QueryRow(ctx, `SELECT `+oooColumns+` FROM mail_out_of_office WHERE user_id = $1 FOR UPDATE`, userID))
		have := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !in.On {
			if !have {
				saved = OutOfOffice{}
				return nil
			}
			// Off keeps what was there, with any new words.
			if in.Subject == "" {
				in.Subject = cur.Subject
			}
			if in.Body == "" {
				in.Body = cur.Body
			}
			in.StartsOn, in.EndsOn = cur.StartsOn, cur.EndsOn
		} else {
			if in.Subject == "" || in.Body == "" {
				return refuse("Write a subject and a message.")
			}
			from, err := parseDay(in.StartsOn, "the first day")
			if err != nil {
				return err
			}
			to, err := parseDay(in.EndsOn, "the last day")
			if err != nil {
				return err
			}
			if to.Before(from) {
				return refuse("The last day cannot be before the first.")
			}
		}
		source, leaveID := SourceManual, (*uuid.UUID)(nil)
		if have && cur.Source == SourceLeave && cur.StartsOn == in.StartsOn && cur.EndsOn == in.EndsOn {
			source, leaveID = SourceLeave, cur.LeaveID
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO mail_out_of_office (user_id, org_id, source, leave_id, starts_on, ends_on, subject, body, enabled, updated_at)
			VALUES ($1, $2, $3, $4, $5::date, $6::date, $7, $8, $9, NOW())
			ON CONFLICT (user_id) DO UPDATE SET source = EXCLUDED.source, leave_id = EXCLUDED.leave_id,
			  starts_on = EXCLUDED.starts_on, ends_on = EXCLUDED.ends_on, subject = EXCLUDED.subject,
			  body = EXCLUDED.body, enabled = EXCLUDED.enabled, updated_at = NOW()`,
			userID, orgID, source, leaveID, in.StartsOn, in.EndsOn, in.Subject, in.Body, in.On); err != nil {
			return err
		}
		saved = OutOfOffice{On: in.On, Source: source, StartsOn: in.StartsOn, EndsOn: in.EndsOn, Subject: in.Subject, Body: in.Body}
		return mailsetup.Enqueue(ctx, tx, orgID, jobOutOfOffice, &userID, map[string]any{"userId": userID})
	})
	if err != nil {
		return OutOfOffice{}, err
	}
	s.runSoon(ctx)
	return saved, nil
}

// dayWords writes a day as the leave-made reply does: "Friday 26 December".
func dayWords(day string) string {
	d, err := time.Parse(dayLayout, day)
	if err != nil {
		return day
	}
	return d.Format("Monday 2 January")
}

// The leave-made reply (coordinator's decision, 24 December 2026, within the
// spec's "one automatic reply at a time per person"):
//   - leave writes only a row it may own: none, or one with source leave; a
//     reply the person wrote, on or off, whatever its days, is never
//     overwritten or removed by leave;
//   - the row follows the current or the next approved leave with a last day
//     (the earliest that has not ended, by the person's own today); leave
//     already over makes none, and leave approved for later days does not
//     displace it;
//   - when that leave is cancelled, changed or ends, the row moves to the
//     next approved leave, or goes when there is none.
// The person may change the words of the row while it follows the same leave
// on the same days; anything else about the leave starts its words afresh.

// LeaveApprovedTx is leave's hook: leave for the person was approved, or
// approved leave changed, inside the transaction that does it. The engine
// follows through the outbox once the change has committed, so an engine
// that is away never holds leave back.
func (s *Service) LeaveApprovedTx(ctx context.Context, tx pgx.Tx, orgID, userID, _ uuid.UUID, _ string, _ *string) (func(context.Context), error) {
	return s.followLeaveTx(ctx, tx, orgID, userID)
}

// LeaveEndedTx is leave's hook: the leave was cancelled or is no longer
// approved. A reply that followed it moves to the person's next approved
// leave, or goes; one the person wrote stays.
func (s *Service) LeaveEndedTx(ctx context.Context, tx pgx.Tx, orgID, leaveID uuid.UUID) (func(context.Context), error) {
	var userID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT user_id FROM leave_periods WHERE id = $1 AND org_id = $2`, leaveID, orgID).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.followLeaveTx(ctx, tx, orgID, userID)
}

// followLeaveTx brings the person's leave-made reply to the leave it should
// follow now, and answers what to run once the change has committed (nil
// when nothing changed).
func (s *Service) followLeaveTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID) (func(context.Context), error) {
	if !s.Installed() {
		return nil, nil
	}
	changed, err := s.syncLeaveReplyTx(ctx, tx, orgID, userID)
	if err != nil || !changed {
		return nil, err
	}
	if err := mailsetup.Enqueue(ctx, tx, orgID, jobOutOfOffice, &userID, map[string]any{"userId": userID}); err != nil {
		return nil, err
	}
	return func(ctx context.Context) { s.runSoon(ctx) }, nil
}

// syncLeaveReplyTx writes, moves or removes the person's leave-made reply
// and says whether it changed anything.
func (s *Service) syncLeaveReplyTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID) (bool, error) {
	ok, err := hasPersonalMailbox(ctx, tx, orgID, userID)
	if err != nil || !ok {
		return false, err
	}
	cur, err := scanOOO(tx.QueryRow(ctx, `SELECT `+oooColumns+` FROM mail_out_of_office WHERE user_id = $1 FOR UPDATE`, userID))
	have := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if have && cur.Source != SourceLeave {
		return false, nil
	}
	// Approved leave cannot overlap other leave of the same person, so the
	// first by its first day is the current one, or else the next.
	var leaveID uuid.UUID
	var startsOn, endsOn string
	err = tx.QueryRow(ctx, `
		SELECT lp.id, to_char(lp.starts_on, 'YYYY-MM-DD'), to_char(lp.ends_on, 'YYYY-MM-DD')
		FROM leave_periods lp JOIN users u ON u.id = lp.user_id
		WHERE lp.org_id = $1 AND lp.user_id = $2 AND lp.status = 'approved' AND lp.removed_at IS NULL
		  AND lp.ends_on IS NOT NULL
		  AND lp.ends_on >= (NOW() AT TIME ZONE COALESCE(NULLIF(u.timezone, ''), 'UTC'))::date
		ORDER BY lp.starts_on, lp.ends_on
		LIMIT 1`, orgID, userID).Scan(&leaveID, &startsOn, &endsOn)
	if errors.Is(err, pgx.ErrNoRows) {
		if !have {
			return false, nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mail_out_of_office WHERE user_id = $1 AND source = 'leave'`, userID); err != nil {
			return false, err
		}
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if have && cur.LeaveID != nil && *cur.LeaveID == leaveID && cur.StartsOn == startsOn && cur.EndsOn == endsOn {
		// Still the same leave on the same days: the person's words, and
		// whether they switched it off, stay.
		return false, nil
	}
	words := dayWords(endsOn)
	if _, err := tx.Exec(ctx, `
		INSERT INTO mail_out_of_office (user_id, org_id, source, leave_id, starts_on, ends_on, subject, body, enabled, updated_at)
		VALUES ($1, $2, 'leave', $3, $4::date, $5::date, $6, $7, TRUE, NOW())
		ON CONFLICT (user_id) DO UPDATE SET source = 'leave', leave_id = EXCLUDED.leave_id,
		  starts_on = EXCLUDED.starts_on, ends_on = EXCLUDED.ends_on, subject = EXCLUDED.subject,
		  body = EXCLUDED.body, enabled = TRUE, updated_at = NOW()
		WHERE mail_out_of_office.source = 'leave'`,
		userID, orgID, leaveID, startsOn, endsOn,
		"Away until "+words, fmt.Sprintf("I am on leave until %s. I will reply when I am back.", words)); err != nil {
		return false, err
	}
	return true, nil
}

// MoveOnLeaveReplies moves every leave-made reply whose leave has ended to
// the person's next approved leave, or removes it; the mailboxes' hourly
// work runs it.
func (s *Service) MoveOnLeaveReplies(ctx context.Context) error {
	if !s.Installed() {
		return nil
	}
	rows, err := s.db.Query(ctx, `
		SELECT o.org_id, o.user_id FROM mail_out_of_office o JOIN users u ON u.id = o.user_id
		WHERE o.source = 'leave'
		  AND o.ends_on < (NOW() AT TIME ZONE COALESCE(NULLIF(u.timezone, ''), 'UTC'))::date`)
	if err != nil {
		return err
	}
	type person struct{ org, user uuid.UUID }
	var due []person
	for rows.Next() {
		var p person
		if err := rows.Scan(&p.org, &p.user); err != nil {
			rows.Close()
			return err
		}
		due = append(due, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	moved := false
	for _, p := range due {
		err := s.inTx(ctx, func(tx pgx.Tx) error {
			changed, err := s.syncLeaveReplyTx(ctx, tx, p.org, p.user)
			if err != nil || !changed {
				return err
			}
			moved = true
			return mailsetup.Enqueue(ctx, tx, p.org, jobOutOfOffice, &p.user, map[string]any{"userId": p.user})
		})
		if err != nil {
			return err
		}
	}
	if moved {
		s.runSoon(ctx)
	}
	return nil
}

// applyOutOfOffice brings the person's vacation response in the engine to
// their row: the words and dates while it is on, off when it is off or gone.
func (s *Service) applyOutOfOffice(ctx context.Context, tx pgx.Tx, engine *mailhost.Client, userID uuid.UUID) error {
	var engineID *string
	err := tx.QueryRow(ctx, `SELECT engine_id FROM mailboxes WHERE user_id = $1 AND kind = 'personal' AND state = 'active'`, userID).Scan(&engineID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && engineID == nil) {
		return nil
	}
	if err != nil {
		return err
	}
	v := mailhost.Vacation{}
	r, err := scanOOO(tx.QueryRow(ctx, `SELECT `+oooColumns+` FROM mail_out_of_office WHERE user_id = $1`, userID))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		var tz *string
		if err := tx.QueryRow(ctx, `SELECT timezone FROM users WHERE id = $1`, userID).Scan(&tz); err != nil {
			return err
		}
		var loc *time.Location
		if tz != nil && *tz != "" {
			loc, _ = time.LoadLocation(*tz)
		}
		from, to := vacationWindow(r.StartsOn, r.EndsOn, loc)
		v = mailhost.Vacation{Enabled: r.Enabled, Subject: r.Subject, Text: r.Body, From: from, To: to}
	}
	if err := engine.SetVacationWindow(ctx, *engineID, v); err != nil && !errors.Is(err, mailhost.ErrNotFound) {
		return err
	}
	return nil
}

// vacationWindow is the automatic reply's days as instants: from midnight at
// the start of the first day to the last second of the last, in the person's
// time zone (UTC when they have none), so an IST company's reply starts at
// its own midnight rather than at 05:30.
func vacationWindow(startsOn, endsOn string, loc *time.Location) (from, to time.Time) {
	if loc == nil {
		loc = time.UTC
	}
	first, _ := time.ParseInLocation(dayLayout, startsOn, loc)
	last, _ := time.ParseInLocation(dayLayout, endsOn, loc)
	// The day after's midnight, less a second: a day the clocks change on
	// is still the whole day.
	return first, last.AddDate(0, 0, 1).Add(-time.Second)
}
