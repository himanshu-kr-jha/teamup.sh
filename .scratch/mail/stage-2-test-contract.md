# Mail stage 2: the test contract

Status: tests written on branch `mail-stage-2`; they run on CI only.
Date: 2026-12-20
Spec: `.scratch/mail/spec.md`, section "2. Mailboxes, addresses and mail apps (stage 2)", criteria MB-1 to MB-21.

Written first on branch `mail-stage-2`, on top of the stage 1 tests and test support.
The builder implements to this file; a change to anything here is a change to the tests too.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/mailbox/pattern_test.go` | MB-2 as pure functions: patterns, folding, numbering, role names |
| `internal/mailbox/world_test.go` | The fixture: test Postgres, real Stalwart, a verified domain (checks forced green through `dnstest`), the quota service, routes mounted on `/api` |
| `internal/mailbox/turn_on_test.go` | MB-1, MB-3, MB-15, MB-16 |
| `internal/mailbox/addresses_test.go` | MB-5 to MB-7 |
| `internal/mailbox/app_passwords_test.go` | MB-8, MB-9 |
| `internal/mailbox/delivery_test.go` | MB-4, MB-13, MB-14 |
| `internal/mailbox/quota_test.go` | MB-11, MB-12 |
| `internal/org/mail_leaver_test.go` | MB-10 with the real mailbox service wired into deactivation |
| `internal/quota/mail_usage_test.go` | The `mail` source and breakdown; shared and leaver mailboxes only in the organization's total |
| `web/src/features/mail/settings.test.ts` | App password grouping, connection settings text, usage line |
| `web/e2e/meetings.y-mail-mailboxes.spec.ts` | MB-17 to MB-21 |

Test support: `mailboxes`, `mail_addresses`, `mail_app_passwords`, `mail_usage`, `mail_sends` join `tablesToClean`; `mailtest.Send(t, Msg)` and `mailtest.DeliverMsg(t, Msg)` send to Stalwart's port 25 (stage 1's `mailtest.Deliver` stays for its tests), with `Msg.Verdict` asking the test engine's spam filter for ham or spam; `mailtest.Submit` hands mail in over submission as a mail app; `mailtest.IMAP(t, user, password, folder)` logs in with `github.com/emersion/go-imap/v2` and lists a folder's subjects; `mailtest.ListenForEvents` receives the engine's events inside `WithServerSettings`.

## How the Go tests run

As stage 1, plus IMAP and SMTP against Stalwart's test ports with its self-signed certificate trusted by the helpers only.
MB-12 sets the person's quota so that their files leave 1 MB, waits for the quota worker (`Service.SyncQuota(ctx, userID)` is called directly), and delivers 2 MB; the engine refuses it at delivery (`451 Mailbox over quota.` in its queue) rather than at SMTP, which the test checks through the queue.
MB-13 and MB-14 run inside `WithServerSettings` (largest message from 1 MB of attachments, cap 25, Junk purge after 2 seconds with the purge run forced through the management API).
MB-11's Drive refusal is the quota check every Drive upload path calls (`quota.Service.Check`).

## Test names

- `TestPatternFirstLast`, `TestPatternFirstInitialLast`, `TestPatternFirst`, `TestPatternFirstLastJoined`, `TestFoldingRemovesAccents`, `TestClashIsNumbered`, `TestRoleNamesAreRefused`.
- `TestTurnOnNeedsGreenChecks`, `TestTurnOnMakesAMailboxForEveryone`, `TestNewMemberGetsAMailbox`, `TestTurnOnWhileEngineIsDown`, `TestMeWithoutMailbox`, `TestAdminRoutesNeedMailManage`.
- `TestRoleAddressDeliversToMailAdmins`, `TestChangedAddressKeepsDelivering`, `TestUsedAddressNeedsConfirmToRelease`.
- `TestAppPasswordShownOnce`, `TestAppPasswordOpensIMAPAndSMTP`, `TestRevokedAppPasswordIsRefused`, `TestEleventhAppPasswordIsRefused`, `TestMainPasswordDoesNotOpenIMAP`.
- `TestMailFromOutsideArrivesInInbox`, `TestTooLargeMessageIsRefused`, `TestDailyCapRefusesOverSubmission`, `TestSpamLandsInJunk`, `TestJunkIsPurged`.
- `TestMailCountsInUsage`, `TestFullMailboxRefusesMail`, `TestDriveUploadRefusedWhenFilesPlusMailFill`.
- `TestDeactivatingRevokesAppPasswordsAndKeepsReceiving`.
- `internal/quota/mail_usage_test.go`: `TestMailIsASourceInTheBreakdown`, `TestSharedAndLeaverMailboxesCountOnlyForTheOrganization`.

## Fixed here

- `GET /api/mail/me` answers `{"on": false}` for a member without a mailbox, else `{"on": true, "addresses": [{"address", "kind"}], "mailbox": {"id", "usedBytes"}, "appPasswords": [{"id", "label", "createdAt"}], "connect": {"imapHost", "imapPort": 993, "smtpHost", "smtpPort": 465, "smtpStartTlsPort": 587, "username"}}`.
- `quota.Breakdown` gains `Mail int64 \`json:"mail"\``.
- The clash refusal: 409, "<address> is taken by <name>." (or "is reserved" for a reserved address with nobody live on it: "<address> was used before. Tick the box to give it to somebody else.").
- The eleventh app password: 409, "You have 10 app passwords. Revoke one you no longer use first."
- The turn-on refusal names the missing checks: "Needs: SPF, DKIM".

## UI: test ids, labels and words

- Organization, Mail card `Mailboxes`; button `Turn on mailboxes`; `data-testid="mailbox-preview-row"` with `data-user-id` and a textbox `Address for <name>`; button `Turn on for <n> people`.
- After: `data-testid="mailbox-row"` with the address, usage, and `Edit address for <name>`.
- Settings card `Mail`: `data-testid="mail-address"` per address; button `Make an app password` opens `dialog` "Make an app password" with textbox `Label`; the secret in `data-testid="app-password-secret"` and "You will not see this again."; rows `data-testid="app-password"` with `Revoke <label>`.
- Settings, Storage breakdown row `Mail`.

## The e2e spec's own people

Olivia Owner, Mia Mailadmin, Asha Patel and Ravi Kumar (members); domain `e2e-<run>.test`.
