package system

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/teamup/teamup/internal/testsupport"
)

func gauge(t *testing.T, name string) (float64, bool) {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() == name && len(f.GetMetric()) > 0 {
			return f.GetMetric()[0].GetGauge().GetValue(), true
		}
	}
	return 0, false
}

// The monitoring kit's "backup missed" alert reads these: the newest backup,
// and the newest that worked, which a failed upload is not.
func TestTheBackupGaugesFollowTheBackupsOwnRecord(t *testing.T) {
	pool := testsupport.DB(t)
	ctx := context.Background()
	ok := time.Date(2026, 12, 27, 23, 55, 0, 0, time.UTC)
	failed := ok.Add(24 * time.Hour)
	if _, err := pool.Exec(ctx, `INSERT INTO backup_runs (finished_at, size_bytes, uploaded, problem) VALUES
		($1, 1000, NULL, NULL), ($2, 2000, false, 'the bucket answered 403')`, ok, failed); err != nil {
		t.Fatal(err)
	}
	s := New(Deps{DB: pool})
	s.recordGauges(ctx)

	for name, want := range map[string]float64{
		"teamup_backup_last_run_timestamp_seconds":     float64(failed.Unix()),
		"teamup_backup_last_success_timestamp_seconds": float64(ok.Unix()),
		"teamup_backup_last_size_bytes":                2000,
		"teamup_calls_active":                          0,
		"teamup_call_participants":                     0,
	} {
		got, found := gauge(t, name)
		if !found || got != want {
			t.Errorf("%s = %v (exposed %v), want %v", name, got, found, want)
		}
	}
}
