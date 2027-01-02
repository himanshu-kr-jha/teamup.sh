package calls

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler {
	return &Handler{service: service}
}

func RegisterRoutes(rg *gin.RouterGroup, service *Service) {
	h := NewHandler(service)

	rg.GET("/calls", h.ListCalls)
	rg.POST("/calls", h.CreateCall)
	rg.GET("/calls/:id", h.GetCall)
	rg.POST("/calls/:id/token", h.GetCallToken)
	rg.POST("/calls/:id/record", h.StartRecording)
	rg.POST("/calls/:id/end", h.EndCall)
	rg.POST("/calls/:id/decline", h.DeclineCall)
	rg.POST("/calls/:id/ring", h.RingInto)
	rg.DELETE("/calls/:id/ring/:userId", h.CancelRing)
	rg.POST("/calls/:id/mute/:userId", h.MuteParticipant)
	rg.PUT("/calls/:id/hand", h.putHand)
	rg.PUT("/calls/:id/video-paused", h.putVideoPaused)
	rg.PUT("/calls/:id/title", h.renameCall)
	rg.DELETE("/calls/:id/record", h.StopRecording)
	rg.GET("/calls/:id/recordings", h.listRecordings)
	rg.GET("/calls/:id/recordings/:rid/url", h.recordingLink)
	rg.DELETE("/calls/:id/recordings/:rid", h.deleteRecording)
	rg.GET("/recording-settings", h.getRecordingSettings)
	rg.PUT("/recording-settings", h.putRecordingSettings)

	rg.GET("/calls/:id/log", h.GetCallLog)
	rg.GET("/calls/:id/notes", h.getNotes)
	rg.PUT("/calls/:id/notes", h.putNotes)
	rg.GET("/notes-default", h.notesDefault)
	rg.GET("/calls/:id/chat", h.listChat)
	rg.POST("/calls/:id/chat", httpx.LongWrite(httpx.ScanDeadline), h.sendChat)
	rg.POST("/calls/:id/chat/files", h.prepareChatFile)
	rg.GET("/calls/:id/chat/files/:fileId", h.chatFileLink)
	rg.DELETE("/calls/:id/chat/files/:fileId", h.discardChatFile)
	rg.POST("/calls/:id/chat/files/:fileId/remove", h.removeChatFile)
	rg.POST("/calls/:id/knock", h.Knock)
	rg.GET("/calls/:id/requests", h.ListKnockRequests)
	rg.POST("/calls/:id/requests/:rid/admit", h.AdmitKnock)
	rg.POST("/calls/:id/requests/:rid/deny", h.DenyKnock)

	rg.GET("/standing-meetings", h.ListStandingMeetings)
	rg.GET("/standing-audience-options", h.StandingAudienceOptions)
	rg.POST("/standing-meetings", h.CreateStandingMeeting)
	rg.PATCH("/standing-meetings/:id", h.UpdateStandingMeeting)
	rg.DELETE("/standing-meetings/:id", h.ArchiveStandingMeeting)
	rg.POST("/standing-meetings/:id/join", h.JoinStandingMeeting)
	rg.GET("/standing-meetings/:id/attendance", h.StandingMeetingAttendance)
	rg.GET("/standing-meetings/:id/attendance/export", h.ExportAttendance)
	rg.POST("/standing-meetings/:id/attendance/review", h.DecideAttendance)
	// A stand-up that writes itself: each person's update for the day (standup_drafts.go).
	rg.GET("/standing-meetings/:id/updates", h.StandupDay)
	rg.GET("/standing-meetings/:id/updates/posted", h.PostedStandups)
	rg.POST("/standing-meetings/:id/updates/mine/draft", h.WriteMyStandupDraft)
	rg.PUT("/standing-meetings/:id/updates/mine", h.saveMyStandup("draft"))
	rg.POST("/standing-meetings/:id/updates/mine/post", h.saveMyStandup("posted"))
	rg.POST("/standing-meetings/:id/updates/mine/skip", h.saveMyStandup("skipped"))
	rg.GET("/calls/:id/standup-updates", h.CallStandups)

	registerGuestRoutes(rg, h)
}

// RegisterWebhook mounts what LiveKit calls. It belongs outside the signed-in group,
// because LiveKit has no session: the signature is the only credential.
func RegisterWebhook(rg *gin.RouterGroup, service *Service) {
	h := NewHandler(service)
	rg.POST("/livekit/webhook", h.LiveKitWebhook)
}

// caller reads who is asking from the session, or answers for them when it cannot.
func caller(c *gin.Context) (orgID, userID uuid.UUID, ok bool) {
	user := auth.GetUserFromContext(c)
	orgID, orgErr := uuid.Parse(user.OrgID)
	userID, userErr := uuid.Parse(user.UserID)
	if orgErr != nil || userErr != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return uuid.Nil, uuid.Nil, false
	}
	return orgID, userID, true
}

func pathID(c *gin.Context, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + name})
		return uuid.Nil, false
	}
	return id, true
}

func isAdmin(c *gin.Context) bool {
	return auth.GetUserFromContext(c).Can(auth.PermMeetingsAll)
}

func (h *Handler) ListCalls(c *gin.Context) {
	user := auth.GetUserFromContext(c)
	orgID, _ := uuid.Parse(user.OrgID)
	viewerID, err := uuid.Parse(user.UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	status := c.Query("status")

	var channelID *uuid.UUID
	if raw := c.Query("channelId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid channelId"})
			return
		}
		channelID = &id
	}

	calls, err := h.service.ListCalls(c.Request.Context(), orgID, viewerID, status, channelID)
	if err != nil {
		httpx.Error(c, err, "failed to list calls")
		return
	}
	for i := range calls {
		readable, err := h.service.MayReadLog(c.Request.Context(), orgID, &calls[i], viewerID, isAdmin(c))
		if err != nil {
			httpx.Error(c, err, "failed to list calls")
			return
		}
		calls[i].CanReadLog = &readable
	}
	if err := h.service.markRecorded(c.Request.Context(), orgID, viewerID, isAdmin(c), calls); err != nil {
		httpx.Error(c, err, "failed to list calls")
		return
	}
	c.JSON(http.StatusOK, gin.H{"calls": calls})
}

func (h *Handler) CreateCall(c *gin.Context) {
	user := auth.GetUserFromContext(c)
	orgID, _ := uuid.Parse(user.OrgID)
	userID, _ := uuid.Parse(user.UserID)

	var req struct {
		Title     *string  `json:"title"`
		ChannelID *string  `json:"channelId"`
		CallType  string   `json:"callType" binding:"required,oneof=video audio"`
		Invitees  []string `json:"invitees"`
		// TakeNotes is the switch in the dialog; left out, the organization's default.
		TakeNotes *bool `json:"takeNotes"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	ctx := c.Request.Context()

	var channelID *uuid.UUID
	invitees := req.Invitees
	notInvited := 0
	if req.ChannelID != nil {
		id, err := uuid.Parse(*req.ChannelID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid channelId"})
			return
		}
		channelID = &id

		// A channel's call belongs to that channel. Anybody in the
		// organization is a member of a public channel, so this is what keeps
		// a private channel's call private.
		member, err := h.service.IsChannelMember(ctx, orgID, id, userID)
		if err != nil {
			httpx.Error(c, err, "failed to start call")
			return
		}
		if !member {
			c.JSON(http.StatusForbidden, gin.H{"error": "you are not a member of this channel"})
			return
		}
		// Your own chat has nobody else in it: the web app shows no call
		// buttons there, and a request that asks anyway is refused here.
		if own, err := h.service.isOwnChat(ctx, orgID, id); err != nil {
			httpx.Error(c, err, "failed to start call")
			return
		} else if own {
			c.JSON(http.StatusBadRequest, gin.H{"error": errCallYourself})
			return
		}

		// Everybody in the channel is called, so a caller does not have to
		// name them one at a time — up to what a room can hold.
		members, total, err := h.service.ChannelMembersFor(ctx, orgID, id, userID)
		if err != nil {
			httpx.Error(c, err, "failed to start call")
			return
		}
		// Nobody else who could answer: a channel of one, or one whose other
		// people have all left. A call there could only ever hold the caller.
		if total == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": errNobodyInConversation})
			return
		}
		notInvited = total - len(members)
		invitees = make([]string, 0, len(members))
		for _, m := range members {
			invitees = append(invitees, m.String())
		}
	}

	// A direct call has to reach somebody who could answer it, or the caller
	// sits in it alone. Nobody rings themselves into their own call: naming
	// only yourself is refused, so the caller hears why; named among others,
	// they are left out and the others rung. Then only active members of the
	// organization are kept: naming nobody else who is, is refused too.
	if channelID == nil {
		if len(invitees) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": errChooseSomebody})
			return
		}
		invitees = withoutCaller(invitees, userID)
		if len(invitees) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": errCallYourself})
			return
		}
		resolved, err := h.service.activeInvitees(ctx, orgID, invitees)
		if err != nil {
			httpx.Error(c, err, "failed to start call")
			return
		}
		if len(resolved) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": errNobodyYouChose})
			return
		}
		invitees = resolved
	}

	call, err := h.service.CreateCall(ctx, orgID, userID, req.Title, req.CallType, channelID, invitees)
	if err != nil {
		httpx.Error(c, err, "failed to create call")
		return
	}
	if err := h.service.ChooseNotes(ctx, orgID, call.ID, req.TakeNotes); err != nil {
		httpx.Error(c, err, "failed to create call")
		return
	}

	// Ring them. Without this a call existed but nobody was ever told.
	// Detached from the request: the caller should not wait on a token and a
	// frame per invitee, and the call is already made either way.
	inviteeIDs := make([]uuid.UUID, 0, len(invitees))
	for _, raw := range invitees {
		if id, err := uuid.Parse(raw); err == nil {
			inviteeIDs = append(inviteeIDs, id)
		}
	}
	ringCtx := context.WithoutCancel(ctx)
	name := callerName(user)
	if id, err := uuid.Parse(user.UserID); err == nil {
		if display := h.service.DisplayName(ctx, orgID, id); display != "" {
			name = display
		}
	}
	h.service.RingInBackground(ringCtx, call, user.UserID, name, inviteeIDs)

	// Say so rather than quietly reaching a subset.
	call.NotInvited = notInvited

	c.JSON(http.StatusCreated, call)
}

// errCallYourself is what a call with nobody but its caller in it is told.
const errCallYourself = "You cannot call yourself. Choose somebody else to call."

// errNobodyInConversation is a call in a conversation with nobody else in it
// who could answer: a channel of one, or one whose other people have left.
const errNobodyInConversation = "Nobody else is in this conversation to call."

// errChooseSomebody is a direct call that names nobody.
const errChooseSomebody = "Choose somebody to call."

// errNobodyYouChose is a direct call whose named people are none of them
// active members of the organization.
const errNobodyYouChose = "Nobody you chose can be called. Choose somebody else to call."

// activeInvitees is the invitees who are active members of the organization,
// in the order named and without repeats. Anything that is not an id names
// nobody.
func (s *Service) activeInvitees(ctx context.Context, orgID uuid.UUID, invitees []string) ([]string, error) {
	ids := make([]uuid.UUID, 0, len(invitees))
	for _, raw := range invitees {
		if id, err := uuid.Parse(raw); err == nil {
			ids = append(ids, id)
		}
	}
	resolved, err := s.inviteesInOrg(ctx, orgID, ids)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(resolved))
	for _, id := range resolved {
		out = append(out, id.String())
	}
	return out, nil
}

// withoutCaller is the invitees with the caller left out, however often they
// are named.
func withoutCaller(invitees []string, callerID uuid.UUID) []string {
	out := make([]string, 0, len(invitees))
	for _, raw := range invitees {
		if id, err := uuid.Parse(raw); err == nil && id == callerID {
			continue
		}
		out = append(out, raw)
	}
	return out
}

// DeclineCall turns a call down and says so, so the caller finds out rather
// than watching it ring out.
func (h *Handler) DeclineCall(c *gin.Context) {
	user := auth.GetUserFromContext(c)
	orgID, err := uuid.Parse(user.OrgID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	userID, err := uuid.Parse(user.UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	ctx := c.Request.Context()
	call, err := h.service.GetCall(ctx, orgID, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "call not found"})
		return
	}

	// Nobody is rung for a meeting, so there is nothing to turn down, and an
	// invitee must not be able to end one this way.
	// Somebody rung into one while it is on can say no to that ring.
	if call.ScheduledStart != nil {
		rung, err := h.service.wasRungInto(ctx, id, userID)
		if err != nil {
			httpx.Error(c, err, "failed to decline call")
			return
		}
		if !rung {
			c.JSON(http.StatusConflict, gin.H{"error": "a scheduled meeting cannot be declined"})
			return
		}
	}

	// Only somebody who was actually called can decline it.
	invited, err := h.service.IsParticipant(ctx, id, userID)
	if err != nil {
		httpx.Error(c, err, "failed to decline call")
		return
	}
	if !invited {
		c.JSON(http.StatusForbidden, gin.H{"error": "you were not called"})
		return
	}

	// A call that simply rang out is not the same as one somebody turned down,
	// and the caller should be told which.
	var req struct {
		Reason string `json:"reason" binding:"omitempty,oneof=declined no_answer"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	reason := req.Reason
	if reason == "" {
		reason = "declined"
	}

	// Answered here rather than left to run on: the caller is told, and a call
	// nobody else could answer is over, before this request returns.
	if err := h.service.TurnedDown(context.WithoutCancel(ctx), orgID, call, userID, reason); err != nil {
		httpx.Error(c, err, "failed to decline call")
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": reason})
}

// MuteParticipant silences somebody else's microphone. Anybody in the call can
// do it — a room where only a host can quieten a stuck microphone is a room
// that stays unusable until the host notices.
//
// It only mutes. Nobody can turn somebody else's microphone back on.
func (h *Handler) MuteParticipant(c *gin.Context) {
	user := auth.GetUserFromContext(c)
	orgID, err := uuid.Parse(user.OrgID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	userID, err := uuid.Parse(user.UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	target := c.Param("userId")

	ctx := c.Request.Context()
	call, err := h.service.GetCall(ctx, orgID, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "call not found"})
		return
	}

	// You have to be entitled to be in the call to quieten anybody in it.
	mayJoin, err := h.service.MayJoin(ctx, orgID, id, userID)
	if err != nil {
		httpx.Error(c, err, "failed to check call access")
		return
	}
	if !mayJoin && !user.Can(auth.PermMeetingsAll) {
		c.JSON(http.StatusForbidden, gin.H{"error": "you are not part of this call"})
		return
	}

	if err := h.service.MuteParticipant(ctx, call.RoomName, target); err != nil {
		httpx.Error(c, err, "failed to mute")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "muted"})
}

// endRecordThenRoom closes the call and then its room, in that order, and says
// whether this is what ended it. Deleting the room makes LiveKit report that it
// finished, and if that report won, this caller would answer that the call could not
// be ended and the conversation would say "Missed call" about a call turned down.
func (s *Service) endRecordThenRoom(ctx context.Context, orgID uuid.UUID, call *CallModel) (bool, error) {
	ended := true
	if err := s.MarkCallEnded(ctx, orgID, call.ID); err != nil {
		if !errors.Is(err, apperrors.ErrNotFound) {
			return false, err
		}
		ended = false
	}
	if err := s.mediaOf().CloseRoom(ctx, call.RoomName); err != nil {
		// The room may already be gone; the record is closed either way.
		s.logger.Warn().Err(err).Str("room", call.RoomName).Msg("LiveKit room teardown failed")
	}
	return ended, nil
}

// callerName is the fallback when the caller's name cannot be read: their
// address, which a callee still recognises, rather than a bare id. The ring itself
// says the name (DisplayName), as the call's own tiles do.
func callerName(user *auth.UserContext) string {
	if user.Email != "" {
		return user.Email
	}
	return "Somebody"
}

// GetCall answers in full to whoever may read the call's log.
func (h *Handler) GetCall(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	call, err := h.service.GetCall(ctx, orgID, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "call not found"})
		return
	}
	view, err := h.service.callAsSeenBy(ctx, orgID, call, userID, isAdmin(c))
	if err != nil {
		httpx.Error(c, err, "failed to load call")
		return
	}
	c.JSON(http.StatusOK, view)
}

// callAsSeenBy is the whole call for whoever may read its log. A link to a private
// call reaches other people too, and they are told only enough to knock: its title,
// who is on it and who came are what the log's rule protects.
func (s *Service) callAsSeenBy(ctx context.Context, orgID uuid.UUID, call *CallModel, userID uuid.UUID, admin bool) (any, error) {
	readable, err := s.MayReadLog(ctx, orgID, call, userID, admin)
	if err != nil {
		return nil, err
	}
	mayJoin, err := s.MayJoin(ctx, orgID, call.ID, userID)
	if err != nil {
		return nil, err
	}
	if readable {
		knock := !mayJoin
		rename := mayRename(call, userID, admin)
		call.CanReadLog = &readable
		call.CanKnock = &knock
		call.CanRename = &rename
		call.DisplayTitle = s.nameFor(ctx, orgID, call.ID, userID)
		return call, nil
	}
	limited := gin.H{"id": call.ID, "status": call.Status, "callType": call.CallType, "canKnock": !mayJoin, "canReadLog": false}
	if mayJoin {
		// Whoever may come in is told, before they do, that it is being recorded.
		limited["recording"] = call.Recording
		// Everybody may be in a standing meeting, but only attendance's rule says
		// who may see who else came: a name made of people is not for them.
		limited["title"] = call.Title
		if same := s.sameForEveryone(ctx, orgID, call.ID); same != "" {
			limited["displayTitle"] = same
		}
	}
	return limited, nil
}

// mayRecord is the rank to record at all, and then a link to this call. Rank alone
// does not walk anybody into a private call (decisions 7 and 11), so a manager with
// no business there gets the same answer as for a call that does not exist. It
// writes the refusal itself.
func (h *Handler) mayRecord(c *gin.Context) (orgID, userID, id uuid.UUID, ok bool) {
	if !auth.GetUserFromContext(c).Can(auth.PermCallsRecord) {
		recordingError(c, ErrMayNotRecord, "")
		return orgID, userID, id, false
	}
	if orgID, userID, ok = caller(c); !ok {
		return orgID, userID, id, false
	}
	if id, ok = pathID(c, "id"); !ok {
		return orgID, userID, id, false
	}
	if isAdmin(c) {
		// An admin may record any call of theirs, but only one that is there.
		if _, err := h.service.GetCall(c.Request.Context(), orgID, id); err != nil {
			if errors.Is(err, apperrors.ErrNotFound) {
				c.JSON(http.StatusNotFound, gin.H{"error": "call not found"})
			} else {
				httpx.Error(c, err, "failed to load call")
			}
			return orgID, userID, id, false
		}
		return orgID, userID, id, true
	}
	mayJoin, err := h.service.MayJoin(c.Request.Context(), orgID, id, userID)
	if err != nil {
		httpx.Error(c, err, "failed to check call access")
		return orgID, userID, id, false
	}
	if !mayJoin {
		c.JSON(http.StatusNotFound, gin.H{"error": "call not found"})
		return orgID, userID, id, false
	}
	return orgID, userID, id, true
}

// GetCallToken issues a LiveKit join grant. It previously signed a token for
// the raw call id — which is not the room name — without loading the call or
// checking that the caller belongs to the organization, so any authenticated
// user could mint a grant for any UUID-shaped room.
func (h *Handler) GetCallToken(c *gin.Context) {
	user := auth.GetUserFromContext(c)
	orgID, err := uuid.Parse(user.OrgID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	ctx := c.Request.Context()
	call, err := h.service.GetCall(ctx, orgID, id)
	if err != nil {
		httpx.Error(c, err, "call not found")
		return
	}
	if call.Status == "cancelled" {
		httpx.Error(c, apperrors.New(apperrors.CodeConflict, "this meeting was cancelled"), "this meeting was cancelled")
		return
	}

	// Being in the organization is not enough: a call between two people must
	// not be joinable by anyone who can see it in the list.
	userID, err := uuid.Parse(user.UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	mayJoin, err := h.service.MayJoin(ctx, orgID, id, userID)
	if err != nil {
		httpx.Error(c, err, "failed to check call access")
		return
	}
	if !mayJoin {
		if call.Missed(h.service.clock()) {
			httpx.Error(c, ErrMeetingMissed, "this meeting was missed")
			return
		}
		if call.Status == "ended" {
			httpx.Error(c, ErrCallOver, "this call has ended")
			return
		}
		// Something the client can act on: this person can ask to come in.
		c.JSON(http.StatusForbidden, gin.H{
			"error":    "you were not invited to this call",
			"code":     "knock_required",
			"canKnock": true,
		})
		return
	}

	if err := h.service.openForJoin(ctx, call); err != nil {
		httpx.Error(c, err, "failed to open call")
		return
	}

	// The name here is what labels their panel in the call, so it has to be
	// the person's name rather than their address — initials taken from an
	// address read as the domain rather than the person.
	displayName := h.service.DisplayName(ctx, orgID, userID)
	if displayName == "" {
		displayName = user.Email
	}
	// Which of their devices this is (companion mode). An older page sends
	// nothing, and joins as its bare user id as it always did.
	device := deviceOf(c)
	token, err := h.service.GetDeviceToken(ctx, call.RoomName, user.UserID, device, displayName)
	if err != nil {
		httpx.Error(c, err, "failed to generate token")
		return
	}

	// A token is permission and not attendance: whether they really came is what
	// LiveKit reports afterwards.
	h.service.notePickedUp(ctx, call, userID)
	if call.StandingMeetingID != nil {
		h.service.markAskedToJoin(ctx, call.ID)
	}

	// The type says how to come in: an audio call starts with the microphone on.
	// Where else they are in it already says whether to ask how this device
	// joins: as a second camera, or taking the call over.
	c.JSON(http.StatusOK, gin.H{
		"token":        token,
		"roomName":     call.RoomName,
		"callType":     call.CallType,
		"identity":     device.identityFor(user.UserID),
		"otherDevices": h.service.OtherDevices(ctx, call.RoomName, userID, device),
	})
}

// deviceOf reads which device a request comes from, from a body of
// {"device": {"id": "...", "kind": "phone"}}. No body, or a body without one,
// is the zero Device: an older page.
func deviceOf(c *gin.Context) Device {
	var req struct {
		Device Device `json:"device"`
	}
	if c.Request.Body == nil || c.Request.ContentLength == 0 {
		return Device{}
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		return Device{}
	}
	return req.Device.clean()
}

func (h *Handler) StartRecording(c *gin.Context) {
	orgID, userID, id, ok := h.mayRecord(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	call, err := h.service.StartRecordingBy(ctx, orgID, id, userID)
	if err != nil {
		recordingError(c, err, "failed to start recording")
		return
	}
	view, err := h.service.callAsSeenBy(ctx, orgID, call, userID, isAdmin(c))
	if err != nil {
		httpx.Error(c, err, "failed to start recording")
		return
	}
	c.JSON(http.StatusOK, view)
}

func (h *Handler) StopRecording(c *gin.Context) {
	orgID, userID, id, ok := h.mayRecord(c)
	if !ok {
		return
	}
	if err := h.service.StopRecordingBy(c.Request.Context(), orgID, id, userID); err != nil {
		recordingError(c, err, "failed to stop recording")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "recording stopped"})
}

func (h *Handler) EndCall(c *gin.Context) {
	user := auth.GetUserFromContext(c)
	orgID, _ := uuid.Parse(user.OrgID)
	id, _ := uuid.Parse(c.Param("id"))
	call, err := h.service.GetCall(c.Request.Context(), orgID, id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "call not found"})
		return
	}

	// A meeting that has not started is cancelled by its organizer, not ended by
	// whoever was invited to it.
	if call.Status == "scheduled" || call.Status == "cancelled" {
		c.JSON(http.StatusConflict, gin.H{"error": "this meeting has not started"})
		return
	}
	// LiveKit may already have said the room emptied.
	if call.Status == "ended" {
		c.JSON(http.StatusOK, gin.H{"message": "call ended"})
		return
	}

	// Ending a call drops everyone, so it needs the same entitlement as
	// joining — it previously had no check at all.
	userID, err := uuid.Parse(user.UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	mayEnd, err := h.service.MayJoin(c.Request.Context(), orgID, id, userID)
	if err != nil {
		httpx.Error(c, err, "failed to check call access")
		return
	}
	if !mayEnd && !user.Can(auth.PermMeetingsAll) {
		c.JSON(http.StatusForbidden, gin.H{"error": "you are not part of this call"})
		return
	}

	// A call ends when the last person leaves, and not before. Nobody hangs up
	// on everybody else, so this closes the record only once the room is empty
	// apart from whoever is asking, from the device asking: their phone still
	// in the call keeps it going.
	//
	// The page asks this as it leaves when it sees nobody else, and somebody
	// who joined a moment ago may not have reached it yet. That is not an
	// error: they left, and the call goes on.
	me := deviceOf(c).identityFor(user.UserID)
	occupied, err := h.service.StillOccupiedBySomebodyElse(c.Request.Context(), call.RoomName, me)
	if err != nil {
		httpx.Error(c, err, "failed to end call")
		return
	}
	if occupied {
		c.JSON(http.StatusOK, gin.H{"message": "somebody else is still in this call, so it goes on", "ended": false})
		return
	}

	ended, err := h.service.endRecordThenRoom(c.Request.Context(), orgID, call)
	if err != nil {
		httpx.Error(c, err, "failed to end call")
		return
	}
	// LiveKit saying the room finished got there first, and did all of this.
	if !ended {
		c.JSON(http.StatusOK, gin.H{"message": "call ended"})
		return
	}

	// Anybody still being rung has to be told, or their phone keeps ringing
	// after the caller has already hung up.
	if others, err := h.service.Participants(c.Request.Context(), id, user.UserID); err == nil {
		go h.service.AnnounceCallOver(context.WithoutCancel(c.Request.Context()), call, "ended", "", others)
	}
	// Hanging up on a call nobody ever picked up leaves a missed call behind,
	// which is the only trace the other person gets if they were away.
	go h.service.NoteIfMissed(context.WithoutCancel(c.Request.Context()), id, "no_answer")

	c.JSON(http.StatusOK, gin.H{"message": "call ended"})
}
