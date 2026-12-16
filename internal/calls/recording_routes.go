package calls

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// recordingError answers a refused recording in its own words, a 503 included,
// which httpx.Error would replace with the generic fallback.
func recordingError(c *gin.Context, err error, fallback string) {
	for _, refusal := range recordingRefusals {
		if errors.Is(err, refusal) {
			c.JSON(apperrors.HTTPStatus(err), gin.H{"error": refusalText(refusal)})
			return
		}
	}
	httpx.Error(c, err, fallback)
}

// mayChangeOrgSettings is whoever may change the organization's settings, the
// recording setting among them.
func mayChangeOrgSettings(c *gin.Context) bool {
	return auth.GetUserFromContext(c).Can(auth.PermOrgSettings)
}

func (h *Handler) getRecordingSettings(c *gin.Context) {
	orgID, _, ok := caller(c)
	if !ok {
		return
	}
	settings, err := h.service.RecordingSettingsOf(c.Request.Context(), orgID, mayChangeOrgSettings(c))
	if err != nil {
		httpx.Error(c, err, "failed to read the recording setting")
		return
	}
	c.JSON(http.StatusOK, settings)
}

func (h *Handler) putRecordingSettings(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	if !mayChangeOrgSettings(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only an organization admin can change the recording setting."})
		return
	}
	var req struct {
		Enabled       bool `json:"enabled"`
		RetentionDays *int `json:"retentionDays"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	ctx := c.Request.Context()
	if err := h.service.SetRecordingSettings(ctx, orgID, userID, req.Enabled, req.RetentionDays); err != nil {
		recordingError(c, err, "failed to change the recording setting")
		return
	}
	h.getRecordingSettings(c)
}

func (h *Handler) listRecordings(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	list, err := h.service.ListRecordings(c.Request.Context(), orgID, id, userID, isAdmin(c))
	if err != nil {
		httpx.Error(c, err, "failed to list recordings")
		return
	}
	c.JSON(http.StatusOK, gin.H{"recordings": list})
}

func (h *Handler) recordingLink(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	rid, ok := pathID(c, "rid")
	if !ok {
		return
	}
	download := c.Query("download") == "1"
	url, expires, err := h.service.RecordingLink(c.Request.Context(), orgID, id, rid, userID, isAdmin(c), download)
	if err != nil {
		recordingError(c, err, "failed to open the recording")
		return
	}
	c.JSON(http.StatusOK, gin.H{"url": url, "expiresAt": expires})
}

func (h *Handler) deleteRecording(c *gin.Context) {
	orgID, userID, ok := caller(c)
	if !ok {
		return
	}
	id, ok := pathID(c, "id")
	if !ok {
		return
	}
	rid, ok := pathID(c, "rid")
	if !ok {
		return
	}
	if err := h.service.DeleteRecording(c.Request.Context(), orgID, id, rid, userID, isAdmin(c)); err != nil {
		recordingError(c, err, "failed to delete the recording")
		return
	}
	c.Status(http.StatusNoContent)
}
