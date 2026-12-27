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
// the one way users.email changes: it needs the current password, and takes
// effect only when the link sent to the new email is opened, so a stolen
// session cannot point somebody's way back in at another address; the old
// email is told. The new one is never an address on TeamUp Mail, so getting
// back in never depends on TeamUp's own mail server.

// RecoveryLinkValidFor is how long the link to confirm a new recovery email works.
const RecoveryLinkValidFor = 24 * time.Hour

// recoveryLinksAllowed is how many links one person is sent in resetRequestWindow.
const recoveryLinksAllowed = 3

// Sentences the screens and the tests share.
const (
	SentenceRecoveryNotYours   = "Only people who sign in with a work address can change their recovery email."
	SentenceRecoveryOnMail     = "Enter a personal email, not an address on TeamUp Mail."
	SentenceRecoveryTaken      = "Somebody in this organization already uses that email."
	SentenceRecoverySame       = "That is your recovery email already."
	SentenceRecoveryNoMail     = "Mail is not set up, so the new email cannot be confirmed. Ask an administrator."
	SentenceRecoveryNotAnEmail = "Enter an email address."
)

// SentenceRecoverySent is the answer once the link is on its way.
func SentenceRecoverySent(email string) string {
	return fmt.Sprintf("Open the link we sent to %s to finish.", email)
}

// ErrRecoveryLinkInvalid is a link that is unknown, used, replaced or out of date.
var ErrRecoveryLinkInvalid = apperrors.New(apperrors.CodeBadRequest,
	"This link has expired or has already been used. Ask for a new one.")

// RecoveryMailer writes the recovery email's messages; *mail.Service is one.
// The reset mailer is asked for it, so an installation without it cannot
// change recovery emails at all rather than change them unconfirmed.
type RecoveryMailer interface {
	RecoveryConfirmMessage(orgName, name, newEmail, token string, validFor time.Duration) mail.Message
	RecoveryChangedMessage(orgName, name, oldEmail, newEmail string) mail.Message
}

// querier is the pool or a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// checkRecoveryEmail refuses an email that may not be userID's recovery
// email: one on TeamUp Mail (on one of the organization's proved mail
// domains, or any live or reserved address on the server), or another
// person's email in the organization.
func checkRecoveryEmail(ctx context.Context, q querier, orgID, userID uuid.UUID, email string) error {
	lower := strings.ToLower(email)
	_, domain, _ := strings.Cut(lower, "@")
	var onMail, taken bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM mail_domains WHERE org_id = $1 AND name = $2 AND verified_at IS NOT NULL AND removed_at IS NULL)
		    OR EXISTS (SELECT 1 FROM mail_addresses WHERE address = $3 AND released_at IS NULL),
		       EXISTS (SELECT 1 FROM users WHERE org_id = $1 AND id <> $4 AND deleted_at IS NULL AND LOWER(email) = $3)`,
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
	if s.tooManyFailures(ctx, user.Email) {
		return "", apperrors.New(apperrors.CodeRateLimited, "too many wrong passwords for this account; try again in 15 minutes")
	}
	if err := s.VerifyPassword(user, password); err != nil {
		s.recordFailure(ctx, user.Email)
		return "", apperrors.New(apperrors.CodeUnauthorized, "your current password is not correct")
	}
	newEmail = strings.TrimSpace(newEmail)
	if parsed, err := netmail.ParseAddress(newEmail); err != nil || parsed.Address != newEmail || len(newEmail) > 255 {
		return "", apperrors.Field(apperrors.CodeValidation, "email", SentenceRecoveryNotAnEmail)
	}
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
	if !s.allowRecoveryRequest(ctx, user.ID) {
		return "", apperrors.New(apperrors.CodeRateLimited, "You asked for 3 links in the last hour. Try again later.")
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("make recovery token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Only the newest link works.
	if _, err := tx.Exec(ctx, `UPDATE recovery_email_changes SET used_at = NOW() WHERE user_id = $1 AND used_at IS NULL`, user.ID); err != nil {
		return "", fmt.Errorf("retire old recovery links: %w", err)
	}
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO recovery_email_changes (user_id, new_email, token_hash, expires_at)
		VALUES ($1, $2, $3, NOW() + $4::interval) RETURNING id`,
		user.ID, newEmail, tokenHash(token), fmt.Sprintf("%d seconds", int(RecoveryLinkValidFor.Seconds()))).Scan(&id); err != nil {
		return "", fmt.Errorf("store recovery link: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	msg := writer.RecoveryConfirmMessage(s.orgName(ctx, user.OrgID), user.Name, newEmail, token, RecoveryLinkValidFor)
	if err := s.resetMailer.Send(ctx, user.OrgID, msg); err != nil {
		s.resetLog().Warn().Err(err).Str("user_id", user.ID.String()).Msg("could not email a recovery email link")
		// A link that never arrived is no use to anybody.
		_, _ = s.db.Exec(ctx, `UPDATE recovery_email_changes SET used_at = NOW() WHERE id = $1`, id)
		return "", apperrors.New(apperrors.CodeUnavailable, "The link could not be sent. Try again in a minute.")
	}
	return SentenceRecoverySent(newEmail), nil
}

// allowRecoveryRequest counts one more link for this person and says
// whether it is within the limit, as reset links are counted.
func (s *Service) allowRecoveryRequest(ctx context.Context, userID uuid.UUID) bool {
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
		keep = append(keep, time.Now())
		s.resets.local[key] = keep
		return len(keep) <= recoveryLinksAllowed
	}
	pipe := s.redis.TxPipeline()
	n := pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, resetRequestWindow)
	if _, err := pipe.Exec(ctx); err != nil {
		return true
	}
	return n.Val() <= recoveryLinksAllowed
}

// ConfirmRecoveryChange makes the new email of a working link the person's
// recovery email, once, tells the old one, and answers the new one.
func (s *Service) ConfirmRecoveryChange(ctx context.Context, token string) (string, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userID, orgID uuid.UUID
	var newEmail, oldEmail, name string
	// FOR UPDATE: two uses of one link at once, and only the first wins.
	err = tx.QueryRow(ctx, `
		SELECT u.id, u.org_id, rc.new_email, u.email, u.name
		FROM recovery_email_changes rc JOIN users u ON u.id = rc.user_id
		WHERE rc.token_hash = $1 AND rc.used_at IS NULL AND rc.expires_at > NOW()
		  AND u.deleted_at IS NULL AND COALESCE(u.is_active, true)
		FOR UPDATE OF rc`, tokenHash(token)).Scan(&userID, &orgID, &newEmail, &oldEmail, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrRecoveryLinkInvalid
	}
	if err != nil {
		return "", fmt.Errorf("check recovery link: %w", err)
	}
	// What was true when the link was asked for may not be now.
	if err := checkRecoveryEmail(ctx, tx, orgID, userID, newEmail); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET email = $2, updated_at = NOW() WHERE id = $1`, userID, newEmail); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			return "", apperrors.Field(apperrors.CodeConflict, "email", SentenceRecoveryTaken)
		}
		return "", fmt.Errorf("store the recovery email: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE recovery_email_changes SET used_at = NOW() WHERE user_id = $1 AND used_at IS NULL`, userID); err != nil {
		return "", fmt.Errorf("retire recovery links: %w", err)
	}
	if err := audit.Write(ctx, tx, audit.Entry{OrgID: orgID, ActorID: userID, Action: "user.recovery_email_changed",
		ResourceType: "user", ResourceID: &userID,
		Old: map[string]string{"email": oldEmail}, New: map[string]string{"email": newEmail}}); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	s.resetLog().Info().Str("user_id", userID.String()).Msg("recovery email changed with an emailed link")

	if writer, ok := s.resetMailer.(RecoveryMailer); ok {
		orgName := s.orgName(ctx, orgID)
		s.inBackground(func(ctx context.Context) {
			if err := s.resetMailer.Send(ctx, orgID, writer.RecoveryChangedMessage(orgName, name, oldEmail, newEmail)); err != nil {
				s.resetLog().Warn().Err(err).Str("user_id", userID.String()).Msg("could not email the old recovery email")
			}
		})
	}
	return newEmail, nil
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
// session: the link may be opened on another device.
func (h *Handler) ConfirmRecoveryEmail(c *gin.Context) {
	var req struct {
		Token string `json:"token" binding:"required,max=128"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Error(c, ErrRecoveryLinkInvalid, "")
		return
	}
	email, err := h.service.ConfirmRecoveryChange(c.Request.Context(), req.Token)
	if err != nil {
		httpx.Error(c, err, "Could not change your recovery email.")
		return
	}
	c.JSON(http.StatusOK, gin.H{"email": email})
}
