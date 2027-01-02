package health

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/health/tally"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Settings is an organization's weekly email.
type Settings struct {
	EmailOn bool `json:"emailOn"`
	// Weekday is 0 for Sunday to 6 for Saturday.
	Weekday int `json:"weekday"`
	// Time is the local time it goes out, as HH:MM.
	Time string `json:"time"`
	// TimeZone is the organization's, which Time is in. Read only.
	TimeZone string `json:"timeZone"`
	// LastSent is when the email last went out, if it has.
	LastSent *time.Time `json:"lastSent"`
	// CanSend is whether TeamUp can send email for the organization; until it
	// can, the weekly email waits.
	CanSend bool `json:"canSend"`
}

// Defaults: on, Monday at 09:00.
const (
	defaultWeekday = 1
	defaultTime    = "09:00"
)

var clock = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Settings is orgID's weekly email, or the defaults when nobody changed it.
func (s *Service) Settings(ctx context.Context, orgID uuid.UUID) (*Settings, error) {
	st := &Settings{EmailOn: true, Weekday: defaultWeekday, Time: defaultTime}
	err := s.d.DB.QueryRow(ctx, `
		SELECT email_on, weekday, to_char(send_at, 'HH24:MI') FROM org_health_settings WHERE org_id = $1`, orgID).
		Scan(&st.EmailOn, &st.Weekday, &st.Time)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("health: settings: %w", err)
	}
	st.TimeZone = s.Zone(ctx, orgID).String()
	st.CanSend = s.d.Mailer != nil && s.d.Mailer.Configured(ctx, orgID)
	var last time.Time
	err = s.d.DB.QueryRow(ctx, `SELECT claimed_at FROM health_report_sends WHERE org_id = $1 AND sent_to > 0
		ORDER BY week_of DESC LIMIT 1`, orgID).Scan(&last)
	switch {
	case err == nil:
		st.LastSent = &last
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, fmt.Errorf("health: last sent: %w", err)
	}
	return st, nil
}

// SettingsInput is what an administrator may change.
type SettingsInput struct {
	EmailOn bool   `json:"emailOn"`
	Weekday int    `json:"weekday"`
	Time    string `json:"time"`
}

// SetSettings saves orgID's weekly email, and records who changed it.
func (s *Service) SetSettings(ctx context.Context, orgID, actorID uuid.UUID, in SettingsInput) (*Settings, error) {
	if in.Weekday < 0 || in.Weekday > 6 {
		return nil, apperrors.New(apperrors.CodeBadRequest, "Choose a day of the week.")
	}
	if !clock.MatchString(in.Time) {
		return nil, apperrors.New(apperrors.CodeBadRequest, "Choose a time as hours and minutes, such as 09:00.")
	}
	before, err := s.Settings(ctx, orgID)
	if err != nil {
		return nil, err
	}
	tx, err := s.d.DB.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("health: save settings: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		INSERT INTO org_health_settings (org_id, email_on, weekday, send_at, updated_by, updated_at)
		VALUES ($1, $2, $3, $4::time, $5, NOW())
		ON CONFLICT (org_id) DO UPDATE SET email_on = EXCLUDED.email_on, weekday = EXCLUDED.weekday,
		    send_at = EXCLUDED.send_at, updated_by = EXCLUDED.updated_by, updated_at = NOW()`,
		orgID, in.EmailOn, in.Weekday, in.Time, actorID); err != nil {
		return nil, fmt.Errorf("health: save settings: %w", err)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		OrgID: orgID, ActorID: actorID, Action: "org.health_email_updated", ResourceType: "organization", ResourceID: &orgID,
		Old: SettingsInput{EmailOn: before.EmailOn, Weekday: before.Weekday, Time: before.Time},
		New: in,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("health: save settings: %w", err)
	}
	return s.Settings(ctx, orgID)
}

// RunWeekly sends the weekly emails until ctx ends. Every server runs it; the
// claim in health_report_sends is what keeps them from sending twice.
func (s *Service) RunWeekly(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.SweepWeekly(ctx); err != nil && ctx.Err() == nil {
				s.d.Logger.Warn().Err(err).Msg("health: could not send the weekly health check")
			}
		}
	}
}

// due is whether, at now in loc, this week's email is due: it is the chosen
// weekday and the chosen time has come. The week's key is its Monday, so an
// administrator who moves the day after this week's email went does not get
// a second one that week.
func due(now time.Time, loc *time.Location, weekday int, at string) (string, bool) {
	local := now.In(loc)
	if int(local.Weekday()) != weekday {
		return "", false
	}
	t, err := time.Parse("15:04", at)
	if err != nil {
		return "", false
	}
	start := time.Date(local.Year(), local.Month(), local.Day(), t.Hour(), t.Minute(), 0, 0, loc)
	if local.Before(start) {
		return "", false
	}
	sinceMonday := (int(local.Weekday()) + 6) % 7
	return local.AddDate(0, 0, -sinceMonday).Format("2006-01-02"), true
}

// SweepWeekly sends every organization's email that is due and not yet sent
// this week, and returns how many organizations it sent for.
func (s *Service) SweepWeekly(ctx context.Context) (int, error) {
	rows, err := s.d.DB.Query(ctx, `
		SELECT o.id, o.name, COALESCE(h.email_on, TRUE), COALESCE(h.weekday, $1), COALESCE(to_char(h.send_at, 'HH24:MI'), $2)
		FROM organizations o LEFT JOIN org_health_settings h ON h.org_id = o.id
		WHERE o.deleted_at IS NULL AND COALESCE(o.is_active, TRUE)`, defaultWeekday, defaultTime)
	if err != nil {
		return 0, fmt.Errorf("health: list organizations: %w", err)
	}
	type org struct {
		id      uuid.UUID
		name    string
		on      bool
		weekday int
		at      string
	}
	var orgs []org
	for rows.Next() {
		var o org
		if err := rows.Scan(&o.id, &o.name, &o.on, &o.weekday, &o.at); err != nil {
			rows.Close()
			return 0, fmt.Errorf("health: list organizations: %w", err)
		}
		orgs = append(orgs, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("health: list organizations: %w", err)
	}

	sent := 0
	for _, o := range orgs {
		if !o.on {
			continue
		}
		week, ok := due(s.d.Now(), s.Zone(ctx, o.id), o.weekday, o.at)
		if !ok {
			continue
		}
		// Nothing can go out: leave the week unclaimed, so it goes once mail works.
		if s.d.Mailer == nil || !s.d.Mailer.Configured(ctx, o.id) {
			continue
		}
		n, err := s.sendWeek(ctx, o.id, o.name, week)
		if err != nil {
			s.d.Logger.Warn().Err(err).Str("org_id", o.id.String()).Msg("health: the weekly email did not go out")
			continue
		}
		if n > 0 {
			sent++
		}
	}
	if err := tally.Prune(ctx, s.d.DB, keepFailures); err != nil {
		s.d.Logger.Warn().Err(err).Msg("health: could not forget old failure counts")
	}
	return sent, nil
}

// admin is somebody the weekly email goes to.
type admin struct {
	id          uuid.UUID
	name, email string
}

// admins is everybody active in orgID who may change its settings.
func (s *Service) admins(ctx context.Context, orgID uuid.UUID) ([]admin, error) {
	rows, err := s.d.DB.Query(ctx, `
		SELECT DISTINCT u.id, u.name, u.email, u.created_at FROM users u
		JOIN user_roles ur ON ur.user_id = u.id
		JOIN roles r ON r.id = ur.role_id
		WHERE u.org_id = $1 AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE) AND u.email <> ''
		  AND (r.permissions ? 'org.settings' OR r.permissions ? '*')
		ORDER BY u.created_at, u.id`, orgID)
	if err != nil {
		return nil, fmt.Errorf("health: administrators: %w", err)
	}
	defer rows.Close()
	var out []admin
	for rows.Next() {
		var a admin
		var created time.Time
		if err := rows.Scan(&a.id, &a.name, &a.email, &created); err != nil {
			return nil, fmt.Errorf("health: administrators: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// sendWeek claims orgID's week and, if this server won the claim, sends the
// email to every administrator. Returns how many it went to.
func (s *Service) sendWeek(ctx context.Context, orgID uuid.UUID, orgName, week string) (int, error) {
	admins, err := s.admins(ctx, orgID)
	if err != nil || len(admins) == 0 {
		return 0, err
	}
	var claimed bool
	err = s.d.DB.QueryRow(ctx, `
		INSERT INTO health_report_sends (org_id, week_of) VALUES ($1, $2::date)
		ON CONFLICT DO NOTHING RETURNING true`, orgID, week).Scan(&claimed)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil // another server has it
	}
	if err != nil {
		return 0, fmt.Errorf("health: claim the week: %w", err)
	}
	// The report is read as the first administrator reads it.
	r, err := s.Build(ctx, orgID, admins[0].id)
	if err != nil {
		// Nothing went: give the week back, so the next sweep tries again.
		if _, derr := s.d.DB.Exec(ctx, `DELETE FROM health_report_sends WHERE org_id = $1 AND week_of = $2::date`, orgID, week); derr != nil {
			s.d.Logger.Warn().Err(derr).Msg("health: could not give back an unsent week")
		}
		return 0, err
	}
	n := 0
	for _, a := range admins {
		if err := s.d.Mailer.Send(ctx, orgID, s.Message(orgName, a.name, a.email, r)); err != nil {
			s.d.Logger.Warn().Err(err).Str("org_id", orgID.String()).Msg("health: the weekly email could not be sent to an administrator")
			continue
		}
		n++
	}
	if n == 0 {
		// Nobody got it (the mail server is down): give the week back, so a
		// later sweep sends it once mail works again.
		if _, err := s.d.DB.Exec(ctx, `DELETE FROM health_report_sends WHERE org_id = $1 AND week_of = $2::date`, orgID, week); err != nil {
			return 0, fmt.Errorf("health: give back an unsent week: %w", err)
		}
		return 0, errors.New("health: no administrator could be sent the weekly email")
	}
	if _, err := s.d.DB.Exec(ctx, `UPDATE health_report_sends SET sent_to = $3 WHERE org_id = $1 AND week_of = $2::date`,
		orgID, week, n); err != nil {
		return n, fmt.Errorf("health: record the send: %w", err)
	}
	return n, nil
}

// SendNow sends the report to one administrator straight away, so they see
// what the weekly email looks like.
func (s *Service) SendNow(ctx context.Context, orgID, userID uuid.UUID) error {
	if s.d.Mailer == nil || !s.d.Mailer.Configured(ctx, orgID) {
		return apperrors.New(apperrors.CodeBadRequest, "TeamUp cannot send email yet. Set up Email first.")
	}
	var orgName, name, email string
	if err := s.d.DB.QueryRow(ctx, `
		SELECT o.name, u.name, u.email FROM users u JOIN organizations o ON o.id = u.org_id
		WHERE u.id = $1 AND u.org_id = $2`, userID, orgID).Scan(&orgName, &name, &email); err != nil {
		return fmt.Errorf("health: who to send to: %w", err)
	}
	r, err := s.Build(ctx, orgID, userID)
	if err != nil {
		return err
	}
	return s.d.Mailer.Send(ctx, orgID, s.Message(orgName, name, email, r))
}

func (s *Service) link(path string) string {
	return strings.TrimSuffix(s.d.BaseURL, "/") + path
}

// Message is the weekly email for one administrator.
func (s *Service) Message(orgName, name, email string, r *Report) mailMessage {
	var text, body strings.Builder
	week := r.From.Format("2 Jan") + " to " + r.To.Format("2 Jan 2006")
	fmt.Fprintf(&text, "Hello %s,\n\nThis is %s's health check for %s.\n\n", name, orgName, week)
	fmt.Fprintf(&body, `<div style="font-family:system-ui,sans-serif;color:#16171d;font-size:14px;line-height:1.5">`+
		`<p>Hello %s,</p><p>This is %s's health check for %s.</p>`,
		html.EscapeString(name), html.EscapeString(orgName), html.EscapeString(week))
	if len(r.Lines) == 0 {
		text.WriteString("Nothing needs attention this week.\n")
		body.WriteString(`<p>Nothing needs attention this week.</p>`)
	} else {
		text.WriteString("Needs attention:\n\n")
		body.WriteString(`<p style="font-weight:600;margin:16px 0 4px">Needs attention</p><ul style="padding-left:18px;margin:0">`)
		for _, l := range r.Lines {
			fmt.Fprintf(&text, "  - %s\n    %s\n", l.Text, s.link(l.Link))
			fmt.Fprintf(&body, `<li style="margin:4px 0">%s - <a href="%s" style="color:#0b7665">Open</a></li>`,
				html.EscapeString(l.Text), html.EscapeString(s.link(l.Link)))
		}
		body.WriteString(`</ul>`)
	}
	fmt.Fprintf(&text, "\nThe whole check: %s\nTo change the day or stop this email, open the same page.\n", s.link(linkHealth))
	fmt.Fprintf(&body, `<p style="margin-top:16px"><a href="%s" style="color:#0b7665">See the whole check</a>. `+
		`To change the day or stop this email, open the same page.</p></div>`, html.EscapeString(s.link(linkHealth)))
	return mailMessage{
		To:      email,
		Subject: fmt.Sprintf("%s health check: %s", orgName, summary(r)),
		Body:    text.String(),
		HTML:    body.String(),
	}
}

// linkHealth is the Health page.
const linkHealth = "/organization?tab=health"

func summary(r *Report) string {
	switch n := len(r.Lines); n {
	case 0:
		return "all clear"
	case 1:
		return "1 thing needs attention"
	default:
		return fmt.Sprintf("%d things need attention", n)
	}
}
