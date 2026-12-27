package mailbox

// Signing in with the work address (stage 9, .scratch/mail/spec.md section
// 9). A person with a mailbox of their own signs in with its main address
// while mailboxes are on; that is worked out from these tables wherever it
// is needed (mail.WorkAddressSQL), so this package's part is to keep work
// addresses apart from everybody's sign-in email, to propose a new member's
// address, to write the audit row of each switch and to tell people at
// their personal email what changed.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mail"
	"github.com/teamup/teamup/internal/mailsetup"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Notices sends TeamUp's own messages about where somebody signs in;
// *mail.Service is one.
type Notices interface {
	Send(ctx context.Context, orgID uuid.UUID, msg mail.Message) error
	SignInChangedMessage(orgName, name, personal, work, old string) mail.Message
	SignInBackMessage(orgName, name, personal, work string) mail.Message
}

// SetNotices lets the mailboxes tell people at their personal email when
// their sign-in address changes. Without it nobody is told.
func (s *Service) SetNotices(n Notices) { s.notices = n }

// Sentences the screens and the tests share.
const (
	SentencePersonalOnMail = "Enter their personal email, not an address on TeamUp Mail."
)

// SentenceTakenElsewhere refuses an address that is the email of somebody
// in another organization on the server, whose name is not theirs to know.
func SentenceTakenElsewhere(address string) string {
	return fmt.Sprintf("%s is taken.", address)
}

// SentenceUsedBefore refuses, on the Add member dialog, an address used
// before (reserved), which that dialog does not give away.
func SentenceUsedBefore(address string) string {
	return fmt.Sprintf("%s was used before; choose another.", address)
}

// NeedOwnerRecovery is what turning mailboxes on waits for while the owner's
// personal email is on one of the organization's proved mail domains.
func NeedOwnerRecovery(domain string) string {
	return "a personal email for the owner outside " + domain
}

// Sign-in switch reasons, as the audit rows name them.
const (
	reasonOn      = "mailboxes_on"
	reasonOff     = "mailboxes_off"
	reasonAddress = "address_changed"
)

// emailHolder is a person whose email is an address on a mail domain.
type emailHolder struct {
	userID, orgID uuid.UUID
	name          string
}

// emailsOn is everybody on the server whose email is on domain, by its
// local part, with the old sign-in emails still naming somebody's new one:
// a work address is never somebody else's email, because the address would
// then sign in as two people, and that person's reset links would reach a
// mailbox that is not theirs.
func emailsOn(ctx context.Context, q mailsetup.Querier, domain string) (map[string][]emailHolder, error) {
	rows, err := q.Query(ctx, `
		SELECT LOWER(split_part(email, '@', 1)), id, org_id, COALESCE(name, '') FROM users
		WHERE deleted_at IS NULL AND LOWER(split_part(email, '@', 2)) = $1
		UNION ALL
		SELECT split_part(p.email, '@', 1), u.id, u.org_id, COALESCE(u.name, '')
		FROM previous_sign_in_emails p JOIN users u ON u.id = p.user_id
		WHERE p.until > NOW() AND split_part(p.email, '@', 2) = $1 AND u.deleted_at IS NULL`, strings.ToLower(domain))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]emailHolder{}
	for rows.Next() {
		var local string
		var h emailHolder
		if err := rows.Scan(&local, &h.userID, &h.orgID, &h.name); err != nil {
			return nil, err
		}
		out[local] = append(out[local], h)
	}
	return out, rows.Err()
}

// someoneElse says whether any of holders is not userID.
func someoneElse(holders []emailHolder, userID uuid.UUID) bool {
	for _, h := range holders {
		if h.userID != userID {
			return true
		}
	}
	return false
}

// emailClash is the refusal of address as a mail address (userID's work
// address, or one with no person, uuid.Nil) because it is somebody else's
// email, or "" when it is nobody else's.
func emailClash(ctx context.Context, q mailsetup.Querier, orgID, userID uuid.UUID, address string) (string, error) {
	var other uuid.UUID
	var name string
	err := q.QueryRow(ctx, `
		SELECT org_id, name FROM (
			SELECT org_id, COALESCE(name, '') AS name FROM users
			WHERE deleted_at IS NULL AND LOWER(email) = $1 AND id <> $2
			UNION ALL
			SELECT u.org_id, COALESCE(u.name, '') FROM previous_sign_in_emails p JOIN users u ON u.id = p.user_id
			WHERE p.email = $1 AND p.until > NOW() AND u.id <> $2 AND u.deleted_at IS NULL
		) holders
		ORDER BY (org_id = $3) DESC LIMIT 1`, strings.ToLower(address), userID, orgID).Scan(&other, &name)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if other != orgID {
		return SentenceTakenElsewhere(address), nil
	}
	if name == "" {
		name = "somebody else"
	}
	return SentenceTaken(address, name), nil
}

// onTeamUpMail says whether email is an address on TeamUp Mail: on one of
// the organization's proved mail domains, or live or reserved anywhere on
// the server. Such an address is no way back in for somebody locked out.
func onTeamUpMail(ctx context.Context, q mailsetup.Querier, orgID uuid.UUID, email string) (bool, error) {
	lower := strings.ToLower(strings.TrimSpace(email))
	_, domain, _ := strings.Cut(lower, "@")
	var on bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM mail_domains WHERE org_id = $1 AND name = $2 AND verified_at IS NOT NULL AND removed_at IS NULL)
		    OR EXISTS (SELECT 1 FROM mail_addresses WHERE address = $3 AND released_at IS NULL)`, orgID, domain, lower).Scan(&on)
	return on, err
}

// NeedRecovery is what turning mailboxes on waits for while a person's email
// is on TeamUp Mail (owner decision, 27 December 2026): it is where their
// reset links go, so it has to be outside it before anybody depends on it.
func NeedRecovery(name string) string {
	return "a recovery email outside TeamUp Mail for " + name
}

// recoveryNeeds is what turning mailboxes on waits for about people's
// recovery emails: the owner, and everybody active who would get a mailbox,
// whose email is on one of the organization's proved mail domains or is a
// live or reserved address anywhere on the server. The owner is named as
// NeedOwnerRecovery says; everybody else as NeedRecovery. The second answer
// says who they are.
func recoveryNeeds(ctx context.Context, q mailsetup.Querier, orgID uuid.UUID) ([]string, map[uuid.UUID]bool, error) {
	rows, err := q.Query(ctx, `
		SELECT u.id, COALESCE(u.name, ''), LOWER(split_part(u.email, '@', 2)),
		       EXISTS (SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id WHERE ur.user_id = u.id AND r.name = 'owner')
		FROM users u
		WHERE u.org_id = $1 AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE)
		  AND (EXISTS (SELECT 1 FROM mail_domains md WHERE md.org_id = u.org_id AND md.verified_at IS NOT NULL
		               AND md.removed_at IS NULL AND md.name = LOWER(split_part(u.email, '@', 2)))
		       OR EXISTS (SELECT 1 FROM mail_addresses ma WHERE ma.address = LOWER(u.email) AND ma.released_at IS NULL
		                  AND ma.mailbox_id IS DISTINCT FROM (SELECT mb.id FROM mailboxes mb WHERE mb.user_id = u.id
		                      AND mb.kind = 'personal' AND mb.state = 'active')))
		  AND (NOT EXISTS (SELECT 1 FROM mailboxes mb WHERE mb.user_id = u.id AND mb.kind = 'personal' AND mb.state <> 'closed')
		       OR EXISTS (SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id WHERE ur.user_id = u.id AND r.name = 'owner'))
		ORDER BY 4 DESC, 2`, orgID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var needs []string
	who := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		var name, domain string
		var owner bool
		if err := rows.Scan(&id, &name, &domain, &owner); err != nil {
			return nil, nil, err
		}
		who[id] = true
		if owner {
			needs = append(needs, NeedOwnerRecovery(domain))
		} else {
			needs = append(needs, NeedRecovery(name))
		}
	}
	return needs, who, rows.Err()
}

// previousOn is each person's old sign-in email on domain, still naming
// their new one, by its local part: somebody who moved their email off the
// domain before turning on keeps it as their work address.
func previousOn(ctx context.Context, q mailsetup.Querier, domain string) (map[uuid.UUID]string, error) {
	rows, err := q.Query(ctx, `
		SELECT user_id, split_part(email, '@', 1) FROM previous_sign_in_emails
		WHERE until > NOW() AND split_part(email, '@', 2) = $1 ORDER BY created_at`, strings.ToLower(domain))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var local string
		if err := rows.Scan(&id, &local); err != nil {
			return nil, err
		}
		out[id] = local
	}
	return out, rows.Err()
}

// NewAddress is POST /api/mail/new-member-address: the work address a
// member added now would get.
type NewAddress struct {
	On        bool         `json:"on"`
	LocalPart string       `json:"localPart,omitempty"`
	Address   string       `json:"address,omitempty"`
	Domain    *NamedDomain `json:"domain,omitempty"`
}

// NamedDomain is a mail domain as a screen names it.
type NamedDomain struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// NewMemberAddress proposes the work address of a member called name, as the
// turn-on preview would: the pattern on the primary domain, numbered past
// every live or reserved address and past everybody's email. Off, or
// without a primary domain, there is none.
func (s *Service) NewMemberAddress(ctx context.Context, orgID uuid.UUID, name string) (*NewAddress, error) {
	if !s.Installed() {
		return &NewAddress{}, nil
	}
	settings, err := mailsetup.ReadSettings(ctx, s.db, orgID)
	if err != nil || !settings.MailboxesOn {
		return &NewAddress{}, err
	}
	domains, err := mailsetup.ProvedDomains(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	primary := primaryOf(domains)
	if primary == nil {
		return &NewAddress{}, nil
	}
	taken, err := takenOn(ctx, s.db, primary.ID)
	if err != nil {
		return nil, err
	}
	emails, err := emailsOn(ctx, s.db, primary.Name)
	if err != nil {
		return nil, err
	}
	out := &NewAddress{On: true, Domain: &NamedDomain{ID: primary.ID, Name: primary.Name}}
	if strings.TrimSpace(name) == "" {
		return out, nil
	}
	out.LocalPart = Numbered(LocalPartFor(settings.AddressPattern, name, ""), func(l string) bool {
		return taken[l] || IsRoleName(l) || someoneElse(emails[l], uuid.Nil)
	})
	out.Address = out.LocalPart + "@" + primary.Name
	return out, nil
}

// switched is one person whose sign-in address changed.
type switched struct {
	userID               uuid.UUID
	name, personal, work string
	// old is the work address they signed in with before, for a new one.
	old string
}

// writeSwitch records in tx that a person's sign-in address moved from
// from to to, for reason.
func writeSwitch(ctx context.Context, tx pgx.Tx, orgID, actor, userID uuid.UUID, from, to, reason string) error {
	return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: actor, Action: "user.sign_in_changed",
		ResourceType: "user", ResourceID: &userID,
		Old: map[string]string{"address": from}, New: map[string]string{"address": to, "reason": reason}})
}

// tell sends each person their notice, after the change has committed, in
// the background: a notice that fails is logged and changes nothing.
func (s *Service) tell(orgID uuid.UUID, people []switched, back bool) {
	if s.notices == nil || len(people) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(len(people))*30*time.Second)
		defer cancel()
		var orgName string
		if err := s.db.QueryRow(ctx, `SELECT name FROM organizations WHERE id = $1`, orgID).Scan(&orgName); err != nil || orgName == "" {
			orgName = "your organization"
		}
		for _, p := range people {
			msg := s.notices.SignInChangedMessage(orgName, p.name, p.personal, p.work, p.old)
			if back {
				msg = s.notices.SignInBackMessage(orgName, p.name, p.personal, p.work)
			}
			sent := true
			if err := s.notices.Send(ctx, orgID, msg); err != nil {
				s.logger.Warn().Err(err).Str("user", p.userID.String()).Msg("mail: could not tell somebody where they sign in now")
				sent = false
			}
			// The administrator sees who could not be told (owner decision,
			// 27 December 2026), on the Mailboxes card.
			address := p.work
			if back {
				address = p.personal
			}
			if _, err := s.db.Exec(ctx, `INSERT INTO sign_in_notices (org_id, user_id, address, sent) VALUES ($1, $2, $3, $4)`,
				orgID, p.userID, address, sent); err != nil {
				s.logger.Warn().Err(err).Msg("mail: could not record whether somebody was told where they sign in")
			}
		}
	}()
}

// NotTold is somebody whose latest notice of where they sign in could not
// be sent.
type NotTold struct {
	UserID  uuid.UUID `json:"userId"`
	Name    string    `json:"name"`
	Email   string    `json:"email"`
	Address string    `json:"address"`
}

// NotToldPeople is everybody active in the organization whose latest notice
// of where they sign in could not be sent, by name.
func (s *Service) NotToldPeople(ctx context.Context, orgID uuid.UUID) ([]NotTold, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT ON (n.user_id) n.user_id, COALESCE(u.name, ''), u.email, n.address, n.sent
		FROM sign_in_notices n JOIN users u ON u.id = n.user_id
		WHERE n.org_id = $1 AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE)
		ORDER BY n.user_id, n.created_at DESC, n.id DESC`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NotTold{}
	for rows.Next() {
		var n NotTold
		var sent bool
		if err := rows.Scan(&n.UserID, &n.Name, &n.Email, &n.Address, &sent); err != nil {
			return nil, err
		}
		if !sent {
			out = append(out, n)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && strings.ToLower(out[j].Name) < strings.ToLower(out[j-1].Name); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// signedInWithWork is everybody of the organization signing in with a work
// address now: active people with an active mailbox of their own.
func signedInWithWork(ctx context.Context, tx pgx.Tx, orgID uuid.UUID) ([]switched, error) {
	rows, err := tx.Query(ctx, `
		SELECT u.id, COALESCE(u.name, ''), u.email, a.address
		FROM mailboxes mb
		JOIN users u ON u.id = mb.user_id
		JOIN mail_addresses a ON a.mailbox_id = mb.id AND a.kind = 'main' AND a.removed_at IS NULL AND a.released_at IS NULL
		WHERE mb.org_id = $1 AND mb.kind = 'personal' AND mb.state = 'active'
		  AND u.deleted_at IS NULL AND COALESCE(u.is_active, TRUE)`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []switched
	for rows.Next() {
		var p switched
		if err := rows.Scan(&p.userID, &p.name, &p.personal, &p.work); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ownLocalPart is the local part of email when it is on domain and may be a
// work address, else "".
func ownLocalPart(email, domain string) string {
	local, at, ok := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	if !ok || at != strings.ToLower(domain) || CheckLocalPart(local) != "" || IsRoleName(local) {
		return ""
	}
	return local
}

// explicitAddress checks the work address an administrator typed for
// userID on domain: an address, not a role name, and nobody else's.
func explicitAddress(ctx context.Context, q mailsetup.Querier, orgID, userID uuid.UUID, localPart string, domain mailsetup.DomainRef) (string, error) {
	local := strings.ToLower(strings.TrimSpace(localPart))
	if why := CheckLocalPart(local); why != "" {
		return "", apperrors.Field(apperrors.CodeValidation, "workLocalPart", why)
	}
	address := local + "@" + domain.Name
	h, err := holderOf(ctx, q, address)
	if err != nil {
		return "", err
	}
	if h != nil {
		sentence, reserved := clash(address, h)
		if reserved {
			// The Add member dialog has no box to give it away: choosing
			// another is the only way on.
			sentence = SentenceUsedBefore(address)
		}
		return "", apperrors.Field(apperrors.CodeConflict, "workLocalPart", sentence)
	}
	sentence, err := emailClash(ctx, q, orgID, userID, address)
	if err != nil {
		return "", err
	}
	if sentence != "" {
		return "", apperrors.Field(apperrors.CodeConflict, "workLocalPart", sentence)
	}
	return local, nil
}
