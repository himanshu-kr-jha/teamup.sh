package webmail

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/mailbox"
	"github.com/teamup/teamup/internal/mailsetup"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// RegisterRoutes mounts the mail screens' routes on rg (/api, behind the
// session middleware). Every one answers 404 on a server without the engine,
// and for a mailbox the caller may not open.
func RegisterRoutes(rg *gin.RouterGroup, s *Service) {
	h := &handler{s: s}
	g := rg.Group("/mail")
	// The session rides on the request's context, so Drive's checks (Drive
	// links, Attach from Drive) see the caller's permissions as Drive's own
	// routes do.
	g.Use(h.installed, auth.CarrySession)
	g.GET("/boxes", h.boxes)
	g.GET("/boxes/:box/threads", h.threads)
	g.GET("/boxes/:box/threads/:thread", h.thread)
	g.POST("/boxes/:box/messages/flags", h.flags)
	g.POST("/boxes/:box/messages/move", h.move)
	g.POST("/boxes/:box/messages/restore", h.restore)
	g.POST("/boxes/:box/trash/empty", h.emptyTrash)
	g.GET("/boxes/:box/messages/:id/attachments/:att", h.attachment)
	g.GET("/boxes/:box/messages/:id/raw", h.raw)
	g.POST("/boxes/:box/threads/:thread/handled", h.markHandled)
	g.PUT("/boxes/:box/watch", h.watch)
	g.GET("/unread", h.unread)
	g.GET("/prefs", h.getPrefs)
	g.PUT("/prefs", h.putPrefs)
	// Writing (stage 4).
	g.GET("/boxes/:box/compose", h.compose)
	g.POST("/boxes/:box/drafts", h.createDraft)
	g.GET("/boxes/:box/drafts/:id", h.getDraft)
	g.PUT("/boxes/:box/drafts/:id", h.replaceDraft)
	g.DELETE("/boxes/:box/drafts/:id", h.deleteDraft)
	g.POST("/boxes/:box/drafts/:id/send", h.sendDraft)
	// Send later (migration 0121).
	g.POST("/boxes/:box/drafts/:id/schedule", h.scheduleDraft)
	g.GET("/boxes/:box/scheduled", h.scheduled)
	g.DELETE("/boxes/:box/scheduled/:id", h.cancelScheduled)
	g.POST("/boxes/:box/scheduled/:id/send", h.sendScheduledNow)
	g.POST("/boxes/:box/uploads", h.upload)
	g.POST("/boxes/:box/uploads/drive", h.uploadFromDrive)
	g.GET("/contacts", h.contacts)
	g.GET("/signature", h.getSignature)
	g.PUT("/signature", h.putSignature)
	// Mail and the rest of TeamUp (stage 6).
	registerTogether(g, h)
	// Out of office (stage 6).
	g.GET("/me/out-of-office", h.getOutOfOffice)
	g.PUT("/me/out-of-office", h.putOutOfOffice)
	// Calendar invitations by mail (stage 7).
	g.GET("/invites/:id", h.getInvite)
	g.POST("/invites/:id/answer", h.answerInvite)
}

type handler struct{ s *Service }

func (h *handler) installed(c *gin.Context) {
	if !h.s.Installed() {
		mailsetup.AbortMailOff(c)
		return
	}
	c.Next()
}

func who(c *gin.Context) (org, user uuid.UUID, ok bool) {
	u := auth.GetUserFromContext(c)
	org, err1 := uuid.Parse(u.OrgID)
	user, err2 := uuid.Parse(u.UserID)
	if err1 != nil || err2 != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Sign in first."})
		return uuid.Nil, uuid.Nil, false
	}
	return org, user, true
}

// target is the caller and the mailbox the route names; a mailbox id that is
// not one answers 404 like one the caller may not open.
func target(c *gin.Context) (org, user, box uuid.UUID, ok bool) {
	org, user, ok = who(c)
	if !ok {
		return
	}
	box, err := uuid.Parse(c.Param("box"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": mailbox.SentenceMailboxNotFound})
		return org, user, uuid.Nil, false
	}
	return org, user, box, true
}

func flag(c *gin.Context, name string) bool {
	v := c.Query(name)
	return v == "1" || v == "true"
}

func (h *handler) boxes(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.Boxes(c.Request.Context(), org, user)
	if err != nil {
		fail(c, err, "Could not read your mail.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"boxes": out})
}

func (h *handler) threads(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	out, err := h.s.Threads(c.Request.Context(), org, user, box, c.Query("folder"), c.Query("q"), c.Query("before"))
	if err != nil {
		fail(c, err, "Could not read your mail.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) thread(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	out, err := h.s.Thread(c.Request.Context(), org, user, box, c.Param("thread"), ThreadOptions{
		Folder: c.Query("folder"), Peek: flag(c, "peek"), Pictures: flag(c, "pictures"),
	})
	if err != nil {
		fail(c, err, "Could not open that conversation.")
		return
	}
	c.JSON(http.StatusOK, out)
}

type flagsBody struct {
	Selection
	Read *bool `json:"read"`
}

func (h *handler) flags(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body flagsBody
	if !httpx.Bind(c, &body) {
		return
	}
	if body.Read == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Say whether to mark them read or unread."})
		return
	}
	n, err := h.s.SetRead(c.Request.Context(), org, user, box, body.Selection, *body.Read)
	if err != nil {
		fail(c, err, "Could not change those messages.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"changed": n})
}

type moveBody struct {
	Selection
	To string `json:"to"`
}

func (h *handler) move(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body moveBody
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.Move(c.Request.Context(), org, user, box, body.Selection, body.To)
	if err != nil {
		fail(c, err, "Could not move those messages.")
		return
	}
	c.JSON(http.StatusOK, out)
}

type restoreBody struct {
	Items []Previous `json:"items"`
}

func (h *handler) restore(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	var body restoreBody
	if !httpx.Bind(c, &body) {
		return
	}
	n, err := h.s.Restore(c.Request.Context(), org, user, box, body.Items)
	if err != nil {
		fail(c, err, "Could not put those messages back.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"restored": n})
}

func (h *handler) emptyTrash(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	n, err := h.s.EmptyTrash(c.Request.Context(), org, user, box)
	if err != nil {
		fail(c, err, "Could not empty the trash.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": n})
}

func (h *handler) attachment(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	f, err := h.s.Attachment(c.Request.Context(), org, user, box, c.Param("id"), c.Param("att"))
	if err != nil {
		fail(c, err, "Could not open that attachment.")
		return
	}
	send(c, f)
}

func (h *handler) raw(c *gin.Context) {
	org, user, box, ok := target(c)
	if !ok {
		return
	}
	f, err := h.s.Raw(c.Request.Context(), org, user, box, c.Param("id"))
	if err != nil {
		fail(c, err, "Could not download that message.")
		return
	}
	send(c, f)
}

// send streams a file: in place only when Inline says so, otherwise as a
// download under its own name.
func send(c *gin.Context, f *File) {
	defer func() { _ = f.Close() }()
	// A large attachment streams for as long as its bytes keep moving.
	_ = http.NewResponseController(c.Writer).SetWriteDeadline(time.Time{})
	disposition := "attachment"
	if f.Inline {
		disposition = "inline"
	}
	c.Header("Content-Type", f.Type)
	c.Header("Content-Disposition", contentDisposition(disposition, f.Name))
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	if !f.Inline {
		c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	if f.Size > 0 {
		c.Header("Content-Length", fmt.Sprint(f.Size))
	}
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, f.Body)
}

// contentDisposition names the file: a plain filename for every browser and,
// for a name that is not plain ASCII, the exact one in UTF-8 (RFC 6266).
func contentDisposition(kind, name string) string {
	plain := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			return '_'
		}
		return r
	}, name)
	if plain == name {
		return kind + `; filename="` + name + `"`
	}
	var enc strings.Builder
	for _, b := range []byte(name) {
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || strings.IndexByte("!#$&+-.^_`|~", b) >= 0 {
			enc.WriteByte(b)
		} else {
			fmt.Fprintf(&enc, "%%%02X", b)
		}
	}
	return kind + `; filename="` + plain + `"; filename*=UTF-8''` + enc.String()
}

func (h *handler) unread(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.Unread(c.Request.Context(), org, user)
	if err != nil {
		fail(c, err, "Could not count your unread mail.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) getPrefs(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	out, err := h.s.GetPrefs(c.Request.Context(), org, user)
	if err != nil {
		fail(c, err, "Could not read your mail settings.")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *handler) putPrefs(c *gin.Context) {
	org, user, ok := who(c)
	if !ok {
		return
	}
	var body PrefsChange
	if !httpx.Bind(c, &body) {
		return
	}
	out, err := h.s.SetPrefs(c.Request.Context(), org, user, body)
	if err != nil {
		fail(c, err, "Could not save your mail settings.")
		return
	}
	c.JSON(http.StatusOK, out)
}

// fail answers an error. An engine that cannot be reached is said in its
// own sentence, which httpx.Error would replace with the fallback, as it
// does for every answer of 500 and above.
func fail(c *gin.Context, err error, fallback string) {
	if apperrors.GetCode(err) == apperrors.CodeUnavailable {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": SentenceUnreachable})
		return
	}
	var r *Refusal
	if errors.As(err, &r) {
		body := gin.H{"error": r.Message}
		for k, v := range r.Details {
			body[k] = v
		}
		c.JSON(r.Status, body)
		return
	}
	httpx.Error(c, err, fallback)
}
