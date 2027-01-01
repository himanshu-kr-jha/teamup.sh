package mailbox

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailsetup"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Shared inboxes (spec section 5): a mailbox of kind shared, made by whoever
// manages mail with a name and an address, whose account in the engine has
// no credentials of its own (nobody signs in to it, and it is shared with
// nobody in the engine, so no mail app ever shows it). TeamUp alone decides
// who uses it, through mail_inbox_grants: people or teams, each "read" (read,
// archive, mark, move) or "reply" (also write and send as its address). A
// team grant follows the team's direct members and its manager at the time,
// read on every request, as Drive's team folders do. What it stores counts in
// the organization's total only (internal/quota).

// Grant roles.
const (
	RoleRead  = "read"
	RoleReply = "reply"
)

// Sentences of the shared inboxes.
const (
	SentenceSharedNotFound = "That shared inbox was not found."
	SentenceNameShared     = "Name the inbox."
	SentenceBadGrantRole   = "Choose read or reply for each grant."
	SentenceGrantNobody    = "Each grant names one person or one team."
	SentenceGrantNotFound  = "A person or team in the grants was not found."
	SentenceOnlySharedKept = "Only a shared inbox can be watched or marked handled."
)

var errSharedNotFound = apperrors.New(apperrors.CodeNotFound, SentenceSharedNotFound)

// SentenceCannotSendFrom refuses writing from a shared inbox the caller may
// only read.
func SentenceCannotSendFrom(name string) string {
	return "You can read " + name + " but not reply from it."
}

// SentenceCannotDeleteFrom refuses deleting for good from a shared inbox the
// caller may only read.
func SentenceCannotDeleteFrom(name string) string {
	return "You can read " + name + " but not delete from it."
}

// Grant is who may use a shared inbox: one person or one team, and how.
type Grant struct {
	UserID *uuid.UUID `json:"userId,omitempty"`
	TeamID *uuid.UUID `json:"teamId,omitempty"`
	Role   string     `json:"role"`
	// Name is the person's or the team's name, in answers.
	Name string `json:"name,omitempty"`
}

// SharedInbox is a shared inbox on the administrator's list.
type SharedInbox struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Address   string    `json:"address"`
	Grants    []Grant   `json:"grants"`
	UsedBytes int64     `json:"usedBytes"`
	// InEngine is whether the engine has made its account yet.
	InEngine bool `json:"inEngine"`
}

// SharedInput makes a shared inbox.
type SharedInput struct {
	Name      string    `json:"name"`
	LocalPart string    `json:"localPart"`
	DomainID  uuid.UUID `json:"domainId"`
}

func cleanName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	switch {
	case name == "":
		return "", apperrors.Field(apperrors.CodeValidation, "name", SentenceNameShared)
	case len([]rune(name)) > 100:
		return "", apperrors.Field(apperrors.CodeValidation, "name", "The name can be at most 100 characters.")
	}
	return name, nil
}

// MakeShared makes a shared inbox with its address; the outbox makes its
// account in the engine, at once when the engine answers.
func (s *Service) MakeShared(ctx context.Context, orgID, actor uuid.UUID, in SharedInput) (*SharedInbox, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	name, err := cleanName(in.Name)
	if err != nil {
		return nil, err
	}
	local := strings.ToLower(strings.TrimSpace(in.LocalPart))
	if why := CheckLocalPart(local); why != "" {
		return nil, apperrors.Field(apperrors.CodeValidation, "localPart", why)
	}
	var id uuid.UUID
	err = s.inTx(ctx, func(tx pgx.Tx) error {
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
		domains, err := mailsetup.ProvedDomains(ctx, tx, orgID)
		if err != nil {
			return err
		}
		var domain *mailsetup.DomainRef
		for i := range domains {
			if domains[i].ID == in.DomainID {
				domain = &domains[i]
			}
		}
		if domain == nil {
			return apperrors.Field(apperrors.CodeValidation, "domainId", "Choose one of your proved domains.")
		}
		address := local + "@" + domain.Name
		h, err := holderOf(ctx, tx, address)
		if err != nil {
			return err
		}
		if h != nil {
			sentence, reserved := clash(address, h)
			e := apperrors.Field(apperrors.CodeConflict, "localPart", sentence)
			e.Details = map[string]any{"reserved": reserved}
			return e
		}
		// Nor anybody's email (stage 9): their reset links would reach this inbox.
		if sentence, err := emailClash(ctx, tx, orgID, uuid.Nil, address); err != nil {
			return err
		} else if sentence != "" {
			return apperrors.Field(apperrors.CodeConflict, "localPart", sentence)
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO mailboxes (org_id, kind, name) VALUES ($1, 'shared', $2) RETURNING id`, orgID, name).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO mail_addresses (org_id, domain_id, local_part, address, kind, mailbox_id, created_by)
			VALUES ($1, $2, $3, $4, 'main', $5, $6)`, orgID, domain.ID, local, address, id, actor); err != nil {
			if isUnique(err) {
				return apperrors.Field(apperrors.CodeConflict, "localPart", SentenceReserved(address))
			}
			return err
		}
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, &id, map[string]any{"mailboxId": id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.shared_made", ResourceType: "mail",
			ResourceID: &id, New: map[string]string{"name": name, "address": address}})
	})
	if err != nil {
		return nil, err
	}
	s.runSoon(ctx)
	return s.sharedOne(ctx, orgID, id)
}

// SharedInboxes is the organization's shared inboxes, by name, with their
// grants.
func (s *Service) SharedInboxes(ctx context.Context, orgID uuid.UUID) ([]SharedInbox, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	return s.sharedList(ctx, orgID, nil)
}

func (s *Service) sharedOne(ctx context.Context, orgID, id uuid.UUID) (*SharedInbox, error) {
	list, err := s.sharedList(ctx, orgID, &id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errSharedNotFound
	}
	return &list[0], nil
}

func (s *Service) sharedList(ctx context.Context, orgID uuid.UUID, only *uuid.UUID) ([]SharedInbox, error) {
	rows, err := s.db.Query(ctx, `
		SELECT mb.id, mb.name, `+mainAddressOf+`, COALESCE(mu.bytes, 0), mb.engine_id IS NOT NULL
		FROM mailboxes mb LEFT JOIN mail_usage mu ON mu.mailbox_id = mb.id
		WHERE mb.org_id = $1 AND mb.kind = 'shared' AND mb.state = 'active' AND ($2::uuid IS NULL OR mb.id = $2)
		ORDER BY lower(mb.name), mb.created_at`, orgID, only)
	if err != nil {
		return nil, err
	}
	out := []SharedInbox{}
	index := map[uuid.UUID]int{}
	for rows.Next() {
		var si SharedInbox
		if err := rows.Scan(&si.ID, &si.Name, &si.Address, &si.UsedBytes, &si.InEngine); err != nil {
			rows.Close()
			return nil, err
		}
		si.Grants = []Grant{}
		index[si.ID] = len(out)
		out = append(out, si)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	ids := make([]uuid.UUID, 0, len(out))
	for _, si := range out {
		ids = append(ids, si.ID)
	}
	grows, err := s.db.Query(ctx, `
		SELECT g.mailbox_id, g.user_id, g.team_id, g.role, COALESCE(u.name, t.name, '')
		FROM mail_inbox_grants g
		LEFT JOIN users u ON u.id = g.user_id
		LEFT JOIN teams t ON t.id = g.team_id
		WHERE g.mailbox_id = ANY($1)
		ORDER BY g.team_id IS NULL, lower(COALESCE(u.name, t.name, '')), g.created_at`, ids)
	if err != nil {
		return nil, err
	}
	defer grows.Close()
	for grows.Next() {
		var box uuid.UUID
		var g Grant
		if err := grows.Scan(&box, &g.UserID, &g.TeamID, &g.Role, &g.Name); err != nil {
			return nil, err
		}
		i := index[box]
		out[i].Grants = append(out[i].Grants, g)
	}
	return out, grows.Err()
}

// mainAddressOf is the SQL of mailbox mb's main address, "" when it has none.
const mainAddressOf = `COALESCE((SELECT a.address FROM mail_addresses a WHERE a.mailbox_id = mb.id AND a.kind = 'main'
	AND a.removed_at IS NULL AND a.released_at IS NULL LIMIT 1), '')`

// lockShared locks a shared inbox of the organization in tx and answers its
// name.
func lockShared(ctx context.Context, tx pgx.Tx, orgID, id uuid.UUID) (string, error) {
	var name string
	err := tx.QueryRow(ctx, `
		SELECT name FROM mailboxes WHERE id = $1 AND org_id = $2 AND kind = 'shared' AND state = 'active' FOR UPDATE`,
		id, orgID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errSharedNotFound
	}
	return name, err
}

// ChangeShared renames a shared inbox; the outbox describes the engine's
// account by the new name too.
func (s *Service) ChangeShared(ctx context.Context, orgID, actor, id uuid.UUID, name string) (*SharedInbox, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	name, err := cleanName(name)
	if err != nil {
		return nil, err
	}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		old, err := lockShared(ctx, tx, orgID, id)
		if err != nil {
			return err
		}
		if old == name {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE mailboxes SET name = $2 WHERE id = $1`, id, name); err != nil {
			return err
		}
		// The engine's account is described by the name too.
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, &id, map[string]any{"mailboxId": id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.shared_changed", ResourceType: "mail",
			ResourceID: &id, Old: map[string]string{"name": old}, New: map[string]string{"name": name}})
	})
	if err != nil {
		return nil, err
	}
	s.runSoon(ctx)
	return s.sharedOne(ctx, orgID, id)
}

// RemoveShared closes a shared inbox: nobody uses it any more, its account
// and the mail in it go from the engine, and its address stays reserved, so
// it is given to somebody else only with the administrator's agreement.
func (s *Service) RemoveShared(ctx context.Context, orgID, actor, id uuid.UUID) error {
	if !s.Installed() {
		return errNotInstalled
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		name, err := lockShared(ctx, tx, orgID, id)
		if err != nil {
			return err
		}
		var address string
		if err := tx.QueryRow(ctx, `SELECT `+mainAddressOf+` FROM mailboxes mb WHERE mb.id = $1`, id).Scan(&address); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE mailboxes SET state = 'closed' WHERE id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE mail_addresses SET removed_at = COALESCE(removed_at, NOW()) WHERE mailbox_id = $1 AND released_at IS NULL`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mail_inbox_grants WHERE mailbox_id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mail_inbox_watchers WHERE mailbox_id = $1`, id); err != nil {
			return err
		}
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, &id, map[string]any{"mailboxId": id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.shared_removed", ResourceType: "mail",
			ResourceID: &id, Old: map[string]string{"name": name, "address": address}})
	})
	if err != nil {
		return err
	}
	s.runSoon(ctx)
	return nil
}

// SetGrants replaces who may use a shared inbox. Each grant names one active
// person or one team of the organization that is not deleted; a person or
// team named twice keeps the last role given.
func (s *Service) SetGrants(ctx context.Context, orgID, actor, id uuid.UUID, grants []Grant) (*SharedInbox, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	type key struct {
		user, team uuid.UUID
	}
	byKey := map[key]string{}
	order := []key{}
	for _, g := range grants {
		if g.Role != RoleRead && g.Role != RoleReply {
			return nil, apperrors.Field(apperrors.CodeValidation, "grants", SentenceBadGrantRole)
		}
		if (g.UserID == nil) == (g.TeamID == nil) {
			return nil, apperrors.Field(apperrors.CodeValidation, "grants", SentenceGrantNobody)
		}
		var k key
		if g.UserID != nil {
			k.user = *g.UserID
		} else {
			k.team = *g.TeamID
		}
		if _, seen := byKey[k]; !seen {
			order = append(order, k)
		}
		byKey[k] = g.Role
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		if _, err := lockShared(ctx, tx, orgID, id); err != nil {
			return err
		}
		before, err := grantSummary(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM mail_inbox_grants WHERE mailbox_id = $1`, id); err != nil {
			return err
		}
		for _, k := range order {
			var ok bool
			if k.user != uuid.Nil {
				err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND org_id = $2
					AND deleted_at IS NULL AND COALESCE(is_active, TRUE))`, k.user, orgID).Scan(&ok)
			} else {
				err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM teams WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL)`,
					k.team, orgID).Scan(&ok)
			}
			if err != nil {
				return err
			}
			if !ok {
				return apperrors.Field(apperrors.CodeValidation, "grants", SentenceGrantNotFound)
			}
			var user, team *uuid.UUID
			if k.user != uuid.Nil {
				u := k.user
				user = &u
			} else {
				t := k.team
				team = &t
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO mail_inbox_grants (org_id, mailbox_id, user_id, team_id, role, granted_by)
				VALUES ($1, $2, $3, $4, $5, $6)`, orgID, id, user, team, byKey[k], actor); err != nil {
				return err
			}
		}
		after, err := grantSummary(ctx, tx, id)
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.shared_grants_changed", ResourceType: "mail",
			ResourceID: &id, Old: map[string]any{"grants": before}, New: map[string]any{"grants": after}})
	})
	if err != nil {
		return nil, err
	}
	return s.sharedOne(ctx, orgID, id)
}

// grantSummary is a shared inbox's grants as the audit keeps them.
func grantSummary(ctx context.Context, tx pgx.Tx, id uuid.UUID) ([]map[string]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT COALESCE(g.user_id::text, ''), COALESCE(g.team_id::text, ''), g.role
		FROM mail_inbox_grants g WHERE g.mailbox_id = $1 ORDER BY g.created_at, g.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var user, team, role string
		if err := rows.Scan(&user, &team, &role); err != nil {
			return nil, err
		}
		g := map[string]string{"role": role}
		if user != "" {
			g["userId"] = user
		}
		if team != "" {
			g["teamId"] = team
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Watch switches "Notify me about new mail here" on or off for the caller in
// a shared inbox they may open.
func (s *Service) Watch(ctx context.Context, orgID, userID, mailboxID uuid.UUID, on bool) error {
	o, err := s.Open(ctx, orgID, userID, mailboxID, PurposeRead)
	if err != nil {
		return err
	}
	if o.Kind != KindShared {
		return refuse(SentenceOnlySharedKept)
	}
	if on {
		_, err = s.db.Exec(ctx, `INSERT INTO mail_inbox_watchers (mailbox_id, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, mailboxID, userID)
	} else {
		_, err = s.db.Exec(ctx, `DELETE FROM mail_inbox_watchers WHERE mailbox_id = $1 AND user_id = $2`, mailboxID, userID)
	}
	return err
}

// sharedPeople is who may open a shared inbox now (its readers, who see new
// mail arrive on their screens) and which of them watch it (who are
// notified).
func (s *Service) sharedPeople(ctx context.Context, mailboxID uuid.UUID) (readers, watchers []uuid.UUID, err error) {
	rows, err := s.db.Query(ctx, `
		SELECT u.id, EXISTS (SELECT 1 FROM mail_inbox_watchers w WHERE w.mailbox_id = mb.id AND w.user_id = u.id)
		FROM mailboxes mb JOIN users u ON u.org_id = mb.org_id
		WHERE mb.id = $1 AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE)
		  AND `+fmtRank("u.id")+` > 0
		ORDER BY u.id`, mailboxID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var watching bool
		if err := rows.Scan(&id, &watching); err != nil {
			return nil, nil, err
		}
		readers = append(readers, id)
		if watching {
			watchers = append(watchers, id)
		}
	}
	return readers, watchers, rows.Err()
}
