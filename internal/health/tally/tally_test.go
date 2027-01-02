package tally_test

import (
	"context"
	"testing"
	"time"

	"github.com/teamup/teamup/internal/health/tally"
	"github.com/teamup/teamup/internal/testsupport"
)

func TestCountsFailuresPerOrganizationKindAndDay(t *testing.T) {
	db := testsupport.DB(t)
	testsupport.Truncate(t, db)
	ctx := context.Background()
	a := testsupport.SeedOrg(t, db)
	b := testsupport.SeedOrg(t, db)

	tally.Count(ctx, db, a.ID, tally.Push)
	tally.Count(ctx, db, a.ID, tally.Push)
	tally.Count(ctx, db, a.ID, tally.Email)
	tally.Count(ctx, db, b.ID, tally.Push)

	since := time.Now().Add(-24 * time.Hour)
	got, err := tally.Since(ctx, db, a.ID, since)
	if err != nil {
		t.Fatal(err)
	}
	if got[tally.Push] != 2 || got[tally.Email] != 1 || got[tally.Mail] != 0 {
		t.Errorf("org a = %v, want push 2, email 1, mail 0", got)
	}
	other, err := tally.Since(ctx, db, b.ID, since)
	if err != nil {
		t.Fatal(err)
	}
	if other[tally.Push] != 1 || other[tally.Email] != 0 {
		t.Errorf("org b = %v, want push 1 only: another organization's failures are not counted", other)
	}
}

func TestAnUnknownOrganizationIsNotCounted(t *testing.T) {
	db := testsupport.DB(t)
	testsupport.Truncate(t, db)
	// No organization: the count is dropped, never an error that stops a push.
	tally.Count(context.Background(), db, [16]byte{}, tally.Push)
}

func TestPruneKeepsTheLastNinetyDays(t *testing.T) {
	db := testsupport.DB(t)
	testsupport.Truncate(t, db)
	ctx := context.Background()
	a := testsupport.SeedOrg(t, db)
	if _, err := db.Exec(ctx, `INSERT INTO health_failures (org_id, kind, day, n) VALUES
		($1, 'push', CURRENT_DATE - 120, 4), ($1, 'push', CURRENT_DATE - 10, 3)`, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := tally.Prune(ctx, db, 90*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(ctx, `SELECT COALESCE(SUM(n), 0) FROM health_failures`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("kept %d, want only the 3 from 10 days ago", n)
	}
}
