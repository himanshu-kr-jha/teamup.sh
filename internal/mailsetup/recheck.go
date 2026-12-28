package mailsetup

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// The daily recheck (spec, "Daily recheck"): once a day at 06:00 in the
// organization's time zone every verified domain is checked. A record that
// was OK and fails starts a failing run; when it fails again on a check an
// hour or more later, every holder of mail.manage is told once. They are told
// again only after the record has been OK again.

// recheckHour is the local hour of the daily recheck.
const recheckHour = 6

// followUp is how long after a first failure the second check comes.
const followUp = time.Hour

// NotificationKind is the kind of the recheck's notification.
const NotificationKind = "mail_dns"

// RecheckMessage is the notification for a record that stopped working,
// title and body: "The DKIM record for example.com has stopped working, so
// mail from it may go to spam. Open Mail settings to see what changed."
func RecheckMessage(record, domain string) (title, body string) {
	if record == "bimi" {
		// The logo is extra: without it mail still arrives as before.
		return fmt.Sprintf("The BIMI record for %s has stopped working, so your logo may no longer show in recipients' inboxes.", domain),
			"Open Mail settings to see what changed."
	}
	return fmt.Sprintf("The %s record for %s has stopped working, so mail from it may go to spam.", RecordName(record), domain),
		"Open Mail settings to see what changed."
}

// orgZone is the organization's time zone: its owner's, or UTC.
func (s *Service) orgZone(ctx context.Context, orgID uuid.UUID) *time.Location {
	var zone *string
	_ = s.db.QueryRow(ctx, `
		SELECT u.timezone FROM users u
		JOIN user_roles ur ON ur.user_id = u.id
		JOIN roles r ON r.id = ur.role_id AND r.name = 'owner' AND r.is_system
		WHERE u.org_id = $1 AND u.deleted_at IS NULL
		ORDER BY u.created_at LIMIT 1`, orgID).Scan(&zone)
	if zone != nil {
		if loc, err := time.LoadLocation(*zone); err == nil {
			return loc
		}
	}
	return time.UTC
}

// Recheck checks every verified domain that is due: its daily check, or the
// follow-up of a failing run; and tells administrators about a record that
// failed twice in a row.
func (s *Service) Recheck(ctx context.Context) error {
	if !s.Installed() {
		return nil
	}
	now := s.Now()
	rows, err := s.db.Query(ctx, `
		SELECT d.id, d.org_id,
		       (SELECT min(checked_at) FROM mail_dns_checks c WHERE c.domain_id = d.id),
		       EXISTS (SELECT 1 FROM mail_dns_checks c WHERE c.domain_id = d.id
		               AND c.failing_since IS NOT NULL AND c.told_admins_at IS NULL AND c.checked_at <= $1)
		FROM mail_domains d
		WHERE d.verified_at IS NOT NULL AND d.removed_at IS NULL`, now.Add(-followUp))
	if err != nil {
		return err
	}
	type due struct {
		id, org  uuid.UUID
		oldest   *time.Time
		followUp bool
	}
	var all []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.org, &d.oldest, &d.followUp); err != nil {
			rows.Close()
			return err
		}
		all = append(all, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range all {
		local := now.In(s.orgZone(ctx, d.org))
		dailyAt := time.Date(local.Year(), local.Month(), local.Day(), recheckHour, 0, 0, 0, local.Location())
		daily := !local.Before(dailyAt) && (d.oldest == nil || d.oldest.Before(dailyAt))
		if !daily && !d.followUp {
			continue
		}
		dom, err := s.domain(ctx, s.db, d.org, d.id)
		if err != nil {
			return err
		}
		if _, err := s.runDomainChecks(ctx, dom); err != nil {
			return err
		}
		if err := s.tellAdmins(ctx, dom); err != nil {
			return err
		}
	}
	return nil
}

// tellAdmins notifies every holder of mail.manage once about each record of
// a domain whose failing run has lasted past the follow-up check.
func (s *Service) tellAdmins(ctx context.Context, d *Domain) error {
	rows, err := s.db.Query(ctx, `
		UPDATE mail_dns_checks SET told_admins_at = $2
		WHERE domain_id = $1 AND failing_since IS NOT NULL AND told_admins_at IS NULL
		  AND state IN ('missing', 'wrong') AND checked_at - failing_since >= $3::interval
		RETURNING record`, d.ID, s.Now(), fmt.Sprintf("%d seconds", int(followUp.Seconds())))
	if err != nil {
		return err
	}
	var records []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			rows.Close()
			return err
		}
		records = append(records, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(records) == 0 {
		return err
	}
	admins, err := s.mailAdmins(ctx, d.orgID)
	if err != nil {
		return err
	}
	if s.notifier == nil || len(admins) == 0 {
		return nil
	}
	for _, rec := range records {
		title, body := RecheckMessage(rec, d.Name)
		if err := s.notifier.NotifyMany(ctx, d.orgID, admins, NotificationKind, title, body,
			map[string]any{"domainId": d.ID.String(), "record": rec, "url": "/admin?tab=mail"}); err != nil {
			return err
		}
	}
	return nil
}

// mailAdmins is everybody in the organization holding mail.manage.
func (s *Service) mailAdmins(ctx context.Context, orgID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT u.id FROM users u
		JOIN user_roles ur ON ur.user_id = u.id
		JOIN roles r ON r.id = ur.role_id
		WHERE u.org_id = $1 AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE)
		  AND (r.permissions ? 'mail.manage' OR r.permissions ? '*')`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
