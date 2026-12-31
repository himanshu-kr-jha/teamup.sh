package quota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/teamup/teamup/internal/audit"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Modes for SetPersonQuota and PUT /storage/people/:id.
const (
	// ModeDefault follows the organization's default: the row is deleted.
	ModeDefault = "default"
	// ModeCustom is a row with its own number.
	ModeCustom = "custom"
	// ModeUnlimited is a row with no number: no limit for this person.
	ModeUnlimited = "unlimited"
)

// The audited actions, all with resource_type "storage".
const (
	ActionDefaultChanged = "storage.default_quota_changed"
	ActionOrgChanged     = "storage.org_quota_changed"
	ActionPersonChanged  = "storage.person_quota_changed"
	resourceType         = "storage"
)

// Breakdown is where a person's usage comes from. MyFiles and Trash are the
// Drive files they own, out of the trash and in it; Mail is their mailbox,
// as the mail engine last measured it.
type Breakdown struct {
	MyFiles  int64 `json:"myFiles"`
	Trash    int64 `json:"trash"`
	Chat     int64 `json:"chat"`
	Tasks    int64 `json:"tasks"`
	Meetings int64 `json:"meetings"`
	Mail     int64 `json:"mail"`
}

// Me is what GET /storage/me answers.
type Me struct {
	UsedBytes  int64  `json:"usedBytes"`
	QuotaBytes *int64 `json:"quotaBytes"`
	State      State  `json:"state"`
	OrgState   State  `json:"orgState"`
	// OrgQuotaBytes is the organization's total, so everybody's banner can say
	// it when the organization is full; null when there is no limit.
	OrgQuotaBytes *int64    `json:"orgQuotaBytes"`
	Breakdown     Breakdown `json:"breakdown"`
}

// Settings is the organization's storage settings and what it uses.
type Settings struct {
	DefaultQuotaBytes int64  `json:"defaultQuotaBytes"`
	OrgQuotaBytes     *int64 `json:"orgQuotaBytes"`
	OrgUsedBytes      int64  `json:"orgUsedBytes"`
	OrgState          State  `json:"orgState"`
}

// Person is one active member's row on the Storage tab.
type Person struct {
	UserID         uuid.UUID `json:"userId"`
	Name           string    `json:"name"`
	UsedBytes      int64     `json:"usedBytes"`
	QuotaBytes     *int64    `json:"quotaBytes"`
	QuotaIsDefault bool      `json:"quotaIsDefault"`
	State          State     `json:"state"`
}

// People is every active member, then what former members and guests use.
type People struct {
	People             []Person `json:"people"`
	FormerMembersBytes int64    `json:"formerMembersBytes"`
	GuestBytes         int64    `json:"guestBytes"`
}

// Team is one team's row on the Storage tab.
type Team struct {
	TeamID           uuid.UUID `json:"teamId"`
	Name             string    `json:"name"`
	MemberCount      int       `json:"memberCount"`
	MembersUsedBytes int64     `json:"membersUsedBytes"`
	TeamFolderBytes  int64     `json:"teamFolderBytes"`
}

// Change is one audited storage change.
type Change struct {
	ID         uuid.UUID       `json:"id"`
	ActorID    *uuid.UUID      `json:"actorId"`
	ActorName  string          `json:"actorName"`
	Action     string          `json:"action"`
	PersonID   *uuid.UUID      `json:"personId"`
	PersonName string          `json:"personName"`
	OldValue   json.RawMessage `json:"oldValue"`
	NewValue   json.RawMessage `json:"newValue"`
	CreatedAt  time.Time       `json:"createdAt"`
}

// Service reads and changes quotas and usage.
type Service struct {
	db *pgxpool.Pool
}

// NewService builds the service over the database.
func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

// querier is the pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// personSources is every row that counts against a person, as
// (user_id, kind, bytes), in organization $1. It is the one place a new
// source (Drive, Mail) is added.
//
//   - chat files they uploaded, sent or waiting to be sent, while neither the
//     file nor its message is deleted and it was not removed by its sender,
//     apart from a file sent to themselves, which is a Drive file of theirs
//     (attachments.drive_item_id) and counts once, as that;
//   - task comment files they uploaded, while neither the file nor its task is
//     deleted and it was not removed;
//   - files they shared in a meeting's chat, until removed. A meeting file
//     is a row from the moment it is added, with the size the page declared,
//     so it counts once it is sent, when its stored size replaces that; until
//     then the declared size is checked on adding and the stored one on sending;
//   - Drive files they own, wherever they sit, in the trash too, until they
//     are deleted forever: "myFiles" out of the trash, "trash" in it;
//   - their own mailbox while they are active, as the mail engine last
//     measured it (mail_usage, TeamUp Mail stage 2): "mail". A leaver's
//     mailbox and a shared inbox count in the organization's total only.
const personSources = `
	SELECT d.owner_id AS user_id, CASE WHEN d.trashed_at IS NULL THEN 'myFiles' ELSE 'trash' END AS kind, d.size_bytes AS bytes
	FROM drive_items d
	WHERE d.org_id = $1 AND d.kind = 'file' AND d.owner_id IS NOT NULL
	UNION ALL
	SELECT a.uploaded_by AS user_id, 'chat' AS kind, a.size_bytes AS bytes
	FROM attachments a
	LEFT JOIN messages m ON m.id = a.message_id
	WHERE a.org_id = $1 AND a.category = 'chat' AND a.drive_item_id IS NULL
	  AND a.deleted_at IS NULL AND a.removed_at IS NULL AND m.deleted_at IS NULL
	UNION ALL
	SELECT a.uploaded_by, 'tasks', a.size_bytes
	FROM attachments a
	LEFT JOIN tasks t ON t.org_id = a.org_id AND t.id::text = a.ref_id
	WHERE a.org_id = $1 AND a.category = 'tasks'
	  AND a.deleted_at IS NULL AND a.removed_at IS NULL AND t.deleted_at IS NULL
	UNION ALL
	SELECT f.uploaded_by_user, 'meetings', f.size_bytes
	FROM call_message_files f
	WHERE f.org_id = $1 AND f.uploaded_by_user IS NOT NULL AND f.removed_at IS NULL AND f.message_id IS NOT NULL
	UNION ALL
	SELECT mb.user_id, 'mail', mu.bytes
	FROM mail_usage mu
	JOIN mailboxes mb ON mb.id = mu.mailbox_id
	WHERE mu.org_id = $1 AND mb.kind = 'personal' AND mb.state = 'active' AND mb.user_id IS NOT NULL`

// personSourcesFor is personSources narrowed to one person, $2.
const personSourcesFor = `
	SELECT CASE WHEN d.trashed_at IS NULL THEN 'myFiles' ELSE 'trash' END AS kind, d.size_bytes AS bytes
	FROM drive_items d
	WHERE d.org_id = $1 AND d.owner_id = $2 AND d.kind = 'file'
	UNION ALL
	SELECT 'chat', a.size_bytes
	FROM attachments a
	LEFT JOIN messages m ON m.id = a.message_id
	WHERE a.org_id = $1 AND a.uploaded_by = $2 AND a.category = 'chat' AND a.drive_item_id IS NULL
	  AND a.deleted_at IS NULL AND a.removed_at IS NULL AND m.deleted_at IS NULL
	UNION ALL
	SELECT 'tasks', a.size_bytes
	FROM attachments a
	LEFT JOIN tasks t ON t.org_id = a.org_id AND t.id::text = a.ref_id
	WHERE a.org_id = $1 AND a.uploaded_by = $2 AND a.category = 'tasks'
	  AND a.deleted_at IS NULL AND a.removed_at IS NULL AND t.deleted_at IS NULL
	UNION ALL
	SELECT 'meetings', f.size_bytes
	FROM call_message_files f
	WHERE f.org_id = $1 AND f.uploaded_by_user = $2 AND f.removed_at IS NULL AND f.message_id IS NOT NULL
	UNION ALL
	SELECT 'mail', mu.bytes
	FROM mail_usage mu
	JOIN mailboxes mb ON mb.id = mu.mailbox_id
	WHERE mu.org_id = $1 AND mb.user_id = $2 AND mb.kind = 'personal' AND mb.state = 'active'`

// orgOnlySources is what counts in the organization's total and against
// nobody: guests' meeting files, call recordings not deleted, and Drive files
// whose owner's account is gone.
const orgOnlySources = `
	SELECT 'unowned' AS kind, d.size_bytes AS bytes
	FROM drive_items d
	WHERE d.org_id = $1 AND d.kind = 'file' AND d.owner_id IS NULL
	UNION ALL
	SELECT 'guests', f.size_bytes
	FROM call_message_files f
	WHERE f.org_id = $1 AND f.uploaded_by_user IS NULL AND f.removed_at IS NULL AND f.message_id IS NOT NULL
	UNION ALL
	SELECT 'recordings', COALESCE(r.size_bytes, 0)
	FROM call_recordings r
	WHERE r.org_id = $1 AND r.deleted_at IS NULL AND r.status <> 'deleted'
	UNION ALL
	SELECT 'mailboxes', mu.bytes
	FROM mail_usage mu
	JOIN mailboxes mb ON mb.id = mu.mailbox_id
	WHERE mu.org_id = $1 AND (mb.kind <> 'personal' OR mb.state <> 'active')`

func breakdownOf(ctx context.Context, q querier, orgID, userID uuid.UUID) (Breakdown, error) {
	var b Breakdown
	rows, err := q.Query(ctx, `SELECT kind, COALESCE(SUM(bytes), 0)::bigint FROM (`+personSourcesFor+`) s GROUP BY kind`, orgID, userID)
	if err != nil {
		return b, fmt.Errorf("quota: usage: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var n int64
		if err := rows.Scan(&kind, &n); err != nil {
			return b, fmt.Errorf("quota: usage: %w", err)
		}
		switch kind {
		case "myFiles":
			b.MyFiles = n
		case "trash":
			b.Trash = n
		case "chat":
			b.Chat = n
		case "tasks":
			b.Tasks = n
		case "meetings":
			b.Meetings = n
		case "mail":
			b.Mail = n
		}
	}
	return b, rows.Err()
}

func (b Breakdown) total() int64 {
	return b.MyFiles + b.Trash + b.Chat + b.Tasks + b.Meetings + b.Mail
}

// MailRoom is how much a person's mailbox may hold: their quota less
// everything else they store (Drive, chat, task and meeting files), never
// below nothing; nil when they have no limit. The mail engine is told it, so
// it refuses new mail once files and mail together fill the quota (spec,
// "Mail and the quota").
func (s *Service) MailRoom(ctx context.Context, orgID, userID uuid.UUID) (*int64, error) {
	b, err := breakdownOf(ctx, s.db, orgID, userID)
	if err != nil {
		return nil, err
	}
	defaultQuota, _, err := orgSettings(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	q, _, err := personQuota(ctx, s.db, orgID, userID, defaultQuota)
	if err != nil || q == nil {
		return nil, err
	}
	room := max(*q-(b.total()-b.Mail), 0)
	return &room, nil
}

func usedBy(ctx context.Context, q querier, orgID, userID uuid.UUID) (int64, error) {
	b, err := breakdownOf(ctx, q, orgID, userID)
	if err != nil {
		return 0, err
	}
	return b.total(), nil
}

func orgUsed(ctx context.Context, q querier, orgID uuid.UUID) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `
		SELECT COALESCE(SUM(bytes), 0)::bigint FROM (
			SELECT bytes FROM (`+personSources+`) p
			UNION ALL
			SELECT bytes FROM (`+orgOnlySources+`) o
		) s`, orgID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("quota: organization usage: %w", err)
	}
	return n, nil
}

// orgSettings is the organization's row, or the defaults when it has none.
func orgSettings(ctx context.Context, q querier, orgID uuid.UUID) (defaultQuota int64, total *int64, err error) {
	err = q.QueryRow(ctx, `SELECT default_quota_bytes, org_quota_bytes FROM org_storage_settings WHERE org_id = $1`, orgID).
		Scan(&defaultQuota, &total)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultQuotaBytes, nil, nil
	}
	if err != nil {
		return 0, nil, fmt.Errorf("quota: settings: %w", err)
	}
	return defaultQuota, total, nil
}

// personQuota is a person's quota and whether it is the default; nil is no limit.
func personQuota(ctx context.Context, q querier, orgID, userID uuid.UUID, defaultQuota int64) (*int64, bool, error) {
	var own *int64
	err := q.QueryRow(ctx, `SELECT quota_bytes FROM storage_quotas WHERE user_id = $1 AND org_id = $2`, userID, orgID).Scan(&own)
	if errors.Is(err, pgx.ErrNoRows) {
		d := defaultQuota
		return &d, true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("quota: person: %w", err)
	}
	return own, false, nil
}

// Me is a person's own storage.
func (s *Service) Me(ctx context.Context, orgID, userID uuid.UUID) (*Me, error) {
	b, err := breakdownOf(ctx, s.db, orgID, userID)
	if err != nil {
		return nil, err
	}
	defaultQuota, total, err := orgSettings(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	q, _, err := personQuota(ctx, s.db, orgID, userID, defaultQuota)
	if err != nil {
		return nil, err
	}
	m := &Me{UsedBytes: b.total(), QuotaBytes: q, Breakdown: b, OrgQuotaBytes: total, OrgState: OK}
	m.State = StateOf(m.UsedBytes, q)
	if total != nil {
		o, err := orgUsed(ctx, s.db, orgID)
		if err != nil {
			return nil, err
		}
		m.OrgState = StateOf(o, total)
	}
	return m, nil
}

// Used is how many bytes count against a person.
func (s *Service) Used(ctx context.Context, orgID, userID uuid.UUID) (int64, error) {
	return usedBy(ctx, s.db, orgID, userID)
}

// OrgUsed is how many bytes the organization stores: every person's usage,
// former members' files, guests' meeting files and call recordings.
func (s *Service) OrgUsed(ctx context.Context, orgID uuid.UUID) (int64, error) {
	return orgUsed(ctx, s.db, orgID)
}

// Settings is the organization's storage settings, with what it uses.
func (s *Service) Settings(ctx context.Context, orgID uuid.UUID) (*Settings, error) {
	defaultQuota, total, err := orgSettings(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	used, err := orgUsed(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	return &Settings{DefaultQuotaBytes: defaultQuota, OrgQuotaBytes: total, OrgUsedBytes: used, OrgState: StateOf(used, total)}, nil
}

func validQuota(field string, n int64) error {
	if n < 0 || n > MaxQuotaBytes {
		return apperrors.Field(apperrors.CodeValidation, field, "Enter a size from 0 to 102,400 GB.")
	}
	return nil
}

// SetSettings changes the default quota and the organization's total (nil for
// no limit), writing one audit row for each value that changed.
func (s *Service) SetSettings(ctx context.Context, orgID, actorID uuid.UUID, defaultQuota int64, orgQuota *int64) error {
	if err := validQuota("defaultQuotaBytes", defaultQuota); err != nil {
		return err
	}
	if orgQuota != nil {
		if err := validQuota("orgQuotaBytes", *orgQuota); err != nil {
			return err
		}
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("quota: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// One administrator's save at a time, so the old values audited are the
	// ones replaced.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('storage-settings:' || $1::text, 0))`, orgID); err != nil {
		return fmt.Errorf("quota: lock settings: %w", err)
	}
	oldDefault, oldTotal, err := orgSettings(ctx, tx, orgID)
	if err != nil {
		return err
	}
	defaultChanged := oldDefault != defaultQuota
	totalChanged := !sameQuota(oldTotal, orgQuota)
	if !defaultChanged && !totalChanged {
		return nil
	}
	var actor *uuid.UUID
	if actorID != uuid.Nil {
		actor = &actorID
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO org_storage_settings (org_id, default_quota_bytes, org_quota_bytes, updated_at, updated_by)
		VALUES ($1, $2, $3, NOW(), $4)
		ON CONFLICT (org_id) DO UPDATE
		SET default_quota_bytes = EXCLUDED.default_quota_bytes,
		    org_quota_bytes = EXCLUDED.org_quota_bytes,
		    updated_at = NOW(), updated_by = EXCLUDED.updated_by`,
		orgID, defaultQuota, orgQuota, actor); err != nil {
		return fmt.Errorf("quota: save settings: %w", err)
	}
	if totalChanged {
		if err := audit.Write(ctx, tx, audit.Entry{
			OrgID: orgID, ActorID: actorID, Action: ActionOrgChanged, ResourceType: resourceType,
			Old: map[string]any{"quotaBytes": oldTotal}, New: map[string]any{"quotaBytes": orgQuota},
		}); err != nil {
			return err
		}
	}
	if defaultChanged {
		if err := audit.Write(ctx, tx, audit.Entry{
			OrgID: orgID, ActorID: actorID, Action: ActionDefaultChanged, ResourceType: resourceType,
			Old: map[string]any{"quotaBytes": oldDefault}, New: map[string]any{"quotaBytes": defaultQuota},
		}); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("quota: commit settings: %w", err)
	}
	return nil
}

func sameQuota(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// SetPersonQuota puts a person on the default, a custom quota, or no limit.
// Somebody not an active member of the organization is ErrNotFound.
func (s *Service) SetPersonQuota(ctx context.Context, orgID, actorID, userID uuid.UUID, mode string, quotaBytes *int64) error {
	switch mode {
	case ModeDefault, ModeUnlimited:
	case ModeCustom:
		if quotaBytes == nil {
			return apperrors.Field(apperrors.CodeValidation, "quotaBytes", "Enter a size from 0 to 102,400 GB.")
		}
		if err := validQuota("quotaBytes", *quotaBytes); err != nil {
			return err
		}
	default:
		return apperrors.Field(apperrors.CodeValidation, "mode", "Choose one of: default, custom, unlimited.")
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("quota: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var found bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND org_id = $2 AND is_active AND deleted_at IS NULL)`,
		userID, orgID).Scan(&found); err != nil {
		return fmt.Errorf("quota: find person: %w", err)
	}
	if !found {
		return apperrors.ErrNotFound
	}
	// Two saves for the same person at once audit in order.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('storage-person:' || $1::text, 0))`, userID); err != nil {
		return fmt.Errorf("quota: lock person: %w", err)
	}
	defaultQuota, _, err := orgSettings(ctx, tx, orgID)
	if err != nil {
		return err
	}
	var (
		oldMode  = ModeDefault
		oldQuota *int64
		own      *int64
	)
	err = tx.QueryRow(ctx, `SELECT quota_bytes FROM storage_quotas WHERE user_id = $1 AND org_id = $2`, userID, orgID).Scan(&own)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		d := defaultQuota
		oldQuota = &d
	case err != nil:
		return fmt.Errorf("quota: read person: %w", err)
	case own == nil:
		oldMode = ModeUnlimited
	default:
		oldMode, oldQuota = ModeCustom, own
	}

	var newQuota *int64
	switch mode {
	case ModeDefault:
		d := defaultQuota
		newQuota = &d
	case ModeCustom:
		v := *quotaBytes
		newQuota = &v
	}
	if oldMode == mode && (mode != ModeCustom || sameQuota(oldQuota, newQuota)) {
		return nil
	}

	var actor *uuid.UUID
	if actorID != uuid.Nil {
		actor = &actorID
	}
	if mode == ModeDefault {
		if _, err := tx.Exec(ctx, `DELETE FROM storage_quotas WHERE user_id = $1 AND org_id = $2`, userID, orgID); err != nil {
			return fmt.Errorf("quota: clear person: %w", err)
		}
	} else {
		if _, err := tx.Exec(ctx, `
			INSERT INTO storage_quotas (user_id, org_id, quota_bytes, updated_at, updated_by)
			VALUES ($1, $2, $3, NOW(), $4)
			ON CONFLICT (user_id) DO UPDATE
			SET org_id = EXCLUDED.org_id, quota_bytes = EXCLUDED.quota_bytes,
			    updated_at = NOW(), updated_by = EXCLUDED.updated_by`,
			userID, orgID, newQuota, actor); err != nil {
			return fmt.Errorf("quota: save person: %w", err)
		}
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		OrgID: orgID, ActorID: actorID, Action: ActionPersonChanged, ResourceType: resourceType, ResourceID: &userID,
		Old: map[string]any{"mode": oldMode, "quotaBytes": oldQuota},
		New: map[string]any{"mode": mode, "quotaBytes": newQuota},
	}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("quota: commit person: %w", err)
	}
	return nil
}

// usageByPerson is what each person in the organization uses, active or not.
const usageByPerson = `SELECT user_id, SUM(bytes)::bigint AS used FROM (` + personSources + `) p GROUP BY user_id`

// People is every active member with their usage and quota, most used first,
// plus what former members' and guests' files take.
func (s *Service) People(ctx context.Context, orgID uuid.UUID) (*People, error) {
	defaultQuota, _, err := orgSettings(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `
		WITH usage AS (`+usageByPerson+`)
		SELECT u.id, COALESCE(u.name, ''), COALESCE(us.used, 0), q.user_id IS NOT NULL, q.quota_bytes
		FROM users u
		LEFT JOIN usage us ON us.user_id = u.id
		LEFT JOIN storage_quotas q ON q.user_id = u.id AND q.org_id = u.org_id
		WHERE u.org_id = $1 AND u.is_active AND u.deleted_at IS NULL
		ORDER BY COALESCE(us.used, 0) DESC, lower(COALESCE(u.name, '')), u.id`, orgID)
	if err != nil {
		return nil, fmt.Errorf("quota: people: %w", err)
	}
	defer rows.Close()
	out := &People{People: []Person{}}
	for rows.Next() {
		var (
			p      Person
			hasRow bool
			own    *int64
		)
		if err := rows.Scan(&p.UserID, &p.Name, &p.UsedBytes, &hasRow, &own); err != nil {
			return nil, fmt.Errorf("quota: people: %w", err)
		}
		if hasRow {
			p.QuotaBytes = own
		} else {
			d := defaultQuota
			p.QuotaBytes, p.QuotaIsDefault = &d, true
		}
		p.State = StateOf(p.UsedBytes, p.QuotaBytes)
		out.People = append(out.People, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("quota: people: %w", err)
	}

	if err := s.db.QueryRow(ctx, `
		WITH usage AS (`+usageByPerson+`)
		SELECT COALESCE(SUM(us.used), 0)::bigint
		FROM usage us
		LEFT JOIN users u ON u.id = us.user_id
		WHERE u.id IS NULL OR NOT u.is_active OR u.deleted_at IS NOT NULL OR u.org_id <> $1`, orgID).
		Scan(&out.FormerMembersBytes); err != nil {
		return nil, fmt.Errorf("quota: former members: %w", err)
	}
	if err := s.db.QueryRow(ctx, `
		SELECT COALESCE(SUM(size_bytes), 0)::bigint FROM call_message_files
		WHERE org_id = $1 AND uploaded_by_user IS NULL AND removed_at IS NULL AND message_id IS NOT NULL`, orgID).
		Scan(&out.GuestBytes); err != nil {
		return nil, fmt.Errorf("quota: guests: %w", err)
	}
	return out, nil
}

// Person is one active member's row.
func (s *Service) Person(ctx context.Context, orgID, userID uuid.UUID) (*Person, error) {
	var name string
	err := s.db.QueryRow(ctx, `
		SELECT COALESCE(name, '') FROM users WHERE id = $1 AND org_id = $2 AND is_active AND deleted_at IS NULL`,
		userID, orgID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperrors.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("quota: person: %w", err)
	}
	defaultQuota, _, err := orgSettings(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	q, isDefault, err := personQuota(ctx, s.db, orgID, userID, defaultQuota)
	if err != nil {
		return nil, err
	}
	used, err := usedBy(ctx, s.db, orgID, userID)
	if err != nil {
		return nil, err
	}
	return &Person{UserID: userID, Name: name, UsedBytes: used, QuotaBytes: q, QuotaIsDefault: isDefault, State: StateOf(used, q)}, nil
}

// Teams is every team with its direct members' usage, and the bytes of the
// files in its team folder, its trash included. A person on two teams counts
// in both. A sub-team's folder counts for the sub-team only, and a folder
// handed over when its team was deleted is in somebody's My files, so it
// counts for no team.
func (s *Service) Teams(ctx context.Context, orgID uuid.UUID) ([]Team, error) {
	rows, err := s.db.Query(ctx, `
		WITH usage AS (`+usageByPerson+`)
		SELECT t.id, t.name, COUNT(u.id)::int, COALESCE(SUM(us.used), 0)::bigint,
		       COALESCE((SELECT SUM(d.size_bytes) FROM drive_items d
		                 WHERE d.space_kind = 'team' AND d.space_team_id = t.id AND d.kind = 'file'), 0)::bigint
		FROM teams t
		LEFT JOIN team_members tm ON tm.team_id = t.id
		LEFT JOIN users u ON u.id = tm.user_id AND u.org_id = t.org_id AND u.is_active AND u.deleted_at IS NULL
		LEFT JOIN usage us ON us.user_id = u.id
		WHERE t.org_id = $1 AND t.deleted_at IS NULL
		GROUP BY t.id, t.name
		ORDER BY lower(t.name), t.id`, orgID)
	if err != nil {
		return nil, fmt.Errorf("quota: teams: %w", err)
	}
	defer rows.Close()
	out := []Team{}
	for rows.Next() {
		var t Team
		if err := rows.Scan(&t.TeamID, &t.Name, &t.MemberCount, &t.MembersUsedBytes, &t.TeamFolderBytes); err != nil {
			return nil, fmt.Errorf("quota: teams: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Changes is the latest 50 storage changes, newest first.
func (s *Service) Changes(ctx context.Context, orgID uuid.UUID) ([]Change, error) {
	rows, err := s.db.Query(ctx, `
		SELECT a.id, a.user_id, COALESCE(actor.name, ''), a.action,
		       CASE WHEN a.action = $2 THEN a.resource_id END,
		       COALESCE(person.name, ''), a.old_value, a.new_value, a.created_at
		FROM audit_logs a
		LEFT JOIN users actor ON actor.id = a.user_id
		LEFT JOIN users person ON person.id = a.resource_id AND a.action = $2
		WHERE a.org_id = $1 AND a.resource_type = 'storage'
		ORDER BY a.created_at DESC, a.id DESC
		LIMIT 50`, orgID, ActionPersonChanged)
	if err != nil {
		return nil, fmt.Errorf("quota: changes: %w", err)
	}
	defer rows.Close()
	out := []Change{}
	for rows.Next() {
		var (
			c          Change
			oldV, newV []byte
			created    *time.Time
		)
		if err := rows.Scan(&c.ID, &c.ActorID, &c.ActorName, &c.Action, &c.PersonID, &c.PersonName, &oldV, &newV, &created); err != nil {
			return nil, fmt.Errorf("quota: changes: %w", err)
		}
		c.OldValue = rawOrNull(oldV)
		c.NewValue = rawOrNull(newV)
		if created != nil {
			c.CreatedAt = *created
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func rawOrNull(b []byte) json.RawMessage {
	if len(b) == 0 {
		return json.RawMessage("null")
	}
	return json.RawMessage(b)
}

// refusal is the QUOTA_EXCEEDED error.
func refusal(message string, used int64, quota *int64, scope string) error {
	var q any
	if quota != nil {
		q = *quota
	}
	return &apperrors.AppError{
		Code:    apperrors.CodeQuotaExceeded,
		Message: message,
		Details: map[string]any{"usedBytes": used, "quotaBytes": q, "scope": scope},
	}
}

// check is the rule for a person (userID) or a guest (uuid.Nil) adding size
// bytes. The organization's total is checked first: when both refuse, the
// organization's words win, because a bigger personal quota would not help.
func check(ctx context.Context, q querier, orgID, userID uuid.UUID, filename string, size int64) error {
	if size < 0 {
		size = 0
	}
	defaultQuota, total, err := orgSettings(ctx, q, orgID)
	if err != nil {
		return err
	}
	if total != nil {
		o, err := orgUsed(ctx, q, orgID)
		if err != nil {
			return err
		}
		if !Fits(o, size, total) {
			return refusal(OrgRefusal(*total), o, total, "organization")
		}
	}
	if userID == uuid.Nil {
		return nil
	}
	own, _, err := personQuota(ctx, q, orgID, userID, defaultQuota)
	if err != nil {
		return err
	}
	if own == nil {
		return nil
	}
	used, err := usedBy(ctx, q, orgID, userID)
	if err != nil {
		return err
	}
	if !Fits(used, size, own) {
		return refusal(PersonRefusal(filename, size, used, *own), used, own, "person")
	}
	return nil
}

// Check is the check every upload path calls with the size the browser
// declares, before any bytes move.
func (s *Service) Check(ctx context.Context, orgID, userID uuid.UUID, filename string, size int64) error {
	return check(ctx, s.db, orgID, userID, filename, size)
}

// CheckGuest is the check for a guest's file: the organization's total only,
// since a guest's files count against nobody.
func (s *Service) CheckGuest(ctx context.Context, orgID uuid.UUID, filename string, size int64) error {
	return check(ctx, s.db, orgID, uuid.Nil, filename, size)
}

// CheckTx is the check with the size storage reports, inside the caller's
// transaction, which writes the row that makes the file count. It first takes
// a lock on the owner, held until that transaction ends, so two uploads
// recorded at once cannot both slip under the limit.
func (s *Service) CheckTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID, filename string, size int64) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('storage-owner:' || $1::text, 0))`, userID); err != nil {
		return fmt.Errorf("quota: lock owner: %w", err)
	}
	return check(ctx, tx, orgID, userID, filename, size)
}
