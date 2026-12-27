package mail

import (
	"fmt"
	"strings"
	"time"
)

// Signing in with the work address (.scratch/mail/spec.md, section 9).
//
// A person's work address is the main address of their own active personal
// mailbox while their organization has mailboxes on. It is worked out from
// TeamUp Mail's tables on every read, never copied into users, so turning
// mailboxes on or off, a new main address and a closed mailbox move it at
// once with nothing to keep in step. users.email stays the person's personal
// email, where the welcome and password reset links go.

// WorkAddressSQL is an SQL expression for the work address of the person
// whose id is userID (an SQL expression, such as "u.id"), NULL when they
// have none.
func WorkAddressSQL(userID string) string {
	return `(SELECT wa.address FROM mailboxes wmb
		JOIN mail_addresses wa ON wa.mailbox_id = wmb.id AND wa.kind = 'main'
		     AND wa.removed_at IS NULL AND wa.released_at IS NULL
		JOIN org_mail_settings wms ON wms.org_id = wmb.org_id AND wms.mailboxes_on
		WHERE wmb.user_id = ` + userID + ` AND wmb.kind = 'personal' AND wmb.state = 'active'
		LIMIT 1)`
}

// ContactSQL is where TeamUp's own messages about somebody's work go: their
// work address when they have one, their email otherwise.
func ContactSQL(userAlias string) string {
	return "COALESCE(" + WorkAddressSQL(userAlias+".id") + ", " + userAlias + ".email)"
}

// SetPasswordLinkValidFor is how long the link in a welcome works.
const SetPasswordLinkValidFor = 7 * 24 * time.Hour

func (s *Service) link(path string) string { return strings.TrimSuffix(s.baseURL, "/") + path }

func days(d time.Duration) string {
	n := int(d.Round(24*time.Hour) / (24 * time.Hour))
	if n == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", n)
}

func hours(d time.Duration) string {
	n := int(d.Round(time.Hour) / time.Hour)
	if n == 1 {
		return "1 hour"
	}
	return fmt.Sprintf("%d hours", n)
}

// WorkWelcomeMessage is what a member added while mailboxes are on receives
// at their personal email: their account is ready, the work address they
// sign in with, and a link to choose their password. No password is in it.
func (s *Service) WorkWelcomeMessage(orgName, name, personal, work, token string, validFor time.Duration) Message {
	body := fmt.Sprintf(`Hello %s,

Your account at %s on TeamUp is ready: a private workspace your organization
runs itself for chat, calls, meetings, mail and work tracking.

Sign in with %s

That is your work address, and your mailbox too. Choose your password here:

  %s

The link works once, for the next %s. If it has run out, use "Forgot
password?" on the sign-in page with your work address: the new link comes
to this address, which stays your recovery email.

Sign in here:  %s

If you were not expecting this, tell whoever runs %s.
`, name, orgName, work, s.link("/reset-password#token="+token), days(validFor), s.link("/login"), orgName)

	return Message{
		To:      personal,
		Subject: fmt.Sprintf("Your %s account on TeamUp", orgName),
		Body:    body,
	}
}

// SignInChangedMessage tells somebody at their personal email that they now
// sign in with a work address: because mailboxes were turned on (old empty),
// or because their work address changed from old.
func (s *Service) SignInChangedMessage(orgName, name, personal, work, old string) Message {
	why := fmt.Sprintf("%s has turned on TeamUp Mail, and your mailbox is %s.", orgName, work)
	if old != "" {
		why = fmt.Sprintf("Your work address is now %s. Mail sent to %s still reaches your mailbox.", work, old)
	}
	body := fmt.Sprintf(`Hello %s,

%s

From now on, sign in to TeamUp with %s
Your password is the same.

Password reset links still come to this address, %s, which is your
recovery email.

Sign in here:  %s
`, name, why, work, personal, s.link("/login"))

	return Message{
		To:      personal,
		Subject: fmt.Sprintf("Sign in to %s with %s", orgName, work),
		Body:    body,
	}
}

// SignInBackMessage tells somebody that they sign in with their personal
// email again, because their organization turned mailboxes off.
func (s *Service) SignInBackMessage(orgName, name, personal, work string) Message {
	body := fmt.Sprintf(`Hello %s,

%s has turned off TeamUp Mail's mailboxes, so %s is no longer
your sign-in address.

From now on, sign in to TeamUp with this address, %s
Your password is the same.

Sign in here:  %s
`, name, orgName, work, personal, s.link("/login"))

	return Message{
		To:      personal,
		Subject: fmt.Sprintf("Sign in to %s with %s", orgName, personal),
		Body:    body,
	}
}

// RecoveryConfirmMessage carries the link that makes newEmail somebody's
// recovery email. The token is in the fragment, as a reset link's is.
func (s *Service) RecoveryConfirmMessage(orgName, name, newEmail, token string, validFor time.Duration) Message {
	body := fmt.Sprintf(`Hello %s,

You asked to make this address the recovery email of your %s account
on TeamUp, where password reset links go. To do that, open:

  %s

The link works once, for the next %s. Until it is opened, nothing changes.

If you did not ask for this, ignore this message.
`, name, orgName, s.link("/confirm-email#token="+token), hours(validFor))

	return Message{
		To:      newEmail,
		Subject: fmt.Sprintf("Confirm your recovery email for %s", orgName),
		Body:    body,
	}
}

// RecoveryChangedMessage tells the old recovery email that it is one no
// longer, so a change somebody else made does not go unnoticed.
func (s *Service) RecoveryChangedMessage(orgName, name, oldEmail, newEmail string) Message {
	body := fmt.Sprintf(`Hello %s,

The recovery email of your %s account on TeamUp was just changed to
%s. Password reset links go there from now on, not to this address.

If that was you, there is nothing to do.

If it was not you, tell whoever runs %s straight away.
`, name, orgName, newEmail, orgName)

	return Message{
		To:      oldEmail,
		Subject: fmt.Sprintf("Your %s recovery email was changed", orgName),
		Body:    body,
	}
}
