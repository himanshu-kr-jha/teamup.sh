package mailbox

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailsetup"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// holder is who an address belongs to while it is live or reserved.
type holder struct {
	addressID uuid.UUID
	mailboxID *uuid.UUID
	kind      string
	removed   bool
	// mailboxState is "" for an address on no mailbox.
	mailboxState string
	name         string
}

// live says whether the address delivers into an active mailbox as its main
// address: the one kind of address that is never given to somebody else.
func (h holder) live() bool {
	return h.kind == "main" && !h.removed && h.mailboxState == "active"
}

// holderOf is who holds address now, or nil when it is free.
func holderOf(ctx context.Context, q mailsetup.Querier, address string) (*holder, error) {
	h := &holder{}
	var mbState, name *string
	err := q.QueryRow(ctx, `
		SELECT a.id, a.mailbox_id, a.kind, a.removed_at IS NOT NULL, mb.state,
		       COALESCE(u.name, mb.name)
		FROM mail_addresses a
		LEFT JOIN mailboxes mb ON mb.id = a.mailbox_id
		LEFT JOIN users u ON u.id = mb.user_id
		WHERE a.address = $1 AND a.released_at IS NULL`, address).
		Scan(&h.addressID, &h.mailboxID, &h.kind, &h.removed, &mbState, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if mbState != nil {
		h.mailboxState = *mbState
	}
	if name != nil {
		h.name = *name
	}
	return h, nil
}

// clash is the refusal of address because of who holds it: taken by a
// person whose main address it is, or reserved (used before) otherwise.
func clash(address string, h *holder) (sentence string, reserved bool) {
	if !h.removed && (h.kind == "alias" || h.kind == "team") {
		return fmt.Sprintf("%s is already an alias or a team address. Delete that first.", address), false
	}
	if h.live() {
		name := h.name
		if name == "" {
			name = "somebody else"
		}
		return SentenceTaken(address, name), false
	}
	return SentenceReserved(address), true
}

// release gives up a reserved address inside tx, so it can be given to
// somebody else: the mailbox it was on stops receiving at it, and the
// administrator who agreed is written in the audit.
func (s *Service) release(ctx context.Context, tx pgx.Tx, orgID, actor uuid.UUID, h *holder, address string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE mail_addresses SET released_at = NOW(), released_by = $2, removed_at = COALESCE(removed_at, NOW())
		WHERE id = $1`, h.addressID, actor); err != nil {
		return err
	}
	if h.mailboxID != nil {
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, h.mailboxID, map[string]any{"mailboxId": *h.mailboxID}); err != nil {
			return err
		}
	}
	return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.address_released", ResourceType: "mail",
		ResourceID: &h.addressID, Old: map[string]any{"address": address, "kind": h.kind, "holder": h.name}})
}

// ChangeResult is PUT /api/mail/admin/people/:id/address.
type ChangeResult struct {
	Address string `json:"address"`
	Old     string `json:"old"`
}

// ChangeAddress gives a person a new main address. The old one becomes an
// old address on the same mailbox, still delivering, forever. An address used
// before is given only with confirm, and then audited as released.
func (s *Service) ChangeAddress(ctx context.Context, orgID, actor, userID uuid.UUID, localPart string, domainID uuid.UUID, confirm bool) (*ChangeResult, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	local := strings.ToLower(strings.TrimSpace(localPart))
	if why := CheckLocalPart(local); why != "" {
		return nil, apperrors.Field(apperrors.CodeValidation, "localPart", why)
	}
	out := &ChangeResult{}
	var moved switched
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if err := mailsetup.EnsureSettingsRow(ctx, tx, orgID); err != nil {
			return err
		}
		settings, err := mailsetup.ReadSettings(ctx, tx, orgID)
		if err != nil {
			return err
		}
		if !settings.MailboxesOn {
			return refuse("Turn on mailboxes first.")
		}
		var mailboxID uuid.UUID
		err = tx.QueryRow(ctx, `
			SELECT mb.id FROM mailboxes mb JOIN users u ON u.id = mb.user_id
			WHERE mb.org_id = $1 AND mb.user_id = $2 AND mb.kind = 'personal' AND mb.state = 'active'
			FOR UPDATE OF mb`, orgID, userID).Scan(&mailboxID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(apperrors.CodeNotFound, SentenceNotPerson)
		}
		if err != nil {
			return err
		}
		domains, err := mailsetup.ProvedDomains(ctx, tx, orgID)
		if err != nil {
			return err
		}
		var domain *mailsetup.DomainRef
		for i := range domains {
			if domains[i].ID == domainID {
				domain = &domains[i]
			}
		}
		if domain == nil {
			return apperrors.Field(apperrors.CodeValidation, "domainId", "Choose one of your proved domains.")
		}
		address := local + "@" + domain.Name
		var oldID uuid.UUID
		if err := tx.QueryRow(ctx, `
			SELECT id, address FROM mail_addresses
			WHERE mailbox_id = $1 AND kind = 'main' AND removed_at IS NULL AND released_at IS NULL`, mailboxID).Scan(&oldID, &out.Old); err != nil {
			return fmt.Errorf("read the main address: %w", err)
		}
		out.Address = address
		if address == out.Old {
			return nil
		}
		// A work address is never somebody else's email (stage 9).
		sentence, err := emailClash(ctx, tx, orgID, userID, address)
		if err != nil {
			return err
		}
		if sentence != "" {
			return apperrors.Field(apperrors.CodeConflict, "localPart", sentence)
		}
		h, err := holderOf(ctx, tx, address)
		if err != nil {
			return err
		}
		switch {
		case h != nil && h.mailboxID != nil && *h.mailboxID == mailboxID:
			// One of their own old addresses becomes the main one again.
			if _, err := tx.Exec(ctx, `UPDATE mail_addresses SET kind = 'main', removed_at = NULL WHERE id = $1`, h.addressID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE mail_addresses SET kind = 'old' WHERE id = $1`, oldID); err != nil {
				return err
			}
		default:
			if h != nil {
				sentence, reserved := clash(address, h)
				if !reserved || !confirm {
					e := apperrors.Field(apperrors.CodeConflict, "localPart", sentence)
					e.Details = map[string]any{"reserved": reserved}
					return e
				}
				if err := s.release(ctx, tx, orgID, actor, h, address); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE mail_addresses SET kind = 'old' WHERE id = $1`, oldID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO mail_addresses (org_id, domain_id, local_part, address, kind, mailbox_id, created_by)
				VALUES ($1, $2, $3, $4, 'main', $5, $6)`, orgID, domain.ID, local, address, mailboxID, actor); err != nil {
				if isUnique(err) {
					return apperrors.Field(apperrors.CodeConflict, "localPart", SentenceReserved(address))
				}
				return err
			}
		}
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, &mailboxID, map[string]any{"mailboxId": mailboxID}); err != nil {
			return err
		}
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobRoles, nil, map[string]any{}); err != nil {
			return err
		}
		// An alias or a team address that lists this person names their new
		// main address.
		if err := refreshPeopleTx(ctx, tx, orgID); err != nil {
			return err
		}
		if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.address_changed", ResourceType: "mail",
			ResourceID: &mailboxID, Old: map[string]string{"address": out.Old}, New: map[string]string{"address": address, "user": userID.String()}}); err != nil {
			return err
		}
		// They sign in with the new address from now on (stage 9).
		var active bool
		if err := tx.QueryRow(ctx, `SELECT COALESCE(name, ''), email, COALESCE(is_active, TRUE) FROM users WHERE id = $1`, userID).
			Scan(&moved.name, &moved.personal, &active); err != nil {
			return err
		}
		if !active {
			return nil
		}
		moved.userID, moved.work, moved.old = userID, address, out.Old
		return writeSwitch(ctx, tx, orgID, actor, userID, out.Old, address, reasonAddress)
	})
	if err != nil {
		return nil, err
	}
	s.runSoon(ctx)
	if moved.work != "" {
		s.tell(orgID, []switched{moved}, false)
	}
	return out, nil
}

// Release gives up a reserved address with the administrator's agreement,
// so it can be given to somebody else.
func (s *Service) Release(ctx context.Context, orgID, actor, addressID uuid.UUID, confirm bool) error {
	if !s.Installed() {
		return errNotInstalled
	}
	if !confirm {
		return refuse("Tick the box to give this address to somebody else.")
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var address string
		err := tx.QueryRow(ctx, `SELECT address FROM mail_addresses WHERE id = $1 AND org_id = $2 AND released_at IS NULL FOR UPDATE`, addressID, orgID).Scan(&address)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(apperrors.CodeNotFound, "That address was not found.")
		}
		if err != nil {
			return err
		}
		h, err := holderOf(ctx, tx, address)
		if err != nil {
			return err
		}
		if h == nil {
			return nil
		}
		if h.live() {
			return conflict(fmt.Sprintf("%s is %s's address now. Give them another one first.", address, h.name))
		}
		if !h.removed && (h.kind == "alias" || h.kind == "team") {
			return conflict(fmt.Sprintf("%s is an alias or a team address now. Delete that first.", address))
		}
		// The engine stops refusing mail to it once it is let go: a deleted
		// team's, or a leaver's whose mail was stopped.
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobRetired, nil, map[string]any{"remove": []string{address}}); err != nil {
			return err
		}
		return s.release(ctx, tx, orgID, actor, h, address)
	})
	if err != nil {
		return err
	}
	s.runSoon(ctx)
	return nil
}

// AddressRow is one address on the administrator's list.
type AddressRow struct {
	ID        uuid.UUID  `json:"id"`
	Address   string     `json:"address"`
	Kind      string     `json:"kind"`
	MailboxID *uuid.UUID `json:"mailboxId"`
	UserID    *uuid.UUID `json:"userId"`
	Name      string     `json:"name"`
	// Reserved is an address used before that nobody receives at as their
	// main address: it is given to somebody else only with confirm.
	Reserved bool   `json:"reserved"`
	State    string `json:"state"`
}

// Addresses is every live or reserved address of the organization, matching
// q in the address or the person's name when q is not empty.
func (s *Service) Addresses(ctx context.Context, orgID uuid.UUID, q string) ([]AddressRow, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	rows, err := s.db.Query(ctx, `
		SELECT a.id, a.address, a.kind, a.mailbox_id, mb.user_id, COALESCE(u.name, mb.name, ''),
		       a.removed_at IS NOT NULL, COALESCE(mb.state, '')
		FROM mail_addresses a
		LEFT JOIN mailboxes mb ON mb.id = a.mailbox_id
		LEFT JOIN users u ON u.id = mb.user_id
		WHERE a.org_id = $1 AND a.released_at IS NULL
		  AND ($2 = '' OR a.address ILIKE '%' || $2 || '%' OR COALESCE(u.name, mb.name, '') ILIKE '%' || $2 || '%')
		ORDER BY lower(COALESCE(u.name, mb.name, '')), a.kind <> 'main', a.address`, orgID, strings.TrimSpace(q))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AddressRow{}
	for rows.Next() {
		var r AddressRow
		var removed bool
		if err := rows.Scan(&r.ID, &r.Address, &r.Kind, &r.MailboxID, &r.UserID, &r.Name, &removed, &r.State); err != nil {
			return nil, err
		}
		h := holder{kind: r.Kind, removed: removed, mailboxState: r.State}
		r.Reserved = !h.live()
		out = append(out, r)
	}
	return out, rows.Err()
}

// MailboxRow is one person's mailbox on the administrator's list.
type MailboxRow struct {
	ID        uuid.UUID  `json:"id"`
	UserID    *uuid.UUID `json:"userId"`
	Name      string     `json:"name"`
	Address   string     `json:"address"`
	DomainID  *uuid.UUID `json:"domainId"`
	UsedBytes int64      `json:"usedBytes"`
	State     string     `json:"state"`
	// InEngine is whether the engine has made the account yet; until then
	// the screen says "Waiting for the mail server".
	InEngine bool `json:"inEngine"`
}

// Mailboxes is every person's mailbox, by name, matching q in the name or
// the address when q is not empty.
func (s *Service) Mailboxes(ctx context.Context, orgID uuid.UUID, q string) ([]MailboxRow, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	rows, err := s.db.Query(ctx, `
		SELECT mb.id, mb.user_id, COALESCE(u.name, mb.name), COALESCE(a.address, ''), a.domain_id,
		       COALESCE(mu.bytes, 0), mb.state, mb.engine_id IS NOT NULL
		FROM mailboxes mb
		LEFT JOIN users u ON u.id = mb.user_id
		LEFT JOIN mail_addresses a ON a.mailbox_id = mb.id AND a.kind = 'main' AND a.removed_at IS NULL AND a.released_at IS NULL
		LEFT JOIN mail_usage mu ON mu.mailbox_id = mb.id
		WHERE mb.org_id = $1 AND mb.kind = 'personal' AND mb.state <> 'closed'
		  AND ($2 = '' OR COALESCE(u.name, mb.name) ILIKE '%' || $2 || '%' OR COALESCE(a.address, '') ILIKE '%' || $2 || '%')
		ORDER BY mb.state, lower(COALESCE(u.name, mb.name)), mb.id`, orgID, strings.TrimSpace(q))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MailboxRow{}
	for rows.Next() {
		var r MailboxRow
		if err := rows.Scan(&r.ID, &r.UserID, &r.Name, &r.Address, &r.DomainID, &r.UsedBytes, &r.State, &r.InEngine); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
