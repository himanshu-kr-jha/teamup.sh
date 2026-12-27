package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Signing in with the work address (mail stage 9, .scratch/mail/spec.md
// section 9). Somebody with a mailbox of their own, while their organization
// has mailboxes on, signs in with its main address; their users.email is
// their personal email, which is only where reset links go. Everybody else
// signs in with users.email, as before.

// SentenceSignInWith refuses the personal email, or an old work address, of
// somebody who signs in with address now. It is said only once the password
// has been found right, so it tells nothing to somebody who does not know it.
func SentenceSignInWith(address string) string {
	return fmt.Sprintf("Sign in with %s.", address)
}

// findSignIn is the account an address typed at sign-in belongs to, and the
// address they must sign in with instead when it is not that one ("" when it
// is). The address is looked up first as a live main or old address of an
// active personal mailbox, which is unique on the server, then as somebody's
// email.
func (s *Service) findSignIn(ctx context.Context, typed string) (*User, string, error) {
	address := strings.ToLower(strings.TrimSpace(typed))
	var userID uuid.UUID
	var current bool
	err := s.db.QueryRow(ctx, `
		SELECT mb.user_id, (a.kind = 'main' AND a.removed_at IS NULL)
		FROM mail_addresses a
		JOIN mailboxes mb ON mb.id = a.mailbox_id
		JOIN org_mail_settings ms ON ms.org_id = mb.org_id AND ms.mailboxes_on
		WHERE a.address = $1 AND a.released_at IS NULL AND a.kind IN ('main', 'old')
		  AND mb.kind = 'personal' AND mb.state = 'active' AND mb.user_id IS NOT NULL
		LIMIT 1`, address).Scan(&userID, &current)
	switch {
	case err == nil:
		user, err := s.getUser(ctx, userID)
		if err != nil {
			return nil, "", err
		}
		if current || strings.EqualFold(user.SignInEmail, address) {
			return user, "", nil
		}
		return user, user.SignInEmail, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, "", fmt.Errorf("find the work address: %w", err)
	}
	user, err := s.GetUserByEmail(ctx, address)
	if errors.Is(err, apperrors.ErrNotFound) {
		// An email somebody without a mailbox signed in with until they
		// changed it, for 30 days: it names the new one.
		var prev uuid.UUID
		perr := s.db.QueryRow(ctx, `
			SELECT user_id FROM previous_sign_in_emails WHERE email = $1 AND until > NOW()
			ORDER BY created_at DESC LIMIT 1`, address).Scan(&prev)
		if perr == nil {
			if user, err = s.getUser(ctx, prev); err != nil {
				return nil, "", err
			}
			return user, user.SignInEmail, nil
		}
		if !errors.Is(perr, pgx.ErrNoRows) {
			return nil, "", fmt.Errorf("find an old sign-in email: %w", perr)
		}
	}
	if err != nil {
		return nil, "", err
	}
	if !strings.EqualFold(user.SignInEmail, user.Email) {
		return user, user.SignInEmail, nil
	}
	return user, "", nil
}
