package mailsetup

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// SentenceScannerNeeded refuses "Turn on mailboxes" while virus scanning is
// not working (spec, section 11, "Mail on needs the scanner").
const SentenceScannerNeeded = "Virus scanning must be working first."

// ScannerNeeded answers a conflict with SentenceScannerNeeded unless this
// server has clamd and the milter (TEAMUP_CLAMD_ADDR, TEAMUP_CLAMAV_MILTER)
// and the virus scanner's monitor last saw both answer
// (virus_scanner_state), or the requirement is off
// (TEAMUP_MAIL_REQUIRE_SCANNER=false). Mailboxes already on stay on when the
// scanner stops later: only turning them on asks.
func (s *Service) ScannerNeeded(ctx context.Context) error {
	if !s.cfg.RequireScanner {
		return nil
	}
	if !s.cfg.ScannerOn || s.cfg.Milter == "" {
		return apperrors.New(apperrors.CodeConflict, SentenceScannerNeeded)
	}
	var clamd, milter bool
	err := s.db.QueryRow(ctx, `SELECT answering, milter_answering FROM virus_scanner_state`).Scan(&clamd, &milter)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// The monitor has not looked yet.
		return apperrors.New(apperrors.CodeConflict, SentenceScannerNeeded)
	case err != nil:
		return err
	case !clamd || !milter:
		return apperrors.New(apperrors.CodeConflict, SentenceScannerNeeded)
	}
	return nil
}
