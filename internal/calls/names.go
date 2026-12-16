package calls

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/callname"
	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
	"github.com/teamup/teamup/pkg/protocol"
)

// maxStoredTitle is what the title column holds.
const maxStoredTitle = 500

// nameFor is what one person calls a call. Reading it is never worth failing
// what it is shown on, so a failure is logged and the call is just "Call".
func (s *Service) nameFor(ctx context.Context, orgID, callID, viewer uuid.UUID) string {
	name, err := callname.For(ctx, s.db, orgID, viewer, callID)
	if err != nil {
		s.logger.Warn().Err(err).Str("call", callID.String()).Msg("could not work out what a call is called")
	}
	return name
}

// namesFor is what each of these people calls a call. A call with a typed name
// or from a channel is called the same by everybody, and is read once.
func (s *Service) namesFor(ctx context.Context, orgID, callID uuid.UUID, viewers []uuid.UUID) map[uuid.UUID]string {
	out := make(map[uuid.UUID]string, len(viewers))
	same := s.sameForEveryone(ctx, orgID, callID)
	for _, v := range viewers {
		if same != "" {
			out[v] = same
		} else {
			out[v] = s.nameFor(ctx, orgID, callID, v)
		}
	}
	return out
}

// sameForEveryone is a call's name when it does not depend on who is looking,
// and "" when it does.
func (s *Service) sameForEveryone(ctx context.Context, orgID, callID uuid.UUID) string {
	facts, err := callname.Load(ctx, s.db, orgID, callname.Nobody, []uuid.UUID{callID})
	if err != nil {
		s.logger.Warn().Err(err).Str("call", callID.String()).Msg("could not work out what a call is called")
		return ""
	}
	if f, ok := facts[callID]; ok && (strings.TrimSpace(f.Title) != "" || f.Channel != "") {
		return callname.Name(f)
	}
	return ""
}

// incomingBody is what a ringing phone says under whoever is calling.
func incomingBody(callType string) string {
	if callType == "audio" {
		return "Incoming call"
	}
	return "Incoming video call"
}

// nameCalls says what viewer calls each of these calls.
func (s *Service) nameCalls(ctx context.Context, orgID, viewer uuid.UUID, calls []CallModel) error {
	ids := make([]uuid.UUID, 0, len(calls))
	for _, c := range calls {
		ids = append(ids, c.ID)
	}
	names, err := callname.Names(ctx, s.db, orgID, viewer, ids)
	if err != nil {
		return err
	}
	for i := range calls {
		calls[i].DisplayTitle = names[calls[i].ID]
	}
	return nil
}

// mayRename says whether somebody may rename a call: whoever started it, or
// somebody who runs every meeting. A stand-up's day is named after the stand-up
// and renamed in its settings, and whoever opened its room organized nothing.
func mayRename(call *CallModel, userID uuid.UUID, admin bool) bool {
	if call.StandingMeetingID != nil {
		return false
	}
	return admin || call.CreatedBy == userID
}

var (
	errRenameNotAllowed = apperrors.New(apperrors.CodeForbidden, "only whoever started the call, or somebody who runs meetings, can rename it")
	errRenameStanding   = apperrors.New(apperrors.CodeBadRequest, "a stand-up is renamed in its settings")
	errRenameOver       = apperrors.New(apperrors.CodeBadRequest, "only a call that is going on can be renamed here")
)

// RenameCall gives a call that is going on a new name, puts it on the call's
// log, and tells everybody in it at once. The name is a typed title from then
// on, so it is what the calls list, the calendar and the minutes say too.
func (s *Service) RenameCall(ctx context.Context, orgID, callID, actor uuid.UUID, admin bool, raw string) (*CallModel, error) {
	call, err := s.GetCall(ctx, orgID, callID)
	if err != nil {
		return nil, err
	}
	// Somebody who may not join the call learns nothing about it here either.
	if !admin {
		may, err := s.MayJoin(ctx, orgID, callID, actor)
		if err != nil {
			return nil, err
		}
		if !may {
			return nil, apperrors.ErrNotFound
		}
	}
	if call.StandingMeetingID != nil {
		return nil, errRenameStanding
	}
	if !mayRename(call, actor, admin) {
		return nil, errRenameNotAllowed
	}
	if call.Status != "active" {
		return nil, errRenameOver
	}
	title := callname.CleanTitle(raw)
	if why := callname.ValidTitle(title); why != "" {
		return nil, apperrors.New(apperrors.CodeBadRequest, why)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`UPDATE calls SET title = $3, updated_at = NOW() WHERE id = $1 AND org_id = $2`,
		callID, orgID, title); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO call_events (call_id, type, user_id, actor_id, at, detail)
		VALUES ($1, 'renamed', $2, $2, $3, $4)`, callID, actor, s.clock(), title); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}

	call.Title = &title
	call.DisplayTitle = title
	s.announceRename(ctx, call, actor, title)
	s.tellRoomItsName(ctx, call)
	return call, nil
}

// CallTitleTopic is the LiveKit data topic a call's new name goes out on. A
// guest has no WebSocket, but is in the room, so this is how they hear it.
const CallTitleTopic = "teamup.call-title"

// tellRoomItsName sends everybody in the call's room its name as a guest reads
// it. Signed-in people already have the WebSocket frame and ignore the topic.
// The rename stands whether or not the room hears it: a guest who missed the
// packet reads the name again when they reconnect.
func (s *Service) tellRoomItsName(ctx context.Context, call *CallModel) {
	if call.RoomName == "" {
		return
	}
	name, err := callname.ForGuest(ctx, s.db, call.OrgID, call.ID)
	if err != nil {
		s.logger.Warn().Err(err).Str("room", call.RoomName).Msg("could not work out a call's new name for its guests")
		return
	}
	payload, _ := json.Marshal(struct {
		Title string `json:"title"`
	}{name})
	if err := s.mediaOf().SendData(ctx, call.RoomName, CallTitleTopic, payload); err != nil && !errors.Is(err, errNoMedia) {
		s.logger.Warn().Err(err).Str("room", call.RoomName).Msg("could not tell a room its call was renamed")
	}
}

// announceRename tells everybody in the call, and everybody it was for, its new
// name, so the bar over the call changes for all of them at once.
func (s *Service) announceRename(ctx context.Context, call *CallModel, actor uuid.UUID, title string) {
	if s.broadcaster == nil {
		return
	}
	people, err := s.Participants(ctx, call.ID, "")
	if err != nil {
		s.logger.Warn().Err(err).Msg("could not list who to tell about a call's new name")
	}
	if !containsString(people, actor.String()) {
		people = append(people, actor.String())
	}
	msg := protocol.NewMessage(protocol.TypeCallRenamed, protocol.CallRenamedPayload{
		CallID: call.ID.String(), Title: title, By: s.DisplayName(ctx, call.OrgID, actor), ByID: actor.String(),
	})
	for _, id := range people {
		s.broadcaster.BroadcastToUser(id, msg)
	}
}

func containsString(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// renameCall is PUT /calls/:id/title.
func (h *Handler) renameCall(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Title string `json:"title"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "give the call a name"})
		return
	}
	call, err := h.service.RenameCall(c.Request.Context(), orgID, id, userID, isAdmin(c), req.Title)
	if errors.Is(err, apperrors.ErrNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "call not found"})
		return
	}
	if err != nil {
		httpx.Error(c, err, "failed to rename the call")
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": call.ID, "title": call.Title, "displayTitle": call.DisplayTitle})
}
