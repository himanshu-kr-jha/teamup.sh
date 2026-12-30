package mailimport

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/mailsetup"
)

// RegisterRoutes mounts the import routes on rg (/api, behind the session
// middleware), under /mail/imports.
func RegisterRoutes(rg *gin.RouterGroup, s *Service) {
	h := &handler{s: s}
	g := rg.Group("/mail/imports")
	g.Use(h.installed)
	g.POST("", h.start)
	g.POST("/uploads", h.startUpload)
	g.POST("/uploads/:id/complete", h.finishUpload)
	g.GET("", h.list)
	g.GET("/:id", h.get)
	g.GET("/:id/problems", h.problems)
	g.POST("/:id/cancel", h.cancel)
	g.POST("/:id/resume", h.resume)
	g.POST("/:id/catch-up", h.catchUp)
}

type handler struct{ s *Service }

func (h *handler) installed(c *gin.Context) {
	if !h.s.Installed() {
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": mailsetup.SentenceNotInstalled, "installed": false})
		return
	}
	c.Next()
}

// caller is who asks: their organization, themselves and whether they hold
// mail.manage.
func caller(c *gin.Context) (org, user uuid.UUID, manage, ok bool) {
	u := auth.GetUserFromContext(c)
	org, err1 := uuid.Parse(u.OrgID)
	user, err2 := uuid.Parse(u.UserID)
	if err1 != nil || err2 != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Sign in first."})
		return uuid.Nil, uuid.Nil, false, false
	}
	return org, user, u.Can(auth.PermMail), true
}

func importID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": SentenceNotFound})
		return uuid.Nil, false
	}
	return id, true
}

func (h *handler) start(c *gin.Context) {
	org, user, manage, ok := caller(c)
	if !ok {
		return
	}
	var req StartRequest
	if !httpx.Bind(c, &req) {
		return
	}
	im, err := h.s.Start(c.Request.Context(), org, user, manage, req)
	if err != nil {
		httpx.Error(c, err, "Could not start copying the old mail.")
		return
	}
	if req.DryRun {
		c.JSON(http.StatusOK, im)
		return
	}
	c.JSON(http.StatusCreated, im)
}

type uploadBody struct {
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
}

// startUpload starts the resumable upload of a file to bring in; its parts
// go up through the generic multipart routes.
func (h *handler) startUpload(c *gin.Context) {
	org, user, _, ok := caller(c)
	if !ok {
		return
	}
	var body uploadBody
	if !httpx.Bind(c, &body) {
		return
	}
	up, err := h.s.StartFileUpload(c.Request.Context(), org, user, body.Filename, body.Size)
	if err != nil {
		httpx.Error(c, err, "Could not start the upload.")
		return
	}
	c.JSON(http.StatusCreated, up)
}

func (h *handler) finishUpload(c *gin.Context) {
	org, user, _, ok := caller(c)
	if !ok {
		return
	}
	id, ok := importID(c)
	if !ok {
		return
	}
	f, err := h.s.FinishFileUpload(c.Request.Context(), org, user, id)
	if err != nil {
		httpx.Error(c, err, "Could not finish the upload.")
		return
	}
	c.JSON(http.StatusOK, f)
}

func (h *handler) list(c *gin.Context) {
	org, user, manage, ok := caller(c)
	if !ok {
		return
	}
	list, err := h.s.List(c.Request.Context(), org, user, manage)
	if err != nil {
		httpx.Error(c, err, "Could not list the imports.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"imports": list})
}

func (h *handler) get(c *gin.Context) {
	org, user, manage, ok := caller(c)
	if !ok {
		return
	}
	id, ok := importID(c)
	if !ok {
		return
	}
	im, err := h.s.Get(c.Request.Context(), org, user, manage, id)
	if err != nil {
		httpx.Error(c, err, "Could not read the import.")
		return
	}
	c.JSON(http.StatusOK, im)
}

func (h *handler) problems(c *gin.Context) {
	org, user, manage, ok := caller(c)
	if !ok {
		return
	}
	id, ok := importID(c)
	if !ok {
		return
	}
	list, err := h.s.Problems(c.Request.Context(), org, user, manage, id)
	if err != nil {
		httpx.Error(c, err, "Could not list the messages not copied.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"problems": list})
}

func (h *handler) cancel(c *gin.Context) {
	org, user, manage, ok := caller(c)
	if !ok {
		return
	}
	id, ok := importID(c)
	if !ok {
		return
	}
	im, err := h.s.Cancel(c.Request.Context(), org, user, manage, id)
	if err != nil {
		httpx.Error(c, err, "Could not cancel the import.")
		return
	}
	c.JSON(http.StatusOK, im)
}

type resumeBody struct {
	Password string `json:"password"`
}

func (h *handler) resume(c *gin.Context) {
	org, user, manage, ok := caller(c)
	if !ok {
		return
	}
	id, ok := importID(c)
	if !ok {
		return
	}
	var body resumeBody
	if c.Request.ContentLength != 0 && !httpx.Bind(c, &body) {
		return
	}
	im, err := h.s.Resume(c.Request.Context(), org, user, manage, id, body.Password)
	if err != nil {
		httpx.Error(c, err, "Could not resume the import.")
		return
	}
	c.JSON(http.StatusOK, im)
}

func (h *handler) catchUp(c *gin.Context) {
	org, user, manage, ok := caller(c)
	if !ok {
		return
	}
	id, ok := importID(c)
	if !ok {
		return
	}
	im, err := h.s.CatchUp(c.Request.Context(), org, user, manage, id)
	if err != nil {
		httpx.Error(c, err, "Could not catch up the import.")
		return
	}
	c.JSON(http.StatusOK, im)
}
