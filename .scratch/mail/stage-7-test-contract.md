# Mail stage 7: the test contract

Status: tests written and the code built to them (26 December 2026); the Go tests and the e2e spec run on CI. MC-1 to MC-5 also tried by hand on test slot 6 against the built server, the real engine and Mailpit.
Date: 2026-12-20
Spec: `.scratch/mail/spec.md`, section "7. Calendar invitations by mail (stage 7)", criteria MC-1 to MC-7.

Written first on branch `mail-stage-7`, on top of the stage 4 tests.
The builder implements to this file; a change to anything here is a change to the tests too.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/webmail/imip_test.go` | Pure functions: reading `METHOD`, `UID`, `SEQUENCE`, `ORGANIZER`, `ATTENDEE;PARTSTAT` from `testdata/*.ics` (Google, Outlook and Apple samples), and writing a `REPLY` |
| `internal/webmail/invites_in_test.go` | MC-1, MC-2, with the real `calendar` service |
| `internal/calls/guest_invites_mail_test.go` | MC-3 to MC-5, with the real `calls` service and the mailbox service wired as its mailer |
| `web/e2e/meetings.y-mail-invites.spec.ts` | MC-6, MC-7 |

Test support: `mail_calendar_invites` joins `tablesToClean`.

## How the Go tests run

As stage 4; invitations from outside are delivered over SMTP with the sample `.ics` parts; replies to outside organizers and invitations to outside guests are read from Mailpit; a guest's reply is delivered over SMTP to the organizer's address.
The `REPLY`s are checked with `github.com/emersion/go-ical`, which the tests add.

## Test names

- `TestReadRequestFromGoogle`, `TestReadRequestFromOutlook`, `TestReadRequestFromApple`, `TestWriteReplyAccepted`.
- `TestRequestMakesEvent`, `TestAcceptSendsReplyFromOwnAddress`, `TestHigherSequenceMovesEvent`, `TestLowerSequenceIgnored`, `TestCancelRemovesEvent`.
- `TestGuestInviteFromOrganizerAddress`, `TestGuestDeclineRecorded`, `TestReplyWithUnknownUIDIgnored`, `TestWithoutMailboxesInvitesAsToday`.

## Fixed here

- `calendar` events made from mail carry `source` `mail` and the invitation's id; their state words: "Invited", "Accepted", "Maybe", "Declined".
- The guest list's words: "Accepted", "Declined", "Maybe", "No answer yet".
- The guest-invite answer JSON (`GuestInvite`) gains `"response"` and `"respondedAt"`.
- The answer route is `POST /api/mail/invites/:id/answer`, and the rest of the shapes are in `internal/webmail/API-stage7.md`.

## UI: test ids, labels and words

- In a message with an invitation: `data-testid="invite-card"` with the event's title, time and buttons `Accept`, `Maybe`, `Decline`.
- On the calendar event: the same three buttons and `data-testid="invite-state"`.
- In a meeting's guest list: `data-testid="guest-response"` per guest.
