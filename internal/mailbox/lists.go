package mailbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Aliases and team addresses (spec, section 5). An alias to one person is an
// extra address on their account (the same outbox job as every address); an
// alias to several people and a team address are a mailing list in the engine
// whose recipients are people's main addresses, brought to what TeamUp's
// tables say by an outbox job. The job works the recipients out when it runs,
// so it is safe to repeat and never goes stale: it runs after any change of
// who is in a team, who runs it, whose main address is what, and every hour.
const (
	// jobLists brings mailing lists to their recipients: one address's when
	// the payload names it, otherwise every list of the organization.
	jobLists = "mailbox.lists"
	// jobListRemove deletes a list by its engine id (its row is gone).
	jobListRemove = "mailbox.list_remove"
	// jobRetired makes the engine refuse the organization's retired team
	// addresses, and stop refusing the ones in the payload's remove.
	jobRetired = "mailbox.retired"
)

// Sentences the screens and the tests share.
const (
	SentenceNoTeam      = "That team was not found."
	SentenceNoAlias     = "That alias was not found."
	SentenceNoTeamAddr  = "That team address was not found."
	SentenceNeedPeople  = "Choose at least one person."
	SentenceMailboxesNo = "Turn on mailboxes first."
)

// SentenceNoMailboxFor refuses a person who has no mailbox to deliver into.
func SentenceNoMailboxFor(name string) string {
	return fmt.Sprintf("%s has no mailbox.", name)
}

// Person is somebody an alias or a team address delivers to.
type Person struct {
	UserID  uuid.UUID `json:"userId"`
	Name    string    `json:"name"`
	Address string    `json:"address"`
}

// AliasRow is one alias on the administrator's list.
type AliasRow struct {
	ID        uuid.UUID `json:"id"`
	Address   string    `json:"address"`
	DomainID  uuid.UUID `json:"domainId"`
	People    []Person  `json:"people"`
	CreatedAt time.Time `json:"createdAt"`
}

// TeamAddressRow is one team address on the administrator's list.
type TeamAddressRow struct {
	ID         uuid.UUID `json:"id"`
	Address    string    `json:"address"`
	DomainID   uuid.UUID `json:"domainId"`
	TeamID     uuid.UUID `json:"teamId"`
	TeamName   string    `json:"teamName"`
	People     []Person  `json:"people"`
	CreatedAt  time.Time `json:"createdAt"`
	TeamActive bool      `json:"teamActive"`
}

// ── making addresses ───────────────────────────────────────────────────────

// claim takes a new local part on a proved domain for the organization inside
// tx and answers the address row's id, or why the address cannot be had.
func (s *Service) claim(ctx context.Context, tx pgx.Tx, orgID, actor uuid.UUID, localPart string, domainID uuid.UUID, kind string, mailboxID *uuid.UUID) (uuid.UUID, string, mailsetup.DomainRef, error) {
	local := strings.ToLower(strings.TrimSpace(localPart))
	if why := CheckLocalPart(local); why != "" {
		return uuid.Nil, "", mailsetup.DomainRef{}, apperrors.Field(apperrors.CodeValidation, "localPart", why)
	}
	if err := mailsetup.EnsureSettingsRow(ctx, tx, orgID); err != nil {
		return uuid.Nil, "", mailsetup.DomainRef{}, err
	}
	settings, err := mailsetup.ReadSettings(ctx, tx, orgID)
	if err != nil {
		return uuid.Nil, "", mailsetup.DomainRef{}, err
	}
	if !settings.MailboxesOn {
		return uuid.Nil, "", mailsetup.DomainRef{}, refuse(SentenceMailboxesNo)
	}
	domains, err := mailsetup.ProvedDomains(ctx, tx, orgID)
	if err != nil {
		return uuid.Nil, "", mailsetup.DomainRef{}, err
	}
	i := slices.IndexFunc(domains, func(d mailsetup.DomainRef) bool { return d.ID == domainID })
	if i < 0 {
		return uuid.Nil, "", mailsetup.DomainRef{}, apperrors.Field(apperrors.CodeValidation, "domainId", "Choose one of your proved domains.")
	}
	domain := domains[i]
	address := local + "@" + domain.Name
	h, err := holderOf(ctx, tx, address)
	if err != nil {
		return uuid.Nil, "", domain, err
	}
	if h != nil {
		sentence, reserved := clash(address, h)
		e := apperrors.Field(apperrors.CodeConflict, "localPart", sentence)
		e.Details = map[string]any{"reserved": reserved}
		return uuid.Nil, "", domain, e
	}
	// Nor anybody's email (stage 9): their reset links would reach it.
	if sentence, err := emailClash(ctx, tx, orgID, uuid.Nil, address); err != nil {
		return uuid.Nil, "", domain, err
	} else if sentence != "" {
		return uuid.Nil, "", domain, apperrors.Field(apperrors.CodeConflict, "localPart", sentence)
	}
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO mail_addresses (org_id, domain_id, local_part, address, kind, mailbox_id, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		orgID, domain.ID, local, address, kind, mailboxID, nullIfNil(actor)).Scan(&id); err != nil {
		if isUnique(err) {
			return uuid.Nil, "", domain, apperrors.Field(apperrors.CodeConflict, "localPart", SentenceReserved(address))
		}
		return uuid.Nil, "", domain, err
	}
	return id, address, domain, nil
}

func nullIfNil(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// mailboxesOf is the active mailbox of each person, or a refusal naming the
// first who has none or is not in the organization.
func mailboxesOf(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, userIDs []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	out := map[uuid.UUID]uuid.UUID{}
	for _, u := range userIDs {
		var name string
		var mb *uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT COALESCE(u.name, ''), (SELECT id FROM mailboxes WHERE user_id = u.id AND kind = 'personal' AND state = 'active')
			FROM users u WHERE u.id = $1 AND u.org_id = $2 AND u.deleted_at IS NULL`, u, orgID).Scan(&name, &mb)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperrors.Field(apperrors.CodeNotFound, "userIds", SentenceNotPerson)
		}
		if err != nil {
			return nil, err
		}
		if mb == nil {
			return nil, apperrors.Field(apperrors.CodeValidation, "userIds", SentenceNoMailboxFor(name))
		}
		out[u] = *mb
	}
	return out, nil
}

func distinct(ids []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// ── aliases ────────────────────────────────────────────────────────────────

// MakeAlias makes an alias for the given people: an extra address on their
// account for one person, a mailing list of their main addresses for several.
func (s *Service) MakeAlias(ctx context.Context, orgID, actor uuid.UUID, localPart string, domainID uuid.UUID, userIDs []uuid.UUID) (*AliasRow, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	userIDs = distinct(userIDs)
	if len(userIDs) == 0 {
		return nil, apperrors.Field(apperrors.CodeValidation, "userIds", SentenceNeedPeople)
	}
	var id uuid.UUID
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		boxes, err := mailboxesOf(ctx, tx, orgID, userIDs)
		if err != nil {
			return err
		}
		var onMailbox *uuid.UUID
		if len(userIDs) == 1 {
			mb := boxes[userIDs[0]]
			onMailbox = &mb
		}
		var address string
		id, address, _, err = s.claim(ctx, tx, orgID, actor, localPart, domainID, "alias", onMailbox)
		if err != nil {
			return err
		}
		if onMailbox != nil {
			if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, onMailbox, map[string]any{"mailboxId": *onMailbox}); err != nil {
				return err
			}
		} else {
			if err := putList(ctx, tx, orgID, id, nil, userIDs); err != nil {
				return err
			}
			if err := mailsetup.Enqueue(ctx, tx, orgID, jobLists, &id, map[string]any{"addressId": id}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.alias_changed", ResourceType: "mail", ResourceID: &id,
			New: map[string]any{"address": address, "users": userIDs}})
	})
	if err != nil {
		return nil, err
	}
	s.runSoon(ctx)
	return s.alias(ctx, orgID, id)
}

// putList makes the mail_lists row of an address and replaces its people.
func putList(ctx context.Context, tx pgx.Tx, orgID, addressID uuid.UUID, teamID *uuid.UUID, userIDs []uuid.UUID) error {
	if _, err := tx.Exec(ctx, `INSERT INTO mail_lists (address_id, org_id, team_id) VALUES ($1, $2, $3) ON CONFLICT (address_id) DO NOTHING`, addressID, orgID, teamID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM mail_list_people WHERE address_id = $1`, addressID); err != nil {
		return err
	}
	for _, u := range userIDs {
		if _, err := tx.Exec(ctx, `INSERT INTO mail_list_people (address_id, user_id) VALUES ($1, $2)`, addressID, u); err != nil {
			return err
		}
	}
	return nil
}

// ChangeAlias changes who an alias delivers to.
func (s *Service) ChangeAlias(ctx context.Context, orgID, actor, aliasID uuid.UUID, userIDs []uuid.UUID) (*AliasRow, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	userIDs = distinct(userIDs)
	if len(userIDs) == 0 {
		return nil, apperrors.Field(apperrors.CodeValidation, "userIds", SentenceNeedPeople)
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var address, local string
		var domainID uuid.UUID
		var oldMailbox *uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT address, local_part, domain_id, mailbox_id FROM mail_addresses
			WHERE id = $1 AND org_id = $2 AND kind = 'alias' AND removed_at IS NULL AND released_at IS NULL FOR UPDATE`, aliasID, orgID).Scan(&address, &local, &domainID, &oldMailbox)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(apperrors.CodeNotFound, SentenceNoAlias)
		}
		if err != nil {
			return err
		}
		boxes, err := mailboxesOf(ctx, tx, orgID, userIDs)
		if err != nil {
			return err
		}
		var engineID *string
		wasList := true
		// Locked, so a list job applying it now finishes, and its engine id is
		// read as that job left it.
		if err := tx.QueryRow(ctx, `SELECT engine_id FROM mail_lists WHERE address_id = $1 FOR UPDATE`, aliasID).Scan(&engineID); errors.Is(err, pgx.ErrNoRows) {
			wasList = false
		} else if err != nil {
			return err
		}
		old, err := s.aliasPeopleIDs(ctx, tx, aliasID)
		if err != nil {
			return err
		}
		// Changes reach the engine in the order they are enqueued: the old
		// holder lets go of the address before the new one takes it.
		switch {
		case len(userIDs) == 1:
			mb := boxes[userIDs[0]]
			if wasList {
				// The list goes before the address moves onto the person's
				// account. Without its engine id (a job that made it stopped
				// before keeping the id) it is found by its address.
				remove := map[string]any{"name": local, "domainId": domainID}
				if engineID != nil {
					remove["engineId"] = *engineID
				}
				if err := mailsetup.Enqueue(ctx, tx, orgID, jobListRemove, nil, remove); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `DELETE FROM mail_lists WHERE address_id = $1`, aliasID); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE mail_addresses SET mailbox_id = $2 WHERE id = $1`, aliasID, mb); err != nil {
				return err
			}
			if oldMailbox != nil && *oldMailbox != mb {
				if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, oldMailbox, map[string]any{"mailboxId": *oldMailbox}); err != nil {
					return err
				}
			}
			if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, &mb, map[string]any{"mailboxId": mb}); err != nil {
				return err
			}
		default:
			if !wasList {
				if _, err := tx.Exec(ctx, `UPDATE mail_addresses SET mailbox_id = NULL WHERE id = $1`, aliasID); err != nil {
					return err
				}
				if oldMailbox != nil {
					if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, oldMailbox, map[string]any{"mailboxId": *oldMailbox}); err != nil {
						return err
					}
				}
			}
			if err := putList(ctx, tx, orgID, aliasID, nil, userIDs); err != nil {
				return err
			}
			if err := mailsetup.Enqueue(ctx, tx, orgID, jobLists, &aliasID, map[string]any{"addressId": aliasID}); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.alias_changed", ResourceType: "mail", ResourceID: &aliasID,
			Old: map[string]any{"address": address, "users": old}, New: map[string]any{"address": address, "users": userIDs}})
	})
	if err != nil {
		return nil, err
	}
	s.runSoon(ctx)
	return s.alias(ctx, orgID, aliasID)
}

// DeleteAlias deletes an alias: it stops delivering, and its address stays
// reserved until an administrator lets it go.
func (s *Service) DeleteAlias(ctx context.Context, orgID, actor, aliasID uuid.UUID) error {
	if !s.Installed() {
		return errNotInstalled
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var address string
		var mailbox *uuid.UUID
		err := tx.QueryRow(ctx, `
			UPDATE mail_addresses SET removed_at = NOW()
			WHERE id = $1 AND org_id = $2 AND kind = 'alias' AND removed_at IS NULL AND released_at IS NULL
			RETURNING address, mailbox_id`, aliasID, orgID).Scan(&address, &mailbox)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(apperrors.CodeNotFound, SentenceNoAlias)
		}
		if err != nil {
			return err
		}
		old, err := s.aliasPeopleIDs(ctx, tx, aliasID)
		if err != nil {
			return err
		}
		if mailbox != nil {
			if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, mailbox, map[string]any{"mailboxId": *mailbox}); err != nil {
				return err
			}
		} else if err := mailsetup.Enqueue(ctx, tx, orgID, jobLists, &aliasID, map[string]any{"addressId": aliasID}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.alias_changed", ResourceType: "mail", ResourceID: &aliasID,
			Old: map[string]any{"address": address, "users": old}, New: map[string]any{"deleted": true}})
	})
	if err != nil {
		return err
	}
	s.runSoon(ctx)
	return nil
}

// aliasPeopleIDs is who an alias delivers to, by the user ids.
func (s *Service) aliasPeopleIDs(ctx context.Context, q mailsetup.Querier, aliasID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `
		SELECT user_id FROM mail_list_people WHERE address_id = $1
		UNION
		SELECT mb.user_id FROM mail_addresses a JOIN mailboxes mb ON mb.id = a.mailbox_id WHERE a.id = $1 AND mb.user_id IS NOT NULL
		ORDER BY 1`, aliasID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Aliases is every live alias of the organization, by address.
func (s *Service) Aliases(ctx context.Context, orgID uuid.UUID) ([]AliasRow, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	rows, err := s.db.Query(ctx, `
		SELECT id, address, domain_id, created_at FROM mail_addresses
		WHERE org_id = $1 AND kind = 'alias' AND removed_at IS NULL AND released_at IS NULL ORDER BY address`, orgID)
	if err != nil {
		return nil, err
	}
	out := []AliasRow{}
	for rows.Next() {
		var r AliasRow
		if err := rows.Scan(&r.ID, &r.Address, &r.DomainID, &r.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].People, err = s.peopleOf(ctx, s.db, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) alias(ctx context.Context, orgID, id uuid.UUID) (*AliasRow, error) {
	list, err := s.Aliases(ctx, orgID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, apperrors.New(apperrors.CodeNotFound, SentenceNoAlias)
}

// peopleOf is who an alias or a team address delivers to now, with the
// person's main address: a team's direct members and manager, an alias's
// chosen people.
func (s *Service) peopleOf(ctx context.Context, q mailsetup.Querier, addressID uuid.UUID) ([]Person, error) {
	rows, err := q.Query(ctx, recipientsSQL, addressID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.UserID, &p.Name, &p.Address); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// recipientsSQL is the people an address delivers to, each with their main
// address: for an alias to one person, that person; for a list, its people
// (an alias) or the team's direct members and manager (a team address).
// Only people who are active and have an active mailbox.
const recipientsSQL = `
	WITH wanted AS (
		SELECT p.user_id FROM mail_list_people p WHERE p.address_id = $1
		UNION
		SELECT mb.user_id FROM mail_addresses a JOIN mailboxes mb ON mb.id = a.mailbox_id
		WHERE a.id = $1 AND a.kind = 'alias' AND mb.user_id IS NOT NULL
		UNION
		SELECT tm.user_id FROM mail_lists l JOIN team_members tm ON tm.team_id = l.team_id WHERE l.address_id = $1
		UNION
		SELECT t.manager_id FROM mail_lists l JOIN teams t ON t.id = l.team_id WHERE l.address_id = $1 AND t.manager_id IS NOT NULL
	)
	SELECT u.id, COALESCE(u.name, ''), ma.address
	FROM wanted w
	JOIN users u ON u.id = w.user_id AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE)
	JOIN mailboxes mb ON mb.user_id = u.id AND mb.kind = 'personal' AND mb.state = 'active'
	JOIN mail_addresses ma ON ma.mailbox_id = mb.id AND ma.kind = 'main' AND ma.removed_at IS NULL AND ma.released_at IS NULL
	ORDER BY lower(COALESCE(u.name, '')), ma.address`

// ── team addresses ─────────────────────────────────────────────────────────

// MakeTeamAddress makes an address that delivers to a team's direct members
// and manager.
func (s *Service) MakeTeamAddress(ctx context.Context, orgID, actor uuid.UUID, localPart string, domainID, teamID uuid.UUID) (*TeamAddressRow, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	var id uuid.UUID
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var team string
		err := tx.QueryRow(ctx, `SELECT name FROM teams WHERE id = $1 AND org_id = $2 AND deleted_at IS NULL`, teamID, orgID).Scan(&team)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(apperrors.CodeNotFound, SentenceNoTeam)
		}
		if err != nil {
			return err
		}
		var address string
		id, address, _, err = s.claim(ctx, tx, orgID, actor, localPart, domainID, "team", nil)
		if err != nil {
			return err
		}
		if err := putList(ctx, tx, orgID, id, &teamID, nil); err != nil {
			return err
		}
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobLists, &id, map[string]any{"addressId": id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.team_address_changed", ResourceType: "mail", ResourceID: &id,
			New: map[string]any{"address": address, "team": team, "teamId": teamID}})
	})
	if err != nil {
		return nil, err
	}
	s.runSoon(ctx)
	return s.teamAddress(ctx, orgID, id)
}

// DeleteTeamAddress deletes a team address: it refuses mail from then on and
// stays reserved until an administrator lets it go.
func (s *Service) DeleteTeamAddress(ctx context.Context, orgID, actor, addressID uuid.UUID) error {
	if !s.Installed() {
		return errNotInstalled
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var address string
		err := tx.QueryRow(ctx, `
			UPDATE mail_addresses SET removed_at = NOW()
			WHERE id = $1 AND org_id = $2 AND kind = 'team' AND removed_at IS NULL AND released_at IS NULL
			RETURNING address`, addressID, orgID).Scan(&address)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(apperrors.CodeNotFound, SentenceNoTeamAddr)
		}
		if err != nil {
			return err
		}
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobLists, &addressID, map[string]any{"addressId": addressID}); err != nil {
			return err
		}
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobRetired, nil, map[string]any{}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.team_address_changed", ResourceType: "mail", ResourceID: &addressID,
			Old: map[string]any{"address": address}, New: map[string]any{"deleted": true}})
	})
	if err != nil {
		return err
	}
	s.runSoon(ctx)
	return nil
}

// TeamAddresses is every live team address of the organization, by address.
func (s *Service) TeamAddresses(ctx context.Context, orgID uuid.UUID) ([]TeamAddressRow, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	rows, err := s.db.Query(ctx, `
		SELECT a.id, a.address, a.domain_id, l.team_id, COALESCE(t.name, ''), t.id IS NOT NULL AND t.deleted_at IS NULL, a.created_at
		FROM mail_addresses a
		JOIN mail_lists l ON l.address_id = a.id AND l.team_id IS NOT NULL
		LEFT JOIN teams t ON t.id = l.team_id
		WHERE a.org_id = $1 AND a.kind = 'team' AND a.removed_at IS NULL AND a.released_at IS NULL ORDER BY a.address`, orgID)
	if err != nil {
		return nil, err
	}
	out := []TeamAddressRow{}
	for rows.Next() {
		var r TeamAddressRow
		if err := rows.Scan(&r.ID, &r.Address, &r.DomainID, &r.TeamID, &r.TeamName, &r.TeamActive, &r.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].People, err = s.peopleOf(ctx, s.db, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) teamAddress(ctx context.Context, orgID, id uuid.UUID) (*TeamAddressRow, error) {
	list, err := s.TeamAddresses(ctx, orgID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, apperrors.New(apperrors.CodeNotFound, SentenceNoTeamAddr)
}

// TeamChangedTx is org's hook: a team's members or manager changed, so each
// of the team's addresses is brought to the new people, through the outbox.
func (s *Service) TeamChangedTx(ctx context.Context, tx pgx.Tx, orgID, teamID uuid.UUID) (func(context.Context), error) {
	if !s.Installed() {
		return nil, nil
	}
	ids, err := addressIDs(ctx, tx, `
		SELECT l.address_id FROM mail_lists l JOIN mail_addresses a ON a.id = l.address_id
		WHERE l.team_id = $1 AND a.removed_at IS NULL AND a.released_at IS NULL`, teamID)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	for _, id := range ids {
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobLists, &id, map[string]any{"addressId": id}); err != nil {
			return nil, err
		}
	}
	return func(ctx context.Context) { s.runSoon(ctx) }, nil
}

// TeamDeletedTx is org's hook: a team is deleted, so each of its addresses
// stops delivering and refuses mail, and stays reserved.
func (s *Service) TeamDeletedTx(ctx context.Context, tx pgx.Tx, orgID, teamID uuid.UUID) (func(context.Context), error) {
	if !s.Installed() {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `
		UPDATE mail_addresses a SET removed_at = NOW() FROM mail_lists l
		WHERE l.address_id = a.id AND l.team_id = $1 AND a.removed_at IS NULL AND a.released_at IS NULL
		RETURNING a.id, a.address`, teamID)
	if err != nil {
		return nil, err
	}
	type gone struct {
		id      uuid.UUID
		address string
	}
	var all []gone
	for rows.Next() {
		var g gone
		if err := rows.Scan(&g.id, &g.address); err != nil {
			rows.Close()
			return nil, err
		}
		all = append(all, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(all) == 0 {
		return nil, nil
	}
	for _, g := range all {
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobLists, &g.id, map[string]any{"addressId": g.id}); err != nil {
			return nil, err
		}
		if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, Action: "mail.team_address_changed", ResourceType: "mail", ResourceID: &g.id,
			Old: map[string]any{"address": g.address}, New: map[string]any{"retired": true, "teamId": teamID}}); err != nil {
			return nil, err
		}
	}
	if err := mailsetup.Enqueue(ctx, tx, orgID, jobRetired, nil, map[string]any{}); err != nil {
		return nil, err
	}
	return func(ctx context.Context) { s.runSoon(ctx) }, nil
}

func addressIDs(ctx context.Context, q mailsetup.Querier, sql string, args ...any) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, sql, args...)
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

// refreshPeopleTx queues a refresh of every list of the organization inside
// tx, for a change that touches many (a main address, a mailbox made or a
// leaver). It does nothing when the organization has no list.
func refreshPeopleTx(ctx context.Context, tx pgx.Tx, orgID uuid.UUID) error {
	var has bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM mail_lists WHERE org_id = $1)`, orgID).Scan(&has); err != nil || !has {
		return err
	}
	return mailsetup.Enqueue(ctx, tx, orgID, jobLists, nil, map[string]any{})
}

// RefreshLists brings every organization's mailing lists to who should be on
// them, through the outbox: the hourly net under the changes that tell the
// lists as they happen.
func (s *Service) RefreshLists(ctx context.Context) error {
	if !s.Installed() {
		return nil
	}
	orgs, err := addressIDs(ctx, s.db, `SELECT DISTINCT l.org_id FROM mail_lists l JOIN mail_addresses a ON a.id = l.address_id WHERE a.removed_at IS NULL`)
	if err != nil {
		return err
	}
	for _, org := range orgs {
		if err := s.inTx(ctx, func(tx pgx.Tx) error {
			return mailsetup.Enqueue(ctx, tx, org, jobLists, nil, map[string]any{})
		}); err != nil {
			return err
		}
	}
	if len(orgs) > 0 {
		s.runSoon(ctx)
	}
	return nil
}

// ── the outbox jobs ────────────────────────────────────────────────────────

// listRow is a mailing list as TeamUp has it.
type listRow struct {
	addressID uuid.UUID
	engineID  *string
	local     string
	domainID  uuid.UUID
	removed   bool
}

func (s *Service) applyLists(ctx context.Context, tx pgx.Tx, engine *mailhost.Client, orgID uuid.UUID, only *uuid.UUID) error {
	rows, err := tx.Query(ctx, `
		SELECT l.address_id, l.engine_id, a.local_part, a.domain_id, a.removed_at IS NOT NULL
		FROM mail_lists l JOIN mail_addresses a ON a.id = l.address_id
		WHERE l.org_id = $1 AND ($2::uuid IS NULL OR l.address_id = $2) ORDER BY a.created_at`, orgID, only)
	if err != nil {
		return err
	}
	var lists []listRow
	for rows.Next() {
		var l listRow
		if err := rows.Scan(&l.addressID, &l.engineID, &l.local, &l.domainID, &l.removed); err != nil {
			rows.Close()
			return err
		}
		lists = append(lists, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(lists) == 0 {
		return nil
	}
	domains, err := mailsetup.ProvedDomains(ctx, tx, orgID)
	if err != nil {
		return err
	}
	engineOf := map[uuid.UUID]string{}
	for _, d := range domains {
		engineOf[d.ID] = d.EngineID
	}
	var existing []mailhost.ListRef
	haveExisting := false
	for _, l := range lists {
		if l.removed {
			if l.engineID != nil {
				if err := engine.DeleteMailingList(ctx, *l.engineID); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `UPDATE mail_lists SET engine_id = NULL WHERE address_id = $1`, l.addressID); err != nil {
					return err
				}
			} else if err := removeListNamed(ctx, tx, engine, l.local, l.domainID); err != nil {
				return err
			}
			continue
		}
		de := engineOf[l.domainID]
		if de == "" {
			return fmt.Errorf("mail: the engine does not have the domain of %s yet", l.local)
		}
		people, err := s.peopleOf(ctx, tx, l.addressID)
		if err != nil {
			return err
		}
		recipients := make([]string, 0, len(people))
		for _, p := range people {
			recipients = append(recipients, p.Address)
		}
		if l.engineID != nil {
			err := engine.SetRecipients(ctx, *l.engineID, recipients)
			if err == nil {
				continue
			}
			if !errors.Is(err, mailhost.ErrNotFound) {
				return err
			}
			// Gone from the engine behind TeamUp's back: made again below.
		}
		if !haveExisting {
			if existing, err = engine.MailingLists(ctx); err != nil {
				return err
			}
			haveExisting = true
		}
		var id string
		if i := slices.IndexFunc(existing, func(e mailhost.ListRef) bool { return e.Name == l.local && e.DomainID == de }); i >= 0 {
			id = existing[i].ID
			if err := engine.SetRecipients(ctx, id, recipients); err != nil {
				return err
			}
		} else {
			made, err := engine.CreateMailingList(ctx, mailhost.MailingList{Name: l.local, DomainID: de, Recipients: recipients})
			if err != nil {
				return fmt.Errorf("make %s: %w", l.local, err)
			}
			id = made.ID
		}
		if _, err := tx.Exec(ctx, `UPDATE mail_lists SET engine_id = $2 WHERE address_id = $1`, l.addressID, id); err != nil {
			return err
		}
	}
	return nil
}

// removeListNamed deletes the engine's list at <local>@<the domain>, if it
// has one: a list TeamUp never kept the engine id of.
func removeListNamed(ctx context.Context, tx pgx.Tx, engine *mailhost.Client, local string, domainID uuid.UUID) error {
	if local == "" {
		return nil
	}
	var de *string
	if err := tx.QueryRow(ctx, `SELECT engine_id FROM mail_domains WHERE id = $1`, domainID).Scan(&de); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	if de == nil {
		return nil
	}
	lists, err := engine.MailingLists(ctx)
	if err != nil {
		return err
	}
	for _, l := range lists {
		if l.Name == local && l.DomainID == *de {
			if err := engine.DeleteMailingList(ctx, l.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// applyRetired makes the engine refuse every retired team address of the
// organization and every address of a leaver whose mail was stopped (stage
// 8), and stop refusing the ones the payload says were let go.
func (s *Service) applyRetired(ctx context.Context, tx pgx.Tx, engine *mailhost.Client, orgID uuid.UUID, remove []string) error {
	rows, err := tx.Query(ctx, `
		SELECT address FROM mail_addresses
		WHERE org_id = $1 AND kind = 'team' AND removed_at IS NOT NULL AND released_at IS NULL
		UNION
		SELECT a.address FROM mail_addresses a JOIN mailboxes mb ON mb.id = a.mailbox_id
		WHERE mb.org_id = $1 AND mb.kind = 'personal' AND mb.state = 'leaver' AND mb.leaver_mode = 'close'
		  AND a.removed_at IS NULL AND a.released_at IS NULL`, orgID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var add []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return err
		}
		add = append(add, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	return engine.SetRetired(ctx, add, remove)
}

// applyListJob is applyJob's part for the list jobs; it answers false for a
// job that is not one of them.
func (s *Service) applyListJob(ctx context.Context, tx pgx.Tx, engine *mailhost.Client, j mailsetup.Job) (bool, error) {
	var p struct {
		AddressID *uuid.UUID `json:"addressId"`
		EngineID  string     `json:"engineId"`
		Name      string     `json:"name"`
		DomainID  uuid.UUID  `json:"domainId"`
		Remove    []string   `json:"remove"`
	}
	if len(j.Payload) > 0 {
		if err := json.Unmarshal(j.Payload, &p); err != nil {
			return true, err
		}
	}
	switch j.Kind {
	case jobLists:
		return true, s.applyLists(ctx, tx, engine, j.OrgID, p.AddressID)
	case jobListRemove:
		if p.EngineID != "" {
			return true, engine.DeleteMailingList(ctx, p.EngineID)
		}
		return true, removeListNamed(ctx, tx, engine, p.Name, p.DomainID)
	case jobRetired:
		return true, s.applyRetired(ctx, tx, engine, j.OrgID, p.Remove)
	}
	return false, nil
}
