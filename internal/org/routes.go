package org

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/teamup/teamup/internal/auth"
	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/mail"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Mailer posts a message on the organization's behalf. An interface so the
// handler can be built without one, which is what an installation with no mail
// server amounts to.
type Mailer interface {
	Send(ctx context.Context, orgID uuid.UUID, msg mail.Message) error
	// WelcomeMessage goes to email and names signIn, the address they sign in with.
	WelcomeMessage(orgName, name, email, signIn, temporaryPassword string) mail.Message
	Configured(ctx context.Context, orgID uuid.UUID) bool
	SendTest(ctx context.Context, orgID uuid.UUID, to string) error
}

// WorkWelcomer writes the welcome of a member who signs in with a work
// address (mail stage 9); *mail.Service is one. A Mailer without it sends
// the welcome of before.
type WorkWelcomer interface {
	WorkWelcomeMessage(orgName, name, personal, work, token string, validFor time.Duration) mail.Message
}

// PasswordLinks makes the link a welcome carries to choose a first
// password with; *auth.Service is one.
type PasswordLinks interface {
	SetPasswordLink(ctx context.Context, userID uuid.UUID, validFor time.Duration) (string, error)
}

type Handler struct {
	service *Service
	mailer  Mailer
	links   PasswordLinks
	logger  zerolog.Logger
	// writeTimeout is how long the server lets a handler take to answer.
	writeTimeout time.Duration
}

// defaultWriteTimeout is the server's own WriteTimeout, assumed when the
// handler is not told otherwise.
const defaultWriteTimeout = 30 * time.Second

func NewHandler(service *Service) *Handler {
	return &Handler{service: service, writeTimeout: defaultWriteTimeout}
}

// SetWriteTimeout tells the handler how long the server gives it to answer, so
// the bulk import can size its work from that rather than from a copy of the
// number.
func (h *Handler) SetWriteTimeout(d time.Duration) {
	if d > 0 {
		h.writeTimeout = d
	}
}

// SetMailer wires outgoing mail. Without it nothing is posted and the
// administrator passes credentials on themselves.
func (h *Handler) SetMailer(m Mailer) { h.mailer = m }

// SetPasswordLinks lets the welcome of somebody who signs in with a work
// address carry a link to choose their password instead of a password.
func (h *Handler) SetPasswordLinks(l PasswordLinks) { h.links = l }

// SetLogger wires real logging for the paths that only warn.
func (h *Handler) SetLogger(l zerolog.Logger) { h.logger = l }

func RegisterRoutes(rg *gin.RouterGroup, service *Service, options ...func(*Handler)) {
	h := NewHandler(service)
	for _, option := range options {
		option(h)
	}

	rg.GET("/org", h.GetOrganization)
	rg.PATCH("/org", h.require(auth.PermOrgSettings), h.UpdateOrganization)

	rg.GET("/org/mail", h.require(auth.PermOrgSettings), h.GetMailSettings)
	rg.PUT("/org/mail", h.require(auth.PermOrgSettings), h.UpdateMailSettings)
	rg.POST("/org/mail/test", h.require(auth.PermOrgSettings), h.TestMailSettings)

	rg.PUT("/org/branding", h.require(auth.PermOrgSettings), h.UpdateBranding)

	rg.GET("/org/call-backgrounds", h.ListCallBackgrounds)
	rg.GET("/org/call-backgrounds/:theme", h.GetCallBackground)
	rg.PUT("/org/call-backgrounds/:theme", h.require(auth.PermOrgSettings), h.SetCallBackground)
	rg.DELETE("/org/call-backgrounds/:theme", h.require(auth.PermOrgSettings), h.RemoveCallBackground)
	rg.POST("/org/call-pictures", h.require(auth.PermOrgSettings), h.AddCallPicture)
	rg.PUT("/org/call-pictures/order", h.require(auth.PermOrgSettings), h.OrderCallPictures)
	rg.GET("/org/call-pictures/:id", h.GetCallPicture)
	rg.GET("/org/call-pictures/:id/thumb", h.GetCallPictureThumb)
	rg.PATCH("/org/call-pictures/:id", h.require(auth.PermOrgSettings), h.RenameCallPicture)
	rg.DELETE("/org/call-pictures/:id", h.require(auth.PermOrgSettings), h.RemoveCallPicture)

	rg.GET("/users", h.ListUsers)
	rg.POST("/users", h.require(auth.PermMembers), h.AddMember)
	rg.POST("/users/import", h.require(auth.PermMembers), h.ImportMembers)
	rg.GET("/users/:id", h.GetUser)
	rg.GET("/users/:id/avatar", h.GetAvatar)
	rg.PUT("/users/:id/avatar", h.SetAvatar)
	rg.DELETE("/users/:id/avatar", h.RemoveAvatar)
	rg.PATCH("/users/:id", h.UpdateUser)
	rg.DELETE("/users/:id", h.require(auth.PermMembers), h.DeleteUser)
	// What deactivating somebody would do with their Drive files, for whoever
	// may deactivate them.
	rg.GET("/users/:id/handover", h.require(auth.PermMembers), h.UserHandover)
	rg.POST("/users/:id/reset-password", h.require(auth.PermMembers), h.ResetPassword)

	rg.GET("/roles", h.ListRoles)
	rg.GET("/permissions", h.ListPermissions)
	rg.POST("/roles", h.require(auth.PermRoles), h.CreateRole)
	rg.PATCH("/roles/:id", h.require(auth.PermRoles), h.UpdateRole)
	rg.DELETE("/roles/:id", h.require(auth.PermRoles), h.DeleteRole)
	rg.POST("/users/:id/roles", h.require(auth.PermRoles), h.AssignRole)
	rg.DELETE("/users/:id/roles/:roleId", h.require(auth.PermRoles), h.RemoveRole)

	rg.GET("/teams", h.ListTeams)
	// Opening and moving a team are not gated here, because the gate depends
	// on what the request asks for — which parent, which manager — and has to
	// be applied to the same tree the write lands in. The service decides,
	// inside the transaction that does the write; see Actor.
	rg.POST("/teams", h.CreateTeam)
	rg.PATCH("/teams/:id", h.UpdateTeam)
	// Deleting stays an administrator's, deliberately. DeleteTeam grafts the
	// children onto the deleted team's parent, so a lead deleting the top of
	// their own subtree would push everything below it up to a team they do
	// not run — the same giving-away that moving out refuses, reached by
	// another route.
	rg.DELETE("/teams/:id", h.require(auth.PermTeams), h.DeleteTeam)
	// What deleting the team would do with its Drive folder, for whoever may
	// delete it.
	rg.GET("/teams/:id/folder-handover", h.require(auth.PermTeams), h.FolderHandover)
	rg.GET("/teams/:id/members", h.ListTeamMembers)
	// Deciding who is on a team belongs to whoever runs it, as well as to the
	// organization's administrators.
	rg.POST("/teams/:id/members", h.requireTeamManager, h.AddTeamMember)
	rg.DELETE("/teams/:id/members/:userId", h.requireTeamManager, h.RemoveTeamMember)
}

// requireTeamManager admits the organization's administrators and the person
// who runs this particular team. A manager needs to be able to put somebody on
// their own team without being given the run of the organization.
func (h *Handler) requireTeamManager(c *gin.Context) {
	if auth.GetUserFromContext(c).Can(auth.PermTeams) {
		return
	}
	orgID, ok := callerOrg(c)
	if !ok {
		c.Abort()
		return
	}
	teamID, ok := pathUUID(c, "id")
	if !ok {
		c.Abort()
		return
	}
	userID, err := uuid.Parse(auth.GetUserFromContext(c).UserID)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}

	manages, err := h.service.ManagesTeam(c.Request.Context(), orgID, teamID, userID)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "failed to check team access"})
		return
	}
	if !manages {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
			"error": "you do not manage this team",
		})
		return
	}
}

// require admits whoever holds a permission through their roles.
func (h *Handler) require(perm string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !auth.GetUserFromContext(c).Can(perm) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "your role does not allow this"})
			return
		}
		c.Next()
	}
}

// callerActor says who is asking and whether they administer the organization,
// for the handlers whose authority the service settles rather than a piece of
// middleware.
func callerActor(c *gin.Context) (Actor, bool) {
	user := auth.GetUserFromContext(c)
	userID, err := uuid.Parse(user.UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return Actor{}, false
	}
	return Actor{UserID: userID, IsAdmin: user.Can(auth.PermTeams)}, true
}

// callerOrg resolves the organization every request is scoped to.
func callerOrg(c *gin.Context) (uuid.UUID, bool) {
	user := auth.GetUserFromContext(c)
	orgID, err := uuid.Parse(user.OrgID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return uuid.Nil, false
	}
	return orgID, true
}

func pathUUID(c *gin.Context, param string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(param))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid " + param})
		return uuid.Nil, false
	}
	return id, true
}

// ── Organization ──────────────────────────────────────────────────────────

func (h *Handler) GetOrganization(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	org, err := h.service.GetOrganization(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "failed to load organization")
		return
	}
	c.JSON(http.StatusOK, org)
}

func (h *Handler) UpdateOrganization(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	var req struct {
		Name     *string                `json:"name"`
		LogoURL  *string                `json:"logoUrl"`
		Settings map[string]interface{} `json:"settings"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	org, err := h.service.UpdateOrganization(c.Request.Context(), orgID, req.Name, req.LogoURL, req.Settings)
	if err != nil {
		httpx.Error(c, err, "failed to update organization")
		return
	}
	c.JSON(http.StatusOK, org)
}

// ── Users ─────────────────────────────────────────────────────────────────

func (h *Handler) ListUsers(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	users, err := h.service.ListUsers(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "failed to list users")
		return
	}
	c.JSON(http.StatusOK, gin.H{"users": users})
}

// AddMember creates an account for a colleague and returns the generated
// password once. There was previously no way to add anybody at all.
func (h *Handler) AddMember(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	var req struct {
		Name  string `json:"name" binding:"required"`
		Email string `json:"email" binding:"required,email"`
		Role  string `json:"role" binding:"omitempty"`
		// WorkLocalPart is the work address the Add member dialog proposed,
		// perhaps edited, while mailboxes are on (mail stage 9).
		WorkLocalPart string `json:"workLocalPart" binding:"omitempty,max=64"`
	}
	if !httpx.Bind(c, &req) {
		return
	}

	ctx := c.Request.Context()
	// Nobody gives a new member a role that can do more than they can.
	if err := h.service.RoleNameWithin(ctx, orgID, req.Role, auth.GetUserFromContext(c).Held()); err != nil {
		httpx.Error(c, err, "failed to add member")
		return
	}
	member, temporaryPassword, err := h.service.AddMemberAs(ctx, orgID, req.Name, req.Email, req.Role, req.WorkLocalPart)
	if err != nil {
		httpx.Error(c, err, "failed to add member")
		return
	}

	// Post them their details. Best effort and reported back either way: an
	// installation with no mail server is a supported setup, and the password
	// is on screen regardless.
	problem := h.sendWelcome(ctx, orgID, member, temporaryPassword)

	// The only time this password is ever visible: it is stored hashed and
	// cannot be recovered.
	c.JSON(http.StatusCreated, gin.H{
		"user":              member,
		"temporaryPassword": temporaryPassword,
		"emailed":           problem == "",
		"mailProblem":       problem,
		"workAddress":       member.WorkAddress,
	})
}

// maxImportBytes bounds what will be read off the wire. maxImportRows already
// caps the people; this caps the file, so a malformed upload cannot be
// streamed into memory forever. 200 rows of name, email, role and team is a
// few tens of kilobytes, so a megabyte is generous.
const maxImportBytes = 1 << 20

// ImportMembers creates accounts for a whole CSV at once and reports what
// happened to each row. Adding fifty colleagues by hand meant repeating the
// add-member dialog forty-nine times and copying forty-nine passwords out of
// it one at a time.
//
// A row that fails is reported in the response, not raised as an error: the
// batch is deliberately not all-or-nothing, because one mistyped address must
// not cost the other forty-nine accounts.
func (h *Handler) ImportMembers(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}

	var file string
	// A CSV posted as a file body, which is what curl and a spreadsheet export
	// produce, and the same thing wrapped in JSON, which is what the browser
	// sends after reading the file.
	if strings.HasPrefix(c.ContentType(), "text/csv") {
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxImportBytes))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "could not read the uploaded file"})
			return
		}
		file = string(raw)
	} else {
		var req struct {
			CSV string `json:"csv" binding:"required"`
		}
		if !httpx.Bind(c, &req) {
			return
		}
		if len(req.CSV) > maxImportBytes {
			c.JSON(http.StatusBadRequest, gin.H{"error": "that file is too large"})
			return
		}
		file = req.CSV
	}

	// The response has to arrive before the server's WriteTimeout, or the
	// administrator never sees the passwords of accounts that exist. The rows
	// get half of it, and the welcome emails run until 80%.
	started := time.Now()
	rowsCtx, cancelRows := context.WithTimeout(c.Request.Context(), h.writeTimeout/2)
	defer cancelRows()
	outcomes, err := h.service.ImportMembers(rowsCtx, orgID, auth.GetUserFromContext(c).Held(), file)
	if err != nil {
		httpx.Error(c, err, "failed to import members")
		return
	}

	created, reissued := 0, 0
	for _, o := range outcomes {
		switch o.Status {
		case ImportCreated:
			created++
		case ImportReissued:
			reissued++
		}
	}

	mailCtx, cancelMail := context.WithDeadline(c.Request.Context(), started.Add(h.writeTimeout*8/10))
	defer cancelMail()

	// Everybody created gets their details by email too. A server that fails once
	// is not tried for the rest, so a broken one costs one timeout and not fifty.
	mailProblem := ""
	for i := range outcomes {
		o := &outcomes[i]
		if (o.Status != ImportCreated && o.Status != ImportReissued) || o.UserID == nil || mailProblem != "" {
			continue
		}
		problem := h.sendWelcome(mailCtx, orgID, &User{ID: *o.UserID, Name: o.Name, Email: o.Email}, o.TemporaryPassword)
		if problem != "" {
			mailProblem = problem
			continue
		}
		o.Emailed = true
	}

	// The passwords are in here and nowhere else: they are stored hashed and
	// cannot be recovered, so this response is the administrator's only copy.
	c.JSON(http.StatusOK, gin.H{
		"outcomes":    outcomes,
		"created":     created,
		"reissued":    reissued,
		"failed":      len(outcomes) - created - reissued,
		"mailProblem": mailProblem,
	})
}

// MailNotConfigured is the reason given when no mail server has been set up.
const MailNotConfigured = "not_configured"

// sendWelcome posts a new member their sign-in details, and says why not when it
// did not: MailNotConfigured, or what went wrong, for the administrator to read.
// Never fails the request: the account exists either way, and the administrator
// can pass the password on by hand.
func (h *Handler) sendWelcome(ctx context.Context, orgID uuid.UUID, member *User, temporaryPassword string) string {
	if h.mailer == nil {
		return MailNotConfigured
	}
	organization, err := h.service.GetOrganization(ctx, orgID)
	if err != nil {
		h.logger.Warn().Err(err).Msg("could not load the organization to write a welcome email")
		return "the organization could not be read"
	}
	// The address they sign in with: their work address while mailboxes are
	// on (mail stage 9). An imported member's outcome carries none: read it.
	if member.WorkAddress == nil {
		if fresh, err := h.service.GetUser(ctx, member.ID); err == nil {
			member.WorkAddress = fresh.WorkAddress
		}
	}
	signIn := member.Email
	if member.WorkAddress != nil {
		signIn = *member.WorkAddress
	}
	msg := h.mailer.WelcomeMessage(organization.Name, member.Name, member.Email, signIn, temporaryPassword)
	// Somebody who signs in with a work address is told it at their personal
	// email, with a link to choose their password rather than a password.
	if work, ok := h.workWelcome(ctx, organization.Name, member); ok {
		msg = work
	}
	if err := h.mailer.Send(ctx, orgID, msg); err != nil {
		if errors.Is(err, mail.ErrNotConfigured) {
			h.logger.Info().Msg("no mail server configured; the new member's password was not posted")
			return MailNotConfigured
		}
		// The detail goes to the log only. The administrator typed the host and
		// port, so the server's own words would let them probe what answers there.
		h.logger.Warn().Err(err).Msg("could not post the new member's password")
		return mail.Problem(err)
	}
	return ""
}

// workWelcome is the welcome of a member who signs in with a work address,
// and false for anybody else or when it cannot be written.
func (h *Handler) workWelcome(ctx context.Context, orgName string, member *User) (mail.Message, bool) {
	writer, ok := h.mailer.(WorkWelcomer)
	if !ok || h.links == nil {
		return mail.Message{}, false
	}
	work := member.WorkAddress
	if work == nil || strings.EqualFold(*work, member.Email) {
		return mail.Message{}, false
	}
	token, err := h.links.SetPasswordLink(ctx, member.ID, mail.SetPasswordLinkValidFor)
	if err != nil {
		h.logger.Warn().Err(err).Msg("could not make the new member's set-password link; their welcome carries the password")
		return mail.Message{}, false
	}
	return writer.WorkWelcomeMessage(orgName, member.Name, member.Email, *work, token, mail.SetPasswordLinkValidFor), true
}

// mailSettingsView is the mail server as an administrator sees it. The password
// is never sent back, only whether one is saved.
type mailSettingsView struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	From        string `json:"from"`
	PasswordSet bool   `json:"passwordSet"`
	Configured  bool   `json:"configured"`
}

func viewOf(s mail.Settings) mailSettingsView {
	return mailSettingsView{Host: s.Host, Port: s.Port, User: s.User, From: s.From,
		PasswordSet: s.Pass != "", Configured: s.Host != "" && s.From != ""}
}

func (h *Handler) savedMail(c *gin.Context, orgID uuid.UUID) (mail.Settings, bool) {
	var saved mail.Settings
	if err := h.service.GetConfigInto(c.Request.Context(), orgID, "smtp", &saved); err != nil && !errors.Is(err, apperrors.ErrNotFound) {
		httpx.Error(c, err, "failed to read the mail settings")
		return saved, false
	}
	return saved, true
}

// GetMailSettings is the mail server new members' details are sent through.
func (h *Handler) GetMailSettings(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	saved, ok := h.savedMail(c, orgID)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, viewOf(saved))
}

// UpdateMailSettings saves the mail server. A blank password keeps the saved one,
// so the form never has to show it; clearing the username clears it too.
func (h *Handler) UpdateMailSettings(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	var req struct {
		Host     string `json:"host"`
		Port     int    `json:"port"`
		User     string `json:"user"`
		Password string `json:"password"`
		From     string `json:"from"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	saved, ok := h.savedMail(c, orgID)
	if !ok {
		return
	}
	next := mail.Settings{Host: strings.TrimSpace(req.Host), Port: req.Port, User: strings.TrimSpace(req.User),
		Pass: req.Password, From: strings.TrimSpace(req.From)}
	// The saved password is only kept for the same server and account: changed
	// to another host, it would be handed to that host at the next email.
	if next.Pass == "" && next.Host == saved.Host && next.User == saved.User {
		next.Pass = saved.Pass
	}
	if next.User == "" {
		next.Pass = ""
	}
	if err := next.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := h.service.SetConfig(c.Request.Context(), orgID, "smtp", next, true); err != nil {
		httpx.Error(c, err, "failed to save the mail settings")
		return
	}
	c.JSON(http.StatusOK, viewOf(next))
}

// TestMailSettings sends a test message to whoever asked, with the saved settings.
// The mail server refusing is the answer to the question, not a failure of this
// request, so it comes back as sent false with a fixed sentence saying what kind
// of failure it was. The server's own words are logged rather than returned,
// because the host and port are the administrator's to choose, and a detailed
// answer would make this a tool for probing the network.
func (h *Handler) TestMailSettings(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	if h.mailer == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "this server cannot send mail"})
		return
	}
	callerID, err := uuid.Parse(auth.GetUserFromContext(c).UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
		return
	}
	caller, err := h.service.GetUser(c.Request.Context(), callerID)
	if err != nil {
		httpx.Error(c, err, "failed to read who is asking")
		return
	}
	if err := h.mailer.SendTest(c.Request.Context(), orgID, caller.Email); err != nil {
		if errors.Is(err, mail.ErrNotConfigured) {
			c.JSON(http.StatusConflict, gin.H{"error": "Save the mail server's settings first."})
			return
		}
		h.logger.Warn().Err(err).Msg("the test email was not sent")
		c.JSON(http.StatusOK, gin.H{"sent": false, "sentTo": caller.Email, "problem": mail.Problem(err)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"sent": true, "sentTo": caller.Email})
}

func (h *Handler) GetUser(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	userID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	u, err := h.service.GetUser(c.Request.Context(), userID)
	// Scoped deliberately: a user from another organization is "not found"
	// rather than forbidden, so ids cannot be probed.
	if err != nil || u.OrgID != orgID {
		httpx.Error(c, apperrors.ErrNotFound, "user not found")
		return
	}
	c.JSON(http.StatusOK, u)
}

func (h *Handler) UpdateUser(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	userID, ok := pathUUID(c, "id")
	if !ok {
		return
	}

	caller := auth.GetUserFromContext(c)
	if caller.UserID != userID.String() {
		if !caller.Can(auth.PermMembers) {
			c.JSON(http.StatusForbidden, gin.H{"error": "you may only edit your own profile"})
			return
		}
		if err := h.service.MayActOn(c.Request.Context(), orgID, userID, caller.Held()); err != nil {
			httpx.Error(c, err, "failed to update user")
			return
		}
	}

	var req struct {
		Name      *string `json:"name"`
		AvatarURL *string `json:"avatarUrl"`
		JobTitle  *string `json:"jobTitle"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	if req.AvatarURL != nil && !validAvatarURL(*req.AvatarURL) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "a picture address must be an https:// link, or the picture uploaded here"})
		return
	}
	u, err := h.service.UpdateUser(c.Request.Context(), orgID, userID, req.Name, req.AvatarURL, req.JobTitle)
	if err != nil {
		httpx.Error(c, err, "failed to update user")
		return
	}
	c.JSON(http.StatusOK, u)
}

func (h *Handler) DeleteUser(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	userID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	caller := auth.GetUserFromContext(c)
	if caller.UserID == userID.String() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "you cannot deactivate your own account"})
		return
	}
	if err := h.service.MayActOn(c.Request.Context(), orgID, userID, caller.Held()); err != nil {
		httpx.Error(c, err, "failed to deactivate user")
		return
	}
	actor, ok := callerActor(c)
	if !ok {
		return
	}
	// Their Drive files go to filesTo, or by default to their nearest manager,
	// or with none to the person deactivating them.
	filesTo, err := ParseFilesTo(c.Query("filesTo"))
	if err != nil {
		httpx.Error(c, err, "failed to deactivate user")
		return
	}
	// Their mail is forwarded, kept or stopped as ?mail= says, read-only for
	// ?mailTo= or by default for the Drive files' receiver (stage 8).
	mail, err := ParseMailChoice(c.Query("mail"), c.Query("mailTo"))
	if err != nil {
		httpx.Error(c, err, "failed to deactivate user")
		return
	}
	if err := h.service.DeactivateUserWithChoices(c.Request.Context(), orgID, userID, actor.UserID, filesTo, mail); err != nil {
		httpx.Error(c, err, "failed to deactivate user")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deactivated"})
}

// UserHandover answers what deactivating somebody would hand over from their
// Drive, to whom by default, and who could receive it.
func (h *Handler) UserHandover(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	userID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	actor, ok := callerActor(c)
	if !ok {
		return
	}
	out, err := h.service.UserHandover(c.Request.Context(), orgID, userID, actor.UserID)
	if err != nil {
		httpx.Error(c, err, "failed to read their Drive files")
		return
	}
	c.JSON(http.StatusOK, out)
}

// ResetPassword is how somebody gets back in after forgetting their password.
// The response is the only time the new password is ever visible.
func (h *Handler) ResetPassword(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	userID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	caller := auth.GetUserFromContext(c)
	// Changing your own password proves you know the current one; this would
	// let a borrowed administrator session skip that.
	if caller.UserID == userID.String() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "change your own password from Settings"})
		return
	}
	if err := h.service.MayActOn(c.Request.Context(), orgID, userID, caller.Held()); err != nil {
		httpx.Error(c, err, "failed to reset password")
		return
	}
	temporaryPassword, err := h.service.ResetMemberPassword(c.Request.Context(), orgID, userID, caller.IsOwner())
	if err != nil {
		httpx.Error(c, err, "failed to reset password")
		return
	}
	c.JSON(http.StatusOK, gin.H{"temporaryPassword": temporaryPassword})
}

// ── Roles ─────────────────────────────────────────────────────────────────

func (h *Handler) ListRoles(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	roles, err := h.service.ListRoles(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "failed to list roles")
		return
	}
	c.JSON(http.StatusOK, gin.H{"roles": roles})
}

// ListPermissions is every permission a role can have, for the Roles screen.
func (h *Handler) ListPermissions(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"permissions": auth.Catalog})
}

func (h *Handler) CreateRole(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	var req struct {
		Name        string   `json:"name" binding:"required"`
		Description string   `json:"description"`
		Permissions []string `json:"permissions"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	role, err := h.service.CreateRole(c.Request.Context(), orgID, req.Name, req.Description, req.Permissions, auth.GetUserFromContext(c).Held())
	if err != nil {
		httpx.Error(c, err, "failed to create role")
		return
	}
	c.JSON(http.StatusCreated, role)
}

func (h *Handler) UpdateRole(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	roleID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Name        *string  `json:"name"`
		Description *string  `json:"description"`
		Permissions []string `json:"permissions"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	role, err := h.service.UpdateRole(c.Request.Context(), orgID, roleID, req.Name, req.Description, req.Permissions, auth.GetUserFromContext(c).Held())
	if err != nil {
		httpx.Error(c, err, "failed to update role")
		return
	}
	c.JSON(http.StatusOK, role)
}

func (h *Handler) DeleteRole(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	roleID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	if err := h.service.DeleteRole(c.Request.Context(), orgID, roleID, auth.GetUserFromContext(c).Held()); err != nil {
		httpx.Error(c, err, "failed to delete role")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

func (h *Handler) AssignRole(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	userID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		RoleID string `json:"roleId" binding:"required,uuid"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	roleID, err := uuid.Parse(req.RoleID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid roleId"})
		return
	}

	caller := auth.GetUserFromContext(c)
	assigner, _ := uuid.Parse(caller.UserID)

	if err := h.service.AssignRole(c.Request.Context(), orgID, userID, roleID, assigner, caller.Held()); err != nil {
		httpx.Error(c, err, "failed to assign role")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "role assigned"})
}

func (h *Handler) RemoveRole(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	userID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	roleID, ok := pathUUID(c, "roleId")
	if !ok {
		return
	}
	if err := h.service.RemoveRole(c.Request.Context(), orgID, userID, roleID, auth.GetUserFromContext(c).Held()); err != nil {
		httpx.Error(c, err, "failed to remove role")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "role removed"})
}

// ── Teams ─────────────────────────────────────────────────────────────────

func (h *Handler) ListTeams(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	teams, err := h.service.ListTeams(c.Request.Context(), orgID)
	if err != nil {
		httpx.Error(c, err, "failed to list teams")
		return
	}
	c.JSON(http.StatusOK, gin.H{"teams": teams})
}

func (h *Handler) CreateTeam(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	actor, ok := callerActor(c)
	if !ok {
		return
	}
	var req struct {
		Name        string  `json:"name" binding:"required"`
		Description string  `json:"description"`
		ParentID    *string `json:"parentId"`
		ManagerID   *string `json:"managerId"`
	}
	if !httpx.Bind(c, &req) {
		return
	}

	parentID, err := optionalUUID(req.ParentID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid parentId"})
		return
	}
	managerID, err := optionalUUID(req.ManagerID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid managerId"})
		return
	}

	team, err := h.service.CreateTeam(c.Request.Context(), orgID, actor, req.Name, req.Description, parentID, managerID)
	if err != nil {
		httpx.Error(c, err, "failed to create team")
		return
	}
	c.JSON(http.StatusCreated, team)
}

func optionalUUID(s *string) (*uuid.UUID, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

// parentFromJSON reads the parentId a caller actually sent. null and "" both
// mean "make this a root" — null because it is the obvious way to say it in
// JSON, and "" because that is what an unset <select> submits.
func parentFromJSON(raw json.RawMessage) (*uuid.UUID, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "null" {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	return optionalUUID(&s)
}

func (h *Handler) UpdateTeam(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	teamID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	actor, ok := callerActor(c)
	if !ok {
		return
	}
	var req struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		ManagerID   *string `json:"managerId"`
		// Raw, because *string cannot tell `{"parentId": null}` from a body
		// that never mentioned parentId - and those mean opposite things here:
		// the first lifts the team to the top level, the second leaves it where
		// it is. A plain RawMessage, not a pointer: encoding/json leaves a
		// pointer nil on null without calling the unmarshaler, so null would
		// read as "not sent". A RawMessage keeps the literal null instead.
		ParentID json.RawMessage `json:"parentId"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	managerID, err := optionalUUID(req.ManagerID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid managerId"})
		return
	}
	// Distinguish "parentId was not mentioned" from "parentId was cleared":
	// only the second should move the team to the top level.
	var parentRef **uuid.UUID
	if len(req.ParentID) > 0 {
		parentID, err := parentFromJSON(req.ParentID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid parentId"})
			return
		}
		parentRef = &parentID
	}

	team, err := h.service.UpdateTeam(c.Request.Context(), orgID, teamID, actor, req.Name, req.Description, managerID, parentRef)
	if err != nil {
		httpx.Error(c, err, "failed to update team")
		return
	}
	c.JSON(http.StatusOK, team)
}

func (h *Handler) DeleteTeam(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	teamID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	actor, ok := callerActor(c)
	if !ok {
		return
	}
	// The team's Drive folder goes to folderTo, or by default to the team's
	// manager, or with none to the person deleting it.
	folderTo, err := ParseReceiver(c.Query("folderTo"))
	if err != nil {
		httpx.Error(c, err, "failed to delete team")
		return
	}
	if err := h.service.DeleteTeamHandingOver(c.Request.Context(), orgID, teamID, actor.UserID, folderTo); err != nil {
		httpx.Error(c, err, "failed to delete team")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// FolderHandover answers what deleting the team would hand over from its
// Drive folder, and to whom by default.
func (h *Handler) FolderHandover(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	teamID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	actor, ok := callerActor(c)
	if !ok {
		return
	}
	out, err := h.service.FolderHandover(c.Request.Context(), orgID, teamID, actor.UserID)
	if err != nil {
		httpx.Error(c, err, "failed to read the team's folder")
		return
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) ListTeamMembers(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	teamID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	members, err := h.service.ListTeamMembers(c.Request.Context(), orgID, teamID)
	if err != nil {
		httpx.Error(c, err, "failed to list team members")
		return
	}
	c.JSON(http.StatusOK, gin.H{"users": members})
}

func (h *Handler) AddTeamMember(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	teamID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	var req struct {
		UserID string `json:"userId" binding:"required,uuid"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	userID, err := uuid.Parse(req.UserID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid userId"})
		return
	}
	actor, ok := callerActor(c)
	if !ok {
		return
	}
	if err := h.service.AddTeamMemberAs(c.Request.Context(), orgID, teamID, actor, userID); err != nil {
		httpx.Error(c, err, "failed to add member")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "member added"})
}

func (h *Handler) RemoveTeamMember(c *gin.Context) {
	orgID, ok := callerOrg(c)
	if !ok {
		return
	}
	teamID, ok := pathUUID(c, "id")
	if !ok {
		return
	}
	userID, ok := pathUUID(c, "userId")
	if !ok {
		return
	}
	if err := h.service.RemoveTeamMember(c.Request.Context(), orgID, teamID, userID); err != nil {
		httpx.Error(c, err, "failed to remove member")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "member removed"})
}
