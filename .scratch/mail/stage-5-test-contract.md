# Mail stage 5: the test contract

Status: every Go test named below is written (14 tests), the routes are built and were checked by hand against the real engine and Mailpit on test slot 6 (MS-1 to MS-10, the noreply reply included); `shared.test.ts` and `meetings.y-mail-shared.spec.ts` are written; all run in CI only.
Date: 2026-12-20
Spec: `.scratch/mail/spec.md`, section "5. Shared inboxes, aliases and team addresses (stage 5)", criteria MS-1 to MS-14.

Written first on branch `mail-stage-5`, on top of the stage 4 tests.
The builder implements to this file; a change to anything here is a change to the tests too.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/mailbox/shared_test.go` | MS-1, MS-2, MS-5, MS-10, MS-11 |
| `internal/webmail/handled_test.go` | MS-3 |
| `internal/webmail/watch_test.go` | MS-4 |
| `internal/mailbox/aliases_test.go` | MS-6 |
| `internal/mailbox/team_address_test.go` | MS-7, MS-8, with the real `org` service changing team membership |
| `internal/mailbox/noreply_reply_test.go` | MS-9 |
| `web/e2e/meetings.y-mail-shared.spec.ts` | MS-12 to MS-14 |

Test support: `mail_inbox_grants`, `mail_handled`, `mail_inbox_watchers`, `mail_lists`, `mail_list_people` join `tablesToClean`.

## How the Go tests run

As stage 4; team membership changes go through `org.Service` so the hook that recomputes a team address's recipients is what is tested, and the tests then read the `MailingList` back from Stalwart and deliver to it.
MS-10 logs in over IMAP as a granted member and checks the shared inbox's folders are absent.

## Test names

- `TestTeamGrantFollowsMembers`, `TestReadGrantCannotSendAs`, `TestReplyGrantSendsAsAndRecordsReplied`, `TestSharedMailCountsAgainstNobody`, `TestSharedInboxNotInIMAP`, `TestSharedAdminRoutesNeedMailManage`.
- `TestMarkHandledRecordsWhoAndWhen`.
- `TestSharedInboxNotifiesOnlyWatchers`.
- `TestAliasToTwoPeople`, `TestAliasFollowsMainAddressChange`.
- `TestTeamAddressReachesMembersAndManager`, `TestTeamAddressFollowsMembership`, `TestDeletedTeamAddressRefusesAndStaysReserved`.
- `TestNoreplyAnswersOnce`.

## Fixed here

- `GET /api/mail/boxes` lists shared inboxes after the person's own, each with `{"id", "name", "address", "kind": "shared", "role": "read" | "reply", "watching"}`.
- The handled line's words: "Replied by <name>, <HH:MM>" and "Handled by <name>".
- The team address refusal at SMTP: "This address is no longer in use."

## UI: test ids, labels and words

- Organization, Mail cards `Shared inboxes`, `Aliases`, `Team addresses`, each with `Add`.
- The grant editor is `dialog` "Who can use <name>" with Drive's people-and-teams picker and a `combobox` per grant with `Read` and `Read and reply`.
- In Mail, shared inboxes in `navigation` "Mail folders" under the heading `Shared`; `data-testid="handled-line"`; button `Mark handled`; switch `Notify me about new mail here`.
- Compose's `combobox` `From` lists shared inboxes the person may reply as.
