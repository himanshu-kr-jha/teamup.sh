package calls

// D3: who may watch or download a recording (MayWatchRecording), through the
// routes a browser uses. Written before the build from
// .scratch/call-recording-live/spec.md.

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"

	"github.com/teamup/teamup/internal/testsupport"
)

// mayWatch asks for a recording's play link, and whether it is listed, as one person.
func mayWatch(t *testing.T, r *gin.Engine, callID uuid.UUID, recordingID string) (url bool, listed bool) {
	t.Helper()
	w := doJSON(t, r, http.MethodGet, callPath(callID, "/recordings/"+recordingID+"/url"), "")
	switch w.Code {
	case http.StatusOK:
		url = true
	case http.StatusNotFound:
	default:
		t.Errorf("the play link answers 200 or 404, got %d: %s", w.Code, w.Body.String())
	}
	w = doJSON(t, r, http.MethodGet, callPath(callID, "/recordings"), "")
	if w.Code == http.StatusOK {
		var list []recordingJSON
		_ = json.Unmarshal(inner(w.Body.Bytes(), "recordings"), &list)
		for _, rec := range list {
			listed = listed || rec.ID == recordingID
		}
	} else if w.Code != http.StatusNotFound {
		t.Errorf("the list answers 200 or 404, got %d: %s", w.Code, w.Body.String())
	}
	return url, listed
}

func TestWhoMayWatchARecording(t *testing.T) {
	t.Run("a private call", func(t *testing.T) {
		e, _, _ := recEnv(t)
		boss := e.person(t, "Boss Bea", "manager")
		mo := e.person(t, "Mo Member", "member")
		lead := e.person(t, "Lena Lead", "manager")
		ada := e.person(t, "Ada Admin", "admin")
		stranger := e.person(t, "Sid Stranger", "member")
		strangerBoss := e.person(t, "Stan Elsewhere", "manager")
		testsupport.SeedTeam(t, e.pool, e.org, "Mos team", &lead, nil, mo)

		start := time.Now().Add(-time.Minute)
		call := e.call(t, e.org.OwnerID, boss, mo)
		wantCode(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)
		e.mustDeliver(t, egressEv("egress_started", egressOf(1), call.RoomName, livekit.EgressStatus_EGRESS_ACTIVE, start))
		wantCode(t, stopRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)
		e.mustDeliver(t, egressEndedEv(egressOf(1), call.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, start, time.Now(), 2048, ""))
		rec := mustOneRecording(t, e.asOwner(t), call.ID)

		for _, tc := range []struct {
			name  string
			who   uuid.UUID
			role  string
			allow bool
		}{
			{"the owner", e.org.OwnerID, "owner", true},
			{"an organization admin", ada, "admin", true},
			{"whoever started it", boss, "manager", true},
			{"a member of the private call", mo, "member", true},
			{"a manager over a member who was in it", lead, "manager", true},
			{"an org member who is none of these", stranger, "member", false},
			{"a manager with no link to it", strangerBoss, "manager", false},
		} {
			url, listed := mayWatch(t, e.as(t, tc.who, tc.role), call.ID, rec.ID)
			if url != tc.allow || listed != tc.allow {
				t.Errorf("%s: want may watch %v, got link %v listed %v", tc.name, tc.allow, url, listed)
			}
		}
	})

	t.Run("a standing meeting, by who was there while it ran", func(t *testing.T) {
		e, _, _ := recEnv(t)
		t0 := time.Now().Add(-time.Hour).Truncate(time.Second)
		move := fixedClock(e, t0)
		m := e.mustCreateStanding(t, "Morning scrum", "09:00", "UTC")
		ann := e.person(t, "Ann Early", "member")
		carl := e.person(t, "Carl During", "member")
		dan := e.person(t, "Dan After", "member")
		eve := e.person(t, "Eve Never", "member")

		j := e.mustJoinStanding(t, ann, "member", m.ID)
		id := uuid.MustParse(j.CallID)
		e.mustDeliver(t, joinedEv(j.RoomName, ann, "PA_ann", t0))

		at := move(time.Minute)
		wantCode(t, startRec(t, e.asOwner(t), id), http.StatusOK)
		e.mustDeliver(t, egressEv("egress_started", egressOf(1), j.RoomName, livekit.EgressStatus_EGRESS_ACTIVE, at))

		at = move(5 * time.Minute)
		e.mustJoinStanding(t, carl, "member", m.ID)
		e.mustDeliver(t, joinedEv(j.RoomName, carl, "PA_carl", at))
		at = move(time.Minute)
		e.mustDeliver(t, leftEv(j.RoomName, carl, "PA_carl", at))

		at = move(time.Minute)
		wantCode(t, stopRec(t, e.asOwner(t), id), http.StatusOK)
		e.mustDeliver(t, egressEndedEv(egressOf(1), j.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, t0.Add(time.Minute), at, 2048, ""))

		at = move(10 * time.Minute)
		e.mustJoinStanding(t, dan, "member", m.ID)
		e.mustDeliver(t, joinedEv(j.RoomName, dan, "PA_dan", at))

		rec := mustOneRecording(t, e.asOwner(t), id)
		for _, tc := range []struct {
			name  string
			who   uuid.UUID
			allow bool
		}{
			{"connected when it started", ann, true},
			{"connected for a while during it", carl, true},
			{"connected only after it stopped", dan, false},
			{"never connected", eve, false},
		} {
			url, listed := mayWatch(t, e.as(t, tc.who, "member"), id, rec.ID)
			if url != tc.allow || listed != tc.allow {
				t.Errorf("%s: want may watch %v, got link %v listed %v", tc.name, tc.allow, url, listed)
			}
		}
	})
}
