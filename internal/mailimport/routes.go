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
	g.POST("/bulk", h.manageOnly, h.bulk)

	// The organization's connections and the bulk copy's people (slice
	// 10d): mail.manage only.
	c := rg.Group("/mail/import")
	c.Use(h.installed, h.manageOnly)
	c.GET("/connections", h.connections)
	c.POST("/connections", h.addConnection)
	c.POST("/connections/:id/test", h.testConnection)
	c.DELETE("/connections/:id", h.removeConnection)
	c.GET("/people", h.people)

	x := rg.Group("/mail/exports")
	x.Use(h.exportsInstalled)
	x.POST("", h.startExport)
	x.GET("/mailboxes", h.accessHolder, h.exportMailboxes)
	x.GET("/log", h.accessHolder, h.exportLog)
	x.GET("", h.listExports)
	x.GET("/folders", h.exportFolders)
	x.GET("/:id", h.getExport)
	x.DELETE("/:id", h.deleteExport)
	x.GET("/:id/download", h.downloadExport)
}

// manageOnly refuses anybody without mail.manage.
func (h *handler) manageOnly(c *gin.Context) {
	if _, _, manage, ok := caller(c); !ok {
		c.Abort()
		return
	} else if !manage {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": SentenceConnectionOnly})
		return
	}
	c.Next()
}

func connectionID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": SentenceConnectionNotFound})
		return uuid.Nil, false
	}
	return id, true
}

func (h *handler) connections(c *gin.Context) {
	org, _, _, _ := caller(c)
	list, err := h.s.Connections(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not list the connections.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"connections": list})
}

func (h *handler) addConnection(c *gin.Context) {
	org, user, _, _ := caller(c)
	var req ConnectionRequest
	if !httpx.Bind(c, &req) {
		return
	}
	conn, err := h.s.AddConnection(c.Request.Context(), org, user, req)
	if err != nil {
		httpx.Error(c, err, "Could not add the connection.")
		return
	}
	c.JSON(http.StatusCreated, conn)
}

type testBody struct {
	Address string `json:"address"`
}

func (h *handler) testConnection(c *gin.Context) {
	org, user, _, _ := caller(c)
	id, ok := connectionID(c)
	if !ok {
		return
	}
	var body testBody
	if !httpx.Bind(c, &body) {
		return
	}
	check, err := h.s.TestConnection(c.Request.Context(), org, user, id, body.Address)
	if err != nil {
		httpx.Error(c, err, "Could not test the connection.")
		return
	}
	c.JSON(http.StatusOK, check)
}

func (h *handler) removeConnection(c *gin.Context) {
	org, user, _, _ := caller(c)
	id, ok := connectionID(c)
	if !ok {
		return
	}
	if err := h.s.RemoveConnection(c.Request.Context(), org, user, id); err != nil {
		httpx.Error(c, err, "Could not remove the connection.")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handler) people(c *gin.Context) {
	org, _, _, _ := caller(c)
	list, err := h.s.People(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not list the people.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"people": list})
}

func (h *handler) bulk(c *gin.Context) {
	org, user, _, _ := caller(c)
	var req BulkRequest
	if !httpx.Bind(c, &req) {
		return
	}
	list, err := h.s.Bulk(c.Request.Context(), org, user, req)
	if err != nil {
		httpx.Error(c, err, "Could not start copying the mail.")
		return
	}
	c.JSON(http.StatusCreated, gin.H{"imports": list})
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
	// ConnectionID is the organization's connection a copy through a
	// removed one reads through from now on (mail.manage only).
	ConnectionID *uuid.UUID `json:"connectionId"`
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
	im, err := h.s.Resume(c.Request.Context(), org, user, manage, id, body.Password, body.ConnectionID)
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

func (h *handler) exportsInstalled(c *gin.Context) {
	if !h.s.ExportsInstalled() {
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": mailsetup.SentenceNotInstalled, "installed": false})
		return
	}
	c.Next()
}

func (h *handler) startExport(c *gin.Context) {
	org, user, _, ok := caller(c)
	if !ok {
		return
	}
	var req ExportRequest
	if c.Request.ContentLength != 0 && !httpx.Bind(c, &req) {
		return
	}
	var ex *Export
	var err error
	switch req.Kind {
	case "", ExportKindOwn:
		ex, err = h.s.StartExport(c.Request.Context(), org, user, req)
	default:
		// Somebody else's mail: the permission first, so a person without
		// it learns nothing about the mailboxes or the reason.
		if !holdsAccess(c) {
			c.JSON(http.StatusForbidden, gin.H{"error": SentenceExportNeedsAccess})
			return
		}
		ex, err = h.s.StartAdminExport(c.Request.Context(), org, user, req)
	}
	if err != nil {
		httpx.Error(c, err, "Could not start putting your mail together.")
		return
	}
	c.JSON(http.StatusCreated, ex)
}

func (h *handler) exportFolders(c *gin.Context) {
	org, user, _, ok := caller(c)
	if !ok {
		return
	}
	list, err := h.s.ExportFolders(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not list your folders.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"folders": list})
}

func (h *handler) listExports(c *gin.Context) {
	org, user, _, ok := caller(c)
	if !ok {
		return
	}
	list, err := h.s.Exports(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not list your downloads.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"exports": list})
}

func exportID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": SentenceExportNotFound})
		return uuid.Nil, false
	}
	return id, true
}

func (h *handler) getExport(c *gin.Context) {
	org, user, _, ok := caller(c)
	if !ok {
		return
	}
	id, ok := exportID(c)
	if !ok {
		return
	}
	ex, err := h.s.GetExport(c.Request.Context(), org, user, id)
	if err != nil {
		httpx.Error(c, err, "Could not read the download.")
		return
	}
	c.JSON(http.StatusOK, ex)
}

func (h *handler) deleteExport(c *gin.Context) {
	org, user, _, ok := caller(c)
	if !ok {
		return
	}
	id, ok := exportID(c)
	if !ok {
		return
	}
	if err := h.s.DeleteExport(c.Request.Context(), org, user, id, holdsAccess(c)); err != nil {
		httpx.Error(c, err, "Could not delete the download.")
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *handler) downloadExport(c *gin.Context) {
	org, user, _, ok := caller(c)
	if !ok {
		return
	}
	id, ok := exportID(c)
	if !ok {
		return
	}
	link, err := h.s.ExportLink(c.Request.Context(), org, user, id, holdsAccess(c))
	if err != nil {
		httpx.Error(c, err, "Could not make a link to the download.")
		return
	}
	c.Header("Cache-Control", "no-store")
	if c.Query("as") == "link" {
		// The screen signs in with a header, which a redirect to the bucket
		// would not carry: it opens the link itself.
		c.JSON(http.StatusOK, gin.H{"url": link})
		return
	}
	c.Redirect(http.StatusFound, link)
}

// holdsAccess says whether the caller may read other people's mail (the
// owner holds every permission).
func holdsAccess(c *gin.Context) bool {
	return auth.GetUserFromContext(c).Can(auth.PermMailAccess)
}

func (h *handler) accessHolder(c *gin.Context) {
	if !holdsAccess(c) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": SentenceExportNeedsAccess})
		return
	}
	c.Next()
}

func (h *handler) exportMailboxes(c *gin.Context) {
	org, user, _, ok := caller(c)
	if !ok {
		return
	}
	list, err := h.s.ExportableMailboxes(c.Request.Context(), org, user)
	if err != nil {
		httpx.Error(c, err, "Could not list the mailboxes.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"mailboxes": list})
}

func (h *handler) exportLog(c *gin.Context) {
	org, _, _, ok := caller(c)
	if !ok {
		return
	}
	log, err := h.s.ExportTrail(c.Request.Context(), org)
	if err != nil {
		httpx.Error(c, err, "Could not read the record of downloads.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"log": log})
}
