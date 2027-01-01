package org

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apperrors "github.com/teamup/teamup/pkg/errors"
)

// Mail stage 9 (.scratch/mail/spec.md, section 9): a person's email is where
// their password reset links go, and for somebody without a mailbox it is
// also their sign-in address, so it is never an address on TeamUp Mail:
// that address would sign in as another person, or carry somebody's way back
// in into a mailbox on the server it is meant to rescue them from.

// SentencePersonalOnMail refuses an email for a new member that is an
// address on TeamUp Mail.
const SentencePersonalOnMail = "Enter their personal email, not an address on TeamUp Mail."

// SentenceOwnerOnMail refuses making somebody the owner while their email,
// where the owner's reset links would go, is on TeamUp Mail.
const SentenceOwnerOnMail = "Give them a personal email outside TeamUp Mail first: the owner's password reset links go there."

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// isTeamUpMailAddress says whether email is a live or reserved address on
// TeamUp Mail anywhere on the server, or somebody's old sign-in email still
// naming their new one.
func isTeamUpMailAddress(ctx context.Context, q rowQuerier, email string) (bool, error) {
	lower := strings.ToLower(strings.TrimSpace(email))
	var on bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM mail_addresses WHERE address = $1 AND released_at IS NULL)
		    OR EXISTS (SELECT 1 FROM previous_sign_in_emails WHERE email = $1 AND until > NOW())`, lower).Scan(&on)
	return on, err
}

// ownerNeedsOutsideEmail refuses giving userID the owner role while
// mailboxes are on and their email is on TeamUp Mail: on one of the
// organization's proved mail domains, or an address anywhere on the server.
func ownerNeedsOutsideEmail(ctx context.Context, q rowQuerier, orgID, userID, roleID uuid.UUID) error {
	var refuse bool
	err := q.QueryRow(ctx, `
		SELECT r.name = 'owner'
		   AND COALESCE((SELECT mailboxes_on FROM org_mail_settings WHERE org_id = $1), FALSE)
		   AND (EXISTS (SELECT 1 FROM mail_domains md WHERE md.org_id = $1 AND md.verified_at IS NOT NULL AND md.removed_at IS NULL
		                AND md.name = LOWER(split_part(u.email, '@', 2)))
		        OR EXISTS (SELECT 1 FROM mail_addresses ma WHERE ma.address = LOWER(u.email) AND ma.released_at IS NULL))
		FROM roles r, users u
		WHERE r.id = $3 AND r.org_id = $1 AND u.id = $2 AND u.org_id = $1`, orgID, userID, roleID).Scan(&refuse)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if refuse {
		return apperrors.New(apperrors.CodeConflict, SentenceOwnerOnMail)
	}
	return nil
}
