package files

import (
	"context"

	"github.com/google/uuid"
)

// RecordingAccess answers who may watch a call recording, which is the calls
// service's rule and not the organization's: the files service asks it for any
// key under recordings/.
//
// TODO(impl): D4. Signature only, so the acceptance tests compile.
type RecordingAccess interface {
	MayWatchRecording(ctx context.Context, orgID, userID uuid.UUID, objectKey string) (bool, error)
}

// SetRecordingAccess wires the calls service's answer.
//
// TODO(impl): D4.
func (s *Service) SetRecordingAccess(access RecordingAccess) {}
