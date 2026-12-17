package calls

// QA findings 2, 3 and 4 (.scratch/call-recording-live/qa-report.md): a job
// Egress finished while its webhook was lost, stops that are not somebody
// pressing Stop while Egress is still starting, a call where nobody has a
// camera or microphone on, and stopping a call that is not there.

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"

	"github.com/teamup/teamup/internal/testsupport"
)

// completeJob is what LiveKit says about an egress that saved its file.
func completeJob(egressID string, started, ended time.Time, size int64) *livekit.EgressInfo {
	return &livekit.EgressInfo{
		EgressId: egressID, Status: livekit.EgressStatus_EGRESS_COMPLETE,
		StartedAt: started.UnixNano(), EndedAt: ended.UnixNano(),
		FileResults: []*livekit.FileInfo{{
			Filename: "recording.mp4", StartedAt: started.UnixNano(), EndedAt: ended.UnixNano(),
			Duration: ended.Sub(started).Nanoseconds(), Size: size,
		}},
	}
}

func sweep(t *testing.T, e *lkEnv) {
	t.Helper()
	if err := e.svc.SweepRecordings(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// A stopped recording whose "saved" webhook never came is finished from what
// LiveKit says about the job: ready, with its length and size, and kept.
func TestTheSweepFinishesAStoppedRecordingWhoseSaveWasNeverReported(t *testing.T) {
	e, media, store := recEnv(t)
	t0 := time.Now().Truncate(time.Second)
	move := fixedClock(e, t0)
	a := startConfirmed(t, e, media, t0, "Lost webhook")
	wantCode(t, stopRec(t, e.as(t, a.boss, "manager"), a.call.ID), http.StatusOK)
	media.job(completeJob(egressOf(1), t0, t0.Add(65*time.Second), 1234567))

	move(finaliseGrace + time.Minute)
	sweep(t, e)
	rec := mustOneRecording(t, e.asOwner(t), a.call.ID)
	if rec.Status != "ready" || rec.Error != nil {
		t.Fatalf("saved, not lost: %+v", rec)
	}
	if rec.DurationMs == nil || *rec.DurationMs != 65000 || rec.SizeBytes == nil || *rec.SizeBytes != 1234567 {
		t.Errorf("with the length and size LiveKit reports: %+v %+v", rec.DurationMs, rec.SizeBytes)
	}
	if rec.ExpiresAt == nil || rec.ExpiresAt.Before(t0.Add(80*24*time.Hour)) {
		t.Errorf("kept for the organization's retention: %+v", rec.ExpiresAt)
	}

	move(time.Minute)
	sweep(t, e)
	if n := len(store.removals()); n != 0 {
		t.Errorf("its file is not deleted: %v", store.removals())
	}
	if titles := bellTitles(t, e, a.boss); !strings.Contains(strings.Join(titles, "\n"), "is ready") {
		t.Errorf("the starter is told it is ready: %q", titles)
	}
}

// A recording Egress ended by itself, unreported, is finished on the next sweep,
// and the room is told it is no longer recorded.
func TestTheSweepFinishesARunningRecordingEgressEndedUnreported(t *testing.T) {
	e, media, _ := recEnv(t)
	t0 := time.Now().Truncate(time.Second)
	fixedClock(e, t0)
	a := startConfirmed(t, e, media, t0.Add(-time.Minute), "Ended alone")
	media.job(completeJob(egressOf(1), t0.Add(-time.Minute), t0, 4096))

	sweep(t, e)
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "ready" {
		t.Fatalf("saved: %+v", rec)
	}
	if p := lastPacket(t, media, a.call.RoomName); p.Active {
		t.Errorf("the room is told it is no longer recorded: %+v", p)
	}
}

// A job LiveKit reports failed keeps Egress's own reason, not "lost".
func TestTheSweepKeepsEgresssReasonForAnUnreportedFailure(t *testing.T) {
	e, media, _ := recEnv(t)
	t0 := time.Now().Truncate(time.Second)
	fixedClock(e, t0)
	a := startConfirmed(t, e, media, t0.Add(-time.Minute), "Crashed")
	media.job(&livekit.EgressInfo{EgressId: egressOf(1), Status: livekit.EgressStatus_EGRESS_FAILED, Error: "Chrome crashed", EndedAt: t0.UnixNano()})

	sweep(t, e)
	rec := mustOneRecording(t, e.asOwner(t), a.call.ID)
	if rec.Status != "failed" || rec.Error == nil || *rec.Error != "Chrome crashed" {
		t.Errorf("failed with Egress's reason: %+v", rec)
	}
}

// A "started" webhook that never came does not make the sweep give up on a job
// LiveKit says is recording.
func TestTheSweepConfirmsAStartWhoseWebhookWasLost(t *testing.T) {
	e, media, _ := recEnv(t)
	t0 := time.Now().Truncate(time.Second)
	move := fixedClock(e, t0)
	boss := e.person(t, "Boss Bea unconfirmed", "manager")
	call := e.call(t, e.org.OwnerID, boss)
	present(media, call.RoomName, boss, true)
	e.mustDeliver(t, joinedEv(call.RoomName, boss, "PA_u", t0))
	wantCode(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)
	media.job(&livekit.EgressInfo{EgressId: egressOf(1), Status: livekit.EgressStatus_EGRESS_ACTIVE})

	move(startConfirmLimit + time.Second)
	sweep(t, e)
	if rec := mustOneRecording(t, e.asOwner(t), call.ID); rec.Status != "recording" {
		t.Errorf("LiveKit says it is recording: %+v", rec)
	}
	if got := media.stops(); len(got) != 0 {
		t.Errorf("and it is not stopped: %v", got)
	}
}

// startUnconfirmed is a call with a manager in it, recording started by them,
// with Egress not yet recording.
func startUnconfirmed(t *testing.T, e *lkEnv, media *fakeMedia, at time.Time, title string) recordedCall {
	t.Helper()
	boss := e.person(t, "Boss Bea "+title, "manager")
	call := e.call(t, e.org.OwnerID, boss)
	present(media, call.RoomName, boss, true)
	e.mustDeliver(t, joinedEv(call.RoomName, boss, "PA_"+uuid.NewString()[:6], at))
	wantCode(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)
	return recordedCall{call: call, boss: boss, at: at}
}

// The call ending while Egress is still starting waits for it to record, as a
// Stop pressed then does, so a short call keeps a short file.
func TestACallEndingWhileItsRecordingStartsWaitsForTheRecorder(t *testing.T) {
	e, media, _ := recEnv(t)
	at := time.Now()
	a := startUnconfirmed(t, e, media, at, "Short call")
	if err := e.svc.MarkCallEnded(context.Background(), e.org.ID, a.call.ID); err != nil {
		t.Fatal(err)
	}
	if got := media.stops(); len(got) != 0 {
		t.Fatalf("an egress still starting is not stopped yet, or Egress throws it away: %v", got)
	}
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "finalising" {
		t.Fatalf("stopped, as far as everybody is concerned: %+v", rec)
	}
	if p := lastPacket(t, media, a.call.RoomName); p.Active || p.Reason != reasonCallEnded {
		t.Errorf("and told so now: %+v", p)
	}

	e.mustDeliver(t, egressEv("egress_updated", egressOf(1), a.call.RoomName, livekit.EgressStatus_EGRESS_ACTIVE, at.Add(3*time.Second)))
	if got := media.stops(); len(got) != 1 || got[0] != egressOf(1) {
		t.Fatalf("once recording, it is stopped: %v", got)
	}
	e.mustDeliver(t, egressEndedEv(egressOf(1), a.call.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, at, at.Add(4*time.Second), 2048, ""))
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "ready" {
		t.Errorf("and the short file is kept: %+v", rec)
	}
}

// Egress giving up on a job stopped before its recorder joined is not a
// mysterious failure: the recording says nothing was recorded, and why.
func TestARecordingStoppedBeforeTheRecorderJoinedSaysNothingWasRecorded(t *testing.T) {
	e, media, _ := recEnv(t)
	at := time.Now()
	a := startUnconfirmed(t, e, media, at, "Too short")
	if err := e.svc.MarkCallEnded(context.Background(), e.org.ID, a.call.ID); err != nil {
		t.Fatal(err)
	}
	e.mustDeliver(t, egressEndedEv(egressOf(1), a.call.RoomName, livekit.EgressStatus_EGRESS_ABORTED, at, at.Add(2*time.Second), 0, "Start signal not received"))
	rec := mustOneRecording(t, e.asOwner(t), a.call.ID)
	if rec.Status != "failed" || rec.Error == nil || *rec.Error != errStoppedBeforeStart {
		t.Errorf("failed, saying nothing was recorded: %+v", rec)
	}
}

// Stopped while starting, with Egress never recording, the sweep gives up at
// the same thirty seconds as an unstopped start, and says why.
func TestAStopWaitingForARecorderThatNeverStartsIsGivenUp(t *testing.T) {
	e, media, _ := recEnv(t)
	t0 := time.Now().Truncate(time.Second)
	move := fixedClock(e, t0)
	a := startUnconfirmed(t, e, media, t0, "Never")
	wantCode(t, stopRec(t, e.as(t, a.boss, "manager"), a.call.ID), http.StatusOK)

	move(20 * time.Second)
	sweep(t, e)
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "finalising" {
		t.Fatalf("still waiting for the recorder: %+v", rec)
	}
	move(11 * time.Second)
	sweep(t, e)
	if got := media.stops(); len(got) != 1 || got[0] != egressOf(1) {
		t.Errorf("the job is stopped: %v", got)
	}
	rec := mustOneRecording(t, e.asOwner(t), a.call.ID)
	if rec.Status != "failed" || rec.Error == nil || *rec.Error != errStoppedBeforeStart {
		t.Errorf("failed, saying nothing was recorded: %+v", rec)
	}
}

// Egress starts recording only once somebody publishes. A start nobody can be
// recorded for says so, rather than "did not start, try again".
func TestARecordingNobodyPublishesForSaysWhy(t *testing.T) {
	e, media, _ := recEnv(t)
	t0 := time.Now().Truncate(time.Second)
	move := fixedClock(e, t0)
	boss := e.person(t, "Boss Bea muted", "manager")
	call := e.call(t, e.org.OwnerID, boss)
	present(media, call.RoomName, boss, true)
	media.mu.Lock()
	media.silent = map[string]bool{call.RoomName + "/" + boss.String(): true}
	media.mu.Unlock()
	e.mustDeliver(t, joinedEv(call.RoomName, boss, "PA_m", t0))
	wantCode(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)

	move(startConfirmLimit + time.Second)
	sweep(t, e)
	rec := mustOneRecording(t, e.asOwner(t), call.ID)
	if rec.Status != "failed" || rec.Error == nil || *rec.Error != errNothingPublished {
		t.Errorf("failed, saying there was nothing to record: %+v", rec)
	}
	if p := lastPacket(t, media, call.RoomName); p.Active || p.Reason != reasonNothingPublished {
		t.Errorf("the room is told why: %+v", p)
	}
}

// QA finding 4: stopping a recording of a call that is not there, or is another
// organization's, is 404 for an admin too, as starting one is.
func TestStoppingARecordingOfACallThatIsNotThereIs404(t *testing.T) {
	e, media, _ := recEnv(t)
	a := startConfirmed(t, e, media, time.Now(), "Elsewhere")
	other := testsupport.SeedOrg(t, e.pool)
	foreign := routerFor(t, e.svc, other.ID, other.OwnerID, "owner")

	wantCode(t, stopRec(t, foreign, a.call.ID), http.StatusNotFound)
	wantCode(t, stopRec(t, e.asOwner(t), uuid.New()), http.StatusNotFound)
	wantCode(t, startRec(t, e.asOwner(t), uuid.New()), http.StatusNotFound)
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "recording" {
		t.Errorf("it goes on: %+v", rec)
	}
}
