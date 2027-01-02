// Package tally counts failures that nothing else keeps a record of, so the
// weekly health check can say how many there were: a web push that never
// arrived, an email TeamUp could not send. Only a count per organization,
// kind and day is kept, never who or what it was.
//
// It depends on nothing but the database so the packages that fail
// (notifications, mail) can use it without importing the health check.
package tally

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Kind is what failed.
type Kind string

const (
	// Push is a web push the push service refused, or never took.
	Push Kind = "push"
	// Email is an invitation or notice TeamUp could not send.
	Email Kind = "email"
	// Mail is a TeamUp Mail message the mail engine did not send.
	Mail Kind = "mail"
)

// Execer is a pool, a connection or a transaction.
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Count adds one failure of kind for orgID today. It is best effort: a
// failure to count is dropped, never passed back to the caller, whose own
// failure is what matters.
func Count(ctx context.Context, db Execer, orgID uuid.UUID, kind Kind) {
	if db == nil || orgID == uuid.Nil {
		return
	}
	_, _ = db.Exec(ctx, `
		INSERT INTO health_failures (org_id, kind, day, n) VALUES ($1, $2, CURRENT_DATE, 1)
		ON CONFLICT (org_id, kind, day) DO UPDATE SET n = health_failures.n + 1`, orgID, string(kind))
}

// Since is how many failures of each kind orgID had from since's day on.
func Since(ctx context.Context, db *pgxpool.Pool, orgID uuid.UUID, since time.Time) (map[Kind]int, error) {
	rows, err := db.Query(ctx, `
		SELECT kind, SUM(n)::int FROM health_failures
		WHERE org_id = $1 AND day >= $2::date GROUP BY kind`, orgID, since.UTC().Format("2006-01-02"))
	if err != nil {
		return nil, fmt.Errorf("tally: read: %w", err)
	}
	defer rows.Close()
	out := map[Kind]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, fmt.Errorf("tally: read: %w", err)
		}
		out[Kind(k)] = n
	}
	return out, rows.Err()
}

// Prune forgets counts older than keep.
func Prune(ctx context.Context, db Execer, keep time.Duration) error {
	days := int(keep / (24 * time.Hour))
	if _, err := db.Exec(ctx, `DELETE FROM health_failures WHERE day < CURRENT_DATE - $1::int`, days); err != nil {
		return fmt.Errorf("tally: prune: %w", err)
	}
	return nil
}
