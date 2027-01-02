package leave

// Approvals, the owner's decision of 29 November 2026: somebody's own leave is
// asked for, and their managers on the org chart approve it. Holders of
// "Approve leave", owners and administrators can approve anybody's, which is
// what covers people who have no manager. Nobody approves their own.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Where a request stands.
const (
	StatusPending   = "pending"
	StatusApproved  = "approved"
	StatusRejected  = "rejected"
	StatusWithdrawn = "withdrawn"
)

// ErrDecided is acting on a request that is no longer waiting for a decision.
var ErrDecided = apperrors.New(apperrors.CodeConflict, "this request has already been decided")

// ErrOwnLeave is somebody deciding their own request.
var ErrOwnLeave = apperrors.New(apperrors.CodeForbidden, "nobody approves their own leave")

// statusForWrite is where leave stands after somebody writes it. current is
// its status now, or empty for new leave. Leave written for somebody else keeps
// its status, and new leave written for somebody else is approved. Somebody's
// own new leave, or their own change to approved leave, is asked for, unless
// nobody else in the organization could ever approve it.
func (s *Service) statusForWrite(ctx context.Context, orgID, actor, subject uuid.UUID, current string) (string, error) {
	if actor != subject {
		if current == "" {
			return StatusApproved, nil
		}
		return current, nil
	}
	if current == StatusPending {
		return StatusPending, nil
	}
	others, err := s.anyApprover(ctx, orgID, subject)
	if err != nil {
		return "", err
	}
	if !others {
		return StatusApproved, nil
	}
	return StatusPending, nil
}

// approvers is who is asked to decide somebody's leave: their nearest managers
// on the org chart, or, for somebody with none, everybody who approves anybody's
// leave. Never the person themself.
func (s *Service) approvers(ctx context.Context, orgID, subject uuid.UUID) ([]uuid.UUID, error) {
	// The chart gives no authority over somebody who administers the
	// organization, so their managers there do not decide it.
	rows, err := s.db.Query(ctx, `
		WITH RECURSIVE subject AS (
			SELECT u.id,
			       COALESCE(u.is_admin, false) OR u.role IN ('owner', 'admin') OR EXISTS (
			           SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
			           WHERE ur.user_id = u.id AND (r.permissions ? '*' OR r.permissions ? 'tasks.all')) AS administers
			FROM users u WHERE u.id = $2 AND u.org_id = $1
		),
		up AS (
			SELECT t.id, t.parent_id, t.manager_id, 1 AS depth
			FROM teams t JOIN team_members tm ON tm.team_id = t.id
			WHERE tm.user_id = $2 AND t.org_id = $1 AND t.deleted_at IS NULL
			UNION
			SELECT p.id, p.parent_id, p.manager_id, up.depth + 1
			FROM teams p JOIN up ON p.id = up.parent_id
			WHERE p.org_id = $1 AND p.deleted_at IS NULL AND up.depth < 20
		),
		managers AS (
			SELECT up.manager_id AS id, up.depth FROM up
			JOIN users m ON m.id = up.manager_id AND m.deleted_at IS NULL AND COALESCE(m.is_active, true)
			WHERE up.manager_id <> $2 AND NOT (SELECT administers FROM subject)
		)
		SELECT DISTINCT id FROM managers WHERE depth = (SELECT MIN(depth) FROM managers)
	`, orgID, subject)
	if err != nil {
		return nil, fmt.Errorf("find managers: %w", err)
	}
	managers, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, fmt.Errorf("find managers: %w", err)
	}
	if len(managers) > 0 {
		return managers, nil
	}
	return s.leaveApprovers(ctx, orgID, subject)
}

// leaveApprovers is everybody but subject who may approve anybody's leave.
func (s *Service) leaveApprovers(ctx context.Context, orgID, subject uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.db.Query(ctx, `
		SELECT u.id FROM users u
		WHERE u.org_id = $1 AND u.id <> $2 AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
		  AND (COALESCE(u.is_admin, false) OR u.role IN ('owner', 'admin') OR EXISTS (
		      SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
		      WHERE ur.user_id = u.id
		        AND (r.permissions ? '*' OR r.permissions ? 'leave.approve' OR r.permissions ? 'members.manage')))
		ORDER BY u.name, u.id
	`, orgID, subject)
	if err != nil {
		return nil, fmt.Errorf("find leave approvers: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, fmt.Errorf("find leave approvers: %w", err)
	}
	return ids, nil
}

// anyApprover is whether anybody but the person could decide their leave.
func (s *Service) anyApprover(ctx context.Context, orgID, subject uuid.UUID) (bool, error) {
	ids, err := s.approvers(ctx, orgID, subject)
	return len(ids) > 0, err
}

// Decide approves or turns down a request, with an optional note that the person
// reads. Whoever asked is told either way.
func (s *Service) Decide(ctx context.Context, orgID uuid.UUID, a Actor, id uuid.UUID, approve bool, note string) (*Leave, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) > maxNote {
		return nil, badRequest("keep the note under 200 characters")
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	current, err := s.get(ctx, tx, orgID, a, id, true)
	if err != nil {
		return nil, err
	}
	if current.UserID == a.ID {
		return nil, ErrOwnLeave
	}
	if current.Status != StatusPending {
		return nil, ErrDecided
	}
	status, action := StatusApproved, "approved"
	if !approve {
		status, action = StatusRejected, "rejected"
	}
	if _, err := tx.Exec(ctx, `
		UPDATE leave_periods SET status = $2, decided_by = $3, decided_at = NOW(), decision_note = $4
		WHERE id = $1
	`, id, status, a.ID, note); err != nil {
		return nil, fmt.Errorf("decide leave: %w", err)
	}
	in := Input{UserID: current.UserID, StartsOn: current.StartsOn, EndsOn: current.EndsOn, Part: current.Part, Note: note, TypeID: current.TypeID}
	if err := record(ctx, tx, orgID, id, a.ID, action, in); err != nil {
		return nil, err
	}
	var mailDone func(context.Context)
	if approve {
		if mailDone, err = s.mailApproved(ctx, tx, orgID, current.UserID, id, current.StartsOn, current.EndsOn); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	afterCommit(ctx, mailDone)
	s.tellChanged(ctx, orgID, current.UserID)
	s.tellDecision(ctx, orgID, a.ID, current, approve, note)
	return s.read(ctx, orgID, id)
}

// Request is leave waiting for, or given, a decision, with what it does to the
// person's allowance.
type Request struct {
	Leave
	// Left is what the person will have left once it is taken, nil when nothing
	// is counted; OverBy how far beyond the allowance it goes.
	Left   *float64 `json:"left"`
	OverBy float64  `json:"overBy"`
	// Allowance is the type's days a year, nil for no limit.
	Allowance *float64 `json:"allowance,omitempty"`
	// Overlaps is other leave, asked for or approved, on any of the same days,
	// of people whose leave the reader may see. Only on requests still waiting.
	Overlaps []Overlap `json:"overlaps,omitempty"`
}

// Overlap is somebody else's leave on the same days as a request.
type Overlap struct {
	ID       uuid.UUID `json:"id"`
	UserID   uuid.UUID `json:"userId"`
	UserName string    `json:"userName"`
	StartsOn string    `json:"startsOn"`
	EndsOn   *string   `json:"endsOn"`
	Part     string    `json:"part"`
	TypeName string    `json:"typeName"`
	Status   string    `json:"status"`
}

// openEndedOverlap is how far ahead leave with no return date yet is checked
// for others away at the same time.
const openEndedOverlap = "30 days"

// overlaps is, for each request, the leave of others among visible on any of
// its days.
func (s *Service) overlaps(ctx context.Context, orgID uuid.UUID, visible []uuid.UUID, r Request) ([]Overlap, error) {
	rows, err := s.db.Query(ctx, `
		SELECT l.id, l.user_id, u.name, l.starts_on::text, l.ends_on::text, l.part, COALESCE(lt.name, ''), l.status
		FROM leave_periods l
		JOIN users u ON u.id = l.user_id
		LEFT JOIN leave_types lt ON lt.id = l.type_id
		WHERE l.org_id = $1 AND l.user_id = ANY($2) AND l.user_id <> $3
		  AND l.removed_at IS NULL AND l.status IN ('pending', 'approved')
		  AND l.starts_on <= COALESCE($5::date, $4::date + interval '`+openEndedOverlap+`')
		  AND COALESCE(l.ends_on, 'infinity'::date) >= $4::date
		ORDER BY l.starts_on, u.name LIMIT 20`, orgID, visible, r.UserID, r.StartsOn, r.EndsOn)
	if err != nil {
		return nil, fmt.Errorf("overlapping leave: %w", err)
	}
	defer rows.Close()
	var out []Overlap
	for rows.Next() {
		var o Overlap
		if err := rows.Scan(&o.ID, &o.UserID, &o.UserName, &o.StartsOn, &o.EndsOn, &o.Part, &o.TypeName, &o.Status); err != nil {
			return nil, fmt.Errorf("overlapping leave: %w", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// Requests is what a may decide: everything waiting, oldest first, and the
// decisions of the last 30 days, newest first.
func (s *Service) Requests(ctx context.Context, orgID uuid.UUID, a Actor) (pending, recent []Request, err error) {
	ids, err := s.decidable(ctx, orgID, a)
	if err != nil {
		return nil, nil, err
	}
	pending, recent = []Request{}, []Request{}
	if len(ids) == 0 {
		return pending, recent, nil
	}
	list := func(where, order string) ([]Leave, error) {
		rows, err := s.db.Query(ctx, `SELECT `+leaveColumns+leaveFrom+`
			WHERE l.org_id = $1 AND l.user_id = ANY($2) AND `+where+` ORDER BY `+order+` LIMIT 200`, orgID, ids)
		if err != nil {
			return nil, fmt.Errorf("list requests: %w", err)
		}
		defer rows.Close()
		out := []Leave{}
		for rows.Next() {
			l, err := scanLeave(rows)
			if err != nil {
				return nil, fmt.Errorf("scan request: %w", err)
			}
			out = append(out, *l)
		}
		return out, rows.Err()
	}
	waiting, err := list(`l.removed_at IS NULL AND l.status = 'pending'`, `l.created_at, l.id`)
	if err != nil {
		return nil, nil, err
	}
	decided, err := list(`l.status IN ('approved', 'rejected') AND l.decided_by IS NOT NULL AND l.decided_at > NOW() - interval '30 days'`,
		`l.decided_at DESC, l.id`)
	if err != nil {
		return nil, nil, err
	}
	all := append(append([]Leave{}, waiting...), decided...)
	quotes, err := s.quoteRecords(ctx, orgID, all)
	if err != nil {
		return nil, nil, err
	}
	var visible []uuid.UUID
	if len(waiting) > 0 {
		people, err := s.People(ctx, orgID, a)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range people {
			visible = append(visible, p.ID)
		}
	}
	for i, l := range all {
		days := quotes[i].Days
		r := Request{Leave: l, Left: quotes[i].Left, OverBy: quotes[i].OverBy, Allowance: quotes[i].Allowance}
		r.Days = &days
		if i < len(waiting) {
			if r.Overlaps, err = s.overlaps(ctx, orgID, visible, r); err != nil {
				return nil, nil, err
			}
			pending = append(pending, r)
		} else {
			recent = append(recent, r)
		}
	}
	return pending, recent, nil
}

// PendingCount is how many requests are waiting for a.
func (s *Service) PendingCount(ctx context.Context, orgID uuid.UUID, a Actor) (int, bool, error) {
	ids, err := s.decidable(ctx, orgID, a)
	if err != nil || len(ids) == 0 {
		return 0, false, err
	}
	var n int
	err = s.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM leave_periods
		WHERE org_id = $1 AND user_id = ANY($2) AND removed_at IS NULL AND status = 'pending'
	`, orgID, ids).Scan(&n)
	return n, true, err
}

// decidable is whose leave a may decide: whoever they answer for, less themself.
func (s *Service) decidable(ctx context.Context, orgID uuid.UUID, a Actor) ([]uuid.UUID, error) {
	_, ids, err := s.chart.AnswerableFor(ctx, orgID, a.ID, a.everybody(), nil)
	if err != nil {
		return nil, err
	}
	out := ids[:0]
	for _, id := range ids {
		if id != a.ID {
			out = append(out, id)
		}
	}
	return out, nil
}

// ── telling people ────────────────────────────────────────────────────────

// leaveFacts is what Activity prints under a leave item ("Jan 5 - Jan 7 ·
// Casual leave"), so the row says it without opening the request.
func leaveFacts(l *Leave) map[string]any {
	facts := map[string]any{"startsOn": l.StartsOn, "part": l.Part, "typeName": l.TypeName}
	if l.EndsOn != nil {
		facts["endsOn"] = *l.EndsOn
	}
	return facts
}

func (s *Service) nameOf(ctx context.Context, id uuid.UUID) string {
	var name string
	if err := s.db.QueryRow(ctx, `SELECT name FROM users WHERE id = $1`, id).Scan(&name); err != nil || name == "" {
		return "Somebody"
	}
	return name
}

// tellApprovers lets whoever decides somebody's leave know it is waiting for
// them: why is asked, or changed when they changed a request.
func (s *Service) tellApprovers(ctx context.Context, orgID, id uuid.UUID, why string) {
	if s.notifier == nil {
		return
	}
	l, err := s.read(ctx, orgID, id)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not read a leave request to tell its approvers")
		return
	}
	to, err := s.approvers(ctx, orgID, l.UserID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not find who approves a leave request")
		return
	}
	quotes, err := s.quoteRecords(ctx, orgID, []Leave{*l})
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not count a leave request")
		return
	}
	title := l.UserName + " asked for leave"
	if why == "changed" {
		title = l.UserName + " changed their leave request"
	}
	body := Describe(l.StartsOn, l.EndsOn, l.Part) + ", " + DaysText(quotes[0].Days)
	if l.TypeName != "" {
		body = l.TypeName + ": " + body
	}
	if quotes[0].OverBy > 0 {
		body += ". Over the allowance by " + DaysText(quotes[0].OverBy)
	}
	data := map[string]any{"leaveId": l.ID.String(), "userId": l.UserID.String()}
	for k, v := range leaveFacts(l) {
		data[k] = v
	}
	for _, approver := range to {
		if err := s.notifier.Notify(ctx, orgID, approver, "leave.asked", title, body, data); err != nil {
			s.logger.Warn().Err(err).Msg("could not tell an approver about a leave request")
		}
	}
}

// tellDecision lets whoever asked know what was decided, and why when the
// approver said.
func (s *Service) tellDecision(ctx context.Context, orgID, actor uuid.UUID, l *Leave, approved bool, note string) {
	if s.notifier == nil {
		return
	}
	verb := " approved your leave"
	if !approved {
		verb = " turned down your leave"
	}
	body := Describe(l.StartsOn, l.EndsOn, l.Part)
	if note != "" {
		body += ". " + note
	}
	data := map[string]any{"leaveId": l.ID.String(), "status": map[bool]string{true: StatusApproved, false: StatusRejected}[approved]}
	for k, v := range leaveFacts(l) {
		data[k] = v
	}
	if err := s.notifier.Notify(ctx, orgID, l.UserID, "leave.decided", s.nameOf(ctx, actor)+verb, body, data); err != nil {
		s.logger.Warn().Err(err).Msg("could not tell somebody about the decision on their leave")
	}
}

// DaysText is a number of days in words: "1 day", "2.5 days".
func DaysText(days float64) string {
	n := round2(days)
	text := fmt.Sprintf("%.2f", n)
	text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	if n == 1 {
		return "1 day"
	}
	return text + " days"
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// isNoRows is whether a query found nothing.
func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
