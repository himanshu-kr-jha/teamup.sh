package mailbox

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/mailhost"
)

// What each mailbox stores and may store (spec, "Mail and the quota"):
// mail_usage holds each mailbox's bytes as the engine last measured them,
// refreshed after each delivery event and every hour; and each person's
// account in the engine may hold their quota less everything else they
// store, kept so by SyncQuota after a mailbox is made, every 10 minutes and
// whenever it is called.

// RefreshUsage measures the given mailboxes again in the engine.
func (s *Service) RefreshUsage(ctx context.Context, mailboxIDs []uuid.UUID) error {
	if !s.Installed() || len(mailboxIDs) == 0 {
		return nil
	}
	rows, err := s.db.Query(ctx, `SELECT id, org_id, engine_id FROM mailboxes WHERE id = ANY($1) AND engine_id IS NOT NULL`, mailboxIDs)
	if err != nil {
		return err
	}
	type box struct {
		id, org uuid.UUID
	}
	byEngine := map[string]box{}
	var ids []string
	for rows.Next() {
		var b box
		var eid string
		if err := rows.Scan(&b.id, &b.org, &eid); err != nil {
			rows.Close()
			return err
		}
		byEngine[eid] = b
		ids = append(ids, eid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	used, err := s.engine().UsedBytes(ctx, ids)
	if err != nil {
		return err
	}
	for eid, n := range used {
		b := byEngine[eid]
		if _, err := s.db.Exec(ctx, `
			INSERT INTO mail_usage (mailbox_id, org_id, bytes, measured_at) VALUES ($1, $2, $3, NOW())
			ON CONFLICT (mailbox_id) DO UPDATE SET bytes = EXCLUDED.bytes, measured_at = NOW()`, b.id, b.org, n); err != nil {
			return err
		}
	}
	return nil
}

// RefreshAllUsage measures every mailbox on the server again.
func (s *Service) RefreshAllUsage(ctx context.Context) error {
	ids, err := s.ids(ctx, `SELECT id FROM mailboxes WHERE state <> 'closed' AND engine_id IS NOT NULL`)
	if err != nil {
		return err
	}
	for start := 0; start < len(ids); start += 200 {
		if err := s.RefreshUsage(ctx, ids[start:min(start+200, len(ids))]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) ids(ctx context.Context, sql string, args ...any) ([]uuid.UUID, error) {
	rows, err := s.db.Query(ctx, sql, args...)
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

// SyncQuota sets the most the person's mailbox may hold in the engine to
// their quota less everything else they store, when it has changed: so the
// engine refuses new mail once files and mail together fill the quota.
func (s *Service) SyncQuota(ctx context.Context, userID uuid.UUID) error {
	if !s.Installed() || s.quota == nil {
		return nil
	}
	var (
		mailboxID, orgID uuid.UUID
		engineID         string
		have             *int64
		known            bool
	)
	err := s.db.QueryRow(ctx, `
		SELECT mb.id, mb.org_id, mb.engine_id, mu.engine_quota_bytes, COALESCE(mu.engine_quota_known, FALSE)
		FROM mailboxes mb LEFT JOIN mail_usage mu ON mu.mailbox_id = mb.id
		WHERE mb.user_id = $1 AND mb.kind = 'personal' AND mb.state = 'active' AND mb.engine_id IS NOT NULL`, userID).
		Scan(&mailboxID, &orgID, &engineID, &have, &known)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	}
	want, err := s.quota.MailRoom(ctx, orgID, userID)
	if err != nil {
		return err
	}
	if known && sameLimit(have, want) {
		return nil
	}
	if err := s.engine().SetDiskQuota(ctx, engineID, want); err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO mail_usage (mailbox_id, org_id, engine_quota_bytes, engine_quota_known) VALUES ($1, $2, $3, TRUE)
		ON CONFLICT (mailbox_id) DO UPDATE SET engine_quota_bytes = EXCLUDED.engine_quota_bytes, engine_quota_known = TRUE`,
		mailboxID, orgID, want)
	return err
}

func sameLimit(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// SyncAllQuotas is SyncQuota for everybody with a mailbox.
func (s *Service) SyncAllQuotas(ctx context.Context) error {
	users, err := s.ids(ctx, `SELECT user_id FROM mailboxes WHERE kind = 'personal' AND state = 'active' AND engine_id IS NOT NULL AND user_id IS NOT NULL`)
	if err != nil {
		return err
	}
	for _, u := range users {
		if err := s.SyncQuota(ctx, u); err != nil {
			return err
		}
	}
	return nil
}

// handleEvents measures a mailbox again after the engine delivered to it.
// The engine waits for the answer, so the work is done beside it.
func (s *Service) handleEvents(_ context.Context, events []mailhost.Event) {
	var addresses []string
	for _, e := range events {
		if strings.HasPrefix(e.Type, "message-ingest.") || e.Type == "delivery.delivered" {
			for _, a := range e.Fields().Recipients() {
				addresses = append(addresses, strings.ToLower(a))
			}
		}
	}
	if len(addresses) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.RefreshAddresses(ctx, addresses); err != nil {
			s.logger.Warn().Err(err).Msg("mail: could not measure a mailbox after a delivery")
		}
	}()
}

// RefreshAddresses measures again the mailboxes the addresses deliver into.
func (s *Service) RefreshAddresses(ctx context.Context, addresses []string) error {
	ids, err := s.ids(ctx, `
		SELECT DISTINCT mailbox_id FROM mail_addresses
		WHERE lower(address) = ANY($1) AND released_at IS NULL AND mailbox_id IS NOT NULL`, addresses)
	if err != nil {
		return err
	}
	return s.RefreshUsage(ctx, ids)
}

// Run is the mailboxes' background work until ctx ends: the quotas every 10
// minutes; the usage, the mailing lists (aliases and team addresses), the
// automatic replies of leave that ended and leavers' forwards whose 30 days
// are over every hour.
func (s *Service) Run(ctx context.Context) {
	if !s.Installed() {
		return
	}
	quotas := time.NewTicker(10 * time.Minute)
	usage := time.NewTicker(time.Hour)
	defer quotas.Stop()
	defer usage.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-quotas.C:
			if err := s.SyncAllQuotas(ctx); err != nil {
				s.logger.Warn().Err(err).Msg("mail: could not bring the mailboxes' quotas up to date")
			}
		case <-usage.C:
			if err := s.RefreshAllUsage(ctx); err != nil {
				s.logger.Warn().Err(err).Msg("mail: could not measure the mailboxes")
			}
			if err := s.RefreshLists(ctx); err != nil {
				s.logger.Warn().Err(err).Msg("mail: could not bring the mailing lists up to date")
			}
			if err := s.MoveOnLeaveReplies(ctx); err != nil {
				s.logger.Warn().Err(err).Msg("mail: could not move automatic replies on from leave that ended")
			}
			if err := s.SweepLeavers(ctx); err != nil {
				s.logger.Warn().Err(err).Msg("mail: could not end leavers' forwards whose 30 days are over")
			}
		}
	}
}
