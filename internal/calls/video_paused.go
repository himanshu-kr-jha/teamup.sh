package calls

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/calls/participant"
	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// VideoPausedAttribute is the LiveKit participant attribute that says why one
// connection is sending and receiving no camera video (low-connection mode,
// web/src/features/calls/lowConnection.ts): "weak" when its connection was
// found too weak for video, "audioOnly" when its person chose audio only.
// Gone when video is back.
//
// It is on the connection, not the person: a laptop on good Wi-Fi and a phone
// on a weak signal are one person with one weak device. Everybody in the room
// reads it, the corner window and those who join later included, so a camera
// that went off for this reason says so on its tile rather than looking as if
// it was turned off.
//
// Only this server writes it, as with the raised hand (HandAttribute): a token
// cannot change its own attributes, so a page can say this only about itself.
const VideoPausedAttribute = "videoPaused"

// videoPauseReasons are the values the attribute takes; "" removes it.
var videoPauseReasons = map[string]bool{"": true, "weak": true, "audioOnly": true}

var (
	errBadPauseReason = apperrors.New(apperrors.CodeBadRequest, `the reason is "weak", "audioOnly" or nothing`)
	errNotYourDevice  = apperrors.New(apperrors.CodeForbidden, "you can only say this about your own device")
)

// SetVideoPaused writes why a member's own device has its video paused, or
// clears it. The identity has to be one of the caller's own devices, connected
// to the call's room now.
func (s *Service) SetVideoPaused(ctx context.Context, orgID, callID, userID uuid.UUID, identity, reason string) error {
	if !videoPauseReasons[reason] {
		return errBadPauseReason
	}
	if !participant.IsMember(identity, userID) {
		return errNotYourDevice
	}
	call, err := s.GetCall(ctx, orgID, callID)
	if errors.Is(err, apperrors.ErrNotFound) {
		return apperrors.New(apperrors.CodeNotFound, "call not found")
	}
	if err != nil {
		return fmt.Errorf("load call: %w", err)
	}
	return s.writeVideoPaused(ctx, call.RoomName, identity, reason)
}

// SetGuestVideoPaused is SetVideoPaused for a guest in the meeting behind a
// link, who is known by their rejoin key and can only speak for themselves.
func (s *Service) SetGuestVideoPaused(ctx context.Context, token, rejoinKey, reason string) error {
	if !videoPauseReasons[reason] {
		return errBadPauseReason
	}
	call, guestID, _, err := s.guestInMeeting(ctx, token, rejoinKey)
	if err != nil {
		return err
	}
	return s.writeVideoPaused(ctx, call.RoomName, GuestIdentityPrefix+guestID.String(), reason)
}

func (s *Service) writeVideoPaused(ctx context.Context, room, identity, reason string) error {
	media := s.mediaOf()
	attrs, present, err := media.Attributes(ctx, room, identity)
	if errors.Is(err, errNoMedia) {
		return apperrors.New(apperrors.CodeBadRequest, "calls are not configured on this installation")
	}
	if err != nil {
		return err
	}
	if !present {
		return errNotInCall
	}
	if attrs[VideoPausedAttribute] == reason {
		return nil
	}
	return media.SetAttributes(ctx, room, identity, map[string]string{VideoPausedAttribute: reason})
}

// putVideoPaused is PUT /calls/:id/video-paused with {"identity": string,
// "reason": "weak" | "audioOnly" | ""}.
func (h *Handler) putVideoPaused(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Identity string  `json:"identity"`
		Reason   *string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Reason == nil || req.Identity == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "say which device, and why its video is paused"})
		return
	}
	if err := h.service.SetVideoPaused(c.Request.Context(), orgID, id, userID, req.Identity, *req.Reason); err != nil {
		httpx.Error(c, err, "failed to say why the video is paused")
		return
	}
	c.Status(http.StatusNoContent)
}

// putGuestVideoPaused is PUT /guest/:token/video-paused with {"reason": ...},
// the rejoin key in GuestKeyHeader.
func (h *Handler) putGuestVideoPaused(c *gin.Context) {
	var req struct {
		Reason *string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Reason == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "say why the video is paused"})
		return
	}
	if err := h.service.SetGuestVideoPaused(c.Request.Context(), c.Param("token"), c.GetHeader(GuestKeyHeader), *req.Reason); err != nil {
		httpx.Error(c, err, "failed to say why the video is paused")
		return
	}
	c.Status(http.StatusNoContent)
}
