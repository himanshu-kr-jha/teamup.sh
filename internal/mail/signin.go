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

// ShareableAddressSQL is an SQL expression for the address of a person
// that may be shown to somebody outside the organization, as in a meeting's
// invitation: their work address; else their users.email when they never had
// a personal mailbox, as it is then their TeamUp email and never a recovery
// email (stage 9); NULL otherwise (a closed or a leaver's mailbox, or
// mailboxes turned off), when only their name may be shown. userAlias is
// the users row's alias in the query, such as "u".
func ShareableAddressSQL(userAlias string) string {
	return `COALESCE(` + WorkAddressSQL(userAlias+".id") + `, CASE WHEN NOT EXISTS (
		SELECT 1 FROM mailboxes smb WHERE smb.user_id = ` + userAlias + `.id AND smb.kind = 'personal') THEN ` + userAlias + `.email END)`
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

// The messages below keep each paragraph on one line, so every mail program
// wraps it to its own width, and say "sign in to TeamUp with" the same way.

// WorkWelcomeMessage is what a member added while mailboxes are on receives
// at their personal email: their account is ready, the work address they
// sign in with, and a link to choose their password. No password is in it.
func (s *Service) WorkWelcomeMessage(orgName, name, personal, work, token string, validFor time.Duration) Message {
	body := fmt.Sprintf(`Hello %s,

Your account at %s on TeamUp is ready: a private workspace your organization runs itself for chat, calls, meetings, mail and work tracking.

Sign in to TeamUp with %s

That is your work address, and your mailbox too. Choose your password here:

%s

The link works once, for the next %s. If it has run out, use "Forgot password?" on the sign-in page with your work address: the new link comes to this address, which stays your recovery email.

Sign in here: %s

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

Password reset links still come to this address, %s, which is your recovery email.

Sign in here: %s
`, name, why, work, personal, s.link("/login"))

	return Message{
		To:      personal,
		Subject: fmt.Sprintf("Sign in to %s on TeamUp with %s", orgName, work),
		Body:    body,
	}
}

// SignInBackMessage tells somebody that they sign in with their personal
// email again, because their organization turned mailboxes off.
func (s *Service) SignInBackMessage(orgName, name, personal, work string) Message {
	body := fmt.Sprintf(`Hello %s,

%s has turned off TeamUp Mail's mailboxes, so %s is no longer your sign-in address.

From now on, sign in to TeamUp with %s
Your password is the same.

Sign in here: %s
`, name, orgName, work, personal, s.link("/login"))

	return Message{
		To:      personal,
		Subject: fmt.Sprintf("Sign in to %s on TeamUp with %s", orgName, personal),
		Body:    body,
	}
}

// RecoveryConfirmMessage carries the link that makes newEmail somebody's
// recovery email; signInToo says it is their sign-in address as well. The
// token is in the fragment, as a reset link's is.
func (s *Service) RecoveryConfirmMessage(orgName, name, newEmail, token string, validFor time.Duration, signInToo bool) Message {
	what := fmt.Sprintf("You asked to make this address the recovery email of your %s account on TeamUp, where password reset links go.", orgName)
	if signInToo {
		what = fmt.Sprintf("You asked to make this address the email of your %s account on TeamUp. Once you open the link, you sign in to TeamUp with %s, and password reset links come here.", orgName, newEmail)
	}
	body := fmt.Sprintf(`Hello %s,

%s To do that, open:

%s

The link works once, for the next %s. Until it is opened, nothing changes. Opening it signs you out everywhere else.

If you did not ask for this, ignore this message.
`, name, what, s.link("/confirm-email#token="+token), hours(validFor))

	return Message{
		To:      newEmail,
		Subject: fmt.Sprintf("Confirm your recovery email for %s on TeamUp", orgName),
		Body:    body,
	}
}

// RecoveryRequestedMessage tells the old recovery email, as soon as a change
// is asked for, where it would go (masked) and how to stop it.
func (s *Service) RecoveryRequestedMessage(orgName, name, oldEmail, newMasked, cancelToken string, signInToo bool) Message {
	what := "recovery email, where password reset links go"
	if signInToo {
		what = "email, which you sign in to TeamUp with and where password reset links go"
	}
	body := fmt.Sprintf(`Hello %s,

Somebody asked to change the %s of your %s account on TeamUp to %s. Nothing changes until a link sent there is opened.

If this was not you, stop it here:

%s

Then tell whoever runs %s.
`, name, what, orgName, newMasked, s.link("/confirm-email#cancel="+cancelToken), orgName)

	return Message{
		To:      oldEmail,
		Subject: fmt.Sprintf("Your recovery email for %s on TeamUp is being changed", orgName),
		Body:    body,
	}
}

// RecoveryChangedMessage tells the old recovery email that it is one no
// longer, naming the new one only masked.
func (s *Service) RecoveryChangedMessage(orgName, name, oldEmail, newMasked string, signInToo bool) Message {
	what := fmt.Sprintf("The recovery email of your %s account on TeamUp was just changed to %s. Password reset links go there from now on, not to this address.", orgName, newMasked)
	if signInToo {
		what = fmt.Sprintf("The email of your %s account on TeamUp was just changed to %s. You now sign in to TeamUp with it, and password reset links go there, not to this address.", orgName, newMasked)
	}
	body := fmt.Sprintf(`Hello %s,

%s

If that was you, there is nothing to do.

If it was not you, tell whoever runs %s straight away.
`, name, what, orgName)

	return Message{
		To:      oldEmail,
		Subject: fmt.Sprintf("Your recovery email for %s on TeamUp was changed", orgName),
		Body:    body,
	}
}
