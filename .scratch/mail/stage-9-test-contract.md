# Mail stage 9: the test contract

Status: tests written first and the code built to them (27 December 2026), then the review's 30 fixes, tests first again (27 December 2026); the Go tests, the vitest files and the e2e spec run on CI. MI-1 to MI-4 and MI-6 to MI-11 also tried by hand on test slot 4 against the built server, the real engine and Mailpit, and the screens looked at on laptop and phone, light and dark; MI-5 (the minutes) and MI-12 (API keys) are proven by their Go tests only.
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
- After review: `TestRecoveryChangeRetiresResetLinks`, `TestPasswordChangeRetiresRecoveryLinks`, `TestOldEmailCanStopTheChange`, `TestRecoveryLinksOutOfDate`, `TestRecoveryLinksAreLimited`, `TestRecoveryEmailNotAnotherOrganizationsEmail`, `TestChangingTheSignInEmailKeepsTheOldOneFor30Days`, `TestTheLockLinksNoAddresses`, `TestConfirmEndsOtherSessions`, `TestAnAdministratorAsksForAnOutsideRecoveryEmail`, `TestReadingASharedInboxChangesNothing` (`internal/auth/mail_signin_review_test.go`); `TestNoMailAddressIsAPersonsEmail`, `TestAReservedAddressGoesToNobodysEmail`, `TestTurningOnWaitsForEveryOutsideRecoveryEmail`, `TestTurningOnShowsWhoCouldNotBeTold`, `TestNewMemberUsedAddressSaysChooseAnother` (`internal/mailbox/signin_review_test.go`); `TestAddMemberRefusesATeamUpMailAddressAnywhere`, `TestOwnerRoleNeedsAnOutsideEmail` (`internal/org/mail_signin_test.go`); `TestTheWelcomeNamesTheSignInAddress`, `TestSignInMessagesShareTheirWords` (`internal/mail/signin_test.go`); and the vitest `Recovery emails outside TeamUp Mail` in `MailboxesCard.test.tsx`.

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

## Changed after review (27 December 2026)

- A locked account (ten wrong passwords, by its id, whichever address was typed) answers every sign-in as "invalid credentials", in the same time and without counting; the address typed keeps its own count, which answers 429 as before. So a locked person who types the right password sees "Wrong email or password." on the sign-in page until the 15 minutes are over (a change from the 429 "too many wrong passwords" of before stage 9).
- The recovery change: the current password's refusal is "Your current password is not correct."; another person's email in any organization is "Somebody else already uses that email."; a fourth link in an hour says "Try again in N minutes."; `new_email` is kept in lower case.
- Asking tells the old email at once (subject "Your recovery email for <organization> on TeamUp is being changed", the new one masked as `o***@domain`) with `/confirm-email#cancel=...`; `POST /api/auth/recovery-email/cancel` with `{token}` stops it ("The change was stopped. Your recovery email stays as it was."), audited as `user.recovery_email_change_stopped`. The notice once it is made masks the new one too.
- Confirming retires every reset link (the welcome's too) and ends every other session (the one the link was opened in stays); a password change or reset retires every recovery link. The answer gains `signInChanged`.
- For somebody without a mailbox the email is their sign-in address: the link's message and the confirm page say they now sign in with it, and for 30 days the old one, with the right password, is told the new one (`previous_sign_in_emails`); it is no work address for anybody meanwhile.
- `POST /api/users/:id/recovery-email` with `{email}`, for `members.manage` (the owner only for an owner): sends the link for them; they confirm it.
- No mail address of any kind (shared inbox, alias, team address, a reserved address given away) is anybody's email.
- `POST /api/users` (and the CSV import, and the setup wizard) refuses an email that is a live TeamUp Mail address anywhere on the server, whatever the organization's mail setting.
- Turning on waits for "a recovery email outside TeamUp Mail for <name>" for everybody whose email is on TeamUp Mail, besides the owner's sentence; the preview's row carries `needsRecovery`. Somebody who moved their email off the domain still keeps its local part.
- Giving the owner role while mailboxes are on refuses an email on TeamUp Mail: 409 "Give them a personal email outside TeamUp Mail first: the owner's password reset links go there."
- `GET /api/mail/admin/mailboxes` gains `notTold`: everybody whose latest notice of where they sign in could not be sent.
- An address used before, on the Add member dialog: "<address> was used before; choose another."
- Subjects all say "on TeamUp": "Sign in to <organization> on TeamUp with <address>", "Confirm your recovery email for <organization> on TeamUp", "Your recovery email for <organization> on TeamUp was changed", "Your <organization> password on TeamUp was changed". Paragraphs are one line each. The welcome without a link names the sign-in address.

## UI: test ids, labels and words

- Organization, Members, Add member, with mailboxes on: the email field is labelled "Personal email"; a textbox "Work address" filled from the name, with `data-testid="work-address-domain"` showing `@<domain>` beside it, and the hint "They sign in with this. Their welcome goes to their personal email."; a clash shows under the field.
- The member-added dialog says "Sent to <personal email>. They sign in with <work address>." when it was emailed.
- Each member row shows `data-testid="member-work-address"` with the work address.
- Login: the refusal is the alert's text, with a button "Use <work address>" that puts it in the Email field; "invalid credentials" shows as "Wrong email or password." (found while building: a failed sign-in used to show "missing refresh token", because the page tried to refresh a session first).
- Settings, Profile, for a person whose `signInEmail` differs from `email` (or with `recoveryEditable`): the sign-in address as text, `data-testid="sign-in-address"`, and the recovery email, `data-testid="recovery-email"`, with the button "Change recovery email" ("Change email" when it is the sign-in address too), whose dialog of that name has textboxes "New recovery email" ("New email") and "Current password" and the button "Send link".
- `/confirm-email#token=...`: the heading "Confirm your new email" and the button "Confirm"; then "Recovery email changed" and "Password reset links now go to <email>." ("Email changed" and "You now sign in with <email>, and password reset links go there."). `#cancel=...`: "Stop the change?" and "Stop the change".
- Organization, Mail: `data-testid="recovery-needs"` lists who needs an outside recovery email and where to fix it; a preview row carries `data-testid="needs-recovery"`; `data-testid="not-told"` lists who could not be told.
- Members: "Signs in with <work address>" and "Recovery email <email>", and the button "Recovery email" with its dialog.
- The e2e helpers follow the work-address refusal only in specs that call `followWorkAddresses()`, count each followed refusal's 401 as expected (`Session.expectedRefusals`), fail with the alert's words on any other refusal, and `turnMailboxesOff` turns mailboxes off in the test database when the route never answers 200.
