package drive

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
)

// Drive and conversations (stage 6): Shared in conversations, Save to Drive,
// and sending a Drive file into channels or onto a task.

// powers are what the caller's roles let them do beyond their memberships.
func powers(c *gin.Context) Powers {
	u := auth.GetUserFromContext(c)
	return Powers{ChannelsAll: u.Can(auth.PermChannelsAll), MeetingsAll: u.Can(auth.PermMeetingsAll)}
}

func (h *handler) conversations(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	out, err := h.s.Conversations(c.Request.Context(), org, user, c.Query("kind"), c.Query("sort"), powers(c))
	if err != nil {
		httpx.Error(c, err, "Could not load what you sent in conversations.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (h *handler) conversationLink(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	inline := c.Query("inline") == "1" || c.Query("inline") == "true"
	out, err := h.s.ConversationLink(c.Request.Context(), org, user, c.Param("kind"), id, inline)
	if err != nil {
		httpx.Error(c, err, "Could not open that file.")
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, out)
}

func (h *handler) save(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	var body struct {
		Source   SaveSource `json:"source"`
		ParentID uuid.UUID  `json:"parentId"`
	}
	if !bind(c, &body) {
		return
	}
	out, err := h.s.Save(c.Request.Context(), org, user, body.Source, body.ParentID, powers(c))
	if err != nil {
		httpx.Error(c, err, "Could not save it to Drive.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

type sendBody struct {
	ItemIDs    []uuid.UUID `json:"itemIds"`
	ChannelIDs []uuid.UUID `json:"channelIds"`
	Message    string      `json:"message"`
}

func (h *handler) send(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	var body sendBody
	if !bind(c, &body) {
		return
	}
	h.sendFiles(c, org, user, body)
}

func (h *handler) sendItem(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	var body sendBody
	if !bind(c, &body) {
		return
	}
	body.ItemIDs = []uuid.UUID{id}
	h.sendFiles(c, org, user, body)
}

func (h *handler) sendFiles(c *gin.Context, org, user uuid.UUID, body sendBody) {
	out, err := h.s.Send(c.Request.Context(), org, user, body.ItemIDs, body.ChannelIDs, body.Message, powers(c))
	if err != nil {
		httpx.Error(c, err, "Could not send that.")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"messages": out})
}

func (h *handler) attachItem(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	var body struct {
		TaskID uuid.UUID `json:"taskId"`
	}
	if !bind(c, &body) {
		return
	}
	out, err := h.s.Attach(c.Request.Context(), org, user, id, body.TaskID)
	if err != nil {
		httpx.Error(c, err, "Could not attach that.")
		return
	}
	c.JSON(http.StatusCreated, out)
}
