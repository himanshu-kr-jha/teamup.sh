package calls

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
)

// Egress throws away a job stopped before its recorder has joined the room, so
// a Stop pressed in the first seconds waits for Egress to say it is recording,
// and the file is saved rather than lost.
func TestStoppingBeforeEgressHasStartedStopsItOnceItHas(t *testing.T) {
	e, media, _ := recEnv(t)
	at := time.Now()
	boss := e.person(t, "Boss Bea early", "manager")
	call := e.call(t, e.org.OwnerID, boss)
	present(media, call.RoomName, boss, true)
	e.mustDeliver(t, joinedEv(call.RoomName, boss, "PA_"+uuid.NewString()[:6], at))
	wantCode(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)

	wantCode(t, stopRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)
	if got := media.stops(); len(got) != 0 {
		t.Fatalf("an egress still starting is not stopped yet: %v", got)
	}
	if rec := mustOneRecording(t, e.asOwner(t), call.ID); rec.Status != "finalising" {
		t.Fatalf("stopped, as far as everybody is concerned: %+v", rec)
	}

	e.mustDeliver(t, egressEv("egress_updated", egressOf(1), call.RoomName, livekit.EgressStatus_EGRESS_ACTIVE, at.Add(5*time.Second)))
	if got := media.stops(); len(got) != 1 || got[0] != egressOf(1) {
		t.Fatalf("once recording, its own egress is stopped: %v", got)
	}
	if rec := mustOneRecording(t, e.asOwner(t), call.ID); rec.Status != "finalising" {
		t.Errorf("still finalising until the file is uploaded: %+v", rec)
	}

	e.mustDeliver(t, egressEndedEv(egressOf(1), call.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, at, at.Add(6*time.Second), 4096, ""))
	if rec := mustOneRecording(t, e.asOwner(t), call.ID); rec.Status != "ready" {
		t.Errorf("and then ready: %+v", rec)
	}
}
