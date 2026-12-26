package mailbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
)

// The outbox jobs of the mailboxes, applied in order by mail setup's worker.
// Each brings the engine to what TeamUp's tables say, so each is safe to
// repeat.
const (
	// jobSync makes a mailbox's account, or brings its name and aliases to
	// its addresses, or removes it once the mailbox is closed.
	jobSync = "mailbox.sync"
	// jobRevokeAll revokes every app password of a mailbox (a leaver).
	jobRevokeAll = "mailbox.revoke_passwords"
	// jobRevoke revokes one app password.
	jobRevoke = "mailbox.revoke_password"
	// jobRoles keeps the role addresses (postmaster@ and the rest) on every
	// proved domain delivering to whoever manages mail.
	jobRoles = "mailbox.roles"
)

func (s *Service) applyJob(ctx context.Context, tx pgx.Tx, engine *mailhost.Client, j mailsetup.Job) error {
	if mine, err := s.applyListJob(ctx, tx, engine, j); mine {
		return err
	}
	var p struct {
		MailboxID uuid.UUID `json:"mailboxId"`
		EngineID  string    `json:"engineId"`
		UserID    uuid.UUID `json:"userId"`
	}
	if len(j.Payload) > 0 {
		if err := json.Unmarshal(j.Payload, &p); err != nil {
			return err
		}
	}
	switch j.Kind {
	case jobOutOfOffice:
		return s.applyOutOfOffice(ctx, tx, engine, p.UserID)
	case jobSync:
		return s.syncMailbox(ctx, tx, engine, p.MailboxID)
	case jobRevokeAll:
		var engineID *string
		if err := tx.QueryRow(ctx, `SELECT engine_id FROM mailboxes WHERE id = $1`, p.MailboxID).Scan(&engineID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		if engineID == nil {
			return nil
		}
		err := engine.RevokeAppPasswords(ctx, *engineID)
		if errors.Is(err, mailhost.ErrNotFound) {
			return nil
		}
		return err
	case jobRevoke:
		var engineID *string
		if err := tx.QueryRow(ctx, `SELECT engine_id FROM mailboxes WHERE id = $1`, p.MailboxID).Scan(&engineID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		if engineID == nil || p.EngineID == "" {
			return nil
		}
		return engine.DeleteAppPassword(ctx, *engineID, p.EngineID)
	case jobRoles:
		return s.syncRoles(ctx, tx, engine, j.OrgID)
	case jobLeaver:
		return s.applyLeaver(ctx, tx, engine, p.MailboxID)
	}
	return fmt.Errorf("mail: unknown mailbox job %q", j.Kind)
}

// accountName is what a mailbox's account is called when it has no main
// address of its own any more (a leaver's address given to somebody else):
// a name nobody is told, so its mail is kept but nothing new is addressed to
// it.
func accountName(mailboxID uuid.UUID) string {
	return "m-" + strings.ReplaceAll(mailboxID.String(), "-", "")
}

// syncMailbox brings a mailbox's account to its addresses: named after its
// main address on that address's domain, with its old addresses as aliases.
func (s *Service) syncMailbox(ctx context.Context, tx pgx.Tx, engine *mailhost.Client, mailboxID uuid.UUID) error {
	var (
		orgID    uuid.UUID
		kind     string
		state    string
		userID   *uuid.UUID
		engineID *string
		name     string
	)
	err := tx.QueryRow(ctx, `SELECT org_id, kind, state, user_id, engine_id, name FROM mailboxes WHERE id = $1 FOR UPDATE`, mailboxID).
		Scan(&orgID, &kind, &state, &userID, &engineID, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if state == "closed" {
		if engineID != nil {
			if err := engine.DeleteAccount(ctx, *engineID); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE mailboxes SET engine_id = NULL WHERE id = $1`, mailboxID)
		}
		return err
	}
	domains, err := mailsetup.ProvedDomains(ctx, tx, orgID)
	if err != nil {
		return err
	}
	engineOf := map[uuid.UUID]string{}
	primaryEngine := ""
	for _, d := range domains {
		engineOf[d.ID] = d.EngineID
		if d.Primary {
			primaryEngine = d.EngineID
		}
	}
	rows, err := tx.Query(ctx, `
		SELECT local_part, domain_id, kind FROM mail_addresses
		WHERE mailbox_id = $1 AND removed_at IS NULL AND released_at IS NULL
		ORDER BY kind <> 'main', created_at`, mailboxID)
	if err != nil {
		return err
	}
	spec := mailhost.AccountSpec{Name: accountName(mailboxID), DomainID: primaryEngine, Description: name}
	hasMain := false
	for rows.Next() {
		var local, kind string
		var domainID uuid.UUID
		if err := rows.Scan(&local, &domainID, &kind); err != nil {
			rows.Close()
			return err
		}
		de, ok := engineOf[domainID]
		if !ok || de == "" {
			rows.Close()
			return fmt.Errorf("mail: the engine does not have the domain of %s yet", local)
		}
		if kind == "main" && !hasMain {
			spec.Name, spec.DomainID, hasMain = local, de, true
			continue
		}
		spec.Aliases = append(spec.Aliases, mailhost.Alias{Name: local, DomainID: de})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if spec.DomainID == "" {
		return fmt.Errorf("mail: the engine does not have the primary domain yet")
	}
	if engineID != nil {
		err := engine.SetAddresses(ctx, *engineID, spec.Name, spec.DomainID, spec.Aliases)
		if err == nil {
			// A renamed shared inbox, or person, is shown by its new name.
			return engine.SetDescription(ctx, *engineID, name)
		}
		if !errors.Is(err, mailhost.ErrNotFound) {
			return err
		}
		// Gone from the engine behind TeamUp's back: made again below.
	}
	if kind == "personal" && userID != nil && s.quota != nil {
		if spec.MaxDiskBytes, err = s.quota.MailRoom(ctx, orgID, *userID); err != nil {
			return err
		}
	}
	// An account made before a crash lost its id is taken back.
	acc, err := engine.AccountAt(ctx, spec.Name, spec.DomainID)
	if errors.Is(err, mailhost.ErrNotFound) {
		acc, err = engine.MakeAccount(ctx, spec)
	} else if err == nil {
		err = engine.SetAddresses(ctx, acc.ID, spec.Name, spec.DomainID, spec.Aliases)
		if err == nil {
			err = engine.SetDiskQuota(ctx, acc.ID, spec.MaxDiskBytes)
		}
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE mailboxes SET engine_id = $2 WHERE id = $1`, mailboxID, acc.ID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO mail_usage (mailbox_id, org_id, engine_quota_bytes, engine_quota_known) VALUES ($1, $2, $3, TRUE)
		ON CONFLICT (mailbox_id) DO UPDATE SET engine_quota_bytes = EXCLUDED.engine_quota_bytes, engine_quota_known = TRUE`,
		mailboxID, orgID, spec.MaxDiskBytes)
	return err
}

// roleRecipients is the main address of everybody active who manages mail
// and has a mailbox.
func roleRecipients(ctx context.Context, q mailsetup.Querier, orgID uuid.UUID) ([]string, error) {
	rows, err := q.Query(ctx, `
		SELECT DISTINCT a.address FROM users u
		JOIN user_roles ur ON ur.user_id = u.id
		JOIN roles r ON r.id = ur.role_id
		JOIN mailboxes mb ON mb.user_id = u.id AND mb.kind = 'personal' AND mb.state = 'active'
		JOIN mail_addresses a ON a.mailbox_id = mb.id AND a.kind = 'main' AND a.removed_at IS NULL AND a.released_at IS NULL
		WHERE u.org_id = $1 AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE)
		  AND (r.permissions ? 'mail.manage' OR r.permissions ? '*')
		ORDER BY a.address`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// syncRoles keeps one mailing list per role name (but noreply, which is its
// own account) on every proved domain, delivering to whoever manages mail,
// while mailboxes are on; otherwise none.
func (s *Service) syncRoles(ctx context.Context, tx pgx.Tx, engine *mailhost.Client, orgID uuid.UUID) error {
	settings, err := mailsetup.ReadSettings(ctx, tx, orgID)
	if err != nil {
		return err
	}
	var recipients []string
	if settings.MailboxesOn {
		if recipients, err = roleRecipients(ctx, tx, orgID); err != nil {
			return err
		}
	}
	domains, err := mailsetup.ProvedDomains(ctx, tx, orgID)
	if err != nil {
		return err
	}
	lists, err := engine.MailingLists(ctx)
	if err != nil {
		return err
	}
	for _, d := range domains {
		if d.EngineID == "" {
			continue
		}
		for _, role := range RoleNames {
			if role == "noreply" {
				continue
			}
			i := slices.IndexFunc(lists, func(l mailhost.ListRef) bool { return l.Name == role && l.DomainID == d.EngineID })
			switch {
			case len(recipients) == 0 && i >= 0:
				if err := engine.DeleteMailingList(ctx, lists[i].ID); err != nil {
					return err
				}
			case len(recipients) == 0:
			case i < 0:
				if _, err := engine.CreateMailingList(ctx, mailhost.MailingList{Name: role, DomainID: d.EngineID, Recipients: recipients}); err != nil {
					return fmt.Errorf("make %s@%s: %w", role, d.Name, err)
				}
			case !slices.Equal(lists[i].Recipients, recipients):
				if err := engine.SetRecipients(ctx, lists[i].ID, recipients); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
