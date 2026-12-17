package calls

// Acceptance tests for call recording, written before the build from
// .scratch/call-recording-live/spec.md. Each test names the criterion it proves.
// Everything goes through HTTP and signed LiveKit webhooks where it can, with the
// fake LiveKit (fakeMedia) and a fake object store (recStore), so these tests do
// not depend on how the builder names internal functions or tables. The names
// they do fix are listed in the spec under "Test contract".

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
	"github.com/rs/zerolog"
	"github.com/twitchtv/twirp"
)

// ── the fake object store ─────────────────────────────────────────────────

type presigned struct {
	key    string
	expiry time.Duration
	name   string
}

type recStore struct {
	mu        sync.Mutex
	presigned []presigned
	removed   []string
	removeErr error
}

func (s *recStore) PresignGet(_ context.Context, key string, expiry time.Duration, downloadName string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presigned = append(s.presigned, presigned{key, expiry, downloadName})
	return "https://storage.example.test/" + key + "?X-Amz-Signature=abc", nil
}

func (s *recStore) RemoveAllVersions(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removed = append(s.removed, key)
	return s.removeErr
}

func (s *recStore) lastPresign() presigned {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.presigned) == 0 {
		return presigned{}
	}
	return s.presigned[len(s.presigned)-1]
}

func (s *recStore) removals() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.removed...)
}

// ── environment ───────────────────────────────────────────────────────────

// recEnv is recordingEnv with the object store wired: this server records and
// the organization has recording on.
func recEnv(t *testing.T) (*lkEnv, *fakeMedia, *recStore) {
	t.Helper()
	e, media := recordingEnv(t)
	store := &recStore{}
	e.svc.SetRecordingStore(store)
	return e, media, store
}

// fixedClock sets the service's clock and returns a way to move it.
func fixedClock(e *lkEnv, start time.Time) func(time.Duration) time.Time {
	var mu sync.Mutex
	now := start
	e.svc.SetClock(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	})
	return func(d time.Duration) time.Time {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(d)
		return now
	}
}

type recordingJSON struct {
	ID            string     `json:"id"`
	Status        string     `json:"status"`
	StartedBy     string     `json:"startedBy"`
	StartedByName string     `json:"startedByName"`
	StartedAt     *time.Time `json:"startedAt"`
	EndedAt       *time.Time `json:"endedAt"`
	DurationMs    *int64     `json:"durationMs"`
	SizeBytes     *int64     `json:"sizeBytes"`
	Error         *string    `json:"error"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	MayDelete     bool       `json:"mayDelete"`
}

type settingsJSON struct {
	Enabled       bool `json:"enabled"`
	RetentionDays *int `json:"retentionDays"`
	MayChange     bool `json:"mayChange"`
	Available     bool `json:"available"`
}

func callPath(id uuid.UUID, rest string) string { return "/api/calls/" + id.String() + rest }

func startRec(t *testing.T, r *gin.Engine, id uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, r, http.MethodPost, callPath(id, "/record"), "")
}

func stopRec(t *testing.T, r *gin.Engine, id uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, r, http.MethodDelete, callPath(id, "/record"), "")
}

func listRecordings(t *testing.T, r *gin.Engine, id uuid.UUID) []recordingJSON {
	t.Helper()
	w := doJSON(t, r, http.MethodGet, callPath(id, "/recordings"), "")
	wantCode(t, w, http.StatusOK)
	var out []recordingJSON
	if err := json.Unmarshal(inner(w.Body.Bytes(), "recordings"), &out); err != nil {
		t.Fatalf("decode recordings %q: %v", w.Body.String(), err)
	}
	return out
}

func mustOneRecording(t *testing.T, r *gin.Engine, id uuid.UUID) recordingJSON {
	t.Helper()
	list := listRecordings(t, r, id)
	if len(list) != 1 {
		t.Fatalf("want one recording, got %+v", list)
	}
	return list[0]
}

func readSettings(t *testing.T, r *gin.Engine) settingsJSON {
	t.Helper()
	w := doJSON(t, r, http.MethodGet, "/api/recording-settings", "")
	wantCode(t, w, http.StatusOK)
	var s settingsJSON
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil {
		t.Fatalf("decode settings %q: %v", w.Body.String(), err)
	}
	return s
}

func putSettings(t *testing.T, r *gin.Engine, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, r, http.MethodPut, "/api/recording-settings", body)
}

func errorText(w *httptest.ResponseRecorder) string {
	var m struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return m.Error
}

func wantError(t *testing.T, w *httptest.ResponseRecorder, code int, message string) {
	t.Helper()
	if w.Code != code || errorText(w) != message {
		t.Errorf("want %d %q, got %d %s", code, message, w.Code, w.Body.String())
	}
}

func egressEv(event, egressID, room string, status livekit.EgressStatus, at time.Time) *livekit.WebhookEvent {
	return &livekit.WebhookEvent{
		Event: event, Id: "EV_" + uuid.NewString(), CreatedAt: at.Unix(),
		EgressInfo: &livekit.EgressInfo{EgressId: egressID, RoomName: room, Status: status, StartedAt: at.UnixNano(), UpdatedAt: at.UnixNano()},
	}
}

func egressEndedEv(egressID, room string, status livekit.EgressStatus, started, ended time.Time, size int64, errText string) *livekit.WebhookEvent {
	ev := egressEv("egress_ended", egressID, room, status, ended)
	ev.EgressInfo.StartedAt = started.UnixNano()
	ev.EgressInfo.EndedAt = ended.UnixNano()
	ev.EgressInfo.Error = errText
	if status == livekit.EgressStatus_EGRESS_COMPLETE {
		ev.EgressInfo.FileResults = []*livekit.FileInfo{{
			Filename: "recording.mp4", StartedAt: started.UnixNano(), EndedAt: ended.UnixNano(),
			Duration: ended.Sub(started).Nanoseconds(), Size: size,
		}}
	}
	return ev
}

// egressOf is the id the fake LiveKit gave the n-th recording it started (1-based).
func egressOf(n int) string { return "EG_test_" + strconv.Itoa(n) }

type recordingPacket struct {
	CallID        string `json:"callId"`
	Active        bool   `json:"active"`
	StartedBy     string `json:"startedBy"`
	StartedByName string `json:"startedByName"`
	At            string `json:"at"`
	Reason        string `json:"reason"`
}

func recordingPackets(t *testing.T, media *fakeMedia, room string) []recordingPacket {
	t.Helper()
	out := []recordingPacket{}
	for _, d := range media.packets("teamup.recording") {
		if d.room != room {
			continue
		}
		var p recordingPacket
		if err := json.Unmarshal(d.data, &p); err != nil {
			t.Errorf("a recording packet is JSON: %q: %v", d.data, err)
			continue
		}
		out = append(out, p)
	}
	return out
}

func lastPacket(t *testing.T, media *fakeMedia, room string) recordingPacket {
	t.Helper()
	ps := recordingPackets(t, media, room)
	if len(ps) == 0 {
		t.Fatalf("nothing was sent to %s on teamup.recording", room)
	}
	return ps[len(ps)-1]
}

func bellTitles(t *testing.T, e *lkEnv, who uuid.UUID) []string {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT title || ' | ' || body || ' | ' || COALESCE(data::text, '') FROM notifications WHERE user_id = $1 ORDER BY created_at`, who)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func present(media *fakeMedia, room string, who uuid.UUID, in bool) {
	media.mu.Lock()
	defer media.mu.Unlock()
	if media.present == nil {
		media.present = map[string]bool{}
	}
	media.present[room+"/"+who.String()] = in
}

// recordedCall is a call by the owner with a manager in it, the manager
// connected, being recorded by the manager, with LiveKit having confirmed it.
type recordedCall struct {
	call *Call
	boss uuid.UUID
	at   time.Time
}

func startConfirmed(t *testing.T, e *lkEnv, media *fakeMedia, at time.Time, title string) recordedCall {
	t.Helper()
	boss := e.person(t, "Boss Bea "+title, "manager")
	call := e.call(t, e.org.OwnerID, boss)
	e.exec(t, `UPDATE calls SET title = $2 WHERE id = $1`, call.ID, title)
	present(media, call.RoomName, boss, true)
	e.mustDeliver(t, joinedEv(call.RoomName, boss, "PA_"+uuid.NewString()[:6], at))
	before := len(media.recorded)
	wantCode(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)
	if len(media.recorded) != before+1 {
		t.Fatalf("Egress is asked once, got %d", len(media.recorded)-before)
	}
	e.mustDeliver(t, egressEv("egress_started", egressOf(len(media.recorded)), call.RoomName, livekit.EgressStatus_EGRESS_ACTIVE, at))
	return recordedCall{call: call, boss: boss, at: at}
}

// ── AC-S the organization setting ─────────────────────────────────────────

// S1.
func TestRecordingIsOffForANewOrganization(t *testing.T) {
	e := newLK(t)
	s := readSettings(t, e.asOwner(t))
	if s.Enabled {
		t.Errorf("recording is off until an admin turns it on: %+v", s)
	}
	if s.RetentionDays == nil || *s.RetentionDays != 90 {
		t.Errorf("recordings are kept for 90 days by default: %+v", s)
	}
	if !s.MayChange {
		t.Errorf("the owner may change it: %+v", s)
	}
	member := e.person(t, "Mo Member", "member")
	if m := readSettings(t, e.as(t, member, "member")); m.Enabled || m.MayChange {
		t.Errorf("a member reads it and may not change it: %+v", m)
	}
}

// S2.
func TestOnlyAnOrganizationAdminTurnsRecordingOn(t *testing.T) {
	e := newLK(t)
	ada := e.person(t, "Ada Admin", "admin")
	boss := e.person(t, "Boss Bea", "manager")
	mo := e.person(t, "Mo Member", "member")

	wantCode(t, putSettings(t, e.as(t, boss, "manager"), `{"enabled":true,"retentionDays":90}`), http.StatusForbidden)
	wantCode(t, putSettings(t, e.as(t, mo, "member"), `{"enabled":true,"retentionDays":90}`), http.StatusForbidden)
	if s := readSettings(t, e.asOwner(t)); s.Enabled {
		t.Fatalf("a refused change changes nothing: %+v", s)
	}

	w := putSettings(t, e.as(t, ada, "admin"), `{"enabled":true,"retentionDays":180}`)
	wantCode(t, w, http.StatusOK)
	if s := readSettings(t, e.as(t, mo, "member")); !s.Enabled || s.RetentionDays == nil || *s.RetentionDays != 180 {
		t.Errorf("the admin's change is what everybody reads: %+v", s)
	}

	for _, bad := range []string{`{"enabled":true,"retentionDays":45}`, `{"enabled":true,"retentionDays":0}`, `{"enabled":true,"retentionDays":-1}`} {
		wantCode(t, putSettings(t, e.as(t, ada, "admin"), bad), http.StatusBadRequest)
	}
	for _, days := range []int{30, 90, 365} {
		wantCode(t, putSettings(t, e.as(t, ada, "admin"), `{"enabled":true,"retentionDays":`+itoa(days)+`}`), http.StatusOK)
	}
	wantCode(t, putSettings(t, e.as(t, ada, "admin"), `{"enabled":true,"retentionDays":null}`), http.StatusOK)
	if s := readSettings(t, e.asOwner(t)); s.RetentionDays != nil {
		t.Errorf("null keeps recordings until somebody deletes them: %+v", s)
	}

	other := newLK(t)
	if s := readSettings(t, other.asOwner(t)); s.Enabled {
		t.Errorf("one organization's setting is its own: %+v", s)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// S3.
func TestStartingWhileTheOrganizationHasRecordingOffIs409(t *testing.T) {
	e := newLK(t)
	media := &fakeMedia{}
	e.svc.media = media
	e.svc.cfg.StorageBucket = "recordings"
	e.svc.cfg.RecordingEnabled = true
	boss := e.person(t, "Boss Bea", "manager")
	call := e.call(t, e.org.OwnerID, boss)

	for _, r := range []*gin.Engine{e.as(t, boss, "manager"), e.asOwner(t)} {
		wantError(t, startRec(t, r, call.ID), http.StatusConflict,
			"Recording is turned off for this organization. An admin can turn it on in Organization settings.")
	}
	if len(media.recorded) != 0 {
		t.Errorf("Egress is not asked: %d", len(media.recorded))
	}
	if list := listRecordings(t, e.asOwner(t), call.ID); len(list) != 0 {
		t.Errorf("no row is written: %+v", list)
	}
	if ps := recordingPackets(t, media, call.RoomName); len(ps) != 0 {
		t.Errorf("nobody is told anything: %+v", ps)
	}
}

// ── AC-A starting and stopping ────────────────────────────────────────────

// A3, F5.
func TestRecordingAvailabilityIsReportedInTheRecordingSettings(t *testing.T) {
	e, _, _ := recEnv(t)
	if s := readSettings(t, e.asOwner(t)); !s.Available || !s.Enabled {
		t.Errorf("LiveKit, a bucket and TEAMUP_RECORDING_ENABLED: this server records: %+v", s)
	}
	e.svc.cfg.RecordingEnabled = false
	if s := readSettings(t, e.asOwner(t)); s.Available {
		t.Errorf("TEAMUP_RECORDING_ENABLED off: not available: %+v", s)
	}
	e.svc.cfg.RecordingEnabled = true
	e.svc.cfg.StorageBucket = ""
	if s := readSettings(t, e.asOwner(t)); s.Available {
		t.Errorf("no bucket: not available: %+v", s)
	}

	// No LiveKit at all: neither the fake nor a real one.
	bare := newLK(t)
	bare.svc.cfg.RecordingEnabled = true
	bare.svc.cfg.StorageBucket = "recordings"
	if s := readSettings(t, bare.asOwner(t)); s.Available {
		t.Errorf("no LiveKit: not available: %+v", s)
	}
}

// A4.
func TestStartingARecordingWritesARowAndAsksEgressOnce(t *testing.T) {
	e, media, _ := recEnv(t)
	boss := e.person(t, "Boss Bea", "manager")
	call := e.call(t, e.org.OwnerID, boss)

	w := startRec(t, e.as(t, boss, "manager"), call.ID)
	wantCode(t, w, http.StatusOK)
	if len(media.recorded) != 1 {
		t.Fatalf("Egress is asked exactly once, got %d", len(media.recorded))
	}
	var view struct {
		Recording *struct {
			Active    bool   `json:"active"`
			StartedBy string `json:"startedBy"`
		} `json:"recording"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &view)
	if view.Recording == nil || !view.Recording.Active || view.Recording.StartedBy != boss.String() {
		t.Errorf("the answer says the call is being recorded, and by whom: %s", w.Body.String())
	}

	rec := mustOneRecording(t, e.asOwner(t), call.ID)
	if rec.Status != "starting" && rec.Status != "recording" {
		t.Errorf("a row in starting or recording: %+v", rec)
	}
	if rec.StartedBy != boss.String() || rec.StartedByName != "Boss Bea" {
		t.Errorf("started_by is set: %+v", rec)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM call_recordings WHERE call_id = $1 AND started_by = $2 AND egress_id = $3`,
		call.ID, boss, egressOf(1)).Scan(&n); err != nil || n != 1 {
		t.Errorf("one call_recordings row with the egress id: %d %v", n, err)
	}

	e.mustDeliver(t, egressEv("egress_started", egressOf(1), call.RoomName, livekit.EgressStatus_EGRESS_ACTIVE, time.Now()))
	if rec := mustOneRecording(t, e.asOwner(t), call.ID); rec.Status != "recording" {
		t.Errorf("LiveKit confirming it makes it recording: %+v", rec)
	}
}

// A6.
func TestStoppingStopsOnlyThisRecordingsEgress(t *testing.T) {
	e, media, _ := recEnv(t)
	e.svc.cfg.RecordingMaxConcurrent = 2
	now := time.Now()
	a := startConfirmed(t, e, media, now, "Call A")
	b := startConfirmed(t, e, media, now, "Call B")

	// Anybody allowed to record it may stop it: the owner, not the starter.
	wantCode(t, stopRec(t, e.asOwner(t), a.call.ID), http.StatusOK)
	if got := media.stops(); len(got) != 1 || got[0] != egressOf(1) {
		t.Fatalf("only call A's own egress is stopped, by its id: %v", got)
	}
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "finalising" {
		t.Errorf("stopped, the file is still being saved: %+v", rec)
	}
	if rec := mustOneRecording(t, e.asOwner(t), b.call.ID); rec.Status != "recording" {
		t.Errorf("call B goes on: %+v", rec)
	}
}

// A6.
func TestEgressEndedCompleteMarksTheRecordingReadyWithLengthAndSize(t *testing.T) {
	e, media, _ := recEnv(t)
	start := time.Now().Add(-2 * time.Minute)
	a := startConfirmed(t, e, media, start, "Design review")
	wantCode(t, stopRec(t, e.as(t, a.boss, "manager"), a.call.ID), http.StatusOK)
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "finalising" {
		t.Fatalf("finalising until Egress says the file is uploaded: %+v", rec)
	}

	e.mustDeliver(t, egressEndedEv(egressOf(1), a.call.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, start, start.Add(65*time.Second), 1234567, ""))
	rec := mustOneRecording(t, e.asOwner(t), a.call.ID)
	if rec.Status != "ready" {
		t.Errorf("ready: %+v", rec)
	}
	if rec.DurationMs == nil || *rec.DurationMs != 65000 {
		t.Errorf("65 seconds long: %+v", rec.DurationMs)
	}
	if rec.SizeBytes == nil || *rec.SizeBytes != 1234567 {
		t.Errorf("its size: %+v", rec.SizeBytes)
	}
	if rec.EndedAt == nil {
		t.Errorf("when it ended: %+v", rec)
	}
}

// A7.
func TestASecondStartOnTheSameCallIs409(t *testing.T) {
	e, media, _ := recEnv(t)
	a := startConfirmed(t, e, media, time.Now(), "Busy call")
	wantError(t, startRec(t, e.asOwner(t), a.call.ID), http.StatusConflict, "This call is already being recorded.")
	if len(media.recorded) != 1 {
		t.Errorf("Egress is not asked twice: %d", len(media.recorded))
	}
	if list := listRecordings(t, e.asOwner(t), a.call.ID); len(list) != 1 {
		t.Errorf("one recording: %+v", list)
	}
}

// A8.
func TestRecordingAReopenedCallListsBothRecordings(t *testing.T) {
	e, media, _ := recEnv(t)
	ctx := context.Background()
	m := e.mustCreateStanding(t, "Morning scrum", "09:00", "UTC")
	j := e.mustJoinStanding(t, e.org.OwnerID, "owner", m.ID)
	id := uuid.MustParse(j.CallID)

	wantCode(t, startRec(t, e.asOwner(t), id), http.StatusOK)
	if err := e.svc.MarkCallEnded(ctx, e.org.ID, id); err != nil {
		t.Fatal(err)
	}
	e.mustJoinStanding(t, e.org.OwnerID, "owner", m.ID)
	time.Sleep(2 * time.Millisecond)
	wantCode(t, startRec(t, e.asOwner(t), id), http.StatusOK)
	if len(media.recorded) != 2 {
		t.Fatalf("got %d", len(media.recorded))
	}
	list := listRecordings(t, e.asOwner(t), id)
	if len(list) != 2 || list[0].ID == list[1].ID {
		t.Errorf("both recordings are listed: %+v", list)
	}
}

// ── AC-B everybody is told ────────────────────────────────────────────────

// B3.
func TestRecordingStateIsSentOnTheRecordingTopic(t *testing.T) {
	e, media, _ := recEnv(t)
	a := startConfirmed(t, e, media, time.Now(), "Weekly")
	p := lastPacket(t, media, a.call.RoomName)
	if !p.Active || p.CallID != a.call.ID.String() || p.StartedBy != a.boss.String() || p.At == "" {
		t.Errorf("everybody in the room is told it is recorded, by whom and when: %+v", p)
	}
	if !strings.HasPrefix(p.StartedByName, "Boss Bea") {
		t.Errorf("by name: %+v", p)
	}
	wantCode(t, stopRec(t, e.as(t, a.boss, "manager"), a.call.ID), http.StatusOK)
	if p := lastPacket(t, media, a.call.RoomName); p.Active {
		t.Errorf("and told when it stops: %+v", p)
	}
}

// B6.
func TestTheGuestMeetingSaysRecordingFromTheRecordingsTable(t *testing.T) {
	e, _, _ := recEnv(t)
	boss := e.person(t, "Boss Bea", "manager")
	call := e.call(t, boss)
	link, err := e.svc.SetGuestLink(context.Background(), e.org.ID, call.ID, boss, false, GuestLinkChange{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	guest := e.guestRouter(t)
	recording := func() bool {
		w := doJSON(t, guest, http.MethodGet, "/api/guest/"+token(link.Path), "")
		wantCode(t, w, http.StatusOK)
		var m GuestMeeting
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		return m.Recording
	}
	if recording() {
		t.Fatal("not recorded yet")
	}
	wantCode(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)
	e.mustDeliver(t, egressEv("egress_started", egressOf(1), call.RoomName, livekit.EgressStatus_EGRESS_ACTIVE, time.Now()))
	if !recording() {
		t.Error("a guest is told before joining that the meeting is recorded")
	}
	var old *string
	if err := e.pool.QueryRow(context.Background(), `SELECT recording_status FROM calls WHERE id = $1`, call.ID).Scan(&old); err != nil {
		t.Fatal(err)
	}
	if old != nil {
		t.Errorf("calls.recording_status is no longer written, call_recordings says it: %q", *old)
	}
	wantCode(t, stopRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)
	if recording() {
		t.Error("stopped: no longer said")
	}
}

// B9.
func TestRecordingStartAndStopAreWrittenToTheMeetingChat(t *testing.T) {
	e, media, _ := recEnv(t)
	a := startConfirmed(t, e, media, time.Now(), "Chatty")
	wantCode(t, stopRec(t, e.as(t, a.boss, "manager"), a.call.ID), http.StatusOK)

	w := doJSON(t, e.asOwner(t), http.MethodGet, callPath(a.call.ID, "/chat"), "")
	wantCode(t, w, http.StatusOK)
	var chat struct {
		Messages []ChatMessage `json:"messages"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &chat)
	started := regexp.MustCompile(`^Recording started by Boss Bea Chatty at \d{2}:\d{2}$`)
	stopped := regexp.MustCompile(`^Recording stopped by Boss Bea Chatty at \d{2}:\d{2}$`)
	var sawStart, sawStop bool
	for _, m := range chat.Messages {
		sawStart = sawStart || started.MatchString(m.Content)
		sawStop = sawStop || stopped.MatchString(m.Content)
	}
	if !sawStart || !sawStop {
		t.Errorf("a system line for the start and for the stop: %+v", chat.Messages)
	}
}

// ── AC-C the recorder leaves, the call ends, things fail ──────────────────

// C1.
func TestTheStarterLeavingDoesNotStopTheRecording(t *testing.T) {
	e, media, _ := recEnv(t)
	now := time.Now()
	a := startConfirmed(t, e, media, now, "Stay on")
	present(media, a.call.RoomName, e.org.OwnerID, true)
	e.mustDeliver(t, joinedEv(a.call.RoomName, e.org.OwnerID, "PA_owner", now))

	present(media, a.call.RoomName, a.boss, false)
	e.mustDeliver(t, leftEv(a.call.RoomName, a.boss, "PA_x", now.Add(time.Minute)))
	if err := e.svc.SweepRecordings(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := media.stops(); len(got) != 0 {
		t.Errorf("the recording keeps running: %v", got)
	}
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "recording" {
		t.Errorf("still recording: %+v", rec)
	}
}

// C2.
func TestEndingACallStopsAndFinalisesItsRecording(t *testing.T) {
	e, media, _ := recEnv(t)
	start := time.Now().Add(-time.Minute)
	a := startConfirmed(t, e, media, start, "Ends")
	if err := e.svc.MarkCallEnded(context.Background(), e.org.ID, a.call.ID); err != nil {
		t.Fatal(err)
	}
	if got := media.stops(); len(got) != 1 || got[0] != egressOf(1) {
		t.Fatalf("ending the call stops its recording by its egress id: %v", got)
	}
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "finalising" {
		t.Errorf("finalising: %+v", rec)
	}
	e.mustDeliver(t, egressEndedEv(egressOf(1), a.call.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, start, time.Now(), 4096, ""))
	if rec := mustOneRecording(t, e.asOwner(t), a.call.ID); rec.Status != "ready" {
		t.Errorf("ready once Egress reports the upload: %+v", rec)
	}
}

// C3.
func TestARecordingOfAnEmptyRoomStopsAfterTwoMinutes(t *testing.T) {
	e, media, _ := recEnv(t)
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Second)
	move := fixedClock(e, t0)
	m := e.mustCreateStanding(t, "Standing room", "09:00", "UTC")
	j := e.mustJoinStanding(t, e.org.OwnerID, "owner", m.ID)
	id := uuid.MustParse(j.CallID)
	present(media, j.RoomName, e.org.OwnerID, true)
	e.mustDeliver(t, joinedEv(j.RoomName, e.org.OwnerID, "PA_o", t0))
	wantCode(t, startRec(t, e.asOwner(t), id), http.StatusOK)
	e.mustDeliver(t, egressEv("egress_started", egressOf(1), j.RoomName, livekit.EgressStatus_EGRESS_ACTIVE, t0))

	if err := e.svc.SweepRecordings(ctx); err != nil {
		t.Fatal(err)
	}
	if len(media.stops()) != 0 {
		t.Fatal("somebody is there")
	}

	left := move(10 * time.Second)
	present(media, j.RoomName, e.org.OwnerID, false)
	e.mustDeliver(t, leftEv(j.RoomName, e.org.OwnerID, "PA_o", left))
	_ = e.svc.SweepRecordings(ctx)
	move(time.Minute)
	_ = e.svc.SweepRecordings(ctx)
	if len(media.stops()) != 0 {
		t.Fatal("empty for a minute only: still recording")
	}
	move(65 * time.Second)
	if err := e.svc.SweepRecordings(ctx); err != nil {
		t.Fatal(err)
	}
	if got := media.stops(); len(got) != 1 || got[0] != egressOf(1) {
		t.Fatalf("empty for two minutes: stopped by itself: %v", got)
	}
	if p := lastPacket(t, media, j.RoomName); p.Active || p.Reason != "Nobody was left in the call" {
		t.Errorf("with the reason: %+v", p)
	}
}

// C4.
func TestARecordingStopsAtTheMaximumLength(t *testing.T) {
	e, media, _ := recEnv(t)
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Second)
	move := fixedClock(e, t0)
	a := startConfirmed(t, e, media, t0, "Marathon")

	move(179 * time.Minute)
	_ = e.svc.SweepRecordings(ctx)
	if len(media.stops()) != 0 {
		t.Fatal("under three hours: still recording")
	}
	move(65 * time.Second)
	if err := e.svc.SweepRecordings(ctx); err != nil {
		t.Fatal(err)
	}
	if got := media.stops(); len(got) != 1 {
		t.Fatalf("three hours: stopped by itself: %v", got)
	}
	if p := lastPacket(t, media, a.call.RoomName); p.Active || p.Reason != "Recording stopped after 3 hours, the longest a recording can be" {
		t.Errorf("everybody is told why: %+v", p)
	}
	rec := mustOneRecording(t, e.asOwner(t), a.call.ID)
	if rec.Status != "finalising" {
		t.Errorf("what was recorded is kept: %+v", rec)
	}
}

// C5.
func TestEgressFailureMarksTheRecordingFailedAndTellsTheRoom(t *testing.T) {
	for _, status := range []livekit.EgressStatus{livekit.EgressStatus_EGRESS_FAILED, livekit.EgressStatus_EGRESS_ABORTED} {
		e, media, _ := recEnv(t)
		start := time.Now().Add(-time.Minute)
		a := startConfirmed(t, e, media, start, "Fragile")
		e.mustDeliver(t, egressEndedEv(egressOf(1), a.call.RoomName, status, start, time.Now(), 0, "Chrome crashed"))

		rec := mustOneRecording(t, e.asOwner(t), a.call.ID)
		if rec.Status != "failed" || rec.Error == nil || !strings.Contains(*rec.Error, "Chrome crashed") {
			t.Errorf("%s: failed, with Egress's error: %+v", status, rec)
		}
		if p := lastPacket(t, media, a.call.RoomName); p.Active || p.Reason != "Recording stopped because of a problem" {
			t.Errorf("%s: the room is told: %+v", status, p)
		}
		titles := strings.Join(bellTitles(t, e, a.boss), "\n")
		if !strings.Contains(strings.ToLower(titles), "failed") {
			t.Errorf("%s: the starter's bell says it failed: %q", status, titles)
		}
	}
}

// C6.
func TestAStartEgressNeverConfirmsIsGivenUpAfterThirtySeconds(t *testing.T) {
	e, media, _ := recEnv(t)
	ctx := context.Background()
	t0 := time.Now().Truncate(time.Second)
	move := fixedClock(e, t0)
	boss := e.person(t, "Boss Bea", "manager")
	call := e.call(t, e.org.OwnerID, boss)
	present(media, call.RoomName, boss, true)
	e.mustDeliver(t, joinedEv(call.RoomName, boss, "PA_b", t0))
	wantCode(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)

	move(20 * time.Second)
	_ = e.svc.SweepRecordings(ctx)
	if rec := mustOneRecording(t, e.asOwner(t), call.ID); rec.Status != "starting" {
		t.Fatalf("twenty seconds: still waiting for LiveKit: %+v", rec)
	}
	move(11 * time.Second)
	if err := e.svc.SweepRecordings(ctx); err != nil {
		t.Fatal(err)
	}
	if rec := mustOneRecording(t, e.asOwner(t), call.ID); rec.Status != "failed" {
		t.Errorf("thirty seconds and no confirmation: given up: %+v", rec)
	}
	if p := lastPacket(t, media, call.RoomName); p.Active || p.Reason != "The recording did not start. Try again." {
		t.Errorf("the notice is withdrawn, and the starter told: %+v", p)
	}
	// A start may be tried again.
	wantCode(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusOK)
}

// C7.
func TestStaleRecordingRowsAreSweptOnStart(t *testing.T) {
	e, media, _ := recEnv(t)
	e.svc.cfg.RecordingMaxConcurrent = 2
	now := time.Now()
	lost := startConfirmed(t, e, media, now, "Lost")
	kept := startConfirmed(t, e, media, now, "Kept")
	media.mu.Lock()
	media.gone = map[string]bool{egressOf(1): true}
	media.mu.Unlock()

	if err := e.svc.SweepRecordings(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rec := mustOneRecording(t, e.asOwner(t), lost.call.ID); rec.Status != "failed" {
		t.Errorf("LiveKit no longer knows its egress: failed, not recording forever: %+v", rec)
	}
	if rec := mustOneRecording(t, e.asOwner(t), kept.call.ID); rec.Status != "recording" {
		t.Errorf("one LiveKit still runs is left alone: %+v", rec)
	}
}

// ── AC-D where recordings appear ──────────────────────────────────────────

// D5.
func TestCallJSONNeverCarriesARecordingKey(t *testing.T) {
	e, media, _ := recEnv(t)
	boss := e.person(t, "Boss Bea", "manager")
	call := e.call(t, boss)
	link, err := e.svc.SetGuestLink(context.Background(), e.org.ID, call.ID, boss, false, GuestLinkChange{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	start := startRec(t, e.as(t, boss, "manager"), call.ID)
	wantCode(t, start, http.StatusOK)
	key := media.recorded[0].GetFileOutputs()[0].GetFilepath()
	if key == "" {
		t.Fatal("no key")
	}
	bodies := map[string]string{"start": start.Body.String()}
	for name, path := range map[string]string{"list": "/api/calls", "one": callPath(call.ID, ""), "log": callPath(call.ID, "/log")} {
		w := doJSON(t, e.as(t, boss, "manager"), http.MethodGet, path, "")
		wantCode(t, w, http.StatusOK)
		bodies[name] = w.Body.String()
	}
	w := doJSON(t, e.guestRouter(t), http.MethodGet, "/api/guest/"+token(link.Path), "")
	wantCode(t, w, http.StatusOK)
	bodies["guest"] = w.Body.String()
	bodies["recordings"] = doJSON(t, e.as(t, boss, "manager"), http.MethodGet, callPath(call.ID, "/recordings"), "").Body.String()
	for name, body := range bodies {
		if strings.Contains(body, key) || strings.Contains(body, "/recordings/") || strings.Contains(body, "recordingUrl") {
			t.Errorf("%s carries the object key: %s", name, body)
		}
	}
	if !strings.Contains(bodies["one"], `"recording":{`) || !strings.Contains(bodies["one"], `"active":true`) {
		t.Errorf("the call says it is being recorded, without the key: %s", bodies["one"])
	}
}

// D6.
func TestRecordingURLsAreShortLivedAndNamed(t *testing.T) {
	e, media, store := recEnv(t)
	t0 := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	fixedClock(e, t0)
	a := startConfirmed(t, e, media, t0, "Design review")
	wantCode(t, stopRec(t, e.as(t, a.boss, "manager"), a.call.ID), http.StatusOK)
	e.mustDeliver(t, egressEndedEv(egressOf(1), a.call.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, t0, t0.Add(time.Minute), 2048, ""))
	rec := mustOneRecording(t, e.asOwner(t), a.call.ID)
	key := media.recorded[0].GetFileOutputs()[0].GetFilepath()

	w := doJSON(t, e.as(t, a.boss, "manager"), http.MethodGet, callPath(a.call.ID, "/recordings/"+rec.ID+"/url"), "")
	wantCode(t, w, http.StatusOK)
	var got struct {
		URL       string     `json:"url"`
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	p := store.lastPresign()
	if got.URL == "" || p.key != key {
		t.Fatalf("a presigned GET for the recording's own key: %s %+v", w.Body.String(), p)
	}
	if p.expiry <= 0 || p.expiry > 15*time.Minute {
		t.Errorf("valid for at most 15 minutes: %v", p.expiry)
	}
	if p.name != "" {
		t.Errorf("for playing in place, no download name: %q", p.name)
	}

	w = doJSON(t, e.as(t, a.boss, "manager"), http.MethodGet, callPath(a.call.ID, "/recordings/"+rec.ID+"/url?download=1"), "")
	wantCode(t, w, http.StatusOK)
	p = store.lastPresign()
	if !regexp.MustCompile(`^Design review \d{4}-\d{2}-\d{2} \d{2}\.\d{2}\.mp4$`).MatchString(p.name) {
		t.Errorf("a download named like 'Design review 2026-12-13 10.05.mp4': %q", p.name)
	}
	if p.expiry <= 0 || p.expiry > 15*time.Minute {
		t.Errorf("valid for at most 15 minutes: %v", p.expiry)
	}
}

// D8.
func TestTheStarterIsToldWhenTheRecordingIsReady(t *testing.T) {
	e, media, _ := recEnv(t)
	start := time.Now().Add(-time.Minute)
	a := startConfirmed(t, e, media, start, "Design review")
	wantCode(t, stopRec(t, e.asOwner(t), a.call.ID), http.StatusOK)
	e.mustDeliver(t, egressEndedEv(egressOf(1), a.call.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, start, time.Now(), 2048, ""))

	titles := bellTitles(t, e, a.boss)
	found := false
	for _, s := range titles {
		if strings.HasPrefix(s, "Recording of Design review is ready | ") && strings.Contains(s, a.call.ID.String()) {
			found = true
		}
	}
	if !found {
		t.Errorf("the starter's bell: 'Recording of Design review is ready', opening the call: %q", titles)
	}
	for _, s := range bellTitles(t, e, e.org.OwnerID) {
		if strings.Contains(s, "is ready") {
			t.Errorf("only the starter is notified, not whoever stopped it: %q", s)
		}
	}
}

// D9.
func TestDeletingARecordingRemovesEveryVersion(t *testing.T) {
	e, media, store := recEnv(t)
	e.svc.cfg.RecordingMaxConcurrent = 2
	start := time.Now().Add(-time.Minute)
	a := startConfirmed(t, e, media, start, "Delete me")
	other := e.person(t, "Other Manager", "manager")
	e.exec(t, `INSERT INTO call_participants (call_id, user_id, role) VALUES ($1, $2, 'participant')`, a.call.ID, other)
	wantCode(t, stopRec(t, e.as(t, a.boss, "manager"), a.call.ID), http.StatusOK)
	e.mustDeliver(t, egressEndedEv(egressOf(1), a.call.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, start, time.Now(), 2048, ""))
	key := media.recorded[0].GetFileOutputs()[0].GetFilepath()
	rec := mustOneRecording(t, e.as(t, a.boss, "manager"), a.call.ID)
	if !rec.MayDelete {
		t.Errorf("the starter may delete it: %+v", rec)
	}
	if r := mustOneRecording(t, e.as(t, other, "manager"), a.call.ID); r.MayDelete {
		t.Errorf("somebody else on the call may not: %+v", r)
	}

	wantCode(t, doJSON(t, e.as(t, other, "manager"), http.MethodDelete, callPath(a.call.ID, "/recordings/"+rec.ID), ""), http.StatusNotFound)
	if len(store.removals()) != 0 {
		t.Fatal("nothing removed for somebody who may not")
	}
	wantCode(t, doJSON(t, e.as(t, a.boss, "manager"), http.MethodDelete, callPath(a.call.ID, "/recordings/"+rec.ID), ""), http.StatusOK, http.StatusNoContent)
	if got := store.removals(); len(got) != 1 || got[0] != key {
		t.Errorf("the object, every version of it: %v", got)
	}
	if list := listRecordings(t, e.asOwner(t), a.call.ID); len(list) != 0 {
		t.Errorf("it disappears from the list: %+v", list)
	}
	var status string
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM call_recordings WHERE egress_id = $1`, egressOf(1)).Scan(&status)
	if status != "deleted" {
		t.Errorf("the row is deleted: %q", status)
	}

	// An organization admin may delete anybody's.
	b := startConfirmed(t, e, media, start, "Admin deletes")
	wantCode(t, stopRec(t, e.as(t, b.boss, "manager"), b.call.ID), http.StatusOK)
	rb := mustOneRecording(t, e.asOwner(t), b.call.ID)
	if !rb.MayDelete {
		t.Errorf("the owner may delete: %+v", rb)
	}
	wantCode(t, doJSON(t, e.asOwner(t), http.MethodDelete, callPath(b.call.ID, "/recordings/"+rb.ID), ""), http.StatusOK, http.StatusNoContent)
}

// ── AC-E errors ───────────────────────────────────────────────────────────

const (
	msgOrgOff      = "Recording is turned off for this organization. An admin can turn it on in Organization settings."
	msgNoServer    = "Recording is not available on this server yet."
	msgNoRecorder  = "The recorder is not running right now, so this call cannot be recorded. Try again in a few minutes."
	msgOneAtATime  = "Another call is being recorded. This server records one call at a time."
	msgNoStorage   = "Recording storage is not set up on this server. Ask your administrator."
	msgAlready     = "This call is already being recorded."
	msgEnded       = "This call has ended."
	msgNoPermitted = "You may not record calls."
)

// E1.
func TestStartWithNoEgressAnsweringIs503WithTheReason(t *testing.T) {
	e, media, _ := recEnv(t)
	media.startErr = twirp.NewError(twirp.Unavailable, "no response from egress")
	boss := e.person(t, "Boss Bea", "manager")
	call := e.call(t, e.org.OwnerID, boss)
	wantError(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusServiceUnavailable, msgNoRecorder)
	if list := listRecordings(t, e.asOwner(t), call.ID); len(list) != 0 {
		t.Errorf("no row is left behind: %+v", list)
	}
	for _, p := range recordingPackets(t, media, call.RoomName) {
		if p.Active {
			t.Errorf("nobody in the call is told it is recorded: %+v", p)
		}
	}
	w := doJSON(t, e.as(t, boss, "manager"), http.MethodGet, callPath(call.ID, ""), "")
	if strings.Contains(w.Body.String(), `"active":true`) {
		t.Errorf("the call does not say it is recorded: %s", w.Body.String())
	}
}

// E1.
func TestStartOnAServerThatCannotRecordIs503(t *testing.T) {
	e, media, _ := recEnv(t)
	e.svc.cfg.RecordingEnabled = false
	boss := e.person(t, "Boss Bea", "manager")
	call := e.call(t, e.org.OwnerID, boss)
	wantError(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusServiceUnavailable, msgNoServer)
	if len(media.recorded) != 0 {
		t.Errorf("Egress is not asked: %d", len(media.recorded))
	}
}

// E2.
func TestTheInstanceRecordsOnlyAsManyCallsAsAllowed(t *testing.T) {
	e, media, _ := recEnv(t)
	startConfirmed(t, e, media, time.Now(), "First")
	boss := e.person(t, "Second Boss", "manager")
	call := e.call(t, e.org.OwnerID, boss)
	wantError(t, startRec(t, e.as(t, boss, "manager"), call.ID), http.StatusServiceUnavailable, msgOneAtATime)
	if len(media.recorded) != 1 {
		t.Errorf("Egress is not asked: %d", len(media.recorded))
	}

}

// E3.
func TestRecordingErrorsAreTranslated(t *testing.T) {
	e, media, _ := recEnv(t)
	boss := e.person(t, "Boss Bea", "manager")
	mo := e.person(t, "Mo Member", "member")
	fresh := func() *Call { return e.call(t, e.org.OwnerID, boss, mo) }
	asBoss := e.as(t, boss, "manager")

	t.Run("organization off", func(t *testing.T) {
		wantCode(t, putSettings(t, e.asOwner(t), `{"enabled":false,"retentionDays":90}`), http.StatusOK)
		defer putSettings(t, e.asOwner(t), `{"enabled":true,"retentionDays":90}`)
		wantError(t, startRec(t, asBoss, fresh().ID), http.StatusConflict, msgOrgOff)
	})
	t.Run("server cannot record", func(t *testing.T) {
		e.svc.cfg.RecordingEnabled = false
		defer func() { e.svc.cfg.RecordingEnabled = true }()
		wantError(t, startRec(t, asBoss, fresh().ID), http.StatusServiceUnavailable, msgNoServer)
	})
	for name, err := range map[string]error{
		"egress unavailable":       twirp.NewError(twirp.Unavailable, "no response from egress"),
		"egress deadline":          twirp.NewError(twirp.DeadlineExceeded, "context deadline exceeded"),
		"no response from egress":  twirp.NewError(twirp.Internal, "no response from egress"),
		"egress has no cpu":        twirp.NewError(twirp.ResourceExhausted, "not enough cpu"),
		"egress refuses, internal": errors.New("twirp error unavailable: no response from egress"),
	} {
		want, code := msgNoRecorder, http.StatusServiceUnavailable
		if name == "egress has no cpu" {
			want = msgOneAtATime
		}
		t.Run(name, func(t *testing.T) {
			media.startErr = err
			defer func() { media.startErr = nil }()
			wantError(t, startRec(t, asBoss, fresh().ID), code, want)
		})
	}
	t.Run("no storage", func(t *testing.T) {
		e.svc.cfg.StorageBucket = ""
		defer func() { e.svc.cfg.StorageBucket = "recordings" }()
		wantError(t, startRec(t, asBoss, fresh().ID), http.StatusServiceUnavailable, msgNoStorage)
	})
	t.Run("already recorded", func(t *testing.T) {
		call := fresh()
		wantCode(t, startRec(t, asBoss, call.ID), http.StatusOK)
		wantError(t, startRec(t, asBoss, call.ID), http.StatusConflict, msgAlready)
		wantCode(t, stopRec(t, asBoss, call.ID), http.StatusOK)
	})
	t.Run("call ended", func(t *testing.T) {
		call := fresh()
		if err := e.svc.MarkCallEnded(context.Background(), e.org.ID, call.ID); err != nil {
			t.Fatal(err)
		}
		wantError(t, startRec(t, asBoss, call.ID), http.StatusBadRequest, msgEnded)
	})
	t.Run("no permission", func(t *testing.T) {
		wantError(t, startRec(t, e.as(t, mo, "member"), fresh().ID), http.StatusForbidden, msgNoPermitted)
	})
	t.Run("no link", func(t *testing.T) {
		stranger := e.person(t, "Stranger Manager", "manager")
		wantCode(t, startRec(t, e.as(t, stranger, "manager"), fresh().ID), http.StatusNotFound)
	})
}

// ── AC-G retention ────────────────────────────────────────────────────────

func readyRecording(t *testing.T, e *lkEnv, media *fakeMedia, t0 time.Time, title string) (recordedCall, recordingJSON) {
	t.Helper()
	a := startConfirmed(t, e, media, t0, title)
	wantCode(t, stopRec(t, e.as(t, a.boss, "manager"), a.call.ID), http.StatusOK)
	e.mustDeliver(t, egressEndedEv(egressOf(len(media.recorded)), a.call.RoomName, livekit.EgressStatus_EGRESS_COMPLETE, t0, t0.Add(time.Hour), 2048, ""))
	return a, mustOneRecording(t, e.asOwner(t), a.call.ID)
}

func within(a, b time.Time, d time.Duration) bool {
	x := a.Sub(b)
	if x < 0 {
		x = -x
	}
	return x <= d
}

// G1.
func TestARecordingExpiresAfterTheOrganizationsRetention(t *testing.T) {
	e, media, _ := recEnv(t)
	e.svc.cfg.RecordingMaxConcurrent = 2
	t0 := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	_, rec := readyRecording(t, e, media, t0, "Kept a while")
	if rec.EndedAt == nil || rec.ExpiresAt == nil {
		t.Fatalf("a ready recording ends and expires: %+v", rec)
	}
	if !within(*rec.ExpiresAt, rec.EndedAt.Add(90*24*time.Hour), time.Minute) {
		t.Errorf("90 days after it ended: ended %v, expires %v", rec.EndedAt, rec.ExpiresAt)
	}

	wantCode(t, putSettings(t, e.asOwner(t), `{"enabled":true,"retentionDays":30}`), http.StatusOK)
	_, rec2 := readyRecording(t, e, media, t0, "Kept a month")
	if rec2.ExpiresAt == nil || !within(*rec2.ExpiresAt, rec2.EndedAt.Add(30*24*time.Hour), time.Minute) {
		t.Errorf("the organization's own retention: %+v", rec2)
	}
}

// G2.
func TestTheSweepDeletesExpiredRecordingsWithEveryVersion(t *testing.T) {
	e, media, store := recEnv(t)
	t0 := time.Now().Truncate(time.Second)
	move := fixedClock(e, t0)
	a, rec := readyRecording(t, e, media, t0, "Old news")
	key := media.recorded[0].GetFileOutputs()[0].GetFilepath()

	move(89 * 24 * time.Hour)
	_ = e.svc.SweepRecordings(context.Background())
	if len(store.removals()) != 0 {
		t.Fatal("not expired yet")
	}
	move(2 * 24 * time.Hour)
	if err := e.svc.SweepRecordings(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := store.removals(); len(got) != 1 || got[0] != key {
		t.Errorf("every version of the expired object is deleted: %v", got)
	}
	if list := listRecordings(t, e.asOwner(t), a.call.ID); len(list) != 0 {
		t.Errorf("gone from the list: %+v", list)
	}
	var status string
	_ = e.pool.QueryRow(context.Background(), `SELECT status FROM call_recordings WHERE id = $1`, rec.ID).Scan(&status)
	if status != "deleted" {
		t.Errorf("the row is deleted: %q", status)
	}
}

// G3.
func TestChangingRetentionMovesExpiriesWithAWeeksGrace(t *testing.T) {
	e, media, _ := recEnv(t)
	t0 := time.Now().Truncate(time.Second)
	move := fixedClock(e, t0)
	a, rec := readyRecording(t, e, media, t0, "Policy")
	ended := *rec.EndedAt
	expires := func() *time.Time { return mustOneRecording(t, e.asOwner(t), a.call.ID).ExpiresAt }

	move(24 * time.Hour)
	wantCode(t, putSettings(t, e.asOwner(t), `{"enabled":true,"retentionDays":365}`), http.StatusOK)
	if x := expires(); x == nil || !within(*x, ended.Add(365*24*time.Hour), time.Minute) {
		t.Errorf("a longer retention moves existing recordings: %v", x)
	}

	now := move(27 * 24 * time.Hour) // 28 days after it ended
	wantCode(t, putSettings(t, e.asOwner(t), `{"enabled":true,"retentionDays":30}`), http.StatusOK)
	if x := expires(); x == nil || !within(*x, now.Add(7*24*time.Hour), time.Minute) {
		t.Errorf("a shorter one never deletes sooner than a week after the change: %v, want %v", x, now.Add(7*24*time.Hour))
	}

	wantCode(t, putSettings(t, e.asOwner(t), `{"enabled":true,"retentionDays":null}`), http.StatusOK)
	if x := expires(); x != nil {
		t.Errorf("keep forever: no expiry: %v", x)
	}
	wantCode(t, putSettings(t, e.asOwner(t), `{"enabled":true,"retentionDays":90}`), http.StatusOK)
	if x := expires(); x == nil || !within(*x, ended.Add(90*24*time.Hour), time.Minute) {
		t.Errorf("back to 90 days after it ended: %v", x)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// G4.
func TestDeletingWithoutVersionPermissionsStillHidesTheRecording(t *testing.T) {
	e, media, store := recEnv(t)
	logs := &lockedBuffer{}
	e.svc.SetLogger(zerolog.New(logs))
	store.removeErr = errors.New("AccessDenied: not authorized to perform s3:ListBucketVersions")
	t0 := time.Now().Add(-2 * time.Hour)
	a, rec := readyRecording(t, e, media, t0, "Stubborn")

	wantCode(t, doJSON(t, e.as(t, a.boss, "manager"), http.MethodDelete, callPath(a.call.ID, "/recordings/"+rec.ID), ""), http.StatusOK, http.StatusNoContent)
	if len(store.removals()) != 1 {
		t.Errorf("deleting every version was tried: %v", store.removals())
	}
	if list := listRecordings(t, e.asOwner(t), a.call.ID); len(list) != 0 {
		t.Errorf("still hidden from everybody: %+v", list)
	}
	wantCode(t, doJSON(t, e.asOwner(t), http.MethodGet, callPath(a.call.ID, "/recordings/"+rec.ID+"/url"), ""), http.StatusNotFound)
	if out := logs.String(); !strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, "s3:") {
		t.Errorf("a warning names the missing permission: %s", out)
	}
}
