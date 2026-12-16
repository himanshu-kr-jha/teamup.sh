package calls

// Call recording (.scratch/call-recording-live/spec.md).
//
// LiveKit's Egress composites a room into an MP4 and uploads it straight to the
// organization's bucket; the media never passes through this process. What
// lives here is everything around that: whether an organization records at all
// and for how long it keeps the files, one row per recording in
// call_recordings, telling everybody in the room when it starts and stops, what
// happens with time (an empty room, the longest length, a start Egress never
// confirmed, a recorder that restarted, expiry), and who may watch, download or
// delete a recording.
//
// The row is the truth. Egress reports on it by webhook, by egress id, and the
// sweep catches whatever a lost webhook would have left behind.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/livekit/protocol/livekit"
	"github.com/twitchtv/twirp"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/calls/participant"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// RecordingTopic is the LiveKit data topic the server says on whether a call is
// being recorded. Members and guests alike receive it.
const RecordingTopic = "teamup.recording"

const (
	// defaultRetentionDays is how long a recording is kept when an organization
	// has not said.
	defaultRetentionDays = 90
	// retentionGrace is the least time a shorter retention leaves a recording,
	// so that a mistake can be undone.
	retentionGrace = 7 * 24 * time.Hour
	// emptyRoomLimit is how long a recording goes on with nobody in the room.
	emptyRoomLimit = 2 * time.Minute
	// startConfirmLimit is how long Egress has to confirm a start.
	startConfirmLimit = 30 * time.Second
	// finaliseGrace is how long a stopped recording may take to upload before a
	// recorder that no longer knows it means it was lost.
	finaliseGrace = 10 * time.Minute
	// recordingLinkTTL is how long a link to watch or download one works.
	recordingLinkTTL = 15 * time.Minute
	// defaultRecordingMinutes is the longest a recording runs by default.
	defaultRecordingMinutes = 180
)

// retentionChoices are the lengths an organization may keep recordings for;
// nil, keep forever, is the other choice.
var retentionChoices = map[int]bool{30: true, 90: true, 180: true, 365: true}

// Why a recording stopped without anybody pressing Stop, as everybody in the
// call is told.
const (
	reasonEmpty     = "Nobody was left in the call"
	reasonProblem   = "Recording stopped because of a problem"
	reasonNoStart   = "The recording did not start. Try again."
	reasonCallEnded = "The call ended"
	reasonRecorder  = "The recorder stopped"
	// reasonNothingPublished is a start given up on because nobody had
	// anything on for the recorder to record.
	reasonNothingPublished = "The recording did not start: nobody has a camera, microphone or screen on."
)

// What a recording that saved nothing says, in the list of recordings.
const (
	errNothingPublished   = "Nobody had a camera, microphone or screen on, so there was nothing to record."
	errStoppedBeforeStart = "It was stopped before the recorder had joined the call, so nothing was recorded."
)

// egressGoing is a job that is starting, recording or uploading its file.
func egressGoing(status livekit.EgressStatus) bool {
	switch status {
	case livekit.EgressStatus_EGRESS_STARTING, livekit.EgressStatus_EGRESS_ACTIVE, livekit.EgressStatus_EGRESS_ENDING:
		return true
	}
	return false
}

// The refusals of a start, each a sentence somebody can act on.
var (
	ErrRecordingOff = apperrors.New(apperrors.CodeConflict,
		"Recording is turned off for this organization. An admin can turn it on in Organization settings.")
	ErrRecordingUnavailable = apperrors.New(apperrors.CodeUnavailable, "Recording is not available on this server yet.")
	ErrRecorderDown         = apperrors.New(apperrors.CodeUnavailable,
		"The recorder is not running right now, so this call cannot be recorded. Try again in a few minutes.")
	ErrRecorderBusy = apperrors.New(apperrors.CodeUnavailable,
		"Another call is being recorded. This server records one call at a time.")
	ErrRecordingNoStorage = apperrors.New(apperrors.CodeUnavailable,
		"Recording storage is not set up on this server. Ask your administrator.")
	ErrRecorderFailed = apperrors.New(apperrors.CodeUnavailable,
		"The recorder could not start this recording. Try again in a few minutes.")
	ErrAlreadyRecording = apperrors.New(apperrors.CodeConflict, "This call is already being recorded.")
	ErrRecordCallEnded  = apperrors.New(apperrors.CodeBadRequest, "This call has ended.")
	ErrMayNotRecord     = apperrors.New(apperrors.CodeForbidden, "You may not record calls.")
	ErrBadRetention     = apperrors.New(apperrors.CodeValidation,
		"Keep recordings for 30, 90, 180 or 365 days, or until they are deleted.")
	ErrRecordingRunning = apperrors.New(apperrors.CodeConflict, "Stop the recording before deleting it.")
	ErrRecordingSaving  = apperrors.New(apperrors.CodeConflict, "This recording is still being saved.")
	errNoRecording      = apperrors.New(apperrors.CodeNotFound, "recording not found")
)

// recordingRefusals are shown to whoever asked in their own words, 503s
// included, which would otherwise be replaced by a generic message.
var recordingRefusals = []error{
	ErrRecordingOff, ErrRecordingUnavailable, ErrRecorderDown, ErrRecorderBusy, ErrRecordingNoStorage,
	ErrRecorderFailed, ErrAlreadyRecording, ErrRecordCallEnded, ErrMayNotRecord, ErrBadRetention,
	ErrRecordingRunning, ErrRecordingSaving,
}

// refusalText is a refusal's sentence, without its code.
func refusalText(err error) string {
	var appErr *apperrors.AppError
	if errors.As(err, &appErr) {
		return appErr.Message
	}
	return err.Error()
}

// RecordingStore is the object storage a recording's file lives in, as the
// calls service needs it: a short-lived link to read one, and deleting one
// with every older version a versioned bucket keeps.
type RecordingStore interface {
	// PresignGet is a link to read key that works for expiry. An empty
	// downloadName is for playing in place; otherwise the link downloads the
	// file under that name.
	PresignGet(ctx context.Context, key string, expiry time.Duration, downloadName string) (string, error)
	// RemoveAllVersions deletes key and every version of it.
	RemoveAllVersions(ctx context.Context, key string) error
}

// SetRecordingStore wires the storage recordings are read from and deleted in.
func (s *Service) SetRecordingStore(store RecordingStore) { s.recordings = store }

// RecordingSettings is an organization's recording setting, as everybody in it
// reads it.
type RecordingSettings struct {
	Enabled bool `json:"enabled"`
	// RetentionDays is how many days after it ends a recording is kept; nil
	// keeps it until somebody deletes it.
	RetentionDays *int `json:"retentionDays"`
	// MayChange says whether whoever asked may change it.
	MayChange bool `json:"mayChange"`
	// Available says whether this server can record at all.
	Available bool `json:"available"`
}

// RecordingNow is the recording a call has running, in the call's own JSON.
type RecordingNow struct {
	Active        bool      `json:"active"`
	StartedBy     string    `json:"startedBy"`
	StartedByName string    `json:"startedByName"`
	StartedAt     time.Time `json:"startedAt"`
}

// Recording is one recording of a call, as somebody who may watch it sees it.
// Where its file is stays on the server.
type Recording struct {
	ID            uuid.UUID  `json:"id"`
	Status        string     `json:"status"`
	StartedBy     *uuid.UUID `json:"startedBy"`
	StartedByName string     `json:"startedByName"`
	StartedAt     time.Time  `json:"startedAt"`
	EndedAt       *time.Time `json:"endedAt"`
	DurationMs    *int64     `json:"durationMs"`
	SizeBytes     *int64     `json:"sizeBytes"`
	Error         *string    `json:"error"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	MayDelete     bool       `json:"mayDelete"`

	callID    uuid.UUID
	objectKey string
}

// recordingState is what the room is told on RecordingTopic.
type recordingState struct {
	CallID        string `json:"callId"`
	Active        bool   `json:"active"`
	StartedBy     string `json:"startedBy"`
	StartedByName string `json:"startedByName"`
	At            string `json:"at"`
	// Reason is why it stopped by itself, or empty when somebody stopped it.
	Reason        string `json:"reason"`
	StoppedBy     string `json:"stoppedBy,omitempty"`
	StoppedByName string `json:"stoppedByName,omitempty"`
}

// ── the organization's setting ────────────────────────────────────────────

// recordingAvailable says whether this server can record: it is turned on here,
// there is a LiveKit to ask, and a bucket for the files.
func (s *Service) recordingAvailable() bool {
	return s.recorderConfigured() && s.cfg.StorageBucket != ""
}

func (s *Service) recorderConfigured() bool {
	return s.cfg.RecordingEnabled && (s.media != nil || s.egressService != nil)
}

// recorderStorageURL is where Egress uploads a recording: the bucket as this
// server reaches it, unless the recorder reaches it elsewhere.
func (s *Service) recorderStorageURL() string {
	if s.cfg.RecordingStorageEndpoint != "" {
		return s.cfg.RecordingStorageEndpoint
	}
	return s.storageEndpointURL()
}

func (s *Service) maxConcurrentRecordings() int {
	if s.cfg.RecordingMaxConcurrent <= 0 {
		return 1
	}
	return s.cfg.RecordingMaxConcurrent
}

func (s *Service) maxRecordingLength() time.Duration {
	if s.cfg.RecordingMaxMinutes <= 0 {
		return defaultRecordingMinutes * time.Minute
	}
	return time.Duration(s.cfg.RecordingMaxMinutes) * time.Minute
}

// RecordingSettingsOf is an organization's setting; mayChange is whether the
// reader holds org.settings.
func (s *Service) RecordingSettingsOf(ctx context.Context, orgID uuid.UUID, mayChange bool) (*RecordingSettings, error) {
	enabled, days, err := s.recordingSetting(ctx, orgID)
	if err != nil {
		return nil, err
	}
	return &RecordingSettings{Enabled: enabled, RetentionDays: days, MayChange: mayChange, Available: s.recordingAvailable()}, nil
}

// recordingSetting reads whether an organization records and for how long it
// keeps recordings. No row is the default: off, and 90 days.
func (s *Service) recordingSetting(ctx context.Context, orgID uuid.UUID) (bool, *int, error) {
	var enabled bool
	var days *int
	err := s.db.QueryRow(ctx, `SELECT enabled, retention_days FROM recording_settings WHERE org_id = $1`, orgID).Scan(&enabled, &days)
	if errors.Is(err, pgx.ErrNoRows) {
		d := defaultRetentionDays
		return false, &d, nil
	}
	if err != nil {
		return false, nil, fmt.Errorf("read recording setting: %w", err)
	}
	return enabled, days, nil
}

// SetRecordingSettings changes an organization's setting. A new retention
// moves the expiry of every recording already made, and a shorter one never
// deletes anything sooner than a week from now.
func (s *Service) SetRecordingSettings(ctx context.Context, orgID, by uuid.UUID, enabled bool, days *int) error {
	if days != nil && !retentionChoices[*days] {
		return ErrBadRetention
	}
	_, before, err := s.recordingSetting(ctx, orgID)
	if err != nil {
		return err
	}
	now := s.clock()
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("change recording setting: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `
		INSERT INTO recording_settings (org_id, enabled, retention_days, updated_by, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (org_id) DO UPDATE
		SET enabled = EXCLUDED.enabled, retention_days = EXCLUDED.retention_days,
		    updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at
	`, orgID, enabled, days, by, now); err != nil {
		return fmt.Errorf("change recording setting: %w", err)
	}
	if !sameDays(before, days) {
		if _, err := tx.Exec(ctx, `
			UPDATE call_recordings
			SET expires_at = CASE WHEN $2::int IS NULL THEN NULL
			                      ELSE GREATEST(ended_at + make_interval(days => $2::int), $3::timestamptz) END
			WHERE org_id = $1 AND status IN ('ready', 'failed') AND ended_at IS NOT NULL
		`, orgID, days, now.Add(retentionGrace)); err != nil {
			return fmt.Errorf("move recording expiries: %w", err)
		}
	}
	return tx.Commit(ctx)
}

func sameDays(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// ── starting and stopping ─────────────────────────────────────────────────

// StartRecording starts recording a call on nobody's behalf.
func (s *Service) StartRecording(ctx context.Context, orgID, callID uuid.UUID) (*CallModel, error) {
	return s.startRecording(ctx, orgID, callID, nil)
}

// StartRecordingBy starts recording a call for somebody who may record it (the
// handler has checked).
func (s *Service) StartRecordingBy(ctx context.Context, orgID, callID, userID uuid.UUID) (*CallModel, error) {
	return s.startRecording(ctx, orgID, callID, &userID)
}

// startRecording runs the checks in the order a person can do something about
// them: the organization's setting, the call itself, then this server.
func (s *Service) startRecording(ctx context.Context, orgID, callID uuid.UUID, by *uuid.UUID) (*CallModel, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return nil, err
	}
	enabled, _, err := s.recordingSetting(ctx, orgID)
	if err != nil {
		return nil, err
	}
	switch {
	case !enabled:
		return nil, ErrRecordingOff
	case call.Status == "ended" || call.Status == "cancelled":
		return nil, ErrRecordCallEnded
	case call.Recording != nil:
		return nil, ErrAlreadyRecording
	case !s.recorderConfigured():
		return nil, ErrRecordingUnavailable
	case s.cfg.StorageBucket == "":
		return nil, ErrRecordingNoStorage
	}

	now := s.clock()
	// A meeting or an occurrence can reopen on the same row and be recorded again,
	// which must not replace the first file.
	objectKey := fmt.Sprintf("org-%s/recordings/%s/%s-%d.mp4", orgID, callID, callID, now.UnixNano())
	id, err := s.claimRecording(ctx, orgID, callID, by, objectKey, now)
	if err != nil {
		return nil, err
	}
	egressID, err := s.mediaOf().StartRecording(ctx, &livekit.RoomCompositeEgressRequest{
		RoomName: call.RoomName,
		Layout:   "grid",
		// File, which LiveKit marks deprecated for FileOutputs, still works with
		// Egress for one MP4, and the tests read the key back from it.
		Output: &livekit.RoomCompositeEgressRequest_File{
			File: &livekit.EncodedFileOutput{ //nolint:staticcheck // see above
				FileType: livekit.EncodedFileType_MP4,
				Filepath: objectKey,
				Output: &livekit.EncodedFileOutput_S3{
					S3: &livekit.S3Upload{
						AccessKey:      s.cfg.StorageAccessKey,
						Secret:         s.cfg.StorageSecretKey,
						Endpoint:       s.recorderStorageURL(),
						Bucket:         s.cfg.StorageBucket,
						ForcePathStyle: true,
						Region:         s.storageRegion(),
					},
				},
			},
		},
	})
	if err != nil {
		// Nothing was started, so nothing is left behind and nobody is told.
		if _, delErr := s.db.Exec(ctx, `DELETE FROM call_recordings WHERE id = $1`, id); delErr != nil {
			s.logger.Warn().Err(delErr).Msg("could not take back a recording that did not start")
		}
		refusal := egressRefusal(err)
		s.logger.Warn().Err(err).Str("call", callID.String()).Str("answer", refusalText(refusal)).Msg("the recorder refused a recording")
		return nil, refusal
	}
	if _, err := s.db.Exec(ctx, `UPDATE call_recordings SET egress_id = $2 WHERE id = $1`, id, egressID); err != nil {
		return nil, fmt.Errorf("record the recording's egress: %w", err)
	}
	s.logger.Info().Str("call", callID.String()).Str("egress", egressID).Msg("recording started")

	state := recordingState{CallID: callID.String(), Active: true, At: now.UTC().Format(time.RFC3339)}
	line := "Recording started at " + now.UTC().Format("15:04")
	if by != nil {
		state.StartedBy, state.StartedByName = by.String(), s.DisplayName(ctx, orgID, *by)
		line = fmt.Sprintf("Recording started by %s at %s", state.StartedByName, s.clockFor(ctx, *by, now))
	}
	s.announceRecording(ctx, call.RoomName, state)
	s.systemChatLine(ctx, call, line)
	return s.GetCall(ctx, orgID, callID)
}

// claimRecording writes the row a recording starts as, once this server's
// limit allows another and nobody else has just started this call. Taken
// under one lock, so two starts at once cannot both get the last place.
func (s *Service) claimRecording(ctx context.Context, orgID, callID uuid.UUID, by *uuid.UUID, objectKey string, now time.Time) (uuid.UUID, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("start recording: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('teamup.recording.start'))`); err != nil {
		return uuid.Nil, fmt.Errorf("start recording: %w", err)
	}
	var running int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM call_recordings WHERE status IN ('starting', 'recording')`).Scan(&running); err != nil {
		return uuid.Nil, fmt.Errorf("count recordings: %w", err)
	}
	if running >= s.maxConcurrentRecordings() {
		return uuid.Nil, ErrRecorderBusy
	}
	var id uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO call_recordings (org_id, call_id, object_key, status, started_by, started_at)
		VALUES ($1, $2, $3, 'starting', $4, $5) RETURNING id
	`, orgID, callID, objectKey, by, now).Scan(&id)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return uuid.Nil, ErrAlreadyRecording
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("write recording: %w", err)
	}
	return id, tx.Commit(ctx)
}

// egressRefusal is what LiveKit's answer to a start means for the person who
// pressed the button.
func egressRefusal(err error) error {
	if errors.Is(err, errNoMedia) {
		return ErrRecordingUnavailable
	}
	var te twirp.Error
	if errors.As(err, &te) {
		switch te.Code() {
		case twirp.ResourceExhausted:
			return ErrRecorderBusy
		case twirp.Unavailable, twirp.DeadlineExceeded:
			return ErrRecorderDown
		}
	}
	text := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, context.DeadlineExceeded),
		strings.Contains(text, "no response from egress"),
		strings.Contains(text, "unavailable"),
		strings.Contains(text, "connection refused"):
		return ErrRecorderDown
	case strings.Contains(text, "not enough cpu"), strings.Contains(text, "resource exhausted"):
		return ErrRecorderBusy
	}
	return ErrRecorderFailed
}

// StopRecording stops a call's recording on nobody's behalf. Not recorded is
// not an error.
func (s *Service) StopRecording(ctx context.Context, orgID, callID uuid.UUID) error {
	return s.stopRecording(ctx, orgID, callID, nil, "")
}

// StopRecordingBy stops a call's recording for somebody who may record it. Not
// recorded is not an error.
func (s *Service) StopRecordingBy(ctx context.Context, orgID, callID, userID uuid.UUID) error {
	return s.stopRecording(ctx, orgID, callID, &userID, "")
}

// stopRecording stops the recording a call has running: by somebody, or by
// itself for a reason everybody is told. The row is finalising until Egress
// says the file is uploaded.
func (s *Service) stopRecording(ctx context.Context, orgID, callID uuid.UUID, by *uuid.UUID, reason string) error {
	var id uuid.UUID
	var egressID *string
	var room, status string
	var startedBy *uuid.UUID
	err := s.db.QueryRow(ctx, `
		SELECT r.id, r.egress_id, c.room_name, r.started_by, r.status
		FROM call_recordings r JOIN calls c ON c.id = r.call_id
		WHERE r.call_id = $1 AND r.org_id = $2 AND r.status IN ('starting', 'recording')
	`, callID, orgID).Scan(&id, &egressID, &room, &startedBy, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find recording: %w", err)
	}
	// Egress throws away a job stopped before its recorder has joined the room,
	// which takes a few seconds, so a stop that soon would leave a failed
	// recording rather than a short one. Every stop, pressed or not (the call
	// ending, say), waits for Egress to say it is recording (handleEgress), and
	// the room is told now. One Egress never starts is given up by the sweep.
	stopLater := status == "starting"
	// This recording's own egress, not every egress in the room.
	if egressID != nil && !stopLater {
		if err := s.mediaOf().StopRecording(ctx, *egressID); err != nil && !errors.Is(err, errNoMedia) {
			s.logger.Warn().Err(err).Str("egress", *egressID).Msg("could not stop a recording")
			return ErrRecorderDown
		}
	}
	now := s.clock()
	tag, err := s.db.Exec(ctx, `
		UPDATE call_recordings SET status = 'finalising', stopped_by = $2, ended_at = $3, empty_since = NULL
		WHERE id = $1 AND status IN ('starting', 'recording')
	`, id, by, now)
	if err != nil {
		return fmt.Errorf("stop recording: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	s.toldStopped(ctx, orgID, callID, room, startedBy, by, reason, now)
	return nil
}

// toldStopped tells the room, and the meeting's chat, that a recording stopped.
func (s *Service) toldStopped(ctx context.Context, orgID, callID uuid.UUID, room string, startedBy, by *uuid.UUID, reason string, at time.Time) {
	p := recordingState{CallID: callID.String(), Active: false, At: at.UTC().Format(time.RFC3339), Reason: reason}
	if startedBy != nil {
		p.StartedBy, p.StartedByName = startedBy.String(), s.DisplayName(ctx, orgID, *startedBy)
	}
	var line string
	switch {
	case by != nil:
		p.StoppedBy, p.StoppedByName = by.String(), s.DisplayName(ctx, orgID, *by)
		line = fmt.Sprintf("Recording stopped by %s at %s", p.StoppedByName, s.clockFor(ctx, *by, at))
	case startedBy != nil:
		line = stopLine(reason, s.clockFor(ctx, *startedBy, at))
	default:
		line = stopLine(reason, at.UTC().Format("15:04"))
	}
	s.announceRecording(ctx, room, p)
	if call, err := s.GetCall(ctx, orgID, callID); err == nil {
		s.systemChatLine(ctx, call, line)
	}
}

// stopLine is the meeting chat's line for a recording that stopped by itself.
func stopLine(reason, at string) string {
	switch {
	case reason == reasonNoStart:
		return "The recording did not start (" + at + ")"
	case reason == reasonNothingPublished:
		return "The recording did not start (" + at + "): nobody had a camera, microphone or screen on"
	case strings.HasPrefix(reason, "Recording stopped"):
		return "Recording stopped at " + at + strings.TrimPrefix(reason, "Recording stopped")
	case reason == "":
		return "Recording stopped at " + at
	}
	r := []rune(strings.TrimSuffix(reason, "."))
	r[0] = unicode.ToLower(r[0])
	return "Recording stopped at " + at + ": " + string(r)
}

// lengthReason is what everybody is told when a recording reaches the longest
// it may be.
func lengthReason(d time.Duration) string {
	limit := fmt.Sprintf("%d minutes", int(d.Minutes()))
	switch {
	case d == time.Hour:
		limit = "1 hour"
	case d%time.Hour == 0:
		limit = fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return "Recording stopped after " + limit + ", the longest a recording can be"
}

// announceRecording tells everybody in a room, guests included.
func (s *Service) announceRecording(ctx context.Context, room string, p recordingState) {
	payload, _ := json.Marshal(p)
	if err := s.mediaOf().SendData(context.WithoutCancel(ctx), room, RecordingTopic, payload); err != nil && !errors.Is(err, errNoMedia) {
		s.logger.Warn().Err(err).Str("room", room).Msg("could not tell a room about its recording")
	}
}

// systemChatLine writes a line from TeamUp itself into a meeting's chat, and
// sends it to whoever is in the room.
func (s *Service) systemChatLine(ctx context.Context, call *CallModel, content string) {
	ctx = context.WithoutCancel(ctx)
	msg := &ChatMessage{
		ID: uuid.New(), CallID: call.ID, SenderName: "TeamUp", System: true, Content: content,
		CreatedAt: s.clock().UTC().Truncate(time.Microsecond),
	}
	if _, err := s.db.Exec(ctx, `
		INSERT INTO call_messages (id, call_id, sender_name, content, created_at, system)
		VALUES ($1, $2, $3, $4, $5, TRUE)
	`, msg.ID, msg.CallID, msg.SenderName, msg.Content, msg.CreatedAt); err != nil {
		s.logger.Warn().Err(err).Str("call", call.ID.String()).Msg("could not write a recording line into the meeting chat")
		return
	}
	payload, _ := json.Marshal(msg)
	if err := s.mediaOf().SendData(ctx, call.RoomName, MeetingChatTopic, payload); err != nil && !errors.Is(err, errNoMedia) {
		s.logger.Warn().Err(err).Str("call", call.ID.String()).Msg("could not deliver a recording line in the meeting chat")
	}
}

// clockFor is a time as somebody's own clock shows it, "10:05".
func (s *Service) clockFor(ctx context.Context, userID uuid.UUID, t time.Time) string {
	return t.In(s.zoneOf(ctx, userID)).Format("15:04")
}

// zoneOf is somebody's time zone, or UTC when they set none we know.
func (s *Service) zoneOf(ctx context.Context, userID uuid.UUID) *time.Location {
	var zone *string
	_ = s.db.QueryRow(ctx, `SELECT timezone FROM users WHERE id = $1`, userID).Scan(&zone)
	if zone == nil || *zone == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(*zone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// ── what Egress reports ───────────────────────────────────────────────────

// handleEgress records what Egress says about one of its jobs, found by its
// id: the events carry no room name. A job that is not one of ours is ignored.
func (s *Service) handleEgress(ctx context.Context, event *livekit.WebhookEvent) error {
	info := event.GetEgressInfo()
	if info.GetEgressId() == "" {
		return nil
	}
	switch info.GetStatus() {
	case livekit.EgressStatus_EGRESS_ACTIVE:
		// A recording stopped while it started (finalising) is confirmed too, so
		// that what it saved is known to be something.
		if _, err := s.db.Exec(ctx, `
			UPDATE call_recordings
			SET status = CASE WHEN status = 'starting' THEN 'recording' ELSE status END,
			    confirmed_at = COALESCE(confirmed_at, $2)
			WHERE egress_id = $1 AND status IN ('starting', 'finalising')
		`, info.GetEgressId(), s.clock()); err != nil {
			return fmt.Errorf("confirm recording: %w", err)
		}
		return s.stopIfStoppedEarly(ctx, info.GetEgressId())
	case livekit.EgressStatus_EGRESS_COMPLETE, livekit.EgressStatus_EGRESS_LIMIT_REACHED,
		livekit.EgressStatus_EGRESS_FAILED, livekit.EgressStatus_EGRESS_ABORTED:
		return s.egressEnded(ctx, info)
	}
	return nil
}

// stopIfStoppedEarly stops an egress that has just started recording when
// somebody pressed Stop while it was still starting (stopRecording): its row
// is already finalising.
func (s *Service) stopIfStoppedEarly(ctx context.Context, egressID string) error {
	var stopped bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM call_recordings WHERE egress_id = $1 AND status = 'finalising')
	`, egressID).Scan(&stopped)
	if err != nil {
		return fmt.Errorf("find recording: %w", err)
	}
	if !stopped {
		return nil
	}
	if err := s.mediaOf().StopRecording(ctx, egressID); err != nil && !errors.Is(err, errNoMedia) {
		// Egress ends it at the longest length, or the room's end, if not now.
		s.logger.Warn().Err(err).Str("egress", egressID).Msg("could not stop a recording stopped while it started")
	}
	return nil
}

// egressEnded finishes a recording: ready with its length and size once its
// file is uploaded, or failed with what Egress said. Repeated, it does nothing.
func (s *Service) egressEnded(ctx context.Context, info *livekit.EgressInfo) error {
	saved := info.GetStatus() == livekit.EgressStatus_EGRESS_COMPLETE || info.GetStatus() == livekit.EgressStatus_EGRESS_LIMIT_REACHED
	now := s.clock()
	ended := now
	if info.GetEndedAt() > 0 {
		ended = time.Unix(0, info.GetEndedAt())
	}

	var orgID, callID, id uuid.UUID
	var startedBy *uuid.UUID
	var startedAt time.Time
	var confirmedAt *time.Time
	var was, room string
	err := s.db.QueryRow(ctx, `
		SELECT r.id, r.org_id, r.call_id, r.started_by, r.started_at, r.confirmed_at, r.status, c.room_name
		FROM call_recordings r JOIN calls c ON c.id = r.call_id
		WHERE r.egress_id = $1 AND r.status IN ('starting', 'recording', 'finalising')
	`, info.GetEgressId()).Scan(&id, &orgID, &callID, &startedBy, &startedAt, &confirmedAt, &was, &room)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.removeLateFile(ctx, info, saved)
	}
	if err != nil {
		return fmt.Errorf("find recording: %w", err)
	}
	_, days, err := s.recordingSetting(ctx, orgID)
	if err != nil {
		return err
	}
	var expires *time.Time
	if days != nil {
		x := ended.Add(time.Duration(*days) * 24 * time.Hour)
		expires = &x
	}

	var tag pgconn.CommandTag
	if saved {
		var duration, size *int64
		if files := info.GetFileResults(); len(files) > 0 {
			d, sz := files[0].GetDuration()/int64(time.Millisecond), files[0].GetSize()
			duration, size = &d, &sz
		}
		if duration == nil || *duration <= 0 {
			d := ended.Sub(startedAt).Milliseconds()
			duration = &d
		}
		tag, err = s.db.Exec(ctx, `
			UPDATE call_recordings
			SET status = 'ready', ended_at = $2, duration_ms = $3, size_bytes = $4, expires_at = $5, empty_since = NULL
			WHERE id = $1 AND status IN ('starting', 'recording', 'finalising')
		`, id, ended, duration, size, expires)
	} else {
		why := info.GetError()
		switch {
		case was == "finalising" && confirmedAt == nil:
			// Stopped before the recorder joined: Egress's "Start signal not
			// received" means nothing to anybody.
			why = errStoppedBeforeStart
		case why == "":
			why = "The recorder stopped without saving the recording."
		}
		tag, err = s.db.Exec(ctx, `
			UPDATE call_recordings
			SET status = 'failed', error = $2, ended_at = COALESCE(ended_at, $3), expires_at = $4, empty_since = NULL
			WHERE id = $1 AND status IN ('starting', 'recording', 'finalising')
		`, id, why, ended, expires)
	}
	if err != nil {
		return fmt.Errorf("finish recording: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	s.logger.Info().Str("call", callID.String()).Str("egress", info.GetEgressId()).Bool("saved", saved).Msg("recording ended")

	// Somebody pressing Stop already told the room; Egress ending it by itself did not.
	if was == "starting" || was == "recording" {
		reason := reasonProblem
		if saved {
			reason = reasonRecorder
		}
		s.toldStopped(ctx, orgID, callID, room, startedBy, nil, reason, now)
	}
	if startedBy != nil {
		s.tellStarter(ctx, orgID, callID, id, *startedBy, saved)
	}
	return nil
}

// removeLateFile deletes the file of a recording somebody deleted while it was
// still being saved, once Egress has uploaded it after all.
func (s *Service) removeLateFile(ctx context.Context, info *livekit.EgressInfo, saved bool) error {
	if !saved {
		return nil
	}
	var id uuid.UUID
	var key string
	err := s.db.QueryRow(ctx, `SELECT id, object_key FROM call_recordings WHERE egress_id = $1 AND status = 'deleted'`,
		info.GetEgressId()).Scan(&id, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find recording: %w", err)
	}
	return s.removeRecording(ctx, id, key)
}

// tellStarter puts the end of a recording in the bell of whoever started it.
func (s *Service) tellStarter(ctx context.Context, orgID, callID, recordingID, starter uuid.UUID, saved bool) {
	if s.notifier == nil {
		return
	}
	name := s.nameFor(ctx, orgID, callID, starter)
	if name == "" {
		name = "the call"
	}
	kind, title, body := "recording.ready", "Recording of "+name+" is ready",
		"Watch or download it from the call's recordings."
	if !saved {
		kind, title, body = "recording.failed", "Recording of "+name+" failed",
			"The recording could not be saved."
	}
	data := map[string]any{"callId": callID.String(), "recordingId": recordingID.String()}
	if err := s.notifier.Notify(context.WithoutCancel(ctx), orgID, starter, kind, title, body, data); err != nil {
		s.logger.Warn().Err(err).Msg("could not tell somebody their recording ended")
	}
}

// ── what happens with time ────────────────────────────────────────────────

// SweepRecordings does what happens to recordings with time: it stops one whose
// room has been empty for two minutes or that reached the longest length, gives
// up on a start Egress never confirmed, fails rows whose egress LiveKit no
// longer knows, and deletes expired recordings. It runs at start and every
// minute, on one replica at a time.
func (s *Service) SweepRecordings(ctx context.Context) error {
	conn, err := s.db.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("sweep recordings: %w", err)
	}
	defer conn.Release()
	var mine bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('teamup.recording.sweep'))`).Scan(&mine); err != nil {
		return fmt.Errorf("sweep recordings: %w", err)
	}
	if !mine {
		return nil
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtext('teamup.recording.sweep'))`)
	}()

	if err := s.sweepOpenRecordings(ctx); err != nil {
		return err
	}
	return s.sweepExpiredRecordings(ctx)
}

type openRecording struct {
	id, orgID, callID uuid.UUID
	egressID          *string
	status, room      string
	startedBy         *uuid.UUID
	startedAt         time.Time
	endedAt           *time.Time
	emptySince        *time.Time
	confirmedAt       *time.Time
}

// confirmed is whether Egress has said it is recording, so the file holds
// something.
func (r openRecording) confirmed() bool { return r.status == "recording" || r.confirmedAt != nil }

func (s *Service) sweepOpenRecordings(ctx context.Context) error {
	rows, err := s.db.Query(ctx, `
		SELECT r.id, r.org_id, r.call_id, r.egress_id, r.status, c.room_name, r.started_by, r.started_at, r.ended_at, r.empty_since, r.confirmed_at
		FROM call_recordings r JOIN calls c ON c.id = r.call_id
		WHERE r.status IN ('starting', 'recording', 'finalising')
		ORDER BY r.started_at
	`)
	if err != nil {
		return fmt.Errorf("find open recordings: %w", err)
	}
	open, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (openRecording, error) {
		var r openRecording
		err := row.Scan(&r.id, &r.orgID, &r.callID, &r.egressID, &r.status, &r.room, &r.startedBy, &r.startedAt, &r.endedAt, &r.emptySince, &r.confirmedAt)
		return r, err
	})
	if err != nil {
		return fmt.Errorf("find open recordings: %w", err)
	}
	now := s.clock()
	for _, r := range open {
		// A stopped recording is given time to upload before LiveKit is asked
		// about it; one stopped before Egress started is asked about at once.
		if r.egressID != nil && (r.status != "finalising" || !r.confirmed() || r.endedAt == nil || now.Sub(*r.endedAt) >= finaliseGrace) {
			if s.sweepEgress(ctx, r, now) {
				continue
			}
		}
		switch r.status {
		case "starting":
			if now.Sub(r.startedAt) >= startConfirmLimit {
				s.stopEgress(ctx, r)
				why, reason := "The recorder never confirmed the start.", reasonNoStart
				if !s.anybodyPublishing(ctx, r.room) {
					why, reason = errNothingPublished, reasonNothingPublished
				}
				s.failRecording(ctx, r, why, reason, now)
			}
		case "finalising":
			// Stopped while its job started, and Egress never did: nothing to save.
			if r.egressID != nil && !r.confirmed() && now.Sub(r.startedAt) >= startConfirmLimit {
				s.stopEgress(ctx, r)
				s.failRecording(ctx, r, errStoppedBeforeStart, reasonNoStart, now)
			}
		case "recording":
			if limit := s.maxRecordingLength(); now.Sub(r.startedAt) >= limit {
				s.stopBySweep(ctx, r, lengthReason(limit))
				continue
			}
			s.sweepEmptyRoom(ctx, r, now)
		}
	}
	return nil
}

// sweepEgress settles a recording by what LiveKit says about its job, for the
// webhooks that never came: a recorder restarted under it forgets it (lost),
// one that ended is finished as its "ended" webhook would have, and one
// recording is confirmed as its "started" webhook would have. It says whether
// the recording was settled.
func (s *Service) sweepEgress(ctx context.Context, r openRecording, now time.Time) bool {
	info, err := s.mediaOf().EgressInfo(ctx, *r.egressID)
	if err != nil {
		if !errors.Is(err, errNoMedia) {
			s.logger.Warn().Err(err).Str("egress", *r.egressID).Msg("could not ask LiveKit about a recording")
		}
		return false
	}
	switch {
	case info == nil:
		s.failRecording(ctx, r, "The recorder lost this recording.", reasonProblem, now)
		return true
	case !egressGoing(info.GetStatus()):
		if err := s.egressEnded(ctx, info); err != nil {
			s.logger.Warn().Err(err).Str("egress", *r.egressID).Msg("could not finish a recording LiveKit says has ended")
		}
		return true
	case info.GetStatus() == livekit.EgressStatus_EGRESS_ACTIVE && !r.confirmed():
		if err := s.handleEgress(ctx, &livekit.WebhookEvent{EgressInfo: info}); err != nil {
			s.logger.Warn().Err(err).Str("egress", *r.egressID).Msg("could not confirm a recording LiveKit says is recording")
		}
		return true
	}
	return false
}

// stopEgress asks Egress to stop a recording's job, if it has one.
func (s *Service) stopEgress(ctx context.Context, r openRecording) {
	if r.egressID == nil {
		return
	}
	if err := s.mediaOf().StopRecording(ctx, *r.egressID); err != nil && !errors.Is(err, errNoMedia) {
		s.logger.Warn().Err(err).Str("egress", *r.egressID).Msg("could not stop a recording that never started")
	}
}

// anybodyPublishing says whether a person in the room has a camera, microphone
// or screen on, which Egress needs before it records. Not knowing is yes.
func (s *Service) anybodyPublishing(ctx context.Context, room string) bool {
	conns, err := s.mediaOf().Connections(ctx, room)
	if err != nil {
		return true
	}
	for _, c := range conns {
		if c.Publishing && participant.Person(c.Identity) != "" {
			return true
		}
	}
	return false
}

// sweepEmptyRoom stops a recording of a room nobody has been in for two
// minutes: a standing meeting's room stays open after everybody leaves.
func (s *Service) sweepEmptyRoom(ctx context.Context, r openRecording, now time.Time) {
	conns, err := s.mediaOf().Connections(ctx, r.room)
	if err != nil {
		return
	}
	if participant.CountPeople(identitiesOf(conns)) > 0 {
		if r.emptySince != nil {
			if _, err := s.db.Exec(ctx, `UPDATE call_recordings SET empty_since = NULL WHERE id = $1`, r.id); err != nil {
				s.logger.Warn().Err(err).Msg("could not note a recording's room has people again")
			}
		}
		return
	}
	if r.emptySince == nil {
		if _, err := s.db.Exec(ctx, `UPDATE call_recordings SET empty_since = $2 WHERE id = $1 AND empty_since IS NULL`, r.id, now); err != nil {
			s.logger.Warn().Err(err).Msg("could not note a recording's room is empty")
		}
		return
	}
	if now.Sub(*r.emptySince) >= emptyRoomLimit {
		s.stopBySweep(ctx, r, reasonEmpty)
	}
}

func (s *Service) stopBySweep(ctx context.Context, r openRecording, reason string) {
	if err := s.stopRecording(ctx, r.orgID, r.callID, nil, reason); err != nil {
		s.logger.Warn().Err(err).Str("call", r.callID.String()).Msg("could not stop a recording by itself")
	}
}

// failRecording gives up on a recording: the row says why, the room is told it
// is no longer recorded, and whoever started it is told it failed.
func (s *Service) failRecording(ctx context.Context, r openRecording, why, reason string, now time.Time) {
	var expires *time.Time
	if _, days, err := s.recordingSetting(ctx, r.orgID); err == nil && days != nil {
		x := now.Add(time.Duration(*days) * 24 * time.Hour)
		expires = &x
	}
	tag, err := s.db.Exec(ctx, `
		UPDATE call_recordings
		SET status = 'failed', error = $2, ended_at = COALESCE(ended_at, $3), expires_at = $4, empty_since = NULL
		WHERE id = $1 AND status IN ('starting', 'recording', 'finalising')
	`, r.id, why, now, expires)
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not mark a recording failed")
		return
	}
	if tag.RowsAffected() == 0 {
		return
	}
	if r.status != "finalising" {
		s.toldStopped(ctx, r.orgID, r.callID, r.room, r.startedBy, nil, reason, now)
	}
	if r.startedBy != nil {
		s.tellStarter(ctx, r.orgID, r.callID, r.id, *r.startedBy, false)
	}
}

func (s *Service) sweepExpiredRecordings(ctx context.Context) error {
	rows, err := s.db.Query(ctx, `
		SELECT id, object_key FROM call_recordings
		WHERE status IN ('ready', 'failed') AND expires_at IS NOT NULL AND expires_at <= $1
	`, s.clock())
	if err != nil {
		return fmt.Errorf("find expired recordings: %w", err)
	}
	type expired struct {
		id  uuid.UUID
		key string
	}
	gone, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (expired, error) {
		var e expired
		err := row.Scan(&e.id, &e.key)
		return e, err
	})
	if err != nil {
		return fmt.Errorf("find expired recordings: %w", err)
	}
	for _, e := range gone {
		if err := s.removeRecording(ctx, e.id, e.key); err != nil {
			s.logger.Warn().Err(err).Msg("could not delete an expired recording")
		}
	}
	return nil
}

// removeRecording deletes a recording's file with every version a versioned
// bucket keeps, and hides it from everybody. Without the bucket permissions to
// delete versions, it is still hidden, and the log says what is missing.
func (s *Service) removeRecording(ctx context.Context, id uuid.UUID, key string) error {
	if s.recordings == nil {
		s.logger.Warn().Str("recording", id.String()).Msg("no storage wired to delete a recording's file; it is hidden, but the bucket still holds it")
	} else if err := s.recordings.RemoveAllVersions(ctx, key); err != nil {
		s.logger.Warn().Err(err).Str("recording", id.String()).
			Str("needs", "s3:ListBucketVersions and s3:DeleteObjectVersion on org-*/recordings/*").
			Msg("could not delete every version of a recording; it is hidden, but the bucket still holds it")
	}
	if _, err := s.db.Exec(ctx, `
		UPDATE call_recordings SET status = 'deleted', deleted_at = $2 WHERE id = $1 AND status <> 'deleted'
	`, id, s.clock()); err != nil {
		return fmt.Errorf("delete recording: %w", err)
	}
	return nil
}

// RunRecordingSweep sweeps now and then every interval until ctx ends.
func (s *Service) RunRecordingSweep(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if err := s.SweepRecordings(ctx); err != nil && ctx.Err() == nil {
			s.logger.Warn().Err(err).Msg("could not sweep recordings")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ── watching ──────────────────────────────────────────────────────────────

const recordingColumns = `
	SELECT r.id, r.status, r.started_by, COALESCE(u.name, ''), r.started_at, r.ended_at, r.duration_ms,
	       r.size_bytes, r.error, r.expires_at, r.call_id, r.object_key
	FROM call_recordings r LEFT JOIN users u ON u.id = r.started_by`

func scanRecording(row pgx.Row) (Recording, error) {
	var r Recording
	err := row.Scan(&r.ID, &r.Status, &r.StartedBy, &r.StartedByName, &r.StartedAt, &r.EndedAt, &r.DurationMs,
		&r.SizeBytes, &r.Error, &r.ExpiresAt, &r.callID, &r.objectKey)
	return r, err
}

// mayWatch is who may watch or download a recording: whoever may read the
// call's log, whoever was connected at any time while it ran, and whoever
// started it. Guests never: they have no account afterwards.
func (s *Service) mayWatch(ctx context.Context, orgID uuid.UUID, call *CallModel, r Recording, userID uuid.UUID, isOrgAdmin bool) (bool, error) {
	if isOrgAdmin || (r.StartedBy != nil && *r.StartedBy == userID) {
		return true, nil
	}
	if active, err := s.isActivePerson(ctx, orgID, userID); err != nil || !active {
		return false, err
	}
	readable, err := s.MayReadLog(ctx, orgID, call, userID, false)
	if err != nil || readable {
		return readable, err
	}
	var there bool
	err = s.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM call_sessions cs
			WHERE cs.call_id = $1 AND cs.user_id = $2 AND cs.joined_at IS NOT NULL
			  AND cs.joined_at <= COALESCE($4::timestamptz, 'infinity')
			  AND (cs.left_at IS NULL OR cs.left_at >= $3))
	`, call.ID, userID, r.StartedAt, r.EndedAt).Scan(&there)
	if err != nil {
		return false, fmt.Errorf("check who was in the call: %w", err)
	}
	return there, nil
}

// ListRecordings is a call's recordings that this person may watch, oldest
// first. Somebody who may neither join nor read the call gets the answer for a
// call that does not exist.
func (s *Service) ListRecordings(ctx context.Context, orgID, callID, userID uuid.UUID, isOrgAdmin bool) ([]Recording, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, recordingColumns+`
		WHERE r.call_id = $1 AND r.org_id = $2 AND r.status <> 'deleted'
		ORDER BY r.started_at, r.id`, callID, orgID)
	if err != nil {
		return nil, fmt.Errorf("list recordings: %w", err)
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Recording, error) { return scanRecording(row) })
	if err != nil {
		return nil, fmt.Errorf("list recordings: %w", err)
	}
	out := []Recording{}
	for _, r := range all {
		may, err := s.mayWatch(ctx, orgID, call, r, userID, isOrgAdmin)
		if err != nil {
			return nil, err
		}
		if may {
			r.MayDelete = isOrgAdmin || (r.StartedBy != nil && *r.StartedBy == userID)
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		seen, err := s.maySeeCall(ctx, orgID, call, userID, isOrgAdmin)
		if err != nil {
			return nil, err
		}
		if !seen {
			return nil, errNoCall
		}
	}
	return out, nil
}

func (s *Service) maySeeCall(ctx context.Context, orgID uuid.UUID, call *CallModel, userID uuid.UUID, isOrgAdmin bool) (bool, error) {
	readable, err := s.MayReadLog(ctx, orgID, call, userID, isOrgAdmin)
	if err != nil || readable {
		return readable, err
	}
	return s.MayJoin(ctx, orgID, call.ID, userID)
}

// markRecorded marks the calls in a list that have a recording this person may
// watch. Only calls with any recording at all are looked at closely.
func (s *Service) markRecorded(ctx context.Context, orgID, userID uuid.UUID, isOrgAdmin bool, calls []CallModel) error {
	if len(calls) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(calls))
	for i := range calls {
		ids[i] = calls[i].ID
	}
	rows, err := s.db.Query(ctx, recordingColumns+`
		WHERE r.org_id = $1 AND r.call_id = ANY($2) AND r.status <> 'deleted'`, orgID, ids)
	if err != nil {
		return fmt.Errorf("find recordings: %w", err)
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Recording, error) { return scanRecording(row) })
	if err != nil {
		return fmt.Errorf("find recordings: %w", err)
	}
	byCall := map[uuid.UUID][]Recording{}
	for _, r := range all {
		byCall[r.callID] = append(byCall[r.callID], r)
	}
	for i := range calls {
		for _, r := range byCall[calls[i].ID] {
			may, err := s.mayWatch(ctx, orgID, &calls[i], r, userID, isOrgAdmin)
			if err != nil {
				return err
			}
			if may {
				calls[i].Recorded = true
				break
			}
		}
	}
	return nil
}

// recordingFor is one recording of a call that this person may watch; anything
// else is not found.
func (s *Service) recordingFor(ctx context.Context, orgID, callID, recordingID, userID uuid.UUID, isOrgAdmin bool) (Recording, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return Recording{}, err
	}
	r, err := scanRecording(s.db.QueryRow(ctx, recordingColumns+`
		WHERE r.id = $1 AND r.call_id = $2 AND r.org_id = $3 AND r.status <> 'deleted'`, recordingID, callID, orgID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Recording{}, errNoRecording
	}
	if err != nil {
		return Recording{}, fmt.Errorf("read recording: %w", err)
	}
	may, err := s.mayWatch(ctx, orgID, call, r, userID, isOrgAdmin)
	if err != nil {
		return Recording{}, err
	}
	if !may {
		return Recording{}, errNoRecording
	}
	r.MayDelete = isOrgAdmin || (r.StartedBy != nil && *r.StartedBy == userID)
	return r, nil
}

// RecordingLink is a link to play a recording in place, or with download to
// save it under a name a person can read, that works for 15 minutes.
func (s *Service) RecordingLink(ctx context.Context, orgID, callID, recordingID, userID uuid.UUID, isOrgAdmin, download bool) (string, time.Time, error) {
	r, err := s.recordingFor(ctx, orgID, callID, recordingID, userID, isOrgAdmin)
	if err != nil {
		return "", time.Time{}, err
	}
	if r.Status != "ready" {
		return "", time.Time{}, ErrRecordingSaving
	}
	if s.recordings == nil {
		return "", time.Time{}, ErrRecordingNoStorage
	}
	name := ""
	if download {
		name = s.downloadName(ctx, orgID, callID, userID, r.StartedAt)
	}
	expires := s.clock().Add(recordingLinkTTL)
	link, err := s.recordings.PresignGet(ctx, r.objectKey, recordingLinkTTL, name)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign recording link: %w", err)
	}
	return link, expires, nil
}

// downloadName is "Design review 2026-12-13 10.05.mp4": the call as this person
// calls it, and when the recording started on their clock.
func (s *Service) downloadName(ctx context.Context, orgID, callID, userID uuid.UUID, started time.Time) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return ' '
		}
		return r
	}, s.nameFor(ctx, orgID, callID, userID))
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		name = "Call"
	}
	if r := []rune(name); len(r) > 120 {
		name = strings.TrimSpace(string(r[:120]))
	}
	return name + " " + started.In(s.zoneOf(ctx, userID)).Format("2006-01-02 15.04") + ".mp4"
}

// DeleteRecording deletes one recording for good, for whoever started it or an
// organization admin. Anybody else is told it is not there.
func (s *Service) DeleteRecording(ctx context.Context, orgID, callID, recordingID, userID uuid.UUID, isOrgAdmin bool) error {
	r, err := s.recordingFor(ctx, orgID, callID, recordingID, userID, isOrgAdmin)
	if err != nil {
		return err
	}
	if !r.MayDelete {
		return errNoRecording
	}
	if r.Status == "starting" || r.Status == "recording" {
		return ErrRecordingRunning
	}
	// One still being saved is hidden now, and its file removed when Egress
	// says it is uploaded (egressEnded).
	return s.removeRecording(ctx, r.ID, r.objectKey)
}

// MayWatchRecording answers the files service for a key under recordings/: the
// same rule as the recordings list, with the person's permissions as they are
// now. A key that is no ready recording, or a deleted one, is nobody's.
func (s *Service) MayWatchRecording(ctx context.Context, orgID, userID uuid.UUID, objectKey string) (bool, error) {
	r, err := scanRecording(s.db.QueryRow(ctx, recordingColumns+`
		WHERE r.org_id = $1 AND r.object_key = $2 AND r.status = 'ready'`, orgID, objectKey))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read recording: %w", err)
	}
	call, err := s.GetCall(ctx, orgID, r.callID)
	if err != nil {
		return false, err
	}
	admin, err := s.holds(ctx, orgID, userID, auth.PermMeetingsAll)
	if err != nil {
		return false, err
	}
	return s.mayWatch(ctx, orgID, call, r, userID, admin)
}

// holds says whether somebody's roles give them a permission, as the database
// has them now.
func (s *Service) holds(ctx context.Context, orgID, userID uuid.UUID, perm string) (bool, error) {
	var ok bool
	err := s.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id JOIN users u ON u.id = ur.user_id
			WHERE ur.user_id = $1 AND u.org_id = $2 AND r.permissions ?| ARRAY[$3::text, $4::text])
	`, userID, orgID, perm, auth.Every).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("check permissions: %w", err)
	}
	return ok, nil
}
