# Mail stage 3: the test contract

Status: tests written and passing against Stalwart v1.3.1 on the stage 3 branch (22 December 2026), 43 Go tests in `internal/webmail`.
What the real engine changed is in the spec's "Found while building stage 3" and stage 3's "Settled while building".
Date: 2026-12-20
Spec: `.scratch/mail/spec.md`, section "3. Reading mail in TeamUp (stage 3)", criteria MR-1 to MR-19.

Written first on branch `mail-stage-3`, on top of the stage 2 tests.
The builder implements to this file; a change to anything here is a change to the tests too.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/webmail/clean_test.go` | MR-5 as pure functions over fixture messages in `internal/webmail/testdata/*.eml` |
| `internal/webmail/world_test.go` | The fixture: stage 2's world plus `webmail` routes, a recording WebSocket broadcaster and a recording notifier |
| `internal/webmail/boxes_test.go` | MR-1, MR-11, MR-12 |
| `internal/webmail/threads_test.go` | MR-2 to MR-4, MR-8 |
| `internal/webmail/attachments_test.go` | MR-6 |
| `internal/webmail/move_test.go` | MR-7 |
| `internal/webmail/live_test.go` | MR-9, MR-10 (events posted to the handler, signed with the test secret) |
| `web/src/features/mail/list.test.ts` | Row text, dates, unread dots, the conversation's collapsed lines |
| `web/src/shared/shortcuts/catalogue.test.ts` | `go.mail`, J, K, E, #, Shift+I, Shift+U, / in a Mail section |
| `web/e2e/meetings.y-mail-read.spec.ts` | MR-13 to MR-19 |

Test support: `mail_notify_prefs`, `mail_trusted_senders` join `tablesToClean`; `mailtest.DeliverEML(t, path, mailtest.EML{From, To, Subject, Verdict})` delivers a `.eml` from `testdata` (stage 1's `mailtest.Deliver` keeps its signature).
`mailtest.IMAPSeen` reads, and with `mark` sets, a message's `\Seen` flag over IMAP as a mail app does; `mailtest.IMAPCreate` and `mailtest.IMAPAppend` make a folder and save a sent copy as a mail app does; `mailtest.EML.MessageID` replaces a fixture's Message-ID.

## How the Go tests run

As stage 2; messages are delivered over SMTP to Stalwart, then read through TeamUp's routes, and IMAP is used to check that flags changed on both sides.
MR-12 points the webmail service at a closed port rather than stopping the shared Stalwart.
MR-10's "within 5 minutes" uses the service's clock.

## Test names

- `TestCleanRemovesScripts`, `TestCleanRemovesEventAttributes`, `TestCleanRemovesForms`, `TestCleanRemovesJavascriptLinks`, `TestOutsidePicturesHeldBack`, `TestPicturesShownWhenAsked`, `TestTrustedSenderPicturesShown`, `TestCidPicturesPointAtAttachments`.
- `TestBoxesListsOwnMailboxOnly`, `TestAnotherMailboxIs404`, `TestUnreadCountsInboxOnly`, `TestEngineDownAnswers503`.
- `TestDeliveredMessageIsFirstAndUnread`, `TestOpeningMarksReadInIMAP`, `TestPeekDoesNotMarkRead`, `TestIMAPReadShowsRead`, `TestConversationIsOneThread`, `TestSearchBody`, `TestSearchFrom`, `TestSearchHasAttachment`.
- `TestMatchingPictureServedInPlace`, `TestMismatchedPictureDownloads`, `TestHTMLAttachmentDownloads`.
- `TestReportSpamMovesAndFlags`, `TestNotSpamMovesAndFlags`.
- `TestDeliveryEventReachesOwnerOnly`, `TestNotifyInsideOnly`, `TestNotifyAll`, `TestNotifyNone`, `TestSpamNeverNotifies`, `TestBurstNotifiesOnce`, `TestMailIsNotInTheBell`.
- Added after review (`undo_test.go`, `guards_test.go`, `clean_test.go`): `TestConversationMoveLeavesOwnReplyInSent`, `TestMoveKeepsOtherFolders`, `TestUndoRestoresExactly`, `TestMailAppArchiveIsAdopted`, `TestMovePartlyGoneCountsWhatMoved`, `TestAnotherAccountsIDsAre404`, `TestPagesFollowEachOtherAfterAMove`, `TestForgedInsideSenderDoesNotNotify`, `TestBurstOfArrivalsAllReachTheScreens`, `TestTrustedSendersAreCapped`, `TestCleanBlocksEveryWayOut`.

## Fixed here

- WebSocket event type `mail.changed` with `{"boxId", "unread"}`.
- The notification kind `mail.new`, title "Mail from <name>", body the subject, data `{"boxId", "threadId"}`, sent with `PushToUsers` only, never `CreateNotification`.
- 503 sentence: "Mail is not reachable just now. Try again in a minute."
- Thread list items as in the spec's route table, inside `{threads, next}`; `count` is the number of messages; `snippet` at most 200 characters.
- `mail.new`'s data also carries `kind` and `url`; the contract's `boxId` and `threadId` are as fixed.

## UI: test ids, labels and words

- Sidebar link `Mail`, after Chat, with badge `data-testid="mail-unread-badge"`; phone tabs for a person with a mailbox: `Chat`, `Calls`, `Calendar`, `Tasks`, `Drive`, `Mail`.
- `navigation` "Mail folders" with links `Inbox`, `Sent`, `Drafts`, `Archive`, `Spam`, `Trash`.
- Rows `data-testid="mail-thread"` with `data-thread-id` and `data-unread`; the conversation `data-testid="mail-conversation"`; message bodies in `iframe[title="Message from <name>"]`.
- Buttons `Archive`, `Move to trash`, `Report spam`, `Not spam`, `Show pictures`, `Always show pictures from this sender`, `Undo`.
- Searchbox `Search mail`.
- Empty words as the spec gives them.

## The e2e spec's own people

Asha Patel and Ravi Kumar with mailboxes, Sam Staff without; mail delivered over SMTP from the spec through `E2E_STALWART_SMTP_PORT`.
