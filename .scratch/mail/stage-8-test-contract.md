# Mail stage 8: the test contract

Status: tests written and the code built to them (26 December 2026); the Go tests and the e2e spec run on CI. ML-1 to ML-6 and ML-8 to ML-10 also tried by hand on test slot 6 against the built server, the real engine and Mailpit; ML-7 (the clock moved 31 days) only in its Go test.
Date: 2026-12-20
Spec: `.scratch/mail/spec.md`, section "8. Audited access and leavers (stage 8)", criteria ML-1 to ML-12.

Written first on branch `mail-stage-8`, on top of the stage 5 tests.
The builder implements to this file; a change to anything here is a change to the tests too.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/mailbox/access_test.go` | ML-1, ML-2, ML-4, ML-5 |
| `internal/audit/mail_append_only_test.go` | ML-3: the trigger, as the database owner role, and that other audit rows can still be deleted |
| `internal/auth/mail_access_permission_test.go` | ML-10 |
| `internal/org/mail_leaver_choice_test.go` | ML-6 to ML-9, with the real mailbox service in deactivation |
| `web/e2e/meetings.y-mail-access.spec.ts` | ML-11, ML-12 |

Test support: `mail_access_sessions` joins `tablesToClean`; because `audit_logs` rows of `mail_access` cannot be deleted, `tablesToClean` empties `audit_logs` with `TRUNCATE` (which the trigger does not cover), and ML-3 asserts that `TRUNCATE` is the only way.

## How the Go tests run

As stage 5.
ML-7 moves the service's clock 31 days and runs the leaver sweep, then delivers again and checks Mailpit and the manager's view.
ML-6's forward is read from the manager's Inbox through the webmail routes, and the leaver's automatic reply from Mailpit.

## Test names

- `TestAccessNeedsMailAccess`, `TestMailManageIsNotEnough`, `TestAccessNeedsAReason`, `TestOpeningIsAudited`, `TestReadingIsAudited`, `TestDownloadingIsAudited`, `TestAccessIsReadOnly`, `TestAccessDoesNotMarkRead`, `TestAccessHidesSpam`, `TestAccessEnds`.
- `TestMailAccessAuditCannotBeUpdated`, `TestMailAccessAuditCannotBeDeleted`, `TestOtherAuditRowsUnaffected`.
- `TestMigrationGivesMailAccessToNoAdmin`.
- `TestLeaverDefaultForwardsAndReplies`, `TestLeaverForwardStopsAfter30Days`, `TestLeaverStopReceivingRefuses`, `TestLeaverMailCountsInOrganizationOnly`, `TestReceiverReadsLeaverMailbox`.

## Fixed here

- Audit actions: `mail_access.opened` (new value `{"mailboxId", "reason", "until"}`), `mail_access.read` (`{"mailboxId", "threadId", "subject"}`), `mail_access.downloaded` (`{"mailboxId", "messageId", "attachment"}`), `mail.leaver_mode` (`{"mode", "receiverId"}`), all `resource_type` `mail_access` except the last (`mail`).
- The database error the trigger raises: "mail access audit rows cannot be changed or deleted".
- `DELETE /api/users/:id` gains `?mail=forward|keep|close&mailTo=<userId>`; without them, `forward` to the default receiver.
- The leaver's automatic reply: "<name> no longer works at <organization>. Your message has been passed to <receiver>."
- The red band: "You are reading <name>'s mail. This is recorded."

## UI: test ids, labels and words

- Organization, Mail card `Read a mailbox` (only with `mail.access`): `combobox` `Person`, textbox `Reason`, `combobox` `For how long` (`1 hour`, `1 day`, `7 days`), button `Open`, the confirm `dialog` with the spec's sentence.
- `data-testid="access-band"`; the audit list `data-testid="mail-access-log"` with rows `data-testid="mail-access-entry"`.
- The deactivate dialog's `radiogroup` "Their mail" with the three choices as the spec words them, and a member picker for the receiver.
