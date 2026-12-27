package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/teamup/teamup/internal/audit"
	"github.com/teamup/teamup/internal/httpx"
	"github.com/teamup/teamup/internal/mail"
	apperrors "github.com/teamup/teamup/pkg/errors"
)

// The recovery email (mail stage 9, .scratch/mail/spec.md section 9).
//
// Somebody who signs in with a work address keeps users.email as their
// personal, recovery, email, where password reset links go. Changing it is
// the one way users.email changes: the person gives their current password
// (or an administrator asks on their behalf), a link goes to the new email,
// and nothing changes until it is opened. The old email is told at once,
// with a link that stops the change, and again once it is made. The new one
// is never an address on TeamUp Mail nor anybody else's email, so getting
// back in never depends on TeamUp's own mail server or on another person.
//
// For somebody without a mailbox the same email is also their sign-in
// address, so changing it moves that too; for 30 days the old one, with the
// right password, is told the new one, as an old work address is.

// RecoveryLinkValidFor is how long the link to confirm a new recovery email works.
const RecoveryLinkValidFor = 24 * time.Hour

// previousSignInFor is how long an old sign-in email still names the new one.
const previousSignInFor = 30 * 24 * time.Hour

// recoveryLinksAllowed is how many links one person is sent in resetRequestWindow.
const recoveryLinksAllowed = 3

// Sentences the screens and the tests share.
const (
	SentenceRecoveryNotYours   = "Only people who sign in with a work address can change their recovery email."
	SentenceRecoveryOnMail     = "Enter a personal email, not an address on TeamUp Mail."
	SentenceRecoveryTaken      = "Somebody else already uses that email."
	SentenceRecoverySame       = "That is your recovery email already."
	SentenceRecoveryNoMail     = "Mail is not set up, so the new email cannot be confirmed. Ask an administrator."
	SentenceRecoveryNotAnEmail = "Enter an email address."
	SentenceWrongPassword      = "Your current password is not correct."
	SentenceRecoveryStopped    = "The change was stopped. Your recovery email stays as it was."
)

// SentenceRecoverySent is the answer once the link is on its way.
func SentenceRecoverySent(email string) string {
	return fmt.Sprintf("Open the link we sent to %s to finish.", email)
}

// SentenceRecoveryTooMany refuses a fourth link within the hour, saying when.
func SentenceRecoveryTooMany(wait time.Duration) string {
	minutes := int((wait + time.Minute - 1) / time.Minute)
	if minutes <= 1 {
		return "You asked for 3 links in the last hour. Try again in a minute."
	}
	return fmt.Sprintf("You asked for 3 links in the last hour. Try again in %d minutes.", minutes)
}

// ErrRecoveryLinkInvalid is a link that is unknown, used, replaced, stopped or out of date.
var ErrRecoveryLinkInvalid = apperrors.New(apperrors.CodeBadRequest,
	"This link has expired or has already been used. Ask for a new one.")

// RecoveryMailer writes the recovery email's messages; *mail.Service is one.
// The reset mailer is asked for it, so an installation without it cannot
// change recovery emails at all rather than change them unconfirmed.
type RecoveryMailer interface {
	RecoveryConfirmMessage(orgName, name, newEmail, token string, validFor time.Duration, signInToo bool) mail.Message
	RecoveryRequestedMessage(orgName, name, oldEmail, newMasked, cancelToken string, signInToo bool) mail.Message
	RecoveryChangedMessage(orgName, name, oldEmail, newMasked string, signInToo bool) mail.Message
}

// MaskEmail shows enough of an address for its owner to know it, and not
// enough for anybody else to write to it: o***@example.com.
func MaskEmail(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" {
		return "***"
	}
	r := []rune(local)
	return string(r[0]) + "***@" + domain
}

// querier is the pool or a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// checkRecoveryEmail refuses an email that may not be userID's recovery
// email: one on TeamUp Mail (on one of the organization's proved mail
// domains, any live or reserved address on the server, or somebody's old
// sign-in email still naming their new one), or anybody else's email in
// any organization on the server.
func checkRecoveryEmail(ctx context.Context, q querier, orgID, userID uuid.UUID, email string) error {
	lower := strings.ToLower(email)
	_, domain, _ := strings.Cut(lower, "@")
	var onMail, taken bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM mail_domains WHERE org_id = $1 AND name = $2 AND verified_at IS NOT NULL AND removed_at IS NULL)
		    OR EXISTS (SELECT 1 FROM mail_addresses WHERE address = $3 AND released_at IS NULL),
		       EXISTS (SELECT 1 FROM users WHERE id <> $4 AND deleted_at IS NULL AND LOWER(email) = $3)
		    OR EXISTS (SELECT 1 FROM previous_sign_in_emails WHERE user_id <> $4 AND email = $3 AND until > NOW())`,
		orgID, domain, lower, userID).Scan(&onMail, &taken); err != nil {
		return fmt.Errorf("check the recovery email: %w", err)
	}
	if onMail {
		return apperrors.Field(apperrors.CodeValidation, "email", SentenceRecoveryOnMail)
	}
	if taken {
		return apperrors.Field(apperrors.CodeConflict, "email", SentenceRecoveryTaken)
	}
	return nil
}

// RequestRecoveryChange sends the link that makes newEmail userID's recovery
// email, once they have given their current password, and answers what to
// tell them. Nothing changes until the link is opened.
func (s *Service) RequestRecoveryChange(ctx context.Context, userID uuid.UUID, newEmail, password string) (string, error) {
	user, err := s.getUser(ctx, userID)
	if err != nil {
		return "", err
	}
	if !user.RecoveryEditable {
		return "", apperrors.New(apperrors.CodeForbidden, SentenceRecoveryNotYours)
	}
	if s.tooManyAccountFailures(ctx, user.ID) {
		return "", apperrors.New(apperrors.CodeRateLimited, "Too many wrong passwords for this account. Try again in 15 minutes.")
	}
	if err := s.VerifyPassword(user, password); err != nil {
		s.recordAccountFailure(ctx, user.ID)
		return "", apperrors.New(apperrors.CodeUnauthorized, SentenceWrongPassword)
	}
	s.clearAccountFailures(ctx, user.ID)
	return s.requestRecovery(ctx, user, newEmail, user.ID)
}

// RequestRecoveryChangeFor is an administrator asking, for somebody else,
// for the link that makes newEmail their recovery email, as turning
// mailboxes on asks of everybody whose email is on TeamUp Mail (owner
// decision, 27 December 2026). The person still confirms by the link, and
// their old email is told.
func (s *Service) RequestRecoveryChangeFor(ctx context.Context, actor, userID uuid.UUID, newEmail string) (string, error) {
	user, err := s.getUser(ctx, userID)
	if err != nil {
		return "", err
	}
	if !user.RecoveryEditable {
		return "", apperrors.New(apperrors.CodeForbidden, "Only people who sign in with a work address, or whose email is on TeamUp Mail, have a recovery email to change.")
	}
	return s.requestRecovery(ctx, user, newEmail, actor)
}

func (s *Service) requestRecovery(ctx context.Context, user *User, newEmail string, actor uuid.UUID) (string, error) {
	newEmail = strings.TrimSpace(newEmail)
	if parsed, err := netmail.ParseAddress(newEmail); err != nil || parsed.Address != newEmail || len(newEmail) > 255 {
		return "", apperrors.Field(apperrors.CodeValidation, "email", SentenceRecoveryNotAnEmail)
	}
	newEmail = strings.ToLower(newEmail)
	if strings.EqualFold(newEmail, user.Email) {
		return "", apperrors.Field(apperrors.CodeValidation, "email", SentenceRecoverySame)
	}
	if err := checkRecoveryEmail(ctx, s.db, user.OrgID, user.ID, newEmail); err != nil {
		return "", err
	}
	writer, ok := s.resetMailer.(RecoveryMailer)
	if s.resetMailer == nil || !ok || !s.resetMailer.Configured(ctx, user.OrgID) {
		return "", apperrors.New(apperrors.CodeConflict, SentenceRecoveryNoMail)
	}
	if allowed, wait := s.allowRecoveryRequest(ctx, user.ID); !allowed {
		return "", apperrors.New(apperrors.CodeRateLimited, SentenceRecoveryTooMany(wait))
	}

	token, err := newToken()
	if err != nil {
		return "", err
	}
	cancel, err := newToken()
	if err != nil {
		return "", err
	}
	signInToo := strings.EqualFold(user.SignInEmail, user.Email)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Only the newest request works.
	if _, err := tx.Exec(ctx, `UPDATE recovery_email_changes SET used_at = NOW() WHERE user_id = $1 AND used_at IS NULL`, user.ID); err != nil {
		return "", fmt.Errorf("retire old recovery links: %w", err)
	}
	var by *uuid.UUID
	if actor != uuid.Nil {
		by = &actor
	}
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO recovery_email_changes (user_id, old_email, new_email, token_hash, cancel_token_hash, requested_by, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW() + $7::interval) RETURNING id`,
		user.ID, user.Email, newEmail, tokenHash(token), tokenHash(cancel), by,
		fmt.Sprintf("%d seconds", int(RecoveryLinkValidFor.Seconds()))).Scan(&id); err != nil {
		return "", fmt.Errorf("store recovery link: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	orgName := s.orgName(ctx, user.OrgID)
	msg := writer.RecoveryConfirmMessage(orgName, user.Name, newEmail, token, RecoveryLinkValidFor, signInToo)
	if err := s.resetMailer.Send(ctx, user.OrgID, msg); err != nil {
		s.resetLog().Warn().Err(err).Str("user_id", user.ID.String()).Msg("could not email a recovery email link")
		// A link that never arrived is no use to anybody.
		_, _ = s.db.Exec(ctx, `UPDATE recovery_email_changes SET used_at = NOW() WHERE id = $1`, id)
		return "", apperrors.New(apperrors.CodeUnavailable, "The link could not be sent. Try again in a minute.")
	}
	// The old email hears of it now, with a way to stop it, so a change
	// somebody else asked for never goes through unseen.
	told := writer.RecoveryRequestedMessage(orgName, user.Name, user.Email, MaskEmail(newEmail), cancel, signInToo)
	s.inBackground(func(ctx context.Context) {
		if err := s.resetMailer.Send(ctx, user.OrgID, told); err != nil {
			s.resetLog().Warn().Err(err).Str("user_id", user.ID.String()).Msg("could not tell the old recovery email of a change asked for")
		}
	})
	return SentenceRecoverySent(newEmail), nil
}

func newToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("make a token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// allowRecoveryRequest counts one more link for this person and says whether
// it is within the limit, and if not how long until it is.
func (s *Service) allowRecoveryRequest(ctx context.Context, userID uuid.UUID) (bool, time.Duration) {
	key := "recovery:" + userID.String()
	if s.redis == nil {
		s.resets.mu.Lock()
		defer s.resets.mu.Unlock()
		if s.resets.local == nil {
			s.resets.local = map[string][]time.Time{}
		}
		var keep []time.Time
		for _, at := range s.resets.local[key] {
			if time.Since(at) < resetRequestWindow {
				keep = append(keep, at)
			}
		}
		if len(keep) >= recoveryLinksAllowed {
			s.resets.local[key] = keep
			return false, resetRequestWindow - time.Since(keep[0])
		}
		s.resets.local[key] = append(keep, time.Now())
		return true, 0
	}
	pipe := s.redis.TxPipeline()
	n := pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, resetRequestWindow)
	ttl := pipe.TTL(ctx, key)
	if _, err := pipe.Exec(ctx); err != nil {
		return true, 0
	}
	if n.Val() > recoveryLinksAllowed {
		return false, ttl.Val()
	}
	return true, 0
}

// ConfirmRecoveryChange makes the new email of a working link the person's
// recovery email, once, and answers it and whether their sign-in address
// moved with it. Every other session of theirs ends (owner decision, 27
// December 2026); keepSession, the session the link was opened in when it
// is theirs, stays. Reset links asked for before go too, and the old email
// is told.
func (s *Service) ConfirmRecoveryChange(ctx context.Context, token, keepSession string) (string, bool, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userID, orgID uuid.UUID
	var newEmail, oldEmail, name string
	var signInToo bool
	// FOR UPDATE: two uses of one link at once, and only the first wins.
	err = tx.QueryRow(ctx, `
		SELECT u.id, u.org_id, rc.new_email, u.email, u.name, `+mail.WorkAddressSQL("u.id")+` IS NULL
		FROM recovery_email_changes rc JOIN users u ON u.id = rc.user_id
		WHERE rc.token_hash = $1 AND rc.used_at IS NULL AND rc.expires_at > NOW()
		  AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
		FOR UPDATE OF rc`, tokenHash(token)).Scan(&userID, &orgID, &newEmail, &oldEmail, &name, &signInToo)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, ErrRecoveryLinkInvalid
	}
	if err != nil {
		return "", false, fmt.Errorf("check recovery link: %w", err)
	}
	// What was true when the link was asked for may not be now.
	if err := checkRecoveryEmail(ctx, tx, orgID, userID, newEmail); err != nil {
		return "", false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET email = $2, updated_at = NOW() WHERE id = $1`, userID, newEmail); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return "", false, apperrors.Field(apperrors.CodeConflict, "email", SentenceRecoveryTaken)
		}
		return "", false, fmt.Errorf("store the recovery email: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE recovery_email_changes SET used_at = NOW() WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return "", false, fmt.Errorf("retire recovery links: %w", err)
	}
	// A reset link sent to the old email (a welcome's too) would let it in.
	if _, err := tx.Exec(ctx, `UPDATE password_resets SET used_at = NOW() WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return "", false, fmt.Errorf("retire reset links: %w", err)
	}
	if signInToo {
		if _, err := tx.Exec(ctx, `
			INSERT INTO previous_sign_in_emails (user_id, email, until) VALUES ($1, LOWER($2), NOW() + $3::interval)`,
			userID, oldEmail, fmt.Sprintf("%d seconds", int(previousSignInFor.Seconds()))); err != nil {
			return "", false, fmt.Errorf("keep the old sign-in email: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE refresh_tokens SET revoked_at = NOW()
		WHERE user_id = $1 AND revoked_at IS NULL AND session_id <> $2`, userID, keepSession); err != nil {
		return "", false, fmt.Errorf("end the other sessions: %w", err)
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: userID, Action: "user.recovery_email_changed",
		ResourceType: "user", ResourceID: &userID,
		Old: map[string]string{"email": oldEmail}, New: map[string]any{"email": newEmail, "signIn": signInToo}}); err != nil {
		return "", false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", false, err
	}
	s.resetLog().Info().Str("user_id", userID.String()).Msg("recovery email changed with an emailed link")
	s.sessionsEnded(userID.String())

	if writer, ok := s.resetMailer.(RecoveryMailer); ok {
		orgName := s.orgName(ctx, orgID)
		s.inBackground(func(ctx context.Context) {
			if err := s.resetMailer.Send(ctx, orgID, writer.RecoveryChangedMessage(orgName, name, oldEmail, MaskEmail(newEmail), signInToo)); err != nil {
				s.resetLog().Warn().Err(err).Str("user_id", userID.String()).Msg("could not email the old recovery email")
			}
		})
	}
	return newEmail, signInToo, nil
}

// CancelRecoveryChange stops the change the old email was told of, with the
// link in that message, while it has not been made.
func (s *Service) CancelRecoveryChange(ctx context.Context, cancelToken string) error {
	var userID, orgID uuid.UUID
	var newEmail string
	err := s.db.QueryRow(ctx, `
		UPDATE recovery_email_changes rc SET used_at = NOW(), cancelled_at = NOW()
		FROM users u
		WHERE u.id = rc.user_id AND rc.cancel_token_hash = $1 AND rc.used_at IS NULL AND rc.expires_at > NOW()
		RETURNING rc.user_id, u.org_id, rc.new_email`, tokenHash(cancelToken)).Scan(&userID, &orgID, &newEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrRecoveryLinkInvalid
	}
	if err != nil {
		return fmt.Errorf("stop the recovery change: %w", err)
	}
	return audit.Write(ctx, s.db, audit.Entry{OrgID: orgID, ActorID: userID, Action: "user.recovery_email_change_stopped",
		ResourceType: "user", ResourceID: &userID, Old: map[string]string{"email": newEmail}})
}

// ChangeRecoveryEmail is POST /api/auth/recovery-email.
func (h *Handler) ChangeRecoveryEmail(c *gin.Context) {
	userID, err := uuid.Parse(GetUserFromContext(c).UserID)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	var req struct {
		Email    string `json:"email" binding:"required,max=255"`
		Password string `json:"password" binding:"required,max=1024"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	message, err := h.service.RequestRecoveryChange(c.Request.Context(), userID, req.Email, req.Password)
	if err != nil {
		httpx.Error(c, err, "Could not change your recovery email.")
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"message": message})
}

// ConfirmRecoveryEmail is POST /api/auth/recovery-email/confirm. It needs no
// session: the link may be opened on another device. Opened where the
// person is signed in, that session stays and every other one ends.
func (h *Handler) ConfirmRecoveryEmail(c *gin.Context) {
	var req struct {
		Token string `json:"token" binding:"required,max=128"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Error(c, ErrRecoveryLinkInvalid, "")
		return
	}
	keep := ""
	if token := accessTokenFrom(c); token != "" {
		if claims, err := h.service.ValidateAccessToken(c.Request.Context(), token); err == nil {
			keep = claims.SessionID
		}
	}
	email, signIn, err := h.service.ConfirmRecoveryChange(c.Request.Context(), req.Token, keep)
	if err != nil {
		httpx.Error(c, err, "Could not change your recovery email.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"email": email, "signInChanged": signIn})
}

// CancelRecoveryEmail is POST /api/auth/recovery-email/cancel, the "this
// was not me" link sent to the old email. It needs no session.
func (h *Handler) CancelRecoveryEmail(c *gin.Context) {
	var req struct {
		Token string `json:"token" binding:"required,max=128"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Error(c, ErrRecoveryLinkInvalid, "")
		return
	}
	if err := h.service.CancelRecoveryChange(c.Request.Context(), req.Token); err != nil {
		httpx.Error(c, err, "Could not stop the change.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": SentenceRecoveryStopped})
}

// SetMemberRecoveryEmail is POST /api/users/:id/recovery-email: an
// administrator asks, for somebody in their organization, for the link that
// makes a new email their recovery email. Only the owner does it for an owner.
func (h *Handler) SetMemberRecoveryEmail(c *gin.Context) {
	caller := GetUserFromContext(c)
	actor, err1 := uuid.Parse(caller.UserID)
	orgID, err2 := uuid.Parse(caller.OrgID)
	if err1 != nil || err2 != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid session"})
		return
	}
	if !caller.Can(PermMembers) {
		c.JSON(http.StatusForbidden, gin.H{"error": "Only people who manage members can change somebody's recovery email."})
		return
	}
	userID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "That person was not found."})
		return
	}
	if userID == actor {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Change your own recovery email from Settings."})
		return
	}
	target, err := h.service.getUser(c.Request.Context(), userID)
	if err != nil || target.OrgID != orgID {
		c.JSON(http.StatusNotFound, gin.H{"error": "That person was not found."})
		return
	}
	for _, r := range target.Roles {
		if r == "owner" && !caller.IsOwner() {
			c.JSON(http.StatusForbidden, gin.H{"error": "Only the owner can change the owner's recovery email."})
			return
		}
	}
	var req struct {
		Email string `json:"email" binding:"required,max=255"`
	}
	if !httpx.Bind(c, &req) {
		return
	}
	message, err := h.service.RequestRecoveryChangeFor(c.Request.Context(), actor, userID, req.Email)
	if err != nil {
		httpx.Error(c, err, "Could not change their recovery email.")
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"message": message})
}

// RegisterMemberRoutes mounts the administrator's recovery email route on
// rg (/api, behind the session middleware).
func RegisterMemberRoutes(rg *gin.RouterGroup, service *Service) {
	h := NewHandler(service)
	rg.POST("/users/:id/recovery-email", h.SetMemberRecoveryEmail)
}
