package files

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// QuotaChecker is the storage quota's check (internal/quota). It is an
// interface so this package does not import quota, whose tests import this one.
type QuotaChecker interface {
	// Check refuses, with apperrors.CodeQuotaExceeded, a file of the declared
	// size that would not fit the person's quota or the organization's total.
	Check(ctx context.Context, orgID, userID uuid.UUID, filename string, size int64) error
	// CheckTx is the same with the stored size, inside the transaction that
	// writes the row, holding a lock on the owner until it ends.
	CheckTx(ctx context.Context, tx pgx.Tx, orgID, userID uuid.UUID, filename string, size int64) error
}

// SetQuota wires the quota check. Without it nothing is refused for size
// beyond the single-file limit.
func (s *Service) SetQuota(q QuotaChecker) { s.quota = q }

// countsAgainstQuota says whether files of a category count against the
// person who uploads them. Profile pictures, exports and recordings do not.
func countsAgainstQuota(category string) bool {
	return category == "chat" || category == "tasks"
}

// checkDeclared is the check with the size the browser declares, before any
// bytes move.
func (s *Service) checkDeclared(ctx context.Context, req UploadRequest) error {
	if s.quota == nil || !countsAgainstQuota(req.Category) {
		return nil
	}
	orgID, err := uuid.Parse(req.OrgID)
	if err != nil {
		return nil // already refused by the access check
	}
	userID, err := uuid.Parse(req.UserID)
	if err != nil {
		return nil
	}
	return s.quota.Check(ctx, orgID, userID, req.Filename, req.Size)
}
