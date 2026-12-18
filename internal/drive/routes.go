package drive

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
)

// RegisterRoutes mounts Drive's routes under /drive on the group it is given
// (/api, behind the session middleware, in production). Every one answers
// 401 without a session.
func RegisterRoutes(rg *gin.RouterGroup, s *Service) {
	h := &handler{s: s}
	g := rg.Group("/drive")
	g.GET("/spaces", h.spaces)
	g.GET("/folders/:id", h.folder)
	g.POST("/folders", h.createFolder)
	g.GET("/items/:id", h.item)
	g.PATCH("/items/:id", h.rename)
	g.GET("/items/:id/link", h.link)
	g.GET("/items/:id/sharing", h.sharing)
	g.PUT("/items/:id/sharing", h.setSharing)
	g.GET("/shared", h.shared)
	g.POST("/items/move", h.move)
	g.POST("/items/trash", h.trash)
	g.POST("/items/restore", h.restore)
	g.POST("/items/delete-forever", h.deleteForever)
	g.POST("/uploads", h.askUpload)
	g.POST("/uploads/:id/complete", h.completeUpload)
	g.DELETE("/uploads/:id", h.discardUpload)
	g.GET("/trash", h.trashList)
	g.POST("/trash/empty", h.emptyTrash)
}

type handler struct{ s *Service }

// caller is the organization and person from the session, the only place
// either is taken from.
func caller(c *gin.Context) (orgID, userID uuid.UUID, ok bool) {
	user := auth.GetUserFromContext(c)
	orgID, err := uuid.Parse(user.OrgID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Sign in to use Drive."})
		return uuid.Nil, uuid.Nil, false
	}
	userID, err = uuid.Parse(user.UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Sign in to use Drive."})
		return uuid.Nil, uuid.Nil, false
	}
	return orgID, userID, true
}

// idParam is the route's id; anything that is not one is a thing nobody can see.
func idParam(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Not found."})
		return uuid.Nil, false
	}
	return id, true
}

func bind(c *gin.Context, v any) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "That request was not understood."})
		return false
	}
	return true
}

type idsBody struct {
	IDs []uuid.UUID `json:"ids"`
}

func (h *handler) spaces(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	out, err := h.s.Spaces(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not open Drive.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) folder(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	out, err := h.s.Folder(c.Request.Context(), org, user, id)
	if err != nil {
		httpx.Error(c, err, "Could not load this folder.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) item(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	out, err := h.s.ItemPage(c.Request.Context(), org, user, id)
	if err != nil {
		httpx.Error(c, err, "Could not open that.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) createFolder(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	var body struct {
		ParentID uuid.UUID `json:"parentId"`
		Name     string    `json:"name"`
	}
	if !bind(c, &body) {
		return
	}
	out, err := h.s.CreateFolder(c.Request.Context(), org, user, body.ParentID, body.Name)
	if err != nil {
		httpx.Error(c, err, "Could not make the folder.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) rename(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !bind(c, &body) {
		return
	}
	out, err := h.s.Rename(c.Request.Context(), org, user, id, body.Name)
	if err != nil {
		httpx.Error(c, err, "Could not rename it.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) link(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	inline := c.Query("inline") == "1" || c.Query("inline") == "true"
	out, err := h.s.LinkTo(c.Request.Context(), org, user, id, inline)
	if err != nil {
		httpx.Error(c, err, "Could not open that file.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) move(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	var body struct {
		IDs      []uuid.UUID `json:"ids"`
		ParentID uuid.UUID   `json:"parentId"`
	}
	if !bind(c, &body) {
		return
	}
	out, err := h.s.Move(c.Request.Context(), org, user, body.IDs, body.ParentID)
	if err != nil {
		httpx.Error(c, err, "Could not move that.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (h *handler) trash(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	var body idsBody
	if !bind(c, &body) {
		return
	}
	if err := h.s.Trash(c.Request.Context(), org, user, body.IDs); err != nil {
		httpx.Error(c, err, "Could not move that to the trash.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Moved to trash."})
}

func (h *handler) restore(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	var body idsBody
	if !bind(c, &body) {
		return
	}
	out, err := h.s.Restore(c.Request.Context(), org, user, body.IDs)
	if err != nil {
		httpx.Error(c, err, "Could not restore that.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (h *handler) deleteForever(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	var body idsBody
	if !bind(c, &body) {
		return
	}
	if err := h.s.DeleteForever(c.Request.Context(), org, user, body.IDs); err != nil {
		httpx.Error(c, err, "Could not delete that forever.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Deleted forever."})
}

func (h *handler) askUpload(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	var body struct {
		ParentID    uuid.UUID `json:"parentId"`
		Filename    string    `json:"filename"`
		Size        int64     `json:"size"`
		ContentType string    `json:"contentType"`
	}
	if !bind(c, &body) {
		return
	}
	out, err := h.s.AskUpload(c.Request.Context(), org, user, body.ParentID, body.Filename, body.Size, body.ContentType)
	if err != nil {
		httpx.Error(c, err, "Could not start the upload.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) completeUpload(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	out, err := h.s.CompleteUpload(c.Request.Context(), org, user, id)
	if err != nil {
		httpx.Error(c, err, "Could not finish the upload.")
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (h *handler) discardUpload(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	if err := h.s.DiscardUpload(c.Request.Context(), org, user, id); err != nil {
		httpx.Error(c, err, "Could not cancel the upload.")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handler) trashList(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	out, err := h.s.TrashList(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not load the trash.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (h *handler) emptyTrash(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	n, err := h.s.EmptyTrash(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not empty the trash.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": n})
}

func (h *handler) sharing(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	out, err := h.s.Sharing(c.Request.Context(), org, user, id)
	if err != nil {
		httpx.Error(c, err, "Could not load who has access.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) setSharing(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	var body struct {
		Grants     []GrantInput `json:"grants"`
		LinkAccess *string      `json:"linkAccess"`
	}
	if !bind(c, &body) {
		return
	}
	out, err := h.s.SetSharing(c.Request.Context(), org, user, id, body.Grants, body.LinkAccess)
	if err != nil {
		httpx.Error(c, err, "Could not save who has access.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) shared(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	out, err := h.s.SharedWithMe(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not load what was shared with you.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}
