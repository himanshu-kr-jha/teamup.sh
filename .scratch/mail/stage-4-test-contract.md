# Mail stage 4: the test contract

Status: every Go test named below is written (20 tests), the routes are built and were checked by hand against the real engine and Mailpit on test slot 6; `compose.test.ts` and `meetings.y-mail-write.spec.ts` are written; all run in CI only.
Date: 2026-12-20, updated 2026-12-23.
Spec: `.scratch/mail/spec.md`, section "4. Writing mail in TeamUp (stage 4)", criteria MW-1 to MW-14.

Written first on branch `mail-stage-4`, on top of the stage 3 tests.
The builder implements to this file; a change to anything here is a change to the tests too.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/webmail/compose_test.go` | Pure functions: quoting, `References`, Reply all's recipients, address checks |
| `internal/webmail/send_test.go` | MW-1, MW-4 to MW-6 |
| `internal/webmail/reply_test.go` | MW-2, MW-3 |
| `internal/webmail/drafts_test.go` | MW-7 |
| `internal/webmail/drive_links_test.go` | MW-8, and "Attach from Drive" copying bytes |
| `internal/webmail/uploads_test.go` | MW-9 |
| `internal/webmail/contacts_test.go` | MW-10 |
| `web/src/features/mail/compose.test.ts` | Chips, the size sum, the Drive-link offer, the outside-recipient warning |
| `web/e2e/meetings.y-mail-write.spec.ts` | MW-11 to MW-14 |

## How the Go tests run

As stage 3; outside recipients are on a domain that is not the test domain, so Stalwart relays them to Mailpit, where the tests read them and verify DKIM.
MW-5 sets the organization's cap to 3 in `org_mail_settings` (TeamUp's own count, no server-wide change); MW-6's SMTP half uses an app password.

## Test names

- `TestQuoteLine`, `TestReferencesChain`, `TestReplyAllLeavesOutOwnAddresses`, `TestAddressRefusals`.
- `TestSendReachesOutsideSigned`, `TestSentIsInSent`, `TestAttachmentLimit`, `TestDailyCapFromScreens`, `TestFromMustBeYours`, `TestSMTPRefusesForeignFrom`.
- `TestReplyJoinsConversation`, `TestForwardKeepsAttachments`.
- `TestDraftSavedOnce`, `TestDraftVisibleInIMAP`, `TestSendingRemovesDraft`.
- `TestDriveLinkOpensForMember`, `TestOutsideRecipientWarning`, `TestAttachFromDriveCopiesBytes`.
- `TestMismatchedAttachmentRefused`.
- `TestContactsMembersFirst`.
- Added after the review (23 December), in `compose_test.go`: `TestOneLineStripsControls`, `TestReplyAllUsesReplyTo`, `TestNamesReadBackDecoded`; in `write_safety_test.go`: `TestBccNotDelivered`, `TestSendsAtOnceAtTheCap`, `TestForwardWithAttachmentRemoved`, `TestReplyGoesToReplyTo`, `TestReopenedDraftSavedTwiceThenSent`, `TestForeignBlobRefused`, `TestOtherMailboxMessageRefused`, `TestAttachFromDriveRefusesUnseenFile`.
- A draft whose attachment is not the mailbox's own answers 404 "An attachment was not found. Attach it again.".

## Fixed here

- Refusal sentences, exactly: "ravi@example is not a complete address.", "Attachments can be 25 MB in all. Send <name> as a Drive link instead.", "You have sent <n> messages today, the most allowed. You can send again from <HH:MM>." (the time in the sender's time zone), "People outside your organization cannot open Drive links."
- At most 100 recipients: "A message can go to at most 100 people."
- The send answer: `{"id", "threadId", "sentAt"}`.

Settled while building (the routes' shapes are in `internal/webmail/API-stage4.md`):

- The mismatch refusal is chat's, with chat's status: 422 "report.pdf is not really a PDF document, so it was not added."
- Attachments over the limit answer 413, the daily cap 429, a From the person may not use 403 "You cannot send from <address>.", no recipient 400 "Add at least one recipient.".
- A draft's `attachments` are `{blobId, name, type, size}` objects, as the upload routes answer them.
- `TestAttachmentLimit` uses 14 + 12 MB (refused, naming the larger) and 12 + 13 MB (sent), and also refuses one 26 MB upload.

## UI: test ids, labels and words

- Button `Compose`; `dialog` "New message", "Reply" or "Forward" (laptop panel, by what is being written) or a page with `h1` of the same words (phone).
- To, Cc and Bcc are comboboxes with a listbox of suggestions (`aria-expanded`, `aria-controls`, `aria-activedescendant`); Subject is a textbox.
- Fields `To`, `Cc`, `Bcc` (behind `Cc/Bcc`), `Subject`; the body `textbox` "Message"; buttons `Attach`, `Attach from Drive`, `Send`, `Discard`; `data-testid="draft-saved"` showing "Saved".
- Chips `data-testid="recipient"` with `data-address`.
- Over the limit: `data-testid="attachment-too-big"` with button `Send as a Drive link`.
- Toast "Sent." with `View`.
