// Package health is the weekly health check for an organization's
// administrators (Idea 16): one page in Organization settings, and an email
// to every administrator once a week, saying what in the last 7 days needs
// somebody to act. Every line links to where it is put right.
//
// It only reads what the rest of TeamUp already keeps. The two things that
// were kept nowhere, failed web pushes and emails TeamUp could not send, are
// counted by the tally package where they fail.
package health

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/calls"
	"github.com/teamup/teamup/internal/health/tally"
	"github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/quota"
)

const (
	// Window is how far back the check looks.
	Window = 7 * 24 * time.Hour
	// StaleAfter is how long an open task goes without a change before it is stale.
	StaleAfter = 14 * 24 * time.Hour
	// LeaveWaiting is how long a leave request waits before it is late.
	LeaveWaiting = 2 * 24 * time.Hour
	// listLimit is how many people, projects or requests a list names.
	listLimit = 20
	// lowAttendance is the rate under which a stand-up needs attention.
	lowAttendance = 80
	// diskWarn is how full the server's disk is before it needs attention.
	diskWarn = 80.0
	// keepFailures is how long failure counts are kept.
	keepFailures = 90 * 24 * time.Hour
)

// Mailer is how the weekly email is sent: the app's own mail service.
type Mailer interface {
	Send(ctx context.Context, orgID uuid.UUID, msg mail.Message) error
	Configured(ctx context.Context, orgID uuid.UUID) bool
}

// Deps are where the numbers come from, so tests can supply their own.
type Deps struct {
	DB    *pgxpool.Pool
	Quota *quota.Service
	// Standups is every stand-up that takes attendance, with how it was attended.
	Standups func(ctx context.Context, orgID, callerID uuid.UUID, from, to time.Time) ([]calls.StandupRate, error)
	// MailOn is whether this server runs TeamUp Mail.
	MailOn func() bool
	// Disk measures the server's disk; nil when it cannot be read.
	Disk   func() (total, free uint64, err error)
	Mailer Mailer
	// BaseURL is where TeamUp is, for the links in the email.
	BaseURL string
	Logger  zerolog.Logger
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// Service builds the report and sends the weekly email.
type Service struct {
	d Deps
}

// New builds a Service.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.MailOn == nil {
		d.MailOn = func() bool { return false }
	}
	return &Service{d: d}
}

// Person is somebody the report names.
type Person struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
	// LastSignIn is when they last used TeamUp; InvitedAt when they were added.
	LastSignIn *time.Time `json:"lastSignIn,omitempty"`
	InvitedAt  *time.Time `json:"invitedAt,omitempty"`
}

// People is who is not using TeamUp.
type People struct {
	NotSignedIn      []Person `json:"notSignedIn"`
	NotSignedInCount int      `json:"notSignedInCount"`
	NeverJoined      []Person `json:"neverJoined"`
	NeverJoinedCount int      `json:"neverJoinedCount"`
}

// ProjectTasks is one project's late work. A nil ID is tasks in no project.
type ProjectTasks struct {
	ID      *uuid.UUID `json:"id"`
	Key     string     `json:"key"`
	Name    string     `json:"name"`
	Overdue int        `json:"overdue"`
	Stale   int        `json:"stale"`
	Link    string     `json:"link"`
}

// Tasks is open work that is late or forgotten.
type Tasks struct {
	Overdue  int            `json:"overdue"`
	Stale    int            `json:"stale"`
	Projects []ProjectTasks `json:"projects"`
}

// Standup is one stand-up's attendance; Rate is nil when nobody was expected.
type Standup struct {
	calls.StandupRate
	Rate *int   `json:"rate"`
	Link string `json:"link"`
}

// Storage is what the organization stores against its quota.
type Storage struct {
	UsedBytes int64 `json:"usedBytes"`
	// QuotaBytes is nil when the organization has no limit.
	QuotaBytes *int64 `json:"quotaBytes"`
	// GrowthBytes is what was stored in the last 7 days.
	GrowthBytes int64 `json:"growthBytes"`
}

// Server is the machine, where TeamUp can read it.
type Server struct {
	DiskTotalBytes *uint64 `json:"diskTotalBytes"`
	DiskFreeBytes  *uint64 `json:"diskFreeBytes"`
	DatabaseBytes  *int64  `json:"databaseBytes"`
}

// JobFailure is background work of one kind that gave up.
type JobFailure struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Count int    `json:"count"`
	Link  string `json:"link"`
}

// PendingLeave is a leave request waiting for an answer for over 2 days.
type PendingLeave struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	StartsOn string    `json:"startsOn"`
	AskedAt  time.Time `json:"askedAt"`
}

// MailHealth is TeamUp Mail's week; only there when Mail is on.
type MailHealth struct {
	Failed int `json:"failed"`
}

// Line is one thing that needs attention, in words, with where it is put right.
type Line struct {
	Key   string `json:"key"`
	Tone  string `json:"tone"` // warn or alarm
	Text  string `json:"text"`
	Link  string `json:"link"`
	Count int    `json:"count"`
}

// Report is the health check for one organization.
type Report struct {
	From        time.Time      `json:"from"`
	To          time.Time      `json:"to"`
	People      People         `json:"people"`
	Tasks       Tasks          `json:"tasks"`
	Standups    []Standup      `json:"standups"`
	Storage     Storage        `json:"storage"`
	Unscanned   int            `json:"unscanned"`
	Mail        *MailHealth    `json:"mail"`
	EmailFailed int            `json:"emailFailed"`
	PushFailed  int            `json:"pushFailed"`
	Server      Server         `json:"server"`
	Jobs        []JobFailure   `json:"jobs"`
	Leave       []PendingLeave `json:"leave"`
	LeaveCount  int            `json:"leaveCount"`
	Lines       []Line         `json:"lines"`
}

// Links to where each line is put right.
const (
	linkMembers  = "/organization?tab=members"
	linkStorage  = "/organization?tab=storage"
	linkSystem   = "/organization?tab=system"
	linkEmail    = "/organization?tab=email"
	linkMail     = "/organization?tab=mail"
	linkFeeds    = "/organization?tab=feeds"
	linkCalls    = "/organization?tab=calls"
	linkLeave    = "/leave/requests"
	linkOverdue  = "/tasks?view=overdue"
	linkAllTasks = "/tasks?view=all"
	linkStandups = "/calls/standing/%s/attendance"
)

func projectLink(key string) string { return projectView("all", key) }

// projectView is one of the task board's views, showing only one project's
// tasks; an empty key is the tasks in no project.
func projectView(view, key string) string {
	if key == "" {
		key = "none"
	}
	return "/tasks?view=" + view + "&projects=" + url.QueryEscape(key)
}

// Build is the report for orgID as callerID, an administrator, reads it.
func (s *Service) Build(ctx context.Context, orgID, callerID uuid.UUID) (*Report, error) {
	to := s.d.Now()
	from := to.Add(-Window)
	r := &Report{From: from, To: to, Standups: []Standup{}, Jobs: []JobFailure{}, Leave: []PendingLeave{}}
	steps := []func(context.Context, uuid.UUID, *Report) error{
		s.people, s.tasks, s.storage, s.unscanned, s.failures, s.jobs, s.leave,
	}
	for _, step := range steps {
		if err := step(ctx, orgID, r); err != nil {
			return nil, err
		}
	}
	if s.d.Standups != nil {
		rates, err := s.d.Standups(ctx, orgID, callerID, from, to)
		if err != nil {
			return nil, fmt.Errorf("health: stand-ups: %w", err)
		}
		for _, rate := range rates {
			st := Standup{StandupRate: rate, Link: fmt.Sprintf(linkStandups, rate.ID)}
			if rate.Expected > 0 {
				pct := rate.Present * 100 / rate.Expected
				st.Rate = &pct
			}
			r.Standups = append(r.Standups, st)
		}
	}
	s.server(ctx, r)
	r.Lines = linesOf(r)
	return r, nil
}

func (s *Service) people(ctx context.Context, orgID uuid.UUID, r *Report) error {
	// Every rotation of a session writes a refresh token, so the newest one is
	// when somebody last used TeamUp. Somebody with none has never signed in.
	rows, err := s.d.DB.Query(ctx, `
		SELECT u.id, u.name, u.email, u.created_at, t.last
		FROM users u
		LEFT JOIN LATERAL (SELECT max(created_at) AS last FROM refresh_tokens WHERE user_id = u.id) t ON TRUE
		WHERE u.org_id = $1 AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE)
		  AND (t.last IS NULL OR t.last < $2)
		ORDER BY t.last NULLS FIRST, lower(u.name), u.id`, orgID, r.From)
	if err != nil {
		return fmt.Errorf("health: people: %w", err)
	}
	defer rows.Close()
	r.People.NotSignedIn, r.People.NeverJoined = []Person{}, []Person{}
	for rows.Next() {
		var p Person
		var created time.Time
		if err := rows.Scan(&p.ID, &p.Name, &p.Email, &created, &p.LastSignIn); err != nil {
			return fmt.Errorf("health: people: %w", err)
		}
		if p.LastSignIn == nil {
			p.InvitedAt = &created
			r.People.NeverJoinedCount++
			if len(r.People.NeverJoined) < listLimit {
				r.People.NeverJoined = append(r.People.NeverJoined, p)
			}
			continue
		}
		r.People.NotSignedInCount++
		if len(r.People.NotSignedIn) < listLimit {
			r.People.NotSignedIn = append(r.People.NotSignedIn, p)
		}
	}
	return rows.Err()
}

func (s *Service) tasks(ctx context.Context, orgID uuid.UUID, r *Report) error {
	rows, err := s.d.DB.Query(ctx, `
		SELECT p.id, COALESCE(p.key, ''), COALESCE(p.name, ''),
		       COUNT(*) FILTER (WHERE t.due_date < $2)::int,
		       COUNT(*) FILTER (WHERE t.updated_at < $3)::int
		FROM tasks t
		LEFT JOIN projects p ON p.id = t.project_id AND p.deleted_at IS NULL
		WHERE t.org_id = $1 AND t.deleted_at IS NULL AND t.status <> 'done'
		  AND (t.due_date < $2 OR t.updated_at < $3)
		GROUP BY p.id, p.key, p.name
		ORDER BY 4 DESC, 5 DESC, lower(COALESCE(p.name, '')), p.id`, orgID, r.To, r.To.Add(-StaleAfter))
	if err != nil {
		return fmt.Errorf("health: tasks: %w", err)
	}
	defer rows.Close()
	r.Tasks.Projects = []ProjectTasks{}
	for rows.Next() {
		var p ProjectTasks
		if err := rows.Scan(&p.ID, &p.Key, &p.Name, &p.Overdue, &p.Stale); err != nil {
			return fmt.Errorf("health: tasks: %w", err)
		}
		if p.ID == nil {
			p.Name = "No project"
		}
		p.Link = projectLink(p.Key)
		r.Tasks.Overdue += p.Overdue
		r.Tasks.Stale += p.Stale
		if len(r.Tasks.Projects) < listLimit {
			r.Tasks.Projects = append(r.Tasks.Projects, p)
		}
	}
	return rows.Err()
}

func (s *Service) storage(ctx context.Context, orgID uuid.UUID, r *Report) error {
	if s.d.Quota != nil {
		st, err := s.d.Quota.Settings(ctx, orgID)
		if err != nil {
			return fmt.Errorf("health: storage: %w", err)
		}
		r.Storage.UsedBytes, r.Storage.QuotaBytes = st.OrgUsedBytes, st.OrgQuotaBytes
	}
	err := s.d.DB.QueryRow(ctx, `
		SELECT COALESCE(SUM(bytes), 0)::bigint FROM (
			SELECT size_bytes AS bytes FROM drive_items
			WHERE org_id = $1 AND kind = 'file' AND created_at >= $2
			UNION ALL
			SELECT size_bytes FROM attachments
			WHERE org_id = $1 AND drive_item_id IS NULL AND deleted_at IS NULL AND removed_at IS NULL AND created_at >= $2
			UNION ALL
			SELECT size_bytes FROM call_message_files
			WHERE org_id = $1 AND removed_at IS NULL AND created_at >= $2
		) s`, orgID, r.From).Scan(&r.Storage.GrowthBytes)
	if err != nil {
		return fmt.Errorf("health: storage growth: %w", err)
	}
	return nil
}

// unscanned counts stored files the virus scanner has not passed: ones from
// before scanning, and ones stored while it was switched off.
func (s *Service) unscanned(ctx context.Context, orgID uuid.UUID, r *Report) error {
	err := s.d.DB.QueryRow(ctx, `
		SELECT
		  (SELECT COUNT(*) FROM drive_items WHERE org_id = $1 AND kind = 'file' AND trashed_at IS NULL
		     AND (scan IS NULL OR scan = 'off')) +
		  (SELECT COUNT(*) FROM attachments WHERE org_id = $1 AND deleted_at IS NULL AND removed_at IS NULL
		     AND drive_item_id IS NULL AND (scan IS NULL OR scan = 'off')) +
		  (SELECT COUNT(*) FROM call_message_files WHERE org_id = $1 AND removed_at IS NULL
		     AND (scan IS NULL OR scan = 'off'))`, orgID).Scan(&r.Unscanned)
	if err != nil {
		return fmt.Errorf("health: unscanned files: %w", err)
	}
	return nil
}

func (s *Service) failures(ctx context.Context, orgID uuid.UUID, r *Report) error {
	counts, err := tally.Since(ctx, s.d.DB, orgID, r.From)
	if err != nil {
		return err
	}
	r.PushFailed, r.EmailFailed = counts[tally.Push], counts[tally.Email]
	if s.d.MailOn() {
		r.Mail = &MailHealth{Failed: counts[tally.Mail]}
	}
	return nil
}

// jobs counts background work that gave up in the window.
func (s *Service) jobs(ctx context.Context, orgID uuid.UUID, r *Report) error {
	type job struct {
		kind, label, link, query string
		mail                     bool
	}
	all := []job{
		{"feeds", "feed deliveries", linkFeeds,
			`SELECT COUNT(*) FROM feed_deliveries d JOIN feeds f ON f.id = d.feed_id
			 WHERE f.org_id = $1 AND d.state = 'failed' AND d.received_at >= $2`, false},
		{"recordings", "call recordings", linkCalls,
			`SELECT COUNT(*) FROM call_recordings WHERE org_id = $1 AND status = 'failed' AND started_at >= $2`, false},
		{"mail_imports", "mail imports", linkMail,
			`SELECT COUNT(*) FROM mail_imports WHERE org_id = $1 AND state = 'failed' AND state_changed_at >= $2`, true},
		{"mail_exports", "mail exports", linkMail,
			`SELECT COUNT(*) FROM mail_exports WHERE org_id = $1 AND state = 'failed' AND created_at >= $2`, true},
	}
	for _, j := range all {
		if j.mail && !s.d.MailOn() {
			continue
		}
		var n int
		if err := s.d.DB.QueryRow(ctx, j.query, orgID, r.From).Scan(&n); err != nil {
			return fmt.Errorf("health: %s: %w", j.kind, err)
		}
		if n > 0 {
			r.Jobs = append(r.Jobs, JobFailure{Kind: j.kind, Label: j.label, Count: n, Link: j.link})
		}
	}
	return nil
}

func (s *Service) leave(ctx context.Context, orgID uuid.UUID, r *Report) error {
	rows, err := s.d.DB.Query(ctx, `
		SELECT l.id, u.name, l.starts_on::text, l.created_at
		FROM leave_periods l JOIN users u ON u.id = l.user_id
		WHERE l.org_id = $1 AND l.status = 'pending' AND l.removed_at IS NULL AND l.created_at < $2
		ORDER BY l.created_at, l.id`, orgID, r.To.Add(-LeaveWaiting))
	if err != nil {
		return fmt.Errorf("health: leave: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var l PendingLeave
		if err := rows.Scan(&l.ID, &l.Name, &l.StartsOn, &l.AskedAt); err != nil {
			return fmt.Errorf("health: leave: %w", err)
		}
		r.LeaveCount++
		if len(r.Leave) < listLimit {
			r.Leave = append(r.Leave, l)
		}
	}
	return rows.Err()
}

// server reads the disk and the database where it can; what it cannot read
// stays empty rather than failing the report.
func (s *Service) server(ctx context.Context, r *Report) {
	if s.d.Disk != nil {
		if total, free, err := s.d.Disk(); err == nil && total > 0 {
			r.Server.DiskTotalBytes, r.Server.DiskFreeBytes = &total, &free
		}
	}
	var size int64
	if err := s.d.DB.QueryRow(ctx, `SELECT pg_database_size(current_database())`).Scan(&size); err == nil {
		r.Server.DatabaseBytes = &size
	}
}

// Zone is the organization's time zone: its owner's, or UTC.
func (s *Service) Zone(ctx context.Context, orgID uuid.UUID) *time.Location {
	var zone *string
	err := s.d.DB.QueryRow(ctx, `
		SELECT u.timezone FROM users u
		JOIN user_roles ur ON ur.user_id = u.id
		JOIN roles r ON r.id = ur.role_id AND r.name = 'owner' AND r.is_system
		WHERE u.org_id = $1 AND u.deleted_at IS NULL
		ORDER BY u.created_at LIMIT 1`, orgID).Scan(&zone)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		s.d.Logger.Warn().Err(err).Msg("health: could not read the organization's time zone; using UTC")
	}
	if zone != nil {
		if loc, err := time.LoadLocation(*zone); err == nil {
			return loc
		}
	}
	return time.UTC
}
