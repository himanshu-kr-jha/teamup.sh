package mailsetup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// What the mailboxes of stage 2 (internal/mailbox) need of mail setup: the
// organization's domains as the engine knows them, its settings, and whether
// it may turn mailboxes on.

// Querier is the pool or a transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// DomainRef is a proved domain as the mailboxes use it.
type DomainRef struct {
	ID      uuid.UUID
	Name    string
	Primary bool
	// EngineID is the domain's id in the engine; empty until the outbox has
	// made it there.
	EngineID string
}

// ProvedDomains is the organization's proved domains, the primary first.
func ProvedDomains(ctx context.Context, q Querier, orgID uuid.UUID) ([]DomainRef, error) {
	rows, err := q.Query(ctx, `
		SELECT id, name, is_primary, COALESCE(engine_id, '') FROM mail_domains
		WHERE org_id = $1 AND verified_at IS NOT NULL AND removed_at IS NULL
		ORDER BY is_primary DESC, name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DomainRef
	for rows.Next() {
		var d DomainRef
		if err := rows.Scan(&d.ID, &d.Name, &d.Primary, &d.EngineID); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// OrgSettings is the part of an organization's mail settings the mailboxes read.
type OrgSettings struct {
	MailboxesOn        bool
	AddressPattern     string
	DailySendLimit     int
	MaxAttachmentBytes int64
}

// ReadSettings is the organization's mail settings, the defaults when it has none.
func ReadSettings(ctx context.Context, q Querier, orgID uuid.UUID) (OrgSettings, error) {
	s := OrgSettings{AddressPattern: "first.last", DailySendLimit: 500, MaxAttachmentBytes: 26214400}
	err := q.QueryRow(ctx, `SELECT mailboxes_on, address_pattern, daily_send_limit, max_attachment_bytes FROM org_mail_settings WHERE org_id = $1`, orgID).
		Scan(&s.MailboxesOn, &s.AddressPattern, &s.DailySendLimit, &s.MaxAttachmentBytes)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	return s, err
}

// EnsureSettingsRow makes the organization's settings row when it has none
// and locks it for the rest of tx, so one change of mailboxes runs at a time.
func EnsureSettingsRow(ctx context.Context, tx pgx.Tx, orgID uuid.UUID) error {
	if err := ensureRow(ctx, tx, orgID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `SELECT 1 FROM org_mail_settings WHERE org_id = $1 FOR UPDATE`, orgID)
	return err
}

// MailHostname is the host name mail apps connect to.
func (s *Service) MailHostname() string { return s.cfg.MailHostname }

// The records that must be green before mailboxes can be turned on: every
// check but MX, which only changes once they are on.
var mailboxRecords = []string{"verify", "host", "ptr", "spf", "dkim", "dmarc"}

// NeedBlobStore is what the needs list says while the engine still keeps
// mail in its own database rather than in the bucket.
const NeedBlobStore = "mail storage in the bucket (restart the mail server once)"

// MailboxesNeeds is what is missing before mailboxes can be turned on: a
// proved primary domain the engine has, its checks other than MX green, and
// the engine keeping mail in the bucket. With fresh, the primary domain's
// checks are run now rather than read as they were last stored. While virus
// scanning is required and not working, SentenceScannerNeeded is the last
// need, a sentence of its own.
func (s *Service) MailboxesNeeds(ctx context.Context, orgID uuid.UUID, fresh bool) ([]string, error) {
	needs, err := s.mailboxesNeeds(ctx, orgID, fresh)
	if err != nil {
		return nil, err
	}
	if err := s.ScannerNeeded(ctx); err != nil {
		if apperrors.GetCode(err) != apperrors.CodeConflict {
			return nil, err
		}
		needs = append(needs, SentenceScannerNeeded)
	}
	return needs, nil
}

func (s *Service) mailboxesNeeds(ctx context.Context, orgID uuid.UUID, fresh bool) ([]string, error) {
	if !s.Installed() {
		return nil, errNotInstalled
	}
	d, err := s.primary(ctx, s.db, orgID)
	if err != nil {
		return nil, err
	}
	if d == nil || !d.Verified {
		return []string{"a proved domain"}, nil
	}
	if fresh {
		if _, err := s.runDomainChecks(ctx, d); err != nil {
			return nil, err
		}
	}
	states := map[string]string{}
	rows, err := s.db.Query(ctx, `SELECT record, state FROM mail_dns_checks WHERE domain_id = $1`, d.ID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var rec, st string
		if err := rows.Scan(&rec, &st); err != nil {
			rows.Close()
			return nil, err
		}
		states[rec] = st
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	needs := []string{}
	for _, rec := range mailboxRecords {
		if states[rec] != string(StateOK) {
			needs = append(needs, RecordName(rec))
		}
	}
	if d.engineID == "" {
		needs = append(needs, "the mail server")
		return needs, nil
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	kind, err := s.engine.BlobStoreKind(pingCtx)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil && !s.blobsInBucket:
		needs = append(needs, "the mail server")
	case err != nil:
		// The engine has stopped since it was seen keeping mail in the
		// bucket: turning on still goes ahead, and its accounts are made
		// through the outbox once it is back (MB-16).
	case kind != "S3":
		s.blobsInBucket = false
		needs = append(needs, NeedBlobStore)
	default:
		s.blobsInBucket = true
	}
	return needs, nil
}

// SentenceDomainHasAddresses refuses to remove a domain people's addresses are on.
func SentenceDomainHasAddresses(domain string) string {
	return fmt.Sprintf("Move or remove the addresses on %s first.", domain)
}

// NeedsSentence is the refusal naming what is missing: "Needs: SPF, DKIM".
func NeedsSentence(needs []string) string {
	return fmt.Sprintf("Needs: %s", strings.Join(needs, ", "))
}
