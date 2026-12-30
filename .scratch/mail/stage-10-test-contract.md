# Mail stage 10: the test contract

Status: approved by the owner with the spec on 27 December 2026 (all fifteen stage 10 decisions settled as recommended); ready to build, after the open mail work is finished, with no test or code written yet.
Date: 2026-12-27
Spec: `.scratch/mail/spec.md`, section "10. Bringing mail in and taking it out (stage 10)", criteria IE-1 to IE-31.

Written first on branch `mail-stage-10`, on top of stages 8 and 9.
The builder implements to this file; a change to anything here is a change to the tests too.
The items follow the owner's decisions of 27 December 2026 in the spec's section 10.
The Stalwart v1.3.2 upgrade is its own PR, in flight; the fact tests IE-1 to IE-4 run against whatever version is pinned when building starts.

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/mailhost/import_facts_test.go` | IE-1 to IE-4, against the real engine |
| `internal/mailimport/writer_test.go` | IE-5, IE-8, IE-9, IE-14, IE-15 |
| `internal/mailimport/imap_test.go` | IE-6, IE-10, IE-11, IE-13, IE-16, IE-21 |
| `internal/mailimport/gmail_test.go` | IE-7, IE-12 |
| `internal/mailimport/files_test.go` | IE-17 |
| `internal/mailimport/google_workspace_test.go` | IE-18 |
| `internal/mailimport/microsoft_test.go` | IE-19 |
| `internal/mailimport/routes_test.go` | IE-20 |
| `internal/mailimport/export_test.go` | IE-22, IE-24 |
| `internal/mailimport/admin_export_test.go` | IE-23, with the stage 8 append-only trigger |
| `web/e2e/meetings.y-mail-import.spec.ts` | IE-25 to IE-28, IE-31 |
| `web/e2e/meetings.y-mail-export.spec.ts` | IE-29, IE-30 |

## Fakes the tests use

Nothing in CI reaches Google or Microsoft, and no test needs a real account.

- **`internal/mailimport/imaptest`**: an in-process IMAP server over TLS with its own certificate (trusted only by the test's dialer), on `github.com/emersion/go-imap/v2/imapserver` with an in-memory store that tests fill with folders, messages, flags, `INTERNALDATE`s and `UIDVALIDITY`.
  - `imaptest.Gmail()` adds `X-GM-EXT-1`: folders with the RFC 6154 attributes under a `\Noselect` "[Gmail]" (and a translated "[Google Mail]" variant), "[Gmail]/All Mail" holding every message but Spam and Trash, and `X-GM-LABELS` and `X-GM-MSGID` in FETCH; where the library cannot add a FETCH item, the fake answers those commands itself.
  - Knobs: refuse a password or a token (with Gmail's base64 JSON challenge for XOAUTH2), drop the connection after N messages, answer Gmail's "bandwidth exceeded" `NO`, change `UIDVALIDITY`, count bytes sent, and record the SASL string it was given.
  - It listens on 127.0.0.1, so tests set `TEAMUP_OUTBOUND_ALLOW` to it, as the stage 1 relay tests do.
- **`internal/mailimport/googletest`**: an HTTP token endpoint that checks a JWT assertion's signature against the test key, its `iss`, `sub` (the old address), `scope` and `aud`, and hands out a token the Gmail fake accepts.
- **`internal/mailimport/graphtest`**: an HTTP server answering the Graph routes TeamUp calls (the client credentials token, `mailFolders` with `wellKnownName` and child folders, `messages/delta` pages with `@odata.nextLink` and `@odata.deltaLink`, `messages/{id}/$value`, `isRead`, `flag`), with knobs for 429 with `Retry-After`, a refused secret and a folder that grows between passes.
- The fakes' addresses reach the code only through test hooks (`mailimport.Endpoints` set by the test), never through an environment variable a production server could be given, so a production build always talks to Google's and Microsoft's real hosts.
- **Fixtures** in `internal/mailimport/testdata/`: a small Takeout archive (`takeout.zip` with `Mail/All mail Including Spam and Trash.mbox`, made by hand in Takeout's shape: `X-Gmail-Labels` and `X-GM-THRID` first, labels Inbox, Sent, Starred, Opened, Unread, Archived, Spam, Trash, Category Promotions and two user labels, one nested), a Thunderbird-style mbox, an mboxrd file with ">From " lines at several depths, a .zip of .eml files in two directories, a message without `Message-ID`, one of 50,000,001 bytes made at test time (never committed), a malformed message, and a zip bomb (a 1 KB entry declaring 1 GB).

## How the Go tests run

As stage 8: the real engine, Postgres, MinIO and Mailpit from `scripts/test-services.sh`, every test with its own domain and accounts.
The worker is run in the test (`mailimport.Worker.RunOnce` until idle) rather than in the background, and the service's clock is the test's, so the daily limit, the 30-day catch-up window and the 7-day export expiry are moved, not waited for.
IE-9's crash is made by a writer hook that returns an error after the engine answered and before the key is recorded, and by cancelling the worker's context mid-message.
Messages are counted in the engine through `mailhost` (every folder, `Email/query` with no filter), never through TeamUp's own counts, so a count can never agree with itself by mistake.

## Items

Backend:

- IE-1 Facts (`TestFactImportRunsNoSieve`, `TestFactImportSkipsSpamFilter`, `TestFactImportSendsNoEvent`, `TestFactImportKeepsDateAndKeywords`, `TestFactImportManyFolders`): on an account with the stage 8 leaver script and an out-of-office reply both active, `Email/import` of a message from an outside sender puts nothing in Mailpit (no redirect, no reply); a message carrying `X-Teamup-Test: spam` stays in the folder it was imported into; the hook port receives no `message-ingest` event within 5 seconds; `receivedAt` reads back as given (2019-03-04T05:06:07Z) with `$seen` and `$flagged`; one import with two `mailboxIds` is listed in both.
  If any of these fails, the spec changes before anything else is built.
- IE-2 `TestFactImportOverQuota`: an account whose `maxDiskQuota` is smaller than the message answers `Email/import` with `overQuota` (the error TeamUp turns into "storage is full").
- IE-3 `TestFactUploadOverLimit`: an upload of 50,000,001 bytes as the recovery administrator is taken, and Email/import takes it.
  Found on 29 December 2026 against v1.3.2: the engine advertises `maxSizeUpload` 50,000,000, but its recovery administrator holds `unlimitedUploads`, which Stalwart exempts from `maxUploadSize`, and Email/import did not apply `maxMessageSize` (75,000,000) to it either (160 MB was taken).
  So TeamUp applies the 50,000,000-byte bound (owner decision 6) itself, in the writer, before it uploads.
- IE-4 `TestFactQueryByReceivedAt`: `Email/query` with `after` and `before` one second apart around an imported message's `receivedAt` finds it among 200 others of other dates.
- IE-5 `TestImportNotifiesNobody`, `TestImportedInvitationNotOnCalendar`: importing 20 unread messages into Asha's Inbox writes no notification row, sends no `mail.changed` WebSocket event, and an imported iMIP invitation makes no calendar event.
- IE-6 `TestImapImportCopiesFolders`: from a fake server with INBOX, "Sent Items" (no attribute), Drafts (`\Drafts`), Archive, Trash, Junk and "Clients/Acme", the default import puts mail in Inbox, Sent, Drafts and Archive, leaves Trash and Junk out, and makes "Imported from <host>/Clients/Acme"; `\Seen`, `\Flagged`, `\Answered` and `\Draft` become `$seen`, `$flagged`, `$answered` and `$draft`; every `receivedAt` equals the source's `INTERNALDATE`; the counts are found 9, written 9.
- IE-7 `TestGmailAllMailOnce`, `TestGmailLabelsAreFolders`, `TestGmailArchivedGoesToArchive`, `TestGmailSpamNeverTrashWhenTicked`, `TestGmailTranslatedFolderNames`: a message labelled `\Inbox`, "Work" and "Work/2024" is one engine message in Inbox, "Imported from Gmail/Work" and "Imported from Gmail/Work/2024"; a message with no `\Inbox`, `\Sent` or `\Draft` lands in Archive; `\Starred` gives `$flagged`; `\Important` and categories make no folder; Spam is never read (the fake records no `SELECT` of it); Trash is read only with `options.trash`; with "[Google Mail]" names and the same attributes the result is the same; the fake reports All Mail selected once and no other label folder selected.
  `TestGmailLabelsSameFromBothSources` (slice 10g): the same labels as `X-GM-LABELS` and as Takeout's `X-Gmail-Labels` give the same folders in the same order and the same star, since both sources go through one mapping.
- IE-8 `TestRerunWritesNothing`, `TestSameMessageTwoFoldersIsOne`, `TestExistingMailIsDuplicate`, `TestNoMessageIDKeyedByBody`: running a finished import again writes 0 and counts every message a duplicate; on a plain IMAP source the same message in INBOX and "Clients" is one engine message in both folders; a message delivered to Asha over SMTP before the import and also on the source counts as a duplicate; two messages without `Message-ID` and different bodies are both written, and the same one twice is written once; `mail_import_keys` holds 32-byte keys and no column holds a Message-ID.
- IE-9 `TestImportResumesAfterRestart`, `TestImportResumesAfterLostLease`, `TestCrashBetweenWriteAndRecord`: an import of 50 messages stopped after 20 (context cancelled), or whose lease is left to expire, finishes on the next run with written 50 and exactly 50 messages in the engine; with the writer hook failing after the engine answered for message 7, the next run records message 7 without writing it again (still 50 in the engine).
- IE-10 `TestUIDValidityChangeRereads`: after a finished import, the fake changes a folder's `UIDVALIDITY` and adds 2 messages; Catch up writes those 2 and counts the rest duplicates.
- IE-11 `TestCatchUpWritesOnlyNew`, `TestCatchUpWindowCloses`: 3 messages added to the source after Done are the only ones Catch up writes; with the clock moved 31 days after Done, Catch up answers 409 "Catch up was offered for 30 days after the copy; start a new import." and the row's `secret` is NULL after the daily sweep.
- IE-12 `TestGmailDailyLimitPauses`, `TestGmailBandwidthAnswerPauses`: with the daily limit lowered to 1 MB for the test, an import stops after that many bytes from the fake as `paused` with `resume_at` 24 hours after the first byte of the window and the sentence "Paused by Google's daily limit, continues at <time>."; moving the clock past it, the next run carries on; the fake's "bandwidth exceeded" `NO` pauses it for 24 hours the same way.
- IE-13 `TestRefusedPasswordNeedsYou`, `TestResumeWithNewPassword`: a refused password sets `needs_you` with "The server refused the password; type a new one and Resume." (Gmail: "Google refused the app password; make a new one and Resume."), keeps the cursor, and Resume with a working password writes only the rest.
  `TestSweepDeletesNeedsYouPasswordAfter30Days`, `TestSweepDeletesFailedPasswordAfter30Days` (owner decision of 30 December 2026): the saved password of an import in `needs_you` or `failed` is kept by the sweep 29 days after the import last changed and deleted at 31 days, each import counted from its own change; Resume with a new password still finishes it.
- IE-14 `TestTooLargeIsListed`, `TestMalformedIsListed`: a source with a 50,000,001-byte message among 5 writes 4, counts `too_large` 1, and the problem row has its folder, date, size and the first 80 characters of its subject; the same for a message the engine refuses (`unreadable`); `GET /imports/:id/problems` answers them.
- IE-15 `TestEstimateBeforeStart`, `TestFullMailboxPauses`: `POST /imports` answers `estimate_count` and `estimate_bytes` equal to the fake's folders (minus Spam and Trash); with the person's quota set below the source's size, the import pauses as "Stopped: Asha's storage is full" after what fits, and after the quota is raised Resume writes the rest; nothing already written is removed.
- IE-16 `TestCancelKeepsWhatWasWritten`: Cancel after 10 of 50 leaves 10 in the engine, state `cancelled`, no further message written by later runs, and `secret` NULL.
- IE-17 `TestTakeoutZip`, `TestPlainMbox`, `TestMboxrdUnquoting`, `TestEmlZip`, `TestOwnExportZip`, `TestZipBombRefused`, `TestStagedFileDeleted`: the Takeout fixture maps labels as IE-7 (Opened gives `$seen`, Unread clears it, Spam skipped, Trash only when ticked, Category dropped) and its messages carry neither `X-Gmail-Labels` nor `X-GM-THRID`; the Thunderbird mbox becomes "Imported files/<file name>" with every message `$seen`; mboxrd lines lose exactly one ">"; the .eml zip makes one folder per directory; a zip made by IE-22's export itself (not a hand-made one, slice 10g), imported as a file into Ravi's mailbox, writes each message once marked `$teamup-imported`, leaves Trash out unless ticked (imported again with the tick it writes only the Trash and counts the rest duplicates) and deletes the staged file; `TestImportReadsEveryManifestPart` and `TestImportRefusesAMissingManifestPart`: an export whose manifest is split is read whole, and one with a part missing fails with the sentence before a message is written; the zip bomb fails the import with "This file is not a mail archive TeamUp can read." after reading no more than the limit; after Done the staged object is gone from MinIO.
- IE-18 `TestGoogleWorkspaceToken`, `TestGoogleWorkspaceRefused`: the token request's JWT is signed with the uploaded key and names `sub` = the old address and `scope` = `https://www.googleapis.com/auth/gmail.imap_admin`; the fake IMAP server receives `AUTHENTICATE XOAUTH2` with exactly `user=<old address>\x01auth=Bearer <token>\x01\x01`; a token the fake refuses sets `needs_you` with "Google refused the organization's connection for <address>; check the delegation in the Google Admin console."; a token expiring mid-import is renewed without a failure.
- IE-19 `TestMicrosoftFolders`, `TestMicrosoftDeltaResumes`, `TestMicrosoftThrottle`: the client credentials request carries the tenant, the client id and the secret with scope `https://graph.microsoft.com/.default`; `inbox`, `sentitems`, `drafts` and `archive` map to their roles, `junkemail` is never listed for messages, `deleteditems` only with `options.trash`, a custom folder goes under "Imported from Microsoft"; `isRead` and a flagged `flag` give `$seen` and `$flagged`; each message's bytes are its `$value`; stopped mid-way, the next run starts from the stored delta link; a 429 with `Retry-After: 2` is waited out (the clock moved 2 seconds) and no more than 4 requests are ever in flight to one mailbox.
- IE-20 `TestPersonImportsOnlyOwn`, `TestManageImportsForOthers`, `TestConnectionNeedsManage`, `TestSharedInboxRefused`, `TestProblemsOnlyForTheOwner`, `TestSecretsNeverAnswered`, `TestImportAudited`: a person's `POST /imports` into another person's mailbox answers 404; a connection import by a person without `mail.manage` answers 403; `mail.manage` starts imports for others, and the old address in the row is the one the administrator gave; a shared inbox or a leaver's mailbox as target answers 403; the administrator who started it gets 404 on `/problems`; no route answers a password, key or secret, and the stored bytes are not the plain text; `mail.import_started` carries `source`, `sourceAddress` and `mailboxId`, and the person gets a notification at the start and the end of an import an administrator started.
- IE-21 `TestPrivateHostRefused`, `TestPlainIMAPRefused`, `TestBadCertificateRefused`: an IMAP host resolving to a private address (without `TEAMUP_OUTBOUND_ALLOW`) is refused before connecting; port 143 without STARTTLS is refused; a certificate for another name is refused with "The server's certificate is not valid for <host>."
- IE-22 `TestOwnExportMboxPerFolder`, `TestExportBytesUnchanged`, `TestExportManifest`, `TestExportOnlyForRequester`, `TestExportExpires`: Asha's export is a zip with `Inbox.mbox`, `Sent.mbox`, `Archive.mbox` and `Archive/2024.mbox`, and no Spam; each message after its "From " line is byte for byte what `/jmap/download` gives for its blob, with mboxrd quoting only; `manifest.json` lists each message's file, offset, `Message-ID`, `receivedAt`, keywords and folders, and a message in two folders appears in both files and once in the manifest with both; `mail.exported` is written; another member's `GET /exports/:id/download` answers 404; the requester's answers 302 to a link valid 10 minutes; with the clock moved 7 days the sweep deletes the object and the state is `deleted`.
  `TestExportSplitsItsManifest` (owner decision of 30 December 2026): with the cap lowered, the manifest is split into `manifest.json`, `manifest-2.json` and on, each within the cap, each naming its `part` and the `parts`, every message in exactly one; under the cap there is one `manifest.json` naming no parts.
- IE-23 `TestAdminExportNeedsMailAccess`, `TestAdminExportNeedsReason`, `TestAdminExportIsPermanentlyRecorded`, `TestOwnerMailboxNotExported`, `TestExportAllOnlyOwner`: `mail.manage` alone answers 403; a reason under 10 characters answers 400; `mail_access.exported` and, per download, `mail_access.export_downloaded` are written with `resource_type` `mail_access` and cannot be updated or deleted (the stage 8 trigger); the owner's mailbox in `mailboxIds` answers 403 "The owner's mailbox cannot be exported this way."; `kind` `all` by anybody but the owner answers 403.
- IE-24 `TestExportThenImportRoundTrip`: Asha's export imported as a file into Ravi's mailbox, through the file import itself (slice 10g), gives the same number of messages, the same folders and the same keywords and `receivedAt` for each (compared by Message-ID through the engine), each marked `$teamup-imported`.

UI (`meetings.y-mail-import.spec.ts`, `meetings.y-mail-export.spec.ts`; the server under test is given the fakes through the e2e harness's test hooks, `TEAMUP_OUTBOUND_ALLOW` covering them):

- IE-25 A person opens Settings, Mail, "Bring my old mail", chooses "Another mail service (IMAP)", types the fake's address, port and password, sees "About 12 messages", starts, sees the card move to Done, and "Show 1 message not copied" lists the oversized one; phone and dark screenshots.
- IE-26 Uploading the Takeout fixture shows the upload's progress, then the import's, then Done; the folder column's "Other folders" lists "Imported from Gmail" with its labels.
  Built in slice 10g with a Takeout archive made in the test: the start screen shows the file's name and size with the room left before Start, and a message the engine refuses gives IE-25's "Show 1 message not copied" through a file; phone and dark screenshots.
  IE-25's own source and IE-28 need the fake IMAP server, which the browser tests' server cannot reach, so they stay covered by the Go tests (IE-6, IE-13, IE-14) until the harness gains one.
- IE-27 An administrator adds a Google Workspace connection (the test key), presses Test with an old address and sees its folders, ticks two people with their old addresses filled in, starts, and sees two rows with counts and no subjects.
- IE-28 An import whose password the fake refuses shows "Needs you" with the sentence; typing a new password and pressing Resume carries it to Done.
- IE-29 Download my mail: Prepare download, the card says Ready with the size and "Deleted on <date>", Download saves a .zip whose names are the folders, and Delete removes the card.
- IE-30 A holder of `mail.access` exports Ravi's mailbox with a reason, sees the confirm sentence, and the log on Organization, Mail shows "<name> exported Ravi Kumar's mail" with the reason; a member with only `mail.manage` does not see the card.
- IE-31 The folder column shows "Other folders" (collapsed on the phone), an imported folder opens with its conversations, and Move to Archive takes a conversation out of it; phone and dark screenshots.

## Fixed here

- Audit actions: `mail.import_connection_added` and `mail.import_connection_removed` (`{"provider", "label"}`), `mail.import_started` (`{"importId", "mailboxId", "source", "sourceAddress"}`), `mail.import_cancelled`, `mail.import_finished` (`{"importId", "found", "written", "duplicates", "tooLarge", "unreadable"}`), `mail.exported` (`{"exportId", "folders"}`) and `mail.export_downloaded` (`{"exportId"}`, each press of Download), all `resource_type` `mail`; `mail_access.exported` (one row for each mailbox: `{"exportId", "kind", "mailboxId", "name", "userId", "reason"}`, so the trail reads whose mail it was), `mail_access.export_downloaded` (`{"exportId"}`) and `mail_access.export_deleted` (`{"exportId"}`, whoever removes an administrator's export file), `resource_type` `mail_access`, `resource_id` the export.
- Import states and their sentences: `queued` "Waiting to start", `running` "Copying, <written> of <found>" (a file, counted only as it is read: "Copying, <written> messages so far", or "Copying" before the first; counts mark thousands, "1,204"), `paused` (the reason's sentence and when it continues), `needs_you` (the reason's sentence), `done` "Done" or "Done, <n> messages not copied", `cancelled` "Cancelled, <n> messages copied", `failed` (the last error in words).
- Folder names TeamUp makes: "Imported from Gmail", "Imported from Microsoft", "Imported from <host>", "Imported files".
- The export's file name: `<address>-mail-<YYYY-MM-DD>.zip`; inside, `<folder path>.mbox` and `manifest.json` (`{"version": 1, "mailbox": "<address>", "exportedAt", "messages": [{"file", "offset", "messageId", "receivedAt", "keywords", "folders"}]}`); past 64 MiB it is split into `manifest-2.json` and on, every part with `"part"` and `"parts"` besides.
- WebSocket events: `mail.import {id, state, found, written}`, `mail.export {id, state}`.

## UI: test ids, labels and words

- Settings, Mail card "Bring my old mail": buttons `Gmail or Google Workspace`, `Another mail service (IMAP)`, `Upload a file`; for a file, the file input `Mail file`, the `progressbar` `Upload` with "Uploading, <n>%", then `data-testid="mail-import-estimate"` with "<file name>, <size>." and Start; textboxes `Old address`, `App password`, `Server`, `Port`, `Password`; checkboxes `Also bring Trash`, `Mark everything as read`; button `Start`; each import `data-testid="mail-import"` with `data-state`; buttons `Cancel`, `Resume`, `Catch up`, `Show <n> messages not copied`.
- Organization, Mail card "Bring mail from Google or Microsoft": button `Add connection`, `radiogroup` `Provider`, file input `Service account key`, textboxes `Tenant ID`, `Application ID`, `Client secret`, button `Test`, the people table `data-testid="mail-import-people"` with a checkbox and an `Old address` textbox per row, button `Start for <n> people`, buttons `Catch up all`, `Cancel all`.
- Settings, Mail card "Download my mail": button `Prepare download`, `data-testid="mail-export"` with `data-state`, buttons `Download`, `Delete`.
- Organization, Mail card "Export mailboxes" (only with `mail.access`): a checkbox for each person (named by the person), textbox `Reason`, button `Prepare export`, then the confirm `dialog` with the spec's sentence and its button `Export`. One administrator export waits or runs at a time (409 for a second).
- The folder column's group `data-testid="other-folders"`.

## What CI can and cannot prove

CI proves everything above against fakes and the real engine.
It cannot prove the following, which are tried by hand at the first real install (on a test slot with the built server, then with the owner's own Google Workspace before cognecto.com moves) and written into the spec's section 10 as "Found while building":

- that Google accepts `gmail.imap_admin` from a delegated service account in a customer's own project without any verification, and how long the delegation takes to work;
- that the Google Cloud policy refusing service account keys can be lifted for one project as the setup guide says;
- the real Gmail daily limit's behaviour (the exact answer and when it lifts), and the real speed of Gmail, Graph and one ordinary IMAP host from the Mumbai server;
- a real Takeout archive's exact shape (mbox variant, label names in other languages, multi-part archives);
- Graph's real answers for online archives, very large folders and throttling under load;
- how the import worker shares the 2 vCPUs with a live call (watched in the load test's style: one call and two imports, CPU and call quality noted).
