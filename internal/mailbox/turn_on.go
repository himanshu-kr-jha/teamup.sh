package mailbox

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Proposal is one person with the address turning mailboxes on gives them.
type Proposal struct {
	UserID    uuid.UUID `json:"userId"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	LocalPart string    `json:"localPart"`
	Address   string    `json:"address"`
	// NeedsRecovery says their email is on TeamUp Mail, so turning on waits
	// for them to have a recovery email outside it (stage 9).
	NeedsRecovery bool `json:"needsRecovery,omitempty"`
}

// Preview is POST /api/mail/admin/mailboxes/preview.
type Preview struct {
	Domain struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	} `json:"domain"`
	People []Proposal `json:"people"`
	// Needs is what turning on still waits for; empty when it may.
	Needs []string `json:"needs"`
}

// takenOn is the local parts on a domain that are live or reserved.
func takenOn(ctx context.Context, q mailsetup.Querier, domainID uuid.UUID) (map[string]bool, error) {
	rows, err := q.Query(ctx, `SELECT local_part FROM mail_addresses WHERE domain_id = $1 AND released_at IS NULL`, domainID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out[l] = true
	}
	return out, rows.Err()
}

// primaryOf is the organization's primary domain, or nil.
func primaryOf(domains []mailsetup.DomainRef) *mailsetup.DomainRef {
	for i := range domains {
		if domains[i].Primary {
			return &domains[i]
		}
	}
	return nil
}

// propose gives every active member without a mailbox the address the
// pattern makes of their name on domain, numbered past every address that is
// live or reserved and past each other's, ordered by name.
func propose(ctx context.Context, q mailsetup.Querier, orgID uuid.UUID, domain mailsetup.DomainRef, pattern string) ([]Proposal, map[string]bool, error) {
	taken, err := takenOn(ctx, q, domain.ID)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.Query(ctx, `
		SELECT u.id, COALESCE(u.name, ''), COALESCE(u.email, '') FROM users u
		WHERE u.org_id = $1 AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE)
		  AND NOT EXISTS (SELECT 1 FROM mailboxes mb WHERE mb.user_id = u.id AND mb.kind = 'personal' AND mb.state <> 'closed')
		ORDER BY u.created_at, u.id`, orgID)
	if err != nil {
		return nil, nil, err
	}
	var people []Proposal
	for rows.Next() {
		var p Proposal
		if err := rows.Scan(&p.UserID, &p.Name, &p.Email); err != nil {
			rows.Close()
			return nil, nil, err
		}
		people = append(people, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	// A work address is never somebody else's email, anywhere on the server
	// (stage 9): that address would sign in as two people.
	emails, err := emailsOn(ctx, q, domain.Name)
	if err != nil {
		return nil, nil, err
	}
	previous, err := previousOn(ctx, q, domain.Name)
	if err != nil {
		return nil, nil, err
	}
	// The earliest member keeps the plain address: asha.patel before asha.patel2.
	used := map[string]bool{}
	for i := range people {
		uid := people[i].UserID
		isTaken := func(l string) bool { return taken[l] || used[l] || IsRoleName(l) || someoneElse(emails[l], uid) }
		// Somebody whose email is on the domain already keeps it, and so does
		// somebody who moved their email off it to give an outside recovery
		// email before turning on.
		own := ownLocalPart(people[i].Email, domain.Name)
		if own == "" && previous[uid] != "" && CheckLocalPart(previous[uid]) == "" && !IsRoleName(previous[uid]) {
			own = previous[uid]
		}
		if own != "" && !isTaken(own) {
			used[own] = true
			people[i].LocalPart = own
			people[i].Address = own + "@" + domain.Name
			continue
		}
		local := Numbered(LocalPartFor(pattern, people[i].Name, emailLocal(people[i].Email)), isTaken)
		used[local] = true
		people[i].LocalPart = local
		people[i].Address = local + "@" + domain.Name
	}
	sortByName(people)
	return people, taken, nil
}

func emailLocal(email string) string {
	if i := strings.IndexByte(email, '@'); i > 0 {
		return email[:i]
	}
	return email
}

func sortByName(p []Proposal) {
	for i := 1; i < len(p); i++ {
		for j := i; j > 0 && strings.ToLower(p[j].Name) < strings.ToLower(p[j-1].Name); j-- {
			p[j], p[j-1] = p[j-1], p[j]
		}
	}
}

// Preview is every active member with the address turning mailboxes on would
// give them, clashes already settled, and what turning on still needs.
func (s *Service) Preview(ctx context.Context, orgID uuid.UUID) (*Preview, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	settings, err := mailsetup.ReadSettings(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	domains, err := mailsetup.ProvedDomains(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	primary := primaryOf(domains)
	if primary == nil {
		return nil, refuse(SentenceNoDomain)
	}
	people, _, err := propose(ctx, s.db, orgID, *primary, settings.AddressPattern)
	if err != nil {
		return nil, err
	}
	out := &Preview{People: people, Needs: []string{}}
	if out.People == nil {
		out.People = []Proposal{}
	}
	out.Domain.ID, out.Domain.Name = primary.ID, primary.Name
	if !settings.MailboxesOn {
		if out.Needs, err = s.needs(ctx, orgID, false); err != nil {
			return nil, err
		}
		_, who, err := recoveryNeeds(ctx, s.db, orgID)
		if err != nil {
			return nil, err
		}
		for i := range out.People {
			out.People[i].NeedsRecovery = who[out.People[i].UserID]
		}
	}
	return out, nil
}

// needs is what turning mailboxes on still waits for: the domain and the
// engine (mail setup's), and a recovery email outside TeamUp Mail for the
// owner and for everybody whose email is on it, so nobody's way back in
// depends on TeamUp Mail (stage 9).
func (s *Service) needs(ctx context.Context, orgID uuid.UUID, fresh bool) ([]string, error) {
	needs, err := s.setup.MailboxesNeeds(ctx, orgID, fresh)
	if err != nil {
		return nil, err
	}
	people, _, err := recoveryNeeds(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	return append(needs, people...), nil
}

// Override is an address the administrator changed in the preview.
type Override struct {
	UserID    uuid.UUID `json:"userId"`
	LocalPart string    `json:"localPart"`
}

// TurnOn makes one mailbox and one main address for every active member in
// one transaction, with the outbox jobs to make them in the engine, and turns
// mailboxes on, so a member added afterwards gets one with their account. It
// is refused, naming what is missing, until the primary domain's checks other
// than MX are green and the engine keeps mail in the bucket.
func (s *Service) TurnOn(ctx context.Context, orgID, actor uuid.UUID, overrides []Override) (int, error) {
	if !s.Installed() {
		return 0, errNotInstalled
	}
	// Mail is never turned on unscanned (spec, section 11).
	if err := s.setup.ScannerNeeded(ctx); err != nil {
		return 0, err
	}
	needs, err := s.needs(ctx, orgID, true)
	if err != nil {
		return 0, err
	}
	if len(needs) > 0 {
		return 0, refuse(mailsetup.NeedsSentence(needs))
	}
	count := 0
	var moved []switched
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if err := mailsetup.EnsureSettingsRow(ctx, tx, orgID); err != nil {
			return err
		}
		settings, err := mailsetup.ReadSettings(ctx, tx, orgID)
		if err != nil {
			return err
		}
		if settings.MailboxesOn {
			return conflict(SentenceMailboxesOn)
		}
		domains, err := mailsetup.ProvedDomains(ctx, tx, orgID)
		if err != nil {
			return err
		}
		primary := primaryOf(domains)
		if primary == nil {
			return refuse(SentenceNoDomain)
		}
		people, taken, err := propose(ctx, tx, orgID, *primary, settings.AddressPattern)
		if err != nil {
			return err
		}
		if err := applyOverrides(ctx, tx, orgID, people, overrides, taken, primary.Name); err != nil {
			return err
		}
		for _, p := range people {
			if err := s.makeMailbox(ctx, tx, orgID, actor, p.UserID, p.Name, *primary, p.LocalPart); err != nil {
				return err
			}
			// Everybody given a mailbox signs in with it from now on (stage 9).
			if strings.EqualFold(p.Email, p.Address) {
				continue
			}
			if err := writeSwitch(ctx, tx, orgID, actor, p.UserID, p.Email, p.Address, reasonOn); err != nil {
				return err
			}
			moved = append(moved, switched{userID: p.UserID, name: p.Name, personal: p.Email, work: p.Address})
		}
		if _, err := tx.Exec(ctx, `UPDATE org_mail_settings SET mailboxes_on = TRUE, updated_at = NOW(), updated_by = $2 WHERE org_id = $1`, orgID, actor); err != nil {
			return err
		}
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobRoles, nil, map[string]any{}); err != nil {
			return err
		}
		count = len(people)
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.mailboxes_on", ResourceType: "mail",
			New: map[string]any{"mailboxes": count, "domain": primary.Name}})
	})
	if err != nil {
		return 0, err
	}
	s.runSoon(ctx)
	s.tell(orgID, moved, false)
	// The MX row goes live at once: checked now, with mailboxes on.
	if _, err := s.setup.MailboxesNeeds(ctx, orgID, true); err != nil {
		s.logger.Warn().Err(err).Msg("mail: the checks after turning mailboxes on failed")
	}
	return count, nil
}

// applyOverrides puts the administrator's own local parts in place of the
// pattern's, refusing, against that person, one that is not an address, a
// role name, or held by somebody else (live, reserved, or another person in
// this list).
func applyOverrides(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, people []Proposal, overrides []Override, taken map[string]bool, domain string) error {
	at := map[uuid.UUID]int{}
	for i, p := range people {
		at[p.UserID] = i
	}
	fields := map[string]string{}
	code := apperrors.CodeValidation
	for _, o := range overrides {
		i, ok := at[o.UserID]
		if !ok {
			continue
		}
		local := strings.ToLower(strings.TrimSpace(o.LocalPart))
		if why := CheckLocalPart(local); why != "" {
			fields[o.UserID.String()] = why
			continue
		}
		if local == people[i].LocalPart {
			continue
		}
		address := local + "@" + domain
		if taken[local] {
			h, err := holderOf(ctx, tx, address)
			if err != nil {
				return err
			}
			if h != nil {
				sentence, _ := clash(address, h)
				fields[o.UserID.String()] = sentence
				code = apperrors.CodeConflict
				continue
			}
		}
		// Nor somebody else's email (stage 9), whose reset links would
		// otherwise reach this person's mailbox.
		sentence, err := emailClash(ctx, tx, orgID, o.UserID, address)
		if err != nil {
			return err
		}
		if sentence != "" {
			fields[o.UserID.String()] = sentence
			code = apperrors.CodeConflict
			continue
		}
		people[i].LocalPart, people[i].Address = local, address
	}
	// Two people with the same address in the list: the later in the list
	// is told who has it.
	seen := map[string]int{}
	for i, p := range people {
		if j, ok := seen[p.LocalPart]; ok {
			if _, has := fields[p.UserID.String()]; !has {
				fields[p.UserID.String()] = SentenceTaken(p.Address, people[j].Name)
				code = apperrors.CodeConflict
			}
			continue
		}
		seen[p.LocalPart] = i
	}
	if len(fields) > 0 {
		return apperrors.Fields(code, fields)
	}
	return nil
}

// makeMailbox makes a person's mailbox, its main address and its usage row
// inside tx, with the outbox job that makes its account in the engine.
func (s *Service) makeMailbox(ctx context.Context, tx pgx.Tx, orgID, actor, userID uuid.UUID, name string, domain mailsetup.DomainRef, local string) error {
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO mailboxes (org_id, kind, user_id, name) VALUES ($1, 'personal', $2, $3) RETURNING id`,
		orgID, userID, name).Scan(&id); err != nil {
		if isUnique(err) {
			return conflict(fmt.Sprintf("%s already has a mailbox.", name))
		}
		return err
	}
	var by *uuid.UUID
	if actor != uuid.Nil {
		by = &actor
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO mail_addresses (org_id, domain_id, local_part, address, kind, mailbox_id, created_by)
		VALUES ($1, $2, $3, $4, 'main', $5, $6)`, orgID, domain.ID, local, local+"@"+domain.Name, id, by); err != nil {
		if isUnique(err) {
			return apperrors.Fields(apperrors.CodeConflict, map[string]string{userID.String(): SentenceReserved(local + "@" + domain.Name)})
		}
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mail_usage (mailbox_id, org_id) VALUES ($1, $2)`, id, orgID); err != nil {
		return err
	}
	return mailsetup.Enqueue(ctx, tx, orgID, jobSync, &id, map[string]any{"mailboxId": id})
}

// ProvisionTx gives a member added while mailboxes are on their mailbox,
// inside the transaction that makes their account, with the address the
// pattern gives them. The answered function (nil allowed) runs once that
// has committed: it applies the outbox.
func (s *Service) ProvisionTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID) (func(context.Context), error) {
	return s.ProvisionAsTx(ctx, tx, orgID, userID, "")
}

// ProvisionAsTx is ProvisionTx with the local part the administrator chose
// on the Add member dialog ("" for the pattern's), refused, against the
// field workLocalPart, when it is not an address or is somebody else's.
// The member's own email is their personal, recovery, email from now on,
// so it is refused, against email, when it is an address on TeamUp Mail
// (stage 9).
func (s *Service) ProvisionAsTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID, localPart string) (func(context.Context), error) {
	if !s.Installed() {
		return nil, nil
	}
	// Locked first, then read, so turning mailboxes on cannot pass between
	// the two and leave this member without a mailbox.
	if err := mailsetup.EnsureSettingsRow(ctx, tx, orgID); err != nil {
		return nil, err
	}
	settings, err := mailsetup.ReadSettings(ctx, tx, orgID)
	if err != nil || !settings.MailboxesOn {
		return nil, err
	}
	var name, email string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(name, ''), COALESCE(email, '') FROM users WHERE id = $1`, userID).Scan(&name, &email); err != nil {
		return nil, err
	}
	onMail, err := onTeamUpMail(ctx, tx, orgID, email)
	if err != nil {
		return nil, err
	}
	if onMail {
		return nil, apperrors.Field(apperrors.CodeValidation, "email", SentencePersonalOnMail)
	}
	domains, err := mailsetup.ProvedDomains(ctx, tx, orgID)
	if err != nil {
		return nil, err
	}
	primary := primaryOf(domains)
	if primary == nil {
		s.logger.Warn().Str("org", orgID.String()).Msg("mail: a new member gets no mailbox: the organization has no primary domain")
		return nil, nil
	}
	var local string
	if strings.TrimSpace(localPart) != "" {
		if local, err = explicitAddress(ctx, tx, orgID, userID, localPart, *primary); err != nil {
			return nil, err
		}
	} else {
		taken, err := takenOn(ctx, tx, primary.ID)
		if err != nil {
			return nil, err
		}
		emails, err := emailsOn(ctx, tx, primary.Name)
		if err != nil {
			return nil, err
		}
		local = Numbered(LocalPartFor(settings.AddressPattern, name, emailLocal(email)), func(l string) bool {
			return taken[l] || IsRoleName(l) || someoneElse(emails[l], userID)
		})
	}
	if err := s.makeMailbox(ctx, tx, orgID, uuid.Nil, userID, name, *primary, local); err != nil {
		// The address went to somebody else in between: said against the
		// field the dialog shows it under.
		if apperrors.GetFields(err)[userID.String()] != "" {
			return nil, apperrors.Field(apperrors.CodeConflict, "workLocalPart", SentenceTakenElsewhere(local+"@"+primary.Name))
		}
		return nil, err
	}
	if err := refreshPeopleTx(ctx, tx, orgID); err != nil {
		return nil, err
	}
	return func(ctx context.Context) { s.runSoon(ctx) }, nil
}

// TurnOff closes every mailbox and turns mailboxes off, which is allowed
// only while no mailbox holds mail: one click must never strand people's
// mail (spec, "Turning mailboxes on"). Their addresses are let go with them.
func (s *Service) TurnOff(ctx context.Context, orgID, actor uuid.UUID) error {
	if !s.Installed() {
		return errNotInstalled
	}
	var engineIDs []string
	rows, err := s.db.Query(ctx, `SELECT engine_id FROM mailboxes WHERE org_id = $1 AND state <> 'closed' AND engine_id IS NOT NULL`, orgID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		engineIDs = append(engineIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	// Mail is messages: what an account stores also counts its automatic
	// reply's Sieve script (the engine's `managed`, kept, inactive, once the
	// reply is off), which strands nobody's mail, so the messages are what
	// is counted, not the bytes.
	for _, id := range engineIDs {
		held, err := s.engine().EmailIDs(ctx, id, nil, 1)
		if err != nil {
			if errors.Is(err, mailhost.ErrNotFound) {
				continue
			}
			return apperrors.Wrap(err, apperrors.CodeUnavailable, SentenceEngineDown)
		}
		if len(held) > 0 {
			return conflict(SentenceHoldMail)
		}
	}
	var moved []switched
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		if err := mailsetup.EnsureSettingsRow(ctx, tx, orgID); err != nil {
			return err
		}
		// Everybody signing in with a work address signs in with their
		// personal email again (stage 9).
		working, err := signedInWithWork(ctx, tx, orgID)
		if err != nil {
			return err
		}
		for _, p := range working {
			if strings.EqualFold(p.personal, p.work) {
				continue
			}
			if err := writeSwitch(ctx, tx, orgID, actor, p.userID, p.work, p.personal, reasonOff); err != nil {
				return err
			}
			moved = append(moved, p)
		}
		// The engine was just asked what each mailbox holds, and is the
		// truth; the hourly figures in mail_usage may be older than a
		// delete, so they are brought up to it rather than trusted.
		if _, err := tx.Exec(ctx, `
			UPDATE mail_usage SET bytes = 0, measured_at = NOW()
			WHERE mailbox_id IN (SELECT id FROM mailboxes WHERE org_id = $1 AND state <> 'closed')`, orgID); err != nil {
			return err
		}
		ids := []uuid.UUID{}
		rows, err := tx.Query(ctx, `UPDATE mailboxes SET state = 'closed' WHERE org_id = $1 AND state <> 'closed' RETURNING id`, orgID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id uuid.UUID
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE mail_addresses SET removed_at = COALESCE(removed_at, NOW()), released_at = NOW(), released_by = $2
			WHERE org_id = $1 AND released_at IS NULL AND mailbox_id IS NOT NULL`, orgID, actor); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE mail_app_passwords SET revoked_at = NOW() WHERE org_id = $1 AND revoked_at IS NULL`, orgID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE org_mail_settings SET mailboxes_on = FALSE, updated_at = NOW(), updated_by = $2 WHERE org_id = $1`, orgID, actor); err != nil {
			return err
		}
		for _, id := range ids {
			if err := mailsetup.Enqueue(ctx, tx, orgID, jobSync, &id, map[string]any{"mailboxId": id}); err != nil {
				return err
			}
		}
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobRoles, nil, map[string]any{}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "mail.mailboxes_off", ResourceType: "mail",
			Old: map[string]any{"mailboxes": len(ids)}})
	})
	if err != nil {
		return err
	}
	s.runSoon(ctx)
	s.tell(orgID, moved, true)
	return nil
}

// errNoMailbox is somebody without an active mailbox of their own.
var errNoMailbox = apperrors.New(apperrors.CodeNotFound, SentenceNoMailbox)

// personalMailbox is the person's active mailbox and its engine id ("" until made).
func personalMailbox(ctx context.Context, q mailsetup.Querier, orgID, userID uuid.UUID) (uuid.UUID, string, error) {
	var id uuid.UUID
	var engineID *string
	err := q.QueryRow(ctx, `
		SELECT id, engine_id FROM mailboxes WHERE org_id = $1 AND user_id = $2 AND kind = 'personal' AND state = 'active'`,
		orgID, userID).Scan(&id, &engineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, "", errNoMailbox
	}
	if err != nil {
		return uuid.Nil, "", err
	}
	if engineID == nil {
		return id, "", nil
	}
	return id, *engineID, nil
}
