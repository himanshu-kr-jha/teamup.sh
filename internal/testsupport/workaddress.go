package testsupport

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SeedPassword is the password SeedUser gives everybody.
const SeedPassword = "correct-horse-battery"

// GiveWorkAddress gives a person a work address the way TeamUp Mail's
// mailboxes do (.scratch/mail/spec.md, section 9), written straight into the
// tables, for the packages that test signing in and TeamUp's own messages
// without the mail engine: the address's domain as the organization's proved
// primary domain, mailboxes on, an active personal mailbox and its main
// address.
func GiveWorkAddress(t *testing.T, p *pgxpool.Pool, orgID, userID uuid.UUID, address string) {
	t.Helper()
	ctx := context.Background()
	address = strings.ToLower(address)
	local, domain, ok := strings.Cut(address, "@")
	if !ok {
		t.Fatalf("not an address: %q", address)
	}
	domainID := ProveMailDomain(t, p, orgID, domain)
	if _, err := p.Exec(ctx, `
		INSERT INTO org_mail_settings (org_id, mailboxes_on) VALUES ($1, TRUE)
		ON CONFLICT (org_id) DO UPDATE SET mailboxes_on = TRUE`, orgID); err != nil {
		t.Fatalf("turn mailboxes on: %v", err)
	}
	var mailboxID uuid.UUID
	err := p.QueryRow(ctx, `
		SELECT id FROM mailboxes WHERE user_id = $1 AND kind = 'personal' AND state = 'active'`, userID).Scan(&mailboxID)
	if err == pgx.ErrNoRows {
		err = p.QueryRow(ctx, `
			INSERT INTO mailboxes (org_id, kind, user_id, name)
			VALUES ($1, 'personal', $2, (SELECT name FROM users WHERE id = $2)) RETURNING id`, orgID, userID).Scan(&mailboxID)
	}
	if err != nil {
		t.Fatalf("the mailbox: %v", err)
	}
	// An earlier main address becomes an old one, as a new main address does.
	if _, err := p.Exec(ctx, `
		UPDATE mail_addresses SET kind = 'old' WHERE mailbox_id = $1 AND kind = 'main' AND removed_at IS NULL AND released_at IS NULL`, mailboxID); err != nil {
		t.Fatalf("the old address: %v", err)
	}
	if _, err := p.Exec(ctx, `
		INSERT INTO mail_addresses (org_id, domain_id, local_part, address, kind, mailbox_id)
		VALUES ($1, $2, $3, $4, 'main', $5)`, orgID, domainID, local, address, mailboxID); err != nil {
		t.Fatalf("the address %s: %v", address, err)
	}
}

// CloseMailbox closes a person's mailbox and lets its addresses go, as
// turning mailboxes off does.
func CloseMailbox(t *testing.T, p *pgxpool.Pool, userID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	if _, err := p.Exec(ctx, `
		UPDATE mail_addresses SET removed_at = COALESCE(removed_at, NOW()), released_at = NOW()
		WHERE released_at IS NULL AND mailbox_id IN (SELECT id FROM mailboxes WHERE user_id = $1 AND kind = 'personal')`, userID); err != nil {
		t.Fatalf("let the addresses go: %v", err)
	}
	if _, err := p.Exec(ctx, `UPDATE mailboxes SET state = 'closed' WHERE user_id = $1 AND kind = 'personal'`, userID); err != nil {
		t.Fatalf("close the mailbox: %v", err)
	}
}

// ProveMailDomain lists domain as one of the organization's proved mail
// domains, its primary one when it has none yet, and answers its id.
func ProveMailDomain(t *testing.T, p *pgxpool.Pool, orgID uuid.UUID, domain string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	domain = strings.ToLower(domain)
	var domainID uuid.UUID
	err := p.QueryRow(ctx, `SELECT id FROM mail_domains WHERE org_id = $1 AND name = $2 AND removed_at IS NULL`, orgID, domain).Scan(&domainID)
	if err == pgx.ErrNoRows {
		var primary bool
		if err := p.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM mail_domains WHERE org_id = $1 AND is_primary AND removed_at IS NULL)`, orgID).Scan(&primary); err != nil {
			t.Fatalf("read the primary domain: %v", err)
		}
		err = p.QueryRow(ctx, `
			INSERT INTO mail_domains (org_id, name, is_primary, verify_token, verified_at)
			VALUES ($1, $2, $3, $4, NOW()) RETURNING id`, orgID, domain, primary, uuid.NewString()).Scan(&domainID)
	}
	if err != nil {
		t.Fatalf("the domain %s: %v", domain, err)
	}
	return domainID
}
