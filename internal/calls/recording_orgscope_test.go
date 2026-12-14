package calls

// QA's addition to the acceptance tests: whatever an organization records is
// invisible and untouchable from another organization, including its owner.

import (
	"net/http"
	"testing"
	"time"

	"github.com/livekit/protocol/livekit"

	"github.com/teamup/teamup/internal/testsupport"
)

func TestAnotherOrganizationCannotReachARecording(t *testing.T) {
	e, media, store := recEnv(t)
	start := time.Now().Add(-2 * time.Minute)
	a := startConfirmed(t, e, media, start, "Board call")
	other := testsupport.SeedOrg(t, e.pool)
	foreign := routerFor(t, e.svc, other.ID, other.OwnerID, "owner")

	// While it runs, another organization's owner cannot start a second, nor stop this one.
	wantCode(t, startRec(t, foreign, a.call.ID), http.StatusNotFound)
	stopRec(t, foreign, a.call.ID)
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "recording" || len(media.stopped) != 0 {
		t.Fatalf("it goes on, and Egress is not asked to stop it: %+v, stopped %v", rec, media.stopped)
	}

	wantCode(t, stopRec(t, e.as(t, a.boss, "manager"), a.call.ID), http.StatusOK)
	e.mustDeliver(t, egressEndedEv(egressOf(1), a.call.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, start, start.Add(65*time.Second), 1234567, ""))
	rec := mustOneRecording(t, e.asOwner(t), a.call.ID)
	if rec.Status != "ready" {
		t.Fatalf("setup: %+v", rec)
	}
	key := media.recorded[0].GetFile().GetFilepath() //nolint:staticcheck // the tests read the key the same way elsewhere

	// Not the list, nor a link to watch or download, nor deleting it.
	wantCode(t, doJSON(t, foreign, http.MethodGet, callPath(a.call.ID, "/recordings"), ""), http.StatusNotFound)
	for _, query := range []string{"", "?download=1"} {
		wantCode(t, doJSON(t, foreign, http.MethodGet, callPath(a.call.ID, "/recordings/"+rec.ID+"/url"+query), ""), http.StatusNotFound)
	}
	wantCode(t, doJSON(t, foreign, http.MethodDelete, callPath(a.call.ID, "/recordings/"+rec.ID), ""), http.StatusNotFound)

	// The files service asks for its key under their organization, and is refused.
	if ok, err := e.svc.MayWatchRecording(t.Context(), other.ID, other.OwnerID, key); err != nil || ok {
		t.Errorf("a foreign organization's owner may not watch it: %v %v", ok, err)
	}
	if ok, err := e.svc.MayWatchRecording(t.Context(), e.org.ID, e.org.OwnerID, key); err != nil || !ok {
		t.Errorf("its own organization's owner may: %v %v", ok, err)
	}

	// The settings are each organization's own.
	if s := readSettings(t, foreign); s.Enabled {
		t.Errorf("another organization starts with recording off: %+v", s)
	}
	wantCode(t, putSettings(t, foreign, `{"enabled":true,"retentionDays":30}`), http.StatusOK)
	if s := readSettings(t, e.asOwner(t)); !s.Enabled || s.RetentionDays == nil || *s.RetentionDays != 90 {
		t.Errorf("one organization's change leaves the other's setting: %+v", s)
	}
	if got := mustOneRecording(t, e.asOwner(t), a.call.ID); got.ExpiresAt == nil || !got.ExpiresAt.Equal(*rec.ExpiresAt) {
		t.Errorf("nor its recordings' expiry: %v then %v", rec.ExpiresAt, got.ExpiresAt)
	}
	if n := len(store.removals()); n != 0 {
		t.Errorf("nothing was deleted: %v", store.removals())
	}
}
