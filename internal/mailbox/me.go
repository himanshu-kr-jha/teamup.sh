package mailbox

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/mailhost"
	"github.com/teamup/teamup/internal/mailsetup"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// A person's own mail: their addresses, what their mailbox stores, their
// app passwords, and how a mail app connects (Settings, Mail).

// The ports a mail app uses (spec, "App passwords").
const (
	IMAPPort          = 993
	SMTPPort          = 465
	SMTPStartTLSPort  = 587
	maxLabel          = 60
	maxAppPasswordsUI = mailhost.MaxAppPasswords
)

// MeAddress is one of the person's addresses.
type MeAddress struct {
	Address string `json:"address"`
	Kind    string `json:"kind"`
}

// AppPassword is an app password as the person sees it: never its secret.
type AppPassword struct {
	ID        uuid.UUID `json:"id"`
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"createdAt"`
}

// Connect is what a mail app needs.
type Connect struct {
	IMAPHost         string `json:"imapHost"`
	IMAPPort         int    `json:"imapPort"`
	SMTPHost         string `json:"smtpHost"`
	SMTPPort         int    `json:"smtpPort"`
	SMTPStartTLSPort int    `json:"smtpStartTlsPort"`
	Username         string `json:"username"`
}

// Me is GET /api/mail/me: {"on": false} for somebody without a mailbox.
type Me struct {
	On           bool          `json:"on"`
	Addresses    []MeAddress   `json:"addresses"`
	Mailbox      *MeMailbox    `json:"mailbox"`
	AppPasswords []AppPassword `json:"appPasswords"`
	Connect      *Connect      `json:"connect"`
}

// MeMailbox is the person's mailbox.
type MeMailbox struct {
	ID        uuid.UUID `json:"id"`
	UsedBytes int64     `json:"usedBytes"`
}

// Me is the person's own mail, or {on: false} without a mailbox.
func (s *Service) Me(ctx context.Context, orgID, userID uuid.UUID) (*Me, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	id, _, err := personalMailbox(ctx, s.db, orgID, userID)
	if errors.Is(err, errNoMailbox) {
		return &Me{On: false}, nil
	}
	if err != nil {
		return nil, err
	}
	out := &Me{On: true, Mailbox: &MeMailbox{ID: id}, Addresses: []MeAddress{}, AppPasswords: []AppPassword{}}
	if err := s.db.QueryRow(ctx, `SELECT COALESCE((SELECT bytes FROM mail_usage WHERE mailbox_id = $1), 0)`, id).Scan(&out.Mailbox.UsedBytes); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `
		SELECT address, kind FROM mail_addresses
		WHERE mailbox_id = $1 AND removed_at IS NULL AND released_at IS NULL
		ORDER BY kind <> 'main', created_at DESC`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a MeAddress
		if err := rows.Scan(&a.Address, &a.Kind); err != nil {
			rows.Close()
			return nil, err
		}
		out.Addresses = append(out.Addresses, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out.AppPasswords, err = s.appPasswords(ctx, id); err != nil {
		return nil, err
	}
	username := ""
	if len(out.Addresses) > 0 {
		username = out.Addresses[0].Address
	}
	host := s.setup.MailHostname()
	out.Connect = &Connect{IMAPHost: host, IMAPPort: IMAPPort, SMTPHost: host, SMTPPort: SMTPPort, SMTPStartTLSPort: SMTPStartTLSPort, Username: username}
	return out, nil
}

func (s *Service) appPasswords(ctx context.Context, mailboxID uuid.UUID) ([]AppPassword, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, label, created_at FROM mail_app_passwords
		WHERE mailbox_id = $1 AND revoked_at IS NULL ORDER BY created_at, id`, mailboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AppPassword{}
	for rows.Next() {
		var p AppPassword
		if err := rows.Scan(&p.ID, &p.Label, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// MadePassword is an app password just made: its secret is shown this once.
type MadePassword struct {
	AppPassword
	Secret string `json:"secret"`
}

// MakeAppPassword makes an app password on the person's account and answers
// its secret, once; TeamUp keeps only its label and the engine's id.
func (s *Service) MakeAppPassword(ctx context.Context, orgID, userID uuid.UUID, label string) (*MadePassword, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	label = strings.Join(strings.Fields(label), " ")
	if label == "" {
		return nil, apperrors.Field(apperrors.CodeValidation, "label", "Give it a label, such as Phone.")
	}
	if utf8.RuneCountInString(label) > maxLabel {
		return nil, apperrors.Field(apperrors.CodeValidation, "label", "At most 60 characters.")
	}
	var out *MadePassword
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		id, engineID, err := personalMailbox(ctx, tx, orgID, userID)
		if err != nil {
			return err
		}
		// One maker at a time per mailbox, so the count holds.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM mailboxes WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		if engineID == "" {
			return conflict(SentenceWaitForAccount)
		}
		var live int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM mail_app_passwords WHERE mailbox_id = $1 AND revoked_at IS NULL`, id).Scan(&live); err != nil {
			return err
		}
		if live >= maxAppPasswordsUI {
			return conflict(SentenceTooMany)
		}
		made, err := s.engine().CreateAppPassword(ctx, engineID, label)
		if err != nil {
			if errors.Is(err, mailhost.ErrUnavailable) {
				return apperrors.Wrap(err, apperrors.CodeUnavailable, SentenceEngineDown)
			}
			return err
		}
		out = &MadePassword{Secret: made.Secret}
		out.Label = label
		if err := tx.QueryRow(ctx, `
			INSERT INTO mail_app_passwords (org_id, mailbox_id, user_id, label, engine_id) VALUES ($1, $2, $3, $4, $5)
			RETURNING id, created_at`, orgID, id, userID, label, made.ID).Scan(&out.ID, &out.CreatedAt); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: userID, Action: "mail.app_password_made", ResourceType: "mail",
			ResourceID: &out.ID, New: map[string]string{"label": label}})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RevokeAppPassword revokes one of the person's own app passwords; the
// engine is told through the outbox.
func (s *Service) RevokeAppPassword(ctx context.Context, orgID, userID, id uuid.UUID) error {
	if !s.Installed() {
		return errNotInstalled
	}
	err := s.inTx(ctx, func(tx pgx.Tx) error {
		var mailboxID uuid.UUID
		var label string
		var engineID *string
		err := tx.QueryRow(ctx, `
			UPDATE mail_app_passwords SET revoked_at = NOW()
			WHERE id = $1 AND org_id = $2 AND user_id = $3 AND revoked_at IS NULL
			RETURNING mailbox_id, label, engine_id`, id, orgID, userID).Scan(&mailboxID, &label, &engineID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(apperrors.CodeNotFound, "That app password was not found.")
		}
		if err != nil {
			return err
		}
		eid := ""
		if engineID != nil {
			eid = *engineID
		}
		if err := mailsetup.Enqueue(ctx, tx, orgID, jobRevoke, &mailboxID, map[string]any{"mailboxId": mailboxID, "engineId": eid}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: userID, Action: "mail.app_password_revoked", ResourceType: "mail",
			ResourceID: &id, Old: map[string]string{"label": label}})
	})
	if err != nil {
		return err
	}
	s.runSoon(ctx)
	return nil
}

// LeaverTx is the mailbox's side of deactivating somebody, inside the
// transaction that deactivates them: every app password is revoked (in the
// engine through the outbox), and the mailbox becomes a leaver's, which keeps
// receiving while nobody can open it (until stage 8); its addresses stay
// reserved. The answered function (nil allowed) runs once that has committed.
func (s *Service) LeaverTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID) (func(context.Context), error) {
	if !s.Installed() {
		return nil, nil
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		UPDATE mailboxes SET state = 'leaver'
		WHERE org_id = $1 AND user_id = $2 AND kind = 'personal' AND state = 'active'
		RETURNING id`, orgID, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE mail_app_passwords SET revoked_at = NOW() WHERE mailbox_id = $1 AND revoked_at IS NULL`, id); err != nil {
		return nil, err
	}
	if err := mailsetup.Enqueue(ctx, tx, orgID, jobRevokeAll, &id, map[string]any{"mailboxId": id}); err != nil {
		return nil, err
	}
	if err := mailsetup.Enqueue(ctx, tx, orgID, jobRoles, nil, map[string]any{}); err != nil {
		return nil, err
	}
	// A leaver is taken off every alias and team address.
	if err := refreshPeopleTx(ctx, tx, orgID); err != nil {
		return nil, err
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, Action: "mail.mailbox_leaver", ResourceType: "mail", ResourceID: &id,
		New: map[string]string{"user": userID.String()}}); err != nil {
		return nil, err
	}
	return func(ctx context.Context) { s.runSoon(ctx) }, nil
}
