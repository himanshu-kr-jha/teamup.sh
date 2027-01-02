// Package notetaker is the meeting note-taker: a visible participant called
// Notes that joins every call and meeting while an administrator has it on,
// transcribes what each person says, and when the call ends sends minutes to
// everybody who was in it.
package notetaker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/pion/webrtc/v4"
	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/callname"
	"github.com/teamup/teamup/internal/calls/participant"
	"github.com/teamup/teamup/internal/mail"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// ConfigKey is where the settings live among the organization's configuration.
const ConfigKey = "notetaker"

// IdentityPrefix starts the note-taker's identity in a room, so the page and
// the attendance record can tell it from a person.
const IdentityPrefix = participant.NoteTakerPrefix

// ConfigStore reads and writes the organization's settings.
type ConfigStore interface {
	GetConfigInto(ctx context.Context, orgID uuid.UUID, key string, dst interface{}) error
	SetConfig(ctx context.Context, orgID uuid.UUID, key string, value interface{}, isSecret bool) error
}

// Notifier tells somebody in the app and on their devices.
type Notifier interface {
	Notify(ctx context.Context, orgID, userID uuid.UUID, kind, title, body string, data map[string]any) error
}

// Mailer sends the minutes by email when a mail server is set up.
type Mailer interface {
	Send(ctx context.Context, orgID uuid.UUID, msg mail.Message) error
	Configured(ctx context.Context, orgID uuid.UUID) bool
}

// LiveKit is where the note-taker joins rooms.
type LiveKit struct {
	URL       string
	APIKey    string
	APISecret string
}

// Service runs the note-taker.
type Service struct {
	db       *pgxpool.Pool
	config   ConfigStore
	livekit  LiveKit
	notifier Notifier
	mailer   Mailer
	baseURL  string
	logger   zerolog.Logger

	// For tests: the clock, and what joins a room.
	now    func() time.Time
	join   func(s *session) error
	listen func(s *session, on bool)

	// redis tells the other servers when notes are turned on or off; see
	// switchbus.go.
	redis *redis.Client

	// GracePeriod is how long it waits in an empty room for somebody to come
	// back before it writes the minutes.
	GracePeriod time.Duration
	// Heartbeat is how often a server says it is still at work on a call's
	// notes, and StaleAfter how long without that before another takes them on.
	Heartbeat  time.Duration
	StaleAfter time.Duration

	// The calls this server is taking notes in, so it never takes one twice, and
	// so it can hand them over when it stops.
	mu       sync.Mutex
	sessions map[uuid.UUID]*session
	stopping bool
	running  sync.WaitGroup

	// transcribing and writing are this server's turns at the two outside
	// services, shared by every meeting it takes notes in. Without them a
	// hundred meetings meant three hundred requests at once to speech to text,
	// which answers that many with "too many requests", and every meeting
	// ending on the hour asked the model for minutes in the same second.
	transcribing chan struct{}
	writing      chan struct{}
}

// MaxTranscribing is how many clips one server sends to speech to text at
// once, across all its meetings. A clip is at most 25 seconds and takes a
// second or two, so twelve keep up with dozens of meetings talking at once;
// past that clips wait their turn in their meeting's queue.
const MaxTranscribing = 12

// MaxWriting is how many meetings' minutes one server asks the model for at
// once. The rest wait, and say they are being written while they do.
const MaxWriting = 4

// NewService builds the note-taker. baseURL is TeamUp's own address, for the
// link in the email.
func NewService(db *pgxpool.Pool, config ConfigStore, lk LiveKit, baseURL string, logger zerolog.Logger) *Service {
	s := &Service{db: db, config: config, livekit: lk, baseURL: strings.TrimRight(baseURL, "/"), logger: logger,
		now: time.Now, GracePeriod: 30 * time.Second, Heartbeat: 15 * time.Second, StaleAfter: 45 * time.Second,
		sessions:     map[uuid.UUID]*session{},
		transcribing: make(chan struct{}, MaxTranscribing), writing: make(chan struct{}, MaxWriting)}
	s.join = s.joinRoom
	s.listen = s.listenAll
	return s
}

func (s *Service) SetNotifier(n Notifier) { s.notifier = n }
func (s *Service) SetMailer(m Mailer)     { s.mailer = m }

// Settings reads the organization's settings; none saved is off.
func (s *Service) Settings(ctx context.Context, orgID uuid.UUID) (Settings, error) {
	var set Settings
	err := s.config.GetConfigInto(ctx, orgID, ConfigKey, &set)
	if err != nil && !errors.Is(err, apperrors.ErrNotFound) {
		return Settings{}, err
	}
	return set, nil
}

// PersonJoined is called when somebody connects to a call's room. The first
// time for a call, and only on one server, the note-taker joins it.
func (s *Service) PersonJoined(ctx context.Context, orgID, callID uuid.UUID, roomName string) {
	set, err := s.Settings(ctx, orgID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("notetaker: could not read the settings")
		return
	}
	if ok, _ := set.Ready(); !ok {
		return
	}
	// Notes off in this call, from the start or since: nobody joins until
	// somebody turns them on, which tells this again.
	if on, err := s.notesOn(ctx, callID, set); err != nil {
		s.logger.Warn().Err(err).Msg("notetaker: could not read whether notes are on in a call")
		return
	} else if !on {
		return
	}
	tag, err := s.db.Exec(ctx, `INSERT INTO meeting_notes (call_id, org_id) VALUES ($1, $2) ON CONFLICT (call_id) DO NOTHING`, callID, orgID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("notetaker: could not claim the call")
		return
	}
	if tag.RowsAffected() == 0 {
		return // already being taken, here or on another server
	}
	s.start(orgID, callID, roomName, set)
}

// start takes notes in a call, newly or carrying on from where another server
// left off: what was said before is already saved, and this adds to it.
func (s *Service) start(orgID, callID uuid.UUID, roomName string, set Settings) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[callID] != nil {
		return
	}
	if s.stopping {
		go s.release(callID)
		return
	}
	sess := &session{svc: s, orgID: orgID, callID: callID, roomName: roomName, settings: set,
		recorders: map[string]*recorder{}, listening: map[string]bool{}, clips: make(chan Clip, 512), done: make(chan struct{})}
	// Paused until it has read whether notes are on: not knowing is not listening.
	sess.paused.Store(true)
	s.sessions[callID] = sess
	s.running.Add(1)
	go func() {
		defer s.running.Done()
		defer func() {
			s.mu.Lock()
			delete(s.sessions, callID)
			s.mu.Unlock()
		}()
		sess.run()
	}()
}

// session is the note-taker in one call.
type session struct {
	svc      *Service
	orgID    uuid.UUID
	callID   uuid.UUID
	roomName string
	settings Settings

	mu        sync.Mutex
	room      *lksdk.Room
	recorders map[string]*recorder
	// listening is the microphones (by track) it has asked the media server for.
	listening map[string]bool
	grace     *time.Timer
	clips     chan Clip
	failures  int
	clipCount int
	lastError string
	// dropped is clips thrown away because transcription was too far behind.
	dropped atomic.Int64
	// paused is notes turned off in the call for now (switch.go). pauseMu
	// keeps one pause or resume at a time.
	paused  atomic.Bool
	pauseMu sync.Mutex
	// subMu keeps one subscribe or unsubscribe at a time; see want.
	subMu sync.Mutex

	finishOnce sync.Once
	done       chan struct{}
	// Set when the server is stopping rather than the call ending: what was
	// heard is saved and the notes are left for the next server to carry on.
	handingOver bool
}

func (sess *session) run() {
	log := sess.svc.logger.With().Str("call", sess.callID.String()).Logger()
	// Paused before it joined, or before the server it carries on from
	// stopped: it joins, and does not listen.
	sess.refresh()
	if err := sess.svc.join(sess); err != nil {
		log.Warn().Err(err).Msg("notetaker: could not join the call")
		sess.svc.markFailed(sess.callID, "The note-taker could not join the call: "+err.Error())
		return
	}

	// Transcribing runs alongside the meeting, three clips at a time, so the
	// minutes are ready soon after it ends.
	var workers sync.WaitGroup
	stt := sess.settings.transcriber()
	for i := 0; i < 3; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for clip := range sess.clips {
				sess.transcribe(stt, clip)
			}
		}()
	}

	tick := time.NewTicker(300 * time.Millisecond)
	beat := time.NewTicker(sess.svc.Heartbeat)
	limit := time.NewTimer(10 * time.Hour)
	defer tick.Stop()
	defer beat.Stop()
	defer limit.Stop()
	sess.checkEmpty()
loop:
	for {
		select {
		case <-tick.C:
			sess.mu.Lock()
			for _, r := range sess.recorders {
				r.Tick()
			}
			sess.mu.Unlock()
		case <-beat.C:
			sess.svc.beat(sess.callID)
			// In case the room's message that notes were paused was lost.
			sess.refresh()
		case <-limit.C:
			sess.finish()
		case <-sess.done:
			break loop
		}
	}

	sess.mu.Lock()
	for _, r := range sess.recorders {
		r.Flush()
	}
	sess.mu.Unlock()
	close(sess.clips)
	workers.Wait()

	sess.mu.Lock()
	handingOver := sess.handingOver
	sess.mu.Unlock()
	if handingOver {
		sess.svc.release(sess.callID)
		log.Info().Msg("notetaker: handed over, for the next server to carry on")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), composeTimeout)
	defer cancel()
	stop := sess.svc.keepAlive(sess.callID)
	defer stop()
	sess.svc.writeMinutes(ctx, sess)
}

// joinRoom connects to LiveKit as a visible agent participant.
func (s *Service) joinRoom(sess *session) error {
	cb := lksdk.NewRoomCallback()
	// Only audio is asked for. Subscribing to everything had the media server
	// send the bot every camera and screen in the meeting, to be thrown away:
	// in a meeting of ten, as much video as one more person watching, at the
	// point a load test found the media server is the first thing to run short.
	cb.OnTrackPublished = func(pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
		sess.listenTo(pub, rp)
	}
	cb.OnTrackSubscribed = func(track *webrtc.TrackRemote, pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
		if track.Kind() != webrtc.RTPCodecTypeAudio || rp.Kind() == lksdk.ParticipantAgent {
			return
		}
		// Asked for just before notes were paused: not listened to.
		if sess.isPaused() {
			sess.stopListening(pub, rp)
			return
		}
		rec := sess.recorderFor(rp.Identity(), rp.Name())
		s.logger.Info().Str("call", sess.callID.String()).Str("who", rp.Name()).Str("codec", track.Codec().MimeType).Msg("notetaker: listening")
		go func() {
			for {
				pkt, _, err := track.ReadRTP()
				if err != nil {
					rec.Flush()
					return
				}
				sess.hear(rec, pkt)
			}
		}()
	}
	// Somebody can be heard speaking before their audio is subscribed here, so
	// the recorder is made by whichever comes first, and neither is lost.
	cb.OnIsSpeakingChanged = func(p lksdk.Participant) {
		// Itself, or another agent, is not somebody to write down.
		if strings.HasPrefix(p.Identity(), IdentityPrefix) {
			return
		}
		// A member from any of their devices, or a guest let in by the meeting's link.
		if kind := participant.Parse(p.Identity()).Kind; kind != participant.Member && kind != participant.Guest {
			return
		}
		s.logger.Debug().Str("who", p.Name()).Bool("speaking", p.IsSpeaking()).Msg("notetaker: speaking")
		sess.recorderFor(p.Identity(), p.Name()).Speaking(p.IsSpeaking())
	}
	// Somebody paused or resumed the notes. The message only says to look:
	// the state is read from the database, so nobody can pause them by
	// sending one.
	cb.OnDataPacket = func(data lksdk.DataPacket, _ lksdk.DataReceiveParams) {
		if p, ok := data.(*lksdk.UserDataPacket); ok && p.Topic == NotesTopic {
			go sess.refresh()
		}
	}
	cb.OnParticipantConnected = func(*lksdk.RemoteParticipant) { sess.checkEmpty() }
	cb.OnParticipantDisconnected = func(*lksdk.RemoteParticipant) { sess.checkEmpty() }
	cb.OnDisconnected = func() { sess.finish() }

	url := strings.Replace(strings.Replace(s.livekit.URL, "https://", "wss://", 1), "http://", "ws://", 1)
	room, err := lksdk.ConnectToRoom(url, lksdk.ConnectInfo{
		APIKey:              s.livekit.APIKey,
		APISecret:           s.livekit.APISecret,
		RoomName:            sess.roomName,
		ParticipantIdentity: IdentityPrefix + sess.callID.String(),
		ParticipantName:     "Notes",
		ParticipantKind:     lksdk.ParticipantAgent,
		ParticipantMetadata: `{"role":"notetaker"}`,
	}, cb, lksdk.WithAutoSubscribe(false))
	if err != nil {
		return err
	}
	sess.mu.Lock()
	sess.room = room
	sess.mu.Unlock()
	// Whoever was already talking when it joined. Asking twice is harmless.
	for _, rp := range room.GetRemoteParticipants() {
		for _, tp := range rp.TrackPublications() {
			if pub, ok := tp.(*lksdk.RemoteTrackPublication); ok {
				sess.listenTo(pub, rp)
			}
		}
	}
	return nil
}

// listenTo subscribes to a person's microphone, and to nothing else.
//
// What it asked for is kept here rather than read from the publication: the
// SDK's IsSubscribed says only whether a track ever arrived, and stays true
// after unsubscribing, so resumed notes were never heard again.
func (sess *session) listenTo(pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
	if pub.Kind() != lksdk.TrackKindAudio || rp.Kind() == lksdk.ParticipantAgent {
		return
	}
	if err := sess.want(pub.SID(), true, pub.SetSubscribed); err != nil {
		sess.svc.logger.Warn().Err(err).Str("call", sess.callID.String()).Str("who", rp.Name()).Msg("notetaker: could not listen to somebody")
	}
}

// stopListening unsubscribes from one microphone it asked for.
func (sess *session) stopListening(pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
	if err := sess.want(pub.SID(), false, pub.SetSubscribed); err != nil {
		sess.svc.logger.Warn().Err(err).Str("call", sess.callID.String()).Str("who", rp.Name()).Msg("notetaker: could not stop listening to somebody")
	}
}

// want asks the media server for one microphone, or lets it go, and records
// what it asked for. One at a time, and paused is read inside: a pause that
// lands while a microphone is being asked for waits, then lets it go, so what
// is recorded always matches what was asked and a resume asks again.
func (sess *session) want(sid string, on bool, set func(bool) error) error {
	sess.subMu.Lock()
	defer sess.subMu.Unlock()
	if on && sess.isPaused() {
		return nil
	}
	sess.mu.Lock()
	asked := sess.listening[sid]
	sess.mu.Unlock()
	if asked == on {
		return nil
	}
	if err := set(on); err != nil {
		return err
	}
	sess.mu.Lock()
	if on {
		sess.listening[sid] = true
	} else {
		delete(sess.listening, sid)
	}
	sess.mu.Unlock()
	return nil
}

// recorderFor is the recorder of one microphone: one per device, since somebody
// in from a laptop and a phone has a microphone on each. Both are said to be the
// person (Speaker.UserID is their user id), so the minutes name them once.
func (sess *session) recorderFor(identity, name string) *recorder {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if r, ok := sess.recorders[identity]; ok {
		return r
	}
	if name == "" {
		name = "Somebody"
	}
	speaker := identity
	if who := participant.Parse(identity); who.Kind == participant.Member {
		speaker = who.UserID.String()
	}
	r := newRecorder(Speaker{UserID: speaker, Name: name}, func(c Clip) {
		select {
		case sess.clips <- c:
		default:
			// Far behind: dropping a clip loses a sentence, blocking would lose
			// the call's audio. Counted, so the minutes can say so. This runs
			// both with and without sess.mu held, so it does not take it.
			sess.dropped.Add(1)
			sess.svc.logger.Warn().Msg("notetaker: transcription is behind; a clip was dropped")
		}
	}, sess.svc.now)
	// Somebody who first speaks while notes are paused is not heard until
	// they are resumed.
	r.off = sess.isPaused()
	sess.recorders[identity] = r
	return r
}

// checkEmpty starts the wait for an empty room, or calls it off when somebody
// is there.
func (sess *session) checkEmpty() {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	people := 0
	if sess.room != nil {
		for _, p := range sess.room.GetRemoteParticipants() {
			if p.Kind() != lksdk.ParticipantAgent {
				people++
			}
		}
	}
	if people > 0 {
		if sess.grace != nil {
			sess.grace.Stop()
			sess.grace = nil
		}
		return
	}
	if sess.grace == nil {
		sess.grace = time.AfterFunc(sess.svc.GracePeriod, sess.finish)
	}
}

// handOver stops listening because the server is stopping, not because the
// call has ended.
func (sess *session) handOver() {
	sess.mu.Lock()
	sess.handingOver = true
	sess.mu.Unlock()
	sess.finish()
}

func (sess *session) finish() {
	sess.finishOnce.Do(func() {
		sess.mu.Lock()
		room := sess.room
		sess.mu.Unlock()
		if room != nil {
			room.Disconnect()
		}
		close(sess.done)
	})
}

func (sess *session) transcribe(stt Transcriber, clip Clip) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// Paused while it was being said, perhaps on another server that had not
	// told this one yet: never sent, never kept.
	if sess.heardWhilePaused(ctx, clip) {
		return
	}
	sess.mu.Lock()
	sess.clipCount++
	sess.mu.Unlock()
	text, err := sess.svc.transcribeClip(ctx, stt, clip.Audio)
	if err != nil {
		sess.mu.Lock()
		sess.failures++
		sess.lastError = err.Error()
		sess.mu.Unlock()
		sess.svc.logger.Warn().Err(err).Msg("notetaker: a clip could not be transcribed")
		return
	}
	if text == "" {
		return
	}
	// And again, for a pause recorded while it was being written down.
	if sess.heardWhilePaused(ctx, clip) {
		return
	}
	var userID *uuid.UUID
	if id, err := uuid.Parse(clip.Speaker.UserID); err == nil {
		userID = &id
	}
	if _, err := sess.svc.db.Exec(ctx, `
		INSERT INTO meeting_note_segments (call_id, user_id, speaker_name, started_at, ended_at, text)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		sess.callID, userID, clip.Speaker.Name, clip.StartedAt, clip.EndedAt, text); err != nil {
		sess.svc.logger.Warn().Err(err).Msg("notetaker: could not save what was said")
	}
}

func (s *Service) markFailed(callID uuid.UUID, why string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = s.db.Exec(ctx, `UPDATE meeting_notes SET status = 'failed', error = $2, finished_at = NOW() WHERE call_id = $1`, callID, why)
}

// writeMinutes turns what was said into minutes and sends them to everybody
// who was there.
func (s *Service) writeMinutes(ctx context.Context, sess *session) {
	sttProblem := ""
	sess.mu.Lock()
	if sess.failures > 0 {
		sttProblem = sess.lastError
	}
	sess.mu.Unlock()
	if n := sess.dropped.Load(); n > 0 && sttProblem == "" {
		sttProblem = fmt.Sprintf("transcription fell behind, and %d parts of what was said were not written down", n)
	}
	s.compose(ctx, sess.orgID, sess.callID, sess.settings, sttProblem)
}

// compose writes a call's minutes from its saved transcript and delivers them,
// or records why it could not and tells the people who were there, who can
// try again from the minutes page once the reason is put right.
func (s *Service) compose(ctx context.Context, orgID, callID uuid.UUID, set Settings, sttProblem string) {
	_, _ = s.db.Exec(ctx, `UPDATE meeting_notes SET status = 'writing', error = NULL WHERE call_id = $1`, callID)
	segments, err := s.segments(ctx, callID)
	if err != nil {
		s.markFailed(callID, "Could not read the transcript.")
		return
	}
	// Whatever was said or written while notes were paused stays out of the
	// minutes, and the minutes say where the gaps were.
	pauses, err := s.pauses(ctx, callID)
	if err != nil {
		s.markFailed(callID, "Could not read when notes were paused.")
		return
	}
	segments = outside(segments, pauses)
	if len(segments) == 0 {
		why := "Nothing was said that could be transcribed."
		if sttProblem != "" {
			why = "Speech to text did not work: " + sttProblem
		}
		_, _ = s.db.Exec(ctx, `UPDATE meeting_notes SET status = 'empty', error = $2, finished_at = NOW() WHERE call_id = $1`, callID, why)
		return
	}

	title, startedAt, attendees, err := s.meeting(ctx, callID)
	if err != nil {
		s.markFailed(callID, "Could not read the meeting.")
		return
	}
	names := make([]string, 0, len(attendees))
	for _, a := range attendees {
		names = append(names, a.name)
	}
	// Guests are in the minutes, though they have no account to receive them.
	guests, err := s.guestNames(ctx, callID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("notetaker: could not read the guests")
	}
	for _, g := range guests {
		names = append(names, g+" (guest)")
	}
	// What was written in the meeting's chat belongs in the minutes as much as
	// what was said: links, figures and decisions are often typed, not spoken.
	chat, err := s.chatLines(ctx, callID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("notetaker: could not read the meeting chat")
	}
	segments = withPauses(withChat(segments, outside(chat, pauses)), pauses, time.UTC)
	w := set.writer()
	if nv, ok := w.(NVIDIA); ok {
		// Which model was asked, and how it went: the first thing to know when
		// minutes do not come.
		nv.OnAttempt = func(model string, err error) {
			ev := s.logger.Info()
			if err != nil {
				ev = s.logger.Warn().Err(err)
			}
			ev.Str("call", callID.String()).Str("model", model).Msg("notetaker: asked a model for the minutes")
		}
		w = nv
	}
	// One of this server's few turns at the model. Meetings that end together
	// queue here, still showing "being written", rather than all asking at once
	// and being told the service is busy.
	if !turn(ctx, s.writing) {
		s.markFailed(callID, "Waited too long for a turn to write the minutes.")
		return
	}
	minutes, err := Write(ctx, w, title, startedAt, names, segments, time.UTC)
	done(s.writing)
	minutes.Pauses = pauses
	if err != nil {
		log := s.logger.Warn().Err(err).Str("call", callID.String())
		// What the model said instead, so the next failure can be understood.
		var unusable *UnusableAnswer
		if errors.As(err, &unusable) {
			log = log.Str("answer", unusable.Sample)
		}
		log.Msg("notetaker: the minutes could not be written")
		s.markFailed(callID, err.Error())
		s.notify(ctx, orgID, callID, attendees, "minutes.failed", "Minutes could not be written: ",
			"The transcript is kept. Open it to see why, and to try again.")
		return
	}
	raw, _ := json.Marshal(minutes)
	if _, err := s.db.Exec(ctx, `UPDATE meeting_notes SET status = 'ready', minutes = $2, error = NULL, finished_at = NOW() WHERE call_id = $1`, callID, raw); err != nil {
		s.logger.Warn().Err(err).Msg("notetaker: could not save the minutes")
		return
	}
	s.deliver(ctx, orgID, callID, minutes, attendees)
}

// readers is the attendees who may read the notes: whoever holds Read minutes
// of their meetings, Read every meeting's minutes, or everything. Nobody else
// is told the minutes are ready or sent them.
func (s *Service) readers(ctx context.Context, attendees []attendee) []attendee {
	if len(attendees) == 0 {
		return attendees
	}
	ids := make([]uuid.UUID, 0, len(attendees))
	for _, a := range attendees {
		ids = append(ids, a.id)
	}
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT ur.user_id FROM user_roles ur JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id = ANY($1) AND r.permissions ?| array['*', 'notes.read_all', 'notes.read_own']`, ids)
	if err != nil {
		s.logger.Warn().Err(err).Msg("notetaker: could not tell who may read the minutes; telling nobody")
		return nil
	}
	defer rows.Close()
	may := map[uuid.UUID]bool{}
	for rows.Next() {
		var id uuid.UUID
		if rows.Scan(&id) == nil {
			may[id] = true
		}
	}
	out := attendees[:0:0]
	for _, a := range attendees {
		if may[a.id] {
			out = append(out, a)
		}
	}
	return out
}

// notify tells each attendee, with the meeting called what they call it
// (package callname): the title is lead followed by that name.
func (s *Service) notify(ctx context.Context, orgID, callID uuid.UUID, attendees []attendee, kind, lead, body string) {
	if s.notifier == nil {
		return
	}
	attendees = s.readers(ctx, attendees)
	link := "/calls/" + callID.String() + "/minutes"
	for _, a := range attendees {
		title := lead + s.meetingName(ctx, orgID, callID, a.id)
		if err := s.notifier.Notify(ctx, orgID, a.id, kind, title, body,
			map[string]any{"callId": callID.String(), "url": link}); err != nil {
			s.logger.Warn().Err(err).Msg("notetaker: could not notify somebody")
		}
	}
}

// meetingName is what viewer calls a meeting, or "Call" when it cannot be read.
func (s *Service) meetingName(ctx context.Context, orgID, callID, viewer uuid.UUID) string {
	name, err := callname.For(ctx, s.db, orgID, viewer, callID)
	if err != nil {
		s.logger.Warn().Err(err).Msg("notetaker: could not work out what a meeting is called")
	}
	return name
}

type attendee struct {
	id    uuid.UUID
	name  string
	email string
}

func (s *Service) meeting(ctx context.Context, callID uuid.UUID) (string, time.Time, []attendee, error) {
	var title string
	var started *time.Time
	var created time.Time
	var orgID uuid.UUID
	if err := s.db.QueryRow(ctx, `SELECT org_id, started_at, created_at FROM calls WHERE id = $1`, callID).
		Scan(&orgID, &started, &created); err != nil {
		return "", time.Time{}, nil, err
	}
	// The minutes are one document for everybody, so they carry the name nobody
	// in particular calls the meeting; each reader is shown their own.
	title = s.meetingName(ctx, orgID, callID, callname.Nobody)
	when := created
	if started != nil {
		when = *started
	}
	// The minutes go to the work mailbox of somebody who has one (mail stage 9).
	rows, err := s.db.Query(ctx, `
		SELECT u.id, u.name, `+mail.ContactSQL("u")+` FROM call_participants p JOIN users u ON u.id = p.user_id
		WHERE p.call_id = $1 AND p.joined_at IS NOT NULL ORDER BY p.joined_at`, callID)
	if err != nil {
		return "", time.Time{}, nil, err
	}
	defer rows.Close()
	var out []attendee
	for rows.Next() {
		var a attendee
		if err := rows.Scan(&a.id, &a.name, &a.email); err != nil {
			return "", time.Time{}, nil, err
		}
		out = append(out, a)
	}
	return title, when, out, rows.Err()
}

func (s *Service) guestNames(ctx context.Context, callID uuid.UUID) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT name FROM call_guests WHERE call_id = $1 GROUP BY name ORDER BY MIN(created_at)`, callID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// chatLines is the meeting's chat as lines of the transcript, each marked as
// written in the chat so the minutes can tell typing from talking. Files
// shared with a message are named in its line, so a message of only files is
// not an empty one.
func (s *Service) chatLines(ctx context.Context, callID uuid.UUID) ([]Segment, error) {
	rows, err := s.db.Query(ctx, `
		SELECT m.sender_name || CASE WHEN m.sender_guest_id IS NOT NULL THEN ' (guest)' ELSE '' END || ' (in the chat)',
		       m.created_at,
		       CASE WHEN f.names IS NULL THEN m.content
		            WHEN m.content = '' THEN 'Shared ' || f.names
		            ELSE m.content || ' (shared ' || f.names || ')' END
		FROM call_messages m
		LEFT JOIN LATERAL (
			SELECT string_agg(filename, ', ' ORDER BY position) AS names
			FROM call_message_files WHERE message_id = m.id
		) f ON TRUE
		WHERE m.call_id = $1 ORDER BY m.created_at, m.id`, callID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Segment
	for rows.Next() {
		var seg Segment
		if err := rows.Scan(&seg.Speaker, &seg.StartedAt, &seg.Text); err != nil {
			return nil, err
		}
		seg.EndedAt = seg.StartedAt
		out = append(out, seg)
	}
	return out, rows.Err()
}

// withChat puts the chat among what was said, in order of time. Both are in
// order already; at the same moment, speech comes first.
func withChat(spoken, chat []Segment) []Segment {
	if len(chat) == 0 {
		return spoken
	}
	out := make([]Segment, 0, len(spoken)+len(chat))
	i, j := 0, 0
	for i < len(spoken) || j < len(chat) {
		if j == len(chat) || (i < len(spoken) && !chat[j].StartedAt.Before(spoken[i].StartedAt)) {
			out = append(out, spoken[i])
			i++
		} else {
			out = append(out, chat[j])
			j++
		}
	}
	return out
}

func (s *Service) segments(ctx context.Context, callID uuid.UUID) ([]Segment, error) {
	rows, err := s.db.Query(ctx, `SELECT speaker_name, started_at, ended_at, text FROM meeting_note_segments WHERE call_id = $1 ORDER BY started_at, id`, callID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Segment
	for rows.Next() {
		var seg Segment
		if err := rows.Scan(&seg.Speaker, &seg.StartedAt, &seg.EndedAt, &seg.Text); err != nil {
			return nil, err
		}
		out = append(out, seg)
	}
	return out, rows.Err()
}

func (s *Service) deliver(ctx context.Context, orgID, callID uuid.UUID, m Minutes, attendees []attendee) {
	link := "/calls/" + callID.String() + "/minutes"
	summary := m.Summary
	if r := []rune(summary); len(r) > 140 {
		summary = string(r[:140]) + "…"
	}
	s.notify(ctx, orgID, callID, attendees, "minutes.ready", "Minutes: ", summary)
	if s.mailer == nil || !s.mailer.Configured(ctx, orgID) {
		return
	}
	attendees = s.readers(ctx, attendees)
	for _, a := range attendees {
		if a.email == "" {
			continue
		}
		theirs := m
		theirs.Title = s.meetingName(ctx, orgID, callID, a.id)
		body := theirs.Text(time.UTC)
		if s.baseURL != "" {
			body += "\nRead them, with the transcript: " + s.baseURL + link + "\n"
		}
		if err := s.mailer.Send(ctx, orgID, mail.Message{To: a.email, Subject: "Minutes: " + theirs.Title, Body: body}); err != nil {
			s.logger.Warn().Err(err).Msg("notetaker: could not email the minutes")
		}
	}
}

// Notes is what the minutes page shows.
type Notes struct {
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	Minutes    *Minutes  `json:"minutes,omitempty"`
	Transcript []Segment `json:"transcript"`
	// Pauses is when notes were not taken, so far.
	Pauses []Pause `json:"pauses"`
}

// mayRead says whether somebody may read a call's notes: they read every
// meeting's, or they were in it (and, checked before this, may read their own).
func (s *Service) mayRead(ctx context.Context, callID, userID uuid.UUID, isAdmin bool) (bool, error) {
	if isAdmin {
		return true, nil
	}
	var was bool
	err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM call_participants WHERE call_id = $1 AND user_id = $2 AND joined_at IS NOT NULL)`, callID, userID).Scan(&was)
	return was, err
}

// ErrNoNotes is a call with no notes, or one the caller may not read.
var ErrNoNotes = apperrors.ErrNotFound

// NotesFor returns a call's notes to somebody who was in it, or to an
// administrator.
func (s *Service) NotesFor(ctx context.Context, orgID, callID, userID uuid.UUID, isAdmin bool) (*Notes, error) {
	var n Notes
	var raw []byte
	var errText *string
	err := s.db.QueryRow(ctx, `SELECT status, minutes, error FROM meeting_notes WHERE call_id = $1 AND org_id = $2`, callID, orgID).Scan(&n.Status, &raw, &errText)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoNotes
	}
	if err != nil {
		return nil, fmt.Errorf("read notes: %w", err)
	}
	if ok, err := s.mayRead(ctx, callID, userID, isAdmin); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrNoNotes
	}
	if errText != nil {
		n.Error = *errText
	}
	if len(raw) > 0 {
		var m Minutes
		if err := json.Unmarshal(raw, &m); err == nil {
			// Named for the reader, and as it is called now: a call renamed after
			// its minutes were written is called by its new name.
			m.Title = s.meetingName(ctx, orgID, callID, userID)
			n.Minutes = &m
		}
	}
	n.Transcript, err = s.segments(ctx, callID)
	if err != nil {
		return nil, err
	}
	if n.Transcript == nil {
		n.Transcript = []Segment{}
	}
	if n.Pauses, err = s.pauses(ctx, callID); err != nil {
		return nil, err
	}
	// Nothing from a pause is shown, whatever was kept before it was known.
	n.Transcript = outside(n.Transcript, n.Pauses)
	if n.Pauses == nil {
		n.Pauses = []Pause{}
	}
	return &n, nil
}

// LiveNotesFor is NotesFor for the Notes tab in a call: a call of this
// organization that the reader may read the notes of, with none taken yet, is
// status "none" with nothing in it rather than ErrNoNotes.
func (s *Service) LiveNotesFor(ctx context.Context, orgID, callID, userID uuid.UUID, isAdmin bool) (*Notes, error) {
	n, err := s.NotesFor(ctx, orgID, callID, userID, isAdmin)
	if !errors.Is(err, ErrNoNotes) {
		return n, err
	}
	var inOrg bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM calls WHERE id = $1 AND org_id = $2)`, callID, orgID).Scan(&inOrg); err != nil {
		return nil, fmt.Errorf("find call: %w", err)
	}
	if !inOrg {
		return nil, ErrNoNotes
	}
	if ok, err := s.mayRead(ctx, callID, userID, isAdmin); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrNoNotes
	}
	return &Notes{Status: "none", Transcript: []Segment{}, Pauses: []Pause{}}, nil
}

// sttPause is the first wait before asking speech to text again about a clip
// it was too busy for; each later wait is twice as long, with some randomness
// so the meetings that were turned away together do not come back together.
var sttPause = 2 * time.Second

// sttAttempts is how many times one clip is sent before it is given up on.
const sttAttempts = 3

// transcribeClip sends one clip to speech to text when this server has a turn
// free, and again after a pause when the service was busy or out of reach. A
// refusal of the request itself (a wrong key) is not sent again.
func (s *Service) transcribeClip(ctx context.Context, stt Transcriber, audio []byte) (string, error) {
	var err error
	for i := 0; i < sttAttempts; i++ {
		if i > 0 {
			if !sleep(ctx, jitter(sttPause<<(i-1))) {
				return "", err
			}
		}
		if !turn(ctx, s.transcribing) {
			return "", ctx.Err()
		}
		var text string
		text, err = stt.Transcribe(ctx, audio, "clip.ogg")
		done(s.transcribing)
		if err == nil || !errors.Is(err, ErrUnavailable) {
			return text, err
		}
	}
	return "", err
}

// turn waits for a free place in slots, or for ctx to end. A nil slots is
// unlimited.
func turn(ctx context.Context, slots chan struct{}) bool {
	if slots == nil {
		return true
	}
	select {
	case slots <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func done(slots chan struct{}) {
	if slots != nil {
		<-slots
	}
}

// jitter is d give or take a quarter, at random: the same wait on average,
// so nothing is slower than it was, but spread out.
func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return d - d/4 + rand.N(d/2+1)
}

// sleep waits d, or until ctx ends, and says whether it waited it out.
func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
