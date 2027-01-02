package webmail

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/httpx"
)

// The routes of writing mail (stage 4); internal/webmail/API-stage4.md has
// their shapes.

func (h *handler) compose(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	out, err := h.s.Compose(c.Request.Context(), org, user, box, c.Query("reply"), c.Query("mode"))
	if err != nil {
		fail(c, err, "Could not start a message.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) createDraft(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body DraftBody
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.CreateDraft(c.Request.Context(), org, user, box, body)
	if err != nil {
		fail(c, err, "Could not save the draft.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) getDraft(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	out, err := h.s.GetDraft(c.Request.Context(), org, user, box, c.Param("id"))
	if err != nil {
		fail(c, err, "Could not open the draft.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) replaceDraft(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body DraftBody
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.ReplaceDraft(c.Request.Context(), org, user, box, c.Param("id"), body)
	if err != nil {
		fail(c, err, "Could not save the draft.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) deleteDraft(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	if err := h.s.DeleteDraft(c.Request.Context(), org, user, box, c.Param("id")); err != nil {
		fail(c, err, "Could not discard the draft.")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handler) sendDraft(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	out, err := h.s.SendDraft(c.Request.Context(), org, user, box, c.Param("id"))
	if err != nil {
		fail(c, err, "Could not send the message.")
		return
	}
	c.JSON(http.StatusOK, out)
}

type scheduleBody struct {
	SendAt time.Time `json:"sendAt"`
}

func (h *handler) scheduleDraft(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body scheduleBody
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.ScheduleDraft(c.Request.Context(), org, user, box, c.Param("id"), body.SendAt)
	if err != nil {
		fail(c, err, "Could not schedule the message.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) scheduled(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	out, err := h.s.ListScheduled(c.Request.Context(), org, user, box)
	if err != nil {
		fail(c, err, "Could not read your scheduled mail.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"scheduled": out})
}

// scheduledID is the route's scheduled message; anything that is not an id
// is one that is not there.
func scheduledID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": errScheduledNotFound.Message})
		return uuid.Nil, false
	}
	return id, true
}

func (h *handler) cancelScheduled(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	id, ok := scheduledID(c)
	if !ok {
		return
	}
	if err := h.s.CancelScheduled(c.Request.Context(), org, user, box, id); err != nil {
		fail(c, err, "Could not cancel the scheduled message.")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handler) sendScheduledNow(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	id, ok := scheduledID(c)
	if !ok {
		return
	}
	out, err := h.s.SendScheduledNow(c.Request.Context(), org, user, box, id)
	if err != nil {
		fail(c, err, "Could not send the message.")
		return
	}
	c.JSON(http.StatusOK, out)
}

// upload streams the one part named "file" of a multipart body to the
// engine. 25 MB over a slow phone line takes minutes, so the server's usual
// 30 seconds is lifted, to a limit that still ends a stalled upload.
func (h *handler) upload(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	rc := http.NewResponseController(c.Writer)
	_ = rc.SetReadDeadline(time.Now().Add(uploadDeadline))
	_ = rc.SetWriteDeadline(time.Now().Add(uploadDeadline))
	mr, err := c.Request.MultipartReader()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": SentenceChooseFile})
		return
	}
	var part *multipart.Part
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "The file did not arrive whole. Try again."})
			return
		}
		if p.FormName() == "file" && p.FileName() != "" {
			part = p
			break
		}
		_ = p.Close()
	}
	if part == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": SentenceChooseFile})
		return
	}
	defer func() { _ = part.Close() }()
	// The whole body's length bounds the file's; the stream is capped too.
	out, err := h.s.Upload(c.Request.Context(), org, user, box, part.FileName(), part.Header.Get("Content-Type"), c.Request.ContentLength-64<<10, part)
	if err != nil {
		fail(c, err, "Could not attach that file.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

type driveUploadBody struct {
	ItemID uuid.UUID `json:"itemId" binding:"required"`
}

func (h *handler) uploadFromDrive(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body driveUploadBody
	if !httpx.Bind(c, &body) {
		return
	}
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})
	out, err := h.s.AttachFromDrive(c.Request.Context(), org, user, box, body.ItemID)
	if err != nil {
		fail(c, err, "Could not attach that file.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) contacts(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.Contacts(c.Request.Context(), org, user, c.Query("q"))
	if err != nil {
		fail(c, err, "Could not look up addresses.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"contacts": out})
}

func (h *handler) getSignature(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.GetSignature(c.Request.Context(), org, user)
	if err != nil {
		fail(c, err, "Could not read your signature.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) putSignature(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var body Signature
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.SetSignature(c.Request.Context(), org, user, body.Signature)
	if err != nil {
		fail(c, err, "Could not save your signature.")
		return
	}
	c.JSON(http.StatusOK, out)
}
