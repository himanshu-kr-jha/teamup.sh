# Mail stage 6: the test contract

Status: tests written and the code built to them (24 December 2026); the Go tests and the e2e spec run on CI.
Beside the contract's names, `TestOutOfOfficeDaysAreThePersonsDays` (internal/mailbox) checks the reply's days are the person's days.
Date: 2026-12-20
Spec: `.scratch/mail/spec.md`, section "6. Mail and the rest of TeamUp (stage 6)", criteria MI-1 to MI-11.

Written first on branch `mail-stage-6`, on top of the stage 4 tests (stage 5 is not needed).
The builder implements to this file; a change to anything here is a change to the tests too.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/webmail/task_test.go` | MI-1, MI-2, with the real `tasks` service |
| `internal/webmail/share_test.go` | MI-3, with the real `chat` service |
| `internal/webmail/save_to_drive_test.go` | MI-4, with the real `drive` and `quota` services and MinIO |
| `internal/webmail/out_of_office_test.go` | MI-5 to MI-7, with the real `leave` service |
| `web/e2e/meetings.y-mail-together.spec.ts` | MI-8 to MI-11 |

Test support: `task_mail_sources`, `mail_out_of_office` join `tablesToClean`.

## How the Go tests run

As stage 4.
MI-5 approves leave through `leave.Service.Decide`, then delivers mail from an outside address and reads the automatic replies from Mailpit; the dates are chosen relative to the test's "today", and Stalwart's own clock decides whether the reply is sent, so the leave covers today and the "after" case uses a leave that ended yesterday.

## Test names

- `TestTaskFromMailFillsTitleAndSource`, `TestTaskSourceOpensForMakerOnly`, `TestTickedAttachmentBecomesTaskFile`.
- `TestShareToChannelPostsCard`, `TestShareCardIsAtMost300Characters`, `TestSharedAttachmentsCountAgainstSharer`.
- `TestSaveAttachmentToFolder`, `TestSaveRefusedOverQuota`, `TestSaveRefusedIntoFolderYouCannotEdit`.
- `TestApprovedLeaveTurnsOnAutomaticReply`, `TestOneReplyPerSender`, `TestNoReplyAfterLeaveEnded`, `TestCancelledLeaveRemovesReply`, `TestManualReplyWins`, `TestEditedWordingIsSent`.

## Fixed here

- The task's description starts "From mail: <subject>, sent by <name> <address> on <date>".
- The task page's line for a person who cannot open the mailbox: "From a mail you cannot open".
- The chat card is a message with `kind` `mail_card` whose `content` is the JSON `{"from", "subject", "date", "excerpt"}`; the excerpt is cut at a word boundary with "..." when longer than 300 characters, so it is at most 303.
- The leave-made reply: subject "Away until <last day>", body "I am on leave until <last day>. I will reply when I am back.", the day written as "Friday 26 December".
- Routes as the spec gives them; `GET /api/mail/me/out-of-office` answers `{"on", "source", "startsOn", "endsOn", "subject", "body"}`.

## UI: test ids, labels and words

- On a message's `More` menu: `Make a task`, `Share to chat`, `Save attachments to Drive`; on an attachment chip's menu: `Save to Drive`.
- The task page's `data-testid="task-mail-source"`.
- Settings, Mail: switch `Automatic reply`, date fields `From` and `Until`, textboxes `Subject` and `Message`, button `Save`; `data-testid="ooo-from-leave"` with "Made from your approved leave" when its source is leave.
