package calls

import (
	"context"
	"time"
)

// RecordingStore is the object storage a recording's file lives in, as the
// calls service needs it: a short-lived link to read one, and deleting one
// with every older version a versioned bucket keeps.
//
// TODO(impl): D6, D9, G2, G4. Signatures only, so the acceptance tests compile.
type RecordingStore interface {
	// PresignGet is a link to read key that works for expiry. An empty
	// downloadName is for playing in place; otherwise the link downloads the
	// file under that name.
	PresignGet(ctx context.Context, key string, expiry time.Duration, downloadName string) (string, error)
	// RemoveAllVersions deletes key and every version of it.
	RemoveAllVersions(ctx context.Context, key string) error
}

// SetRecordingStore wires the storage recordings are read from and deleted in.
//
// TODO(impl): D6, D9, G2, G4.
func (s *Service) SetRecordingStore(store RecordingStore) {}

// SweepRecordings does what happens to recordings with time: it stops one whose
// room has been empty for two minutes or that reached the longest length, gives
// up on a start Egress never confirmed, fails rows whose egress LiveKit no
// longer knows, and deletes expired recordings. It runs at start and every minute.
//
// TODO(impl): C3, C4, C6, C7, G2.
func (s *Service) SweepRecordings(ctx context.Context) error { return nil }
