# Mail stage 9: the test contract

Status: tests written first and the code built to them (27 December 2026); the Go tests and the e2e spec run on CI. MI-1 to MI-12 also tried by hand on test slot 4 against the built server, the real engine and Mailpit, and the screens looked at on laptop and phone, light and dark.
Date: 2026-12-27
Spec: `.scratch/mail/spec.md`, section "9. Signing in with the work address (stage 9)", criteria MI-1 to MI-15.

Written first on branch `mail-stage-9`, on top of stage 8.
The builder implements to this file; a change to anything here is a change to the tests too.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/auth/mail_signin_test.go` | MI-3, MI-4, MI-6 (sessions), MI-8 (no mailbox), MI-10, MI-11, with work addresses written straight into the tables, no engine |
| `internal/mailbox/signin_test.go` | MI-1, MI-2, MI-6, MI-7, MI-9, with the real engine, the real organization routes and the real auth routes |
| `internal/notetaker/mail_signin_test.go` | MI-5 |
| `internal/apikeys/mail_signin_test.go` | MI-12 |
| `web/e2e/meetings.y-mail-signin.spec.ts` | MI-13 to MI-15 |

Test support: `testsupport.GiveWorkAddress(t, pool, org, userID, address)` writes a proved primary domain, `org_mail_settings.mailboxes_on`, an active personal mailbox and its main address straight into the tables, for the packages that test sign-in without the engine; `testsupport.CloseMailbox(t, pool, userID)` closes it again.
`recovery_email_changes` joins `tablesToClean`.
The e2e helpers (`signIn` in `support/fixtures.ts`, `Api.signIn` in `support/api.ts`) sign in again with the address the refusal names, as a person would, because every mail spec that turns mailboxes on moves its people to their work addresses.

## How the Go tests run

As stage 8.
The auth tests use the existing fake reset mailer, which records every message with its `To`.
The mailbox tests mount `auth.RegisterRoutes` under `/api/auth` and `org.RegisterRoutes` under `/api` next to the mail routes, with a recording mailer as the organization handler's mailer, the auth service's reset mailer and the mailbox service's notice sender, so a test reads what was sent to whom without Mailpit.

## Test names

- `TestWorkAddressSignsIn`, `TestPersonalAddressIsToldTheWorkAddress`, `TestSignInRefusalsSayNothingMore`, `TestOldWorkAddressIsToldTheNewOne`, `TestWithoutAMailboxSignInIsUnchanged`, `TestForgotPasswordGoesToThePersonalEmail`, `TestSessionsSurviveTheSwitch`, `TestRecoveryEmailChangeNeedsPasswordAndLink`, `TestRecoveryEmailMustNotBeOnTeamUpMail`, `TestRecoveryEmailChangeOnlyForWorkAddressOrOwner`.
- `TestNewMemberGetsTheProposedAddress`, `TestNewMemberAddressClashRefusesTheAccount`, `TestWelcomeGoesToThePersonalEmailWithALink`, `TestTurningOnSwitchesEverybody`, `TestTurningOffMovesSignInBack`, `TestRenamingMovesSignIn`, `TestPersonalEmailMayNotBeATeamUpMailAddress`, `TestWorkAddressNeverAnotherPersonsEmail`, `TestOwnerRecoveryOnTheMailDomainBlocksTurningOn`.
- `TestMinutesGoToTheWorkMailbox`.
- `TestAKeyKeepsWorkingAcrossTheSwitch`.

## Fixed here

- Signing in with the personal address while a work address is the sign-in address, and the password is right: 401 `{"error": "Sign in with <work address>.", "signInWith": "<work address>"}`.
  With a wrong password, the answer is the one an unknown address gets today: 401 `{"error": "invalid credentials"}`.
  The same refusal names the new address for somebody who types an old work address of theirs.
- The login and `/api/auth/me` user object gains `signInEmail` (the work address, or `email` when there is none) and `recoveryEditable`; `email` stays the personal email, which is the recovery address.
- `POST /api/auth/password/reset/check` answers the sign-in address as `email`.
- `POST /api/mail/new-member-address` with `{name}`, for `members.manage`: `{on: false}` while mailboxes are off, else `{on: true, localPart, address, domain: {id, name}}`.
- `POST /api/users` takes `workLocalPart` (optional) and answers `workAddress` beside `user`; a clash answers 409 with `fields.workLocalPart` set to "<address> is taken by <name>." and no account is made.
- `GET /api/users` rows carry `workAddress` for people who sign in with one.
- The personal email of a member added while mailboxes are on may not be an address on TeamUp Mail (on one of the organization's proved mail domains, or any live or reserved address on the server): 400, `fields.email` "Enter their personal email, not an address on TeamUp Mail.".
- A work address is never another person's email, in any organization on the server: the proposal and the turn-on preview number past it, and an edited one answers "<address> is taken by <name>." for somebody in the organization, and "<address> is taken." for somebody in another (whose name it does not give).
- A person whose personal email is on the primary domain is proposed its local part when it is free.
- Turning on (preview `needs` and the refusal) while the owner's personal email is on one of the organization's proved mail domains: "a personal email for the owner outside <domain>".
- `POST /api/auth/recovery-email` with `{email, password}`: 202 `{"message": "Open the link we sent to <email> to finish."}`; refusals: 403 "Only people who sign in with a work address can change their recovery email." (nobody else but the owner while the organization has a proved mail domain), 401 "your current password is not correct", 400 `fields.email` "Enter a personal email, not an address on TeamUp Mail.", 409 `fields.email` "Somebody in this organization already uses that email.", 400 `fields.email` "That is your recovery email already.", 409 "Mail is not set up, so the new email cannot be confirmed. Ask an administrator.".
- `POST /api/auth/recovery-email/confirm` with `{token}` (no session needed): 200 `{"email": "<new>"}`; an unknown, used or expired link: 400 "This link has expired or has already been used. Ask for a new one.". The link works once, for 24 hours, and only the newest one works.
- Messages, all from `internal/mail`:
  - The welcome with a work address: to the personal email, subject "Your <organization> account on TeamUp", the words "Sign in with <work address>" and a set-password link `/reset-password#token=...` that works once for 7 days; no password in it.
  - Turning on, and a new main address: to the personal email, subject "Sign in to <organization> with <work address>".
  - Turning off: to the personal email, subject "Sign in to <organization> with <personal email>".
  - The recovery link: to the new email, subject "Confirm your recovery email for <organization>", link `/confirm-email#token=...`.
  - The recovery change: to the old email, subject "Your <organization> recovery email was changed".
- Audit rows: `user.sign_in_changed` (`resource_type` `user`, `resource_id` the person, old `{"address"}`, new `{"address", "reason"}` with reason `mailboxes_on`, `mailboxes_off` or `address_changed`), one per person, in the transaction of the change; `user.recovery_email_changed` (old `{"email"}`, new `{"email"}`).
- Migration `0087_recovery_email_changes`.

## UI: test ids, labels and words

- Organization, Members, Add member, with mailboxes on: the email field is labelled "Personal email"; a textbox "Work address" filled from the name, with `data-testid="work-address-domain"` showing `@<domain>` beside it, and the hint "They sign in with this. Their welcome goes to their personal email."; a clash shows under the field.
- The member-added dialog says "Sent to <personal email>. They sign in with <work address>." when it was emailed.
- Each member row shows `data-testid="member-work-address"` with the work address.
- Login: the refusal is the alert's text, with a button "Use <work address>" that puts it in the Email field; "invalid credentials" shows as "Wrong email or password." (found while building: a failed sign-in used to show "missing refresh token", because the page tried to refresh a session first).
- Settings, Profile, for a person whose `signInEmail` differs from `email` (or with `recoveryEditable`): a read-only "Sign-in address", a "Recovery email" with the button "Change recovery email", whose dialog "Change recovery email" has textboxes "New recovery email" and "Current password" and the button "Send link".
- `/confirm-email#token=...`: the heading "Recovery email changed" and "Password reset links now go to <email>.".
