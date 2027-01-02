package calls

// Two things done to a whole room at once, both drawn on the call boards:
//
// Mute everyone (the owner's decision of 2 January 2027). Only the meeting's
// host and the organization's administrators may do it, the same people who
// manage its guests and lower hands. It only mutes: the media server cannot
// turn anybody's microphone back on, and everybody may turn their own back on
// at once. Nothing is locked.
//
// Reactions. A quick emoji floats over the sender's tile for everybody. It goes
// through this server rather than straight from the browser, so that who sent it
// is known and how often is limited; it is never stored.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/calls/participant"
	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// MutedTopic is the LiveKit data topic that tells a room somebody muted
// everybody in it, so each page muted can say who and that they may speak again.
const MutedTopic = "teamup.muted"

// ReactionTopic is the LiveKit data topic a reaction arrives on.
const ReactionTopic = "teamup.reaction"

// Reactions offers these and nothing else: what the reaction menu shows.
var Reactions = []string{"👍", "👏", "❤️", "😂", "😮", "🎉"}

// reactionBurst reactions in reactionWindow is as often as one person may
// react in one call: enough to clap along, not enough to flood a room.
const (
	reactionBurst  = 8
	reactionWindow = 10 * time.Second
)

var (
	errMuteHostOnly   = apperrors.New(apperrors.CodeForbidden, "only the host or an administrator can mute everyone")
	errNoSuchReaction = apperrors.New(apperrors.CodeBadRequest, "that reaction is not offered")
	errReactTooFast   = apperrors.New(apperrors.CodeRateLimited, "too many reactions at once; wait a moment")
	errNoCalls        = apperrors.New(apperrors.CodeBadRequest, "calls are not configured on this installation")
)

// MutedNotice is what the room hears when somebody muted everybody.
type MutedNotice struct {
	ByID     string `json:"byId"`
	By       string `json:"by"`
	Everyone bool   `json:"everyone"`
}

// Reaction is one reaction as the room hears it.
type Reaction struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
	Emoji  string `json:"emoji"`
	At     string `json:"at"`
}

// roomFor loads a call of this organization and who is in its room now, and
// refuses somebody who is not in it.
func (s *Service) roomFor(ctx context.Context, orgID, callID, actor uuid.UUID) (*CallModel, []Connection, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if errors.Is(err, apperrors.ErrNotFound) {
		return nil, nil, errNoCall
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load call: %w", err)
	}
	conns, err := s.mediaOf().Connections(ctx, call.RoomName)
	if errors.Is(err, errNoMedia) {
		return nil, nil, errNoCalls
	}
	if err != nil {
		return nil, nil, err
	}
	if len(devicesOf(conns, actor)) == 0 {
		return nil, nil, errNotInCall
	}
	return call, conns, nil
}

// MuteEveryone mutes every microphone in the call but the caller's own, and
// says how many people it muted. The caller has to be the host or an
// administrator, and in the call.
func (s *Service) MuteEveryone(ctx context.Context, orgID, callID, actor uuid.UUID, admin bool) (int, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if errors.Is(err, apperrors.ErrNotFound) {
		return 0, errNoCall
	}
	if err != nil {
		return 0, fmt.Errorf("load call: %w", err)
	}
	if !mayManageGuests(call, actor, admin) {
		return 0, errMuteHostOnly
	}
	_, conns, err := s.roomFor(ctx, orgID, callID, actor)
	if err != nil {
		return 0, err
	}
	media := s.mediaOf()
	people := map[string]bool{}
	var failed error
	for _, c := range conns {
		id := participant.Parse(c.Identity)
		if id.Kind == participant.NoteTaker || id.Kind == participant.Unknown {
			continue
		}
		if participant.IsMember(c.Identity, actor) {
			continue
		}
		if err := media.MuteMicrophone(ctx, call.RoomName, c.Identity); err != nil {
			// One device the media server would not mute does not leave the
			// rest of the room talking.
			failed = err
			s.logger.Warn().Err(err).Str("room", call.RoomName).Str("identity", c.Identity).Msg("could not mute a microphone")
			continue
		}
		people[id.UserID.String()] = true
	}
	if failed != nil && len(people) == 0 {
		return 0, fmt.Errorf("mute everyone: %w", failed)
	}
	payload, _ := json.Marshal(MutedNotice{ByID: actor.String(), By: s.DisplayName(ctx, orgID, actor), Everyone: true})
	if err := media.SendData(ctx, call.RoomName, MutedTopic, payload); err != nil && !errors.Is(err, errNoMedia) {
		s.logger.Warn().Err(err).Str("room", call.RoomName).Msg("could not tell a room it was muted")
	}
	return len(people), nil
}

// React sends a reaction to everybody in the call. The caller has to be in it.
func (s *Service) React(ctx context.Context, orgID, callID, actor uuid.UUID, emoji string) error {
	if !offered(emoji) {
		return errNoSuchReaction
	}
	call, _, err := s.roomFor(ctx, orgID, callID, actor)
	if err != nil {
		return err
	}
	now := s.clock()
	if !s.allowReaction(callID, actor, now) {
		return errReactTooFast
	}
	payload, _ := json.Marshal(Reaction{
		UserID: actor.String(), Name: s.DisplayName(ctx, orgID, actor), Emoji: emoji, At: now.UTC().Format(time.RFC3339Nano),
	})
	if err := s.mediaOf().SendData(ctx, call.RoomName, ReactionTopic, payload); err != nil && !errors.Is(err, errNoMedia) {
		return fmt.Errorf("send reaction: %w", err)
	}
	return nil
}

func offered(emoji string) bool {
	for _, r := range Reactions {
		if r == emoji {
			return true
		}
	}
	return false
}

// allowReaction counts one more reaction by this person in this call, unless
// they already sent reactionBurst in the last reactionWindow. It is kept in
// memory: a reaction is gone in seconds, and so may the count be.
func (s *Service) allowReaction(callID, actor uuid.UUID, now time.Time) bool {
	s.reactionsMu.Lock()
	defer s.reactionsMu.Unlock()
	if s.reactions == nil {
		s.reactions = map[string][]time.Time{}
	}
	key := callID.String() + "/" + actor.String()
	recent := s.reactions[key][:0]
	for _, t := range s.reactions[key] {
		if now.Sub(t) < reactionWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= reactionBurst {
		s.reactions[key] = recent
		return false
	}
	s.reactions[key] = append(recent, now)
	// Forget people who stopped reacting, so the map does not grow for ever.
	if len(s.reactions) > 10_000 {
		for k, times := range s.reactions {
			if len(times) == 0 || now.Sub(times[len(times)-1]) >= reactionWindow {
				delete(s.reactions, k)
			}
		}
	}
	return true
}

// muteEveryone is POST /calls/:id/mute-everyone.
func (h *Handler) muteEveryone(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	n, err := h.service.MuteEveryone(c.Request.Context(), orgID, id, userID, isAdmin(c))
	if err != nil {
		httpx.Error(c, err, "failed to mute everyone")
		return
	}
	c.JSON(http.StatusOK, gin.H{"muted": n})
}

// react is POST /calls/:id/reactions with {"emoji": string}.
func (h *Handler) react(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Emoji string `json:"emoji"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "say which reaction"})
		return
	}
	if err := h.service.React(c.Request.Context(), orgID, id, userID, req.Emoji); err != nil {
		httpx.Error(c, err, "failed to react")
		return
	}
	c.Status(http.StatusNoContent)
}
