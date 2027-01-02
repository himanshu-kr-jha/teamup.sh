package drive

import (
	"fmt"
	"net/http"
	"strings"
	"time"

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
	// Who is an editor of the organization folder is read from the session.
	g.Use(auth.CarrySession)
	g.GET("/spaces", h.spaces)
	g.GET("/folders/:id", h.folder)
	g.POST("/folders", h.createFolder)
	g.GET("/items/:id", h.item)
	g.PATCH("/items/:id", h.rename)
	g.GET("/items/:id/link", h.link)
	g.GET("/items/:id/sharing", h.sharing)
	g.PUT("/items/:id/sharing", h.setSharing)
	g.GET("/shared", h.shared)
	// The boards' places and details (migration 0120).
	g.GET("/recent", h.recent)
	g.GET("/starred", h.starred)
	g.PUT("/items/:id/star", h.star(true))
	g.DELETE("/items/:id/star", h.star(false))
	g.GET("/items/:id/activity", h.activity)
	g.POST("/items/move", h.move)
	g.POST("/items/trash", h.trash)
	g.POST("/items/restore", h.restore)
	g.POST("/items/delete-forever", h.deleteForever)
	g.POST("/uploads", h.askUpload)
	g.POST("/uploads/:id/complete", httpx.LongWrite(httpx.ScanDeadline), h.completeUpload)
	g.DELETE("/uploads/:id", h.discardUpload)
	g.GET("/trash", h.trashList)
	g.POST("/trash/empty", h.emptyTrash)
	g.GET("/search", h.search)
	g.POST("/folders/tree", h.makeTree)
	g.GET("/items/:id/zip", h.zipFolder)
	g.POST("/zip", h.zipSelection)
	// Drive and conversations (stage 6).
	g.GET("/conversations", h.conversations)
	g.GET("/conversations/:kind/:id/link", h.conversationLink)
	g.POST("/save", h.save)
	g.POST("/send", h.send)
	g.POST("/items/:id/send", h.sendItem)
	g.POST("/items/:id/attach", h.attachItem)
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

func (h *handler) search(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	out, err := h.s.Search(c.Request.Context(), org, user, c.Query("q"))
	if err != nil {
		httpx.Error(c, err, "Could not search Drive.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (h *handler) makeTree(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	var body Tree
	if !bind(c, &body) {
		return
	}
	out, err := h.s.MakeTree(c.Request.Context(), org, user, body)
	if err != nil {
		httpx.Error(c, err, "Could not make the folders.")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"folders": out})
}

func (h *handler) zipFolder(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	z, err := h.s.ZipFolder(c.Request.Context(), org, user, id)
	if err != nil {
		httpx.Error(c, err, "Could not download that folder.")
		return
	}
	h.sendZip(c, z)
}

// zipSelection takes the ids as JSON, or as a form's repeated "ids" field, so
// the page can save the zip by submitting a form and the browser streams it
// straight to disk instead of holding it in memory.
func (h *handler) zipSelection(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	var ids []uuid.UUID
	if c.ContentType() == "application/x-www-form-urlencoded" || c.ContentType() == "multipart/form-data" {
		for _, raw := range c.PostFormArray("ids") {
			id, err := uuid.Parse(raw)
			if err != nil {
				c.JSON(http.StatusNotFound, gin.H{"error": "Not found."})
				return
			}
			ids = append(ids, id)
		}
	} else {
		var body idsBody
		if !bind(c, &body) {
			return
		}
		ids = body.IDs
	}
	z, err := h.s.ZipSelection(c.Request.Context(), org, user, ids)
	if err != nil {
		httpx.Error(c, err, "Could not download those.")
		return
	}
	h.sendZip(c, z)
}

// sendZip streams a planned zip while holding one of the server's zip slots;
// with none free the answer is 429 and nothing is read.
func (h *handler) sendZip(c *gin.Context, z *Zip) {
	release, ok := h.s.TakeZipSlot()
	if !ok {
		httpx.Error(c, errZipBusy, "Another download is being prepared. Try again in a minute.")
		return
	}
	defer release()
	// A zip of a few gigabytes takes longer than the server's write timeout,
	// which is there for ordinary answers; this one streams for as long as
	// the bytes keep moving.
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})
	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", attachment(z.Filename))
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusOK)
	if err := h.s.WriteZip(c.Request.Context(), c.Writer, z); err != nil {
		// The answer has begun, so it can only stop short; the browser
		// sees a download that failed.
		h.s.logger.Warn().Err(err).Str("zip", z.Filename).Msg("a Drive zip stopped part way")
	}
}

// attachment is a Content-Disposition that saves the answer under name: a
// plain filename for every browser and, for a name that is not plain ASCII,
// the exact one in UTF-8 as RFC 6266 has it.
func attachment(name string) string {
	plain := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	if plain == name {
		return `attachment; filename="` + name + `"`
	}
	var enc strings.Builder
	for _, b := range []byte(name) {
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || strings.IndexByte("!#$&+-.^_`|~", b) >= 0 {
			enc.WriteByte(b)
		} else {
			fmt.Fprintf(&enc, "%%%02X", b)
		}
	}
	return `attachment; filename="` + plain + `"; filename*=UTF-8''` + enc.String()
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

func (h *handler) recent(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	out, err := h.s.Recent(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not load your recent files.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (h *handler) starred(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	out, err := h.s.Starred(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not load your starred files.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (h *handler) star(on bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		org, user, ok := caller(c)
		if !ok {
			return
		}
		id, ok := idParam(c)
		if !ok {
			return
		}
		if err := h.s.SetStar(c.Request.Context(), org, user, id, on); err != nil {
			httpx.Error(c, err, "Could not change the star.")
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func (h *handler) activity(c *gin.Context) {
	org, user, ok := caller(c)
	if !ok {
		return
	}
	id, ok := idParam(c)
	if !ok {
		return
	}
	out, err := h.s.Activity(c.Request.Context(), org, user, id)
	if err != nil {
		httpx.Error(c, err, "Could not load what happened to it.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"events": out})
}
