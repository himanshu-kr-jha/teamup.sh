# Mail stage 11: the test contract

Status: written with the spec on 30 December 2026, after the owner's five decisions of that day; the owner settled the spec's seven open questions on 31 December 2026 as recommended, so the items below stand as written.
Stage 11a (31 December 2026) wrote AV-1 to AV-5; what the fact tests found is in the spec, V-23 to V-31.
Two findings change words below for every later item: `clamd` reports the test signature as `TeamUp.Test.EICAR.UNOFFICIAL` (V-23), so wherever an item says `TeamUp.Test.EICAR` as a verdict, a sentence or a count's signature, the test expects `TeamUp.Test.EICAR.UNOFFICIAL` (`virusscantest.Signature`); and the test `clamd` answers `VERSION` with the engine alone, `ClamAV 1.4.7`, no database version or date (V-24).
Date: 2026-12-30
Spec: `.scratch/mail/spec.md`, section "11. Virus scanning (stage 11)", criteria AV-1 to AV-22.

Written first on branch `mail-clamav-spec`, on top of stage 10.
The builder implements to this file; a change to anything here is a change to the tests too.
The owner decisions of 31 December 2026 these items rest on: decision 1 (AV-12, AV-22), 2 (AV-11), 3 (AV-18), 4 (AV-12) and 7 (AV-16).

## Where the tests are

| File | What it covers |
| --- | --- |
| `internal/mailhost/clamav_facts_test.go` | AV-1 to AV-4, against the real engine and the real ClamAV |
| `internal/virusscan/clamd_test.go` | AV-5 |
| `internal/mailhost/apply_milter_test.go` | AV-6 |
| `internal/files/virus_test.go` | AV-7, AV-10, AV-11, AV-12, AV-18 |
| `internal/drive/virus_test.go` | AV-8 (Drive simple and multipart, Save to Drive from mail), AV-11 and AV-12 for Drive, copies keeping their mark |
| `internal/calls/meeting_files_virus_test.go` | AV-8 and AV-11 (meeting files) |
| `internal/webmail/virus_chat_test.go` | AV-8 (mail to chat), built in 11c in a file of its own |
| `internal/webmail/virus_test.go` | AV-13 |
| `internal/org/pictures_virus_test.go` | AV-9 |
| `internal/mailimport/virus_test.go` | AV-14 |
| `internal/virusscan/monitor_test.go` | AV-15 |
| `internal/mailsetup/scanner_test.go` | AV-16, AV-17 |
| `web/e2e/meetings.y-virus-files.spec.ts` | AV-19 and AV-22, built in 11c in a spec of its own |
| `web/e2e/meetings.y-virus-scan.spec.ts` | AV-20 and AV-21 |

## Fakes and fixtures the tests use

- **The real `clamd`**: the test services' `<prefix>-clamav` container (spec, "How the tests run ClamAV"), from the pinned `clamav/clamav:1.4.7_base` image, with `freshclam` off and only `scripts/clamav/test-db/teamup-test.ndb` loaded, reached at `TEAMUP_TEST_CLAMD` through `virusscantest.Clamd(t)`.
  No test downloads signatures, in CI or locally.
- **`virusscantest.Fake`**: a `virusscan.Scanner` that answers `FOUND TeamUp.Test.EICAR.UNOFFICIAL` for any stream containing the EICAR string, clean otherwise, and `ErrUnavailable` while `Fake.Down(true)`; it counts the streams and bytes it was given, so a test can prove nothing was scanned (AV-12, AV-18).
- **`virusscantest.EICAR()`** builds the 68-byte EICAR string at run time from two halves; no committed file holds it, so a developer's own antivirus never deletes a file of the repo.
  Fixtures made at test time from it: `eicar.txt`, `eicar.zip` (the string inside a .zip), `eicar.png` (the string behind a valid PNG header, so the content check passes and only the scanner refuses it), and a message with it as a base64 attachment (`mailtest.Msg` with `Attach`).
- **`virusscantest.FakeClamd`**: an in-process TCP server speaking the `clamd` protocol, for AV-5's answers the real one cannot be made to give on demand (a stall, a garbled reply, `INSTREAM size limit exceeded` at a chosen byte, a slow `PONG`).
- **The milter's closed port**: AV-4 points the engine's `MtaMilter` at a port nothing listens on, inside `mailtest.WithServerSettings`, and puts it back.
- **The milter itself**: a test makes the `MtaMilter` object at `TEAMUP_TEST_CLAMAV_MILTER` inside `mailtest.WithServerSettings`, which removes it; the test engine has no milter otherwise (spec, "How the tests run ClamAV").

## How the Go tests run

As stage 10: the real engine, Postgres, MinIO, Mailpit and now ClamAV from `scripts/test-services.sh`, every test with its own domain and accounts.
Packages whose tests only need a verdict (`files`, `drive`, `calls`, `org`, `webmail`, `mailimport`) are given `virusscantest.Fake` through their service's scanner field, except one test in each that uses the real `clamd`, so the wiring is proven end to end once per path.
The monitor runs in the test (`Monitor.RunOnce`) with the test's clock, so 10 minutes and 3 days are moved, not waited for.
Blocked counts are read from `virus_blocks` directly; objects from MinIO directly; messages from the engine through `mailhost`; never from TeamUp's own answers alone.

## Items

Facts (`internal/mailhost/clamav_facts_test.go`; if any fails, the spec changes before anything else is built):

- AV-1 `TestFactMilterRefusesVirusFromOutside`, `TestFactMilterPassesCleanMail`, `TestFactMilterRejectEvent`: a message with the EICAR attachment sent to the test engine's port 25 is answered at DATA with a 550 whose text contains `TeamUp.Test.EICAR.UNOFFICIAL`, and no message is in the recipient's account; a clean one is delivered with an `X-Virus-Scanned` header; the hook port receives an event for the rejection within 5 seconds, and the test records its name and fields (if none arrives, the test asserts that and the spec's data model drops the `mail_in` and `mail_out` counts).
  Built: the event is `milter.action-reply-code` without the reply or any address (V-28); the test listens for every event and waits up to two minutes, nudging, as the other webhook facts do, since the webhook is live only some seconds after it is made.
- AV-2 `TestFactMilterRefusesSubmission`, `TestFactMilterRefusesJMAPSubmission`: the same message submitted over 465 by an account with an app password is answered 550; the same message made a draft and sent with `EmailSubmission/set` is not created, and the test records the error's `type` and `description` that `webmail` turns into "Not sent: <attachment> carries a virus (<name>)."; Mailpit receives nothing.
- AV-3 `TestFactImportPassesNoMilter`: the same message written with `Upload` and `Email/import` is in the account, unchanged, without `X-Virus-Scanned`.
- AV-4 `TestFactMilterUnreachableTempFails`, `TestFactRefusedBlobIsDropped`, `TestFactTestDatabase`: with the `MtaMilter` pointed at a closed port, a clean message to port 25 is answered `451 4.3.5`, and after the setting is restored it is delivered; a blob uploaded and never put in a message is answered `blobNotFound` once the engine has had its purge run (`AccountMaintenance`), or the test records how long it stays; `clamd` answers `PONG`, a `VERSION` that `virusscan.ParseVersion` reads into engine `1.4.7`, a database version and a date, and `FOUND TeamUp.Test.EICAR.UNOFFICIAL` for `eicar.txt`, `eicar.zip` and the message.
  Built: the purge does not drop the blob; its upload's time to live does (an hour, `x:Jmap` `uploadTtl`), so the test uploads one blob with the TTL lowered to 10 seconds for that upload alone and waits for it to go (V-31); `VERSION` reads as engine `1.4.7` with no database version or date, which is what the test database gives (V-24).

Backend:

- AV-5 `TestClamdCleanAndFound`, `TestClamdChunks`, `TestClamdUnavailable`, `TestClamdAtMostFourAtOnce`, `TestParseVersion`: against the real `clamd`, a clean stream answers `Clean`, EICAR answers `Signature` `TeamUp.Test.EICAR.UNOFFICIAL`; against `FakeClamd`, a 1 MiB stream arrives as 256 KiB chunks with 4-byte big-endian lengths and a zero terminator; a closed port, a stall past the timeout (the test's 200 ms), `INSTREAM size limit exceeded` and a garbled answer each give `ErrUnavailable`, never `Clean`; 10 scans started at once reach `FakeClamd` no more than 4 at a time; `VERSION` answers of 1.4 and 1.5 shapes parse, and a garbled one is an error.
- AV-6 `TestApplyWritesMilter`, `TestApplyRemovesMilter`: with `TEAMUP_CLAMAV_MILTER` set, the engine's `MtaMilter` reads back with that host and port, `stages` `{"data": true}`, `enable` true, `tempFailOnError` true, `connectTimeout` 10000, `commandTimeout` 30000 and `dataTimeout` 180000; applying again changes nothing; with it empty, the object is gone.
- AV-7 `TestChatFileWithVirusRefused`, `TestMultipartFileWithVirusRefused`, `TestCleanFileMarkedClean`, `TestBlockCountsNothingPersonal`: `POST /files/record` of `eicar.png` in a channel answers 422 code `INFECTED` with "eicar.png carries a virus (TeamUp.Test.EICAR.UNOFFICIAL) and was not added.", the object is gone from MinIO, no `attachments` row exists; the same through `/files/multipart/:id/complete`, with the `multipart_uploads` row gone; a task attachment the same; a clean file is recorded with `scan` `clean`; each refusal writes one `virus_blocks` row with `source` (`chat`, `tasks`) and `signature`, and the table has no column holding a name, key or person.
- AV-8 `TestDriveUploadWithVirusRefused`, `TestDriveMultipartWithVirusRefused`, `TestSaveToDriveWithVirusRefused` (`internal/drive/virus_test.go`), `TestMeetingFileWithVirusRefused` (`internal/calls/meeting_files_virus_test.go`), `TestMailToChatWithVirusRefused` (`internal/webmail/virus_chat_test.go`): a Drive upload of `eicar.png` (simple and multipart) answers 422 with the sentence, no `drive_items` row, the `drive_uploads` row and the object gone; Save to Drive of a mail attachment carrying it, delivered to the engine before the milter was configured, answers the same; a meeting message with the file answers the same and posts no message; sharing a mail with it to chat answers the same and posts nothing; one of these uses the real `clamd`.
- AV-9 `TestAvatarWithVirusRefused`, `TestLogoWithVirusRefused`, `TestCallBackgroundWithVirusRefused`, `TestCallPictureWithVirusRefused`: each route given `eicar.png` answers 422 with the sentence and the stored avatar, logo, background or picture is unchanged; `virus_blocks` has `source` `picture`.
- AV-10 `TestUnrecordedKeyNotDownloadable`, `TestRecordedFilesStillDownload`: a key from `/files/upload-url` whose object was put in MinIO but never recorded answers 404 at `/files/download-url`, for its uploader and for another member of the channel; a recorded file, a file forwarded to another channel, and a task attachment download as before; a removed file still answers `ErrFileRemoved`.
- AV-11 `TestScannerDownRefusesUploads`, `TestRetryAfterScannerReturns`: with `Fake.Down(true)`, `/files/record`, multipart complete, Drive's completion, a meeting file's send and the avatar route each answer 503 code `SCANNER_UNAVAILABLE` with "TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes."; the object is still in MinIO and the upload record kept; with the scanner back, the same completion succeeds with `scan` `clean`.
- AV-12 `TestTooLargeFileMarked`, `TestScannerOffFileMarked`: with `TEAMUP_VIRUS_SCAN_MAX_BYTES` lowered to 1 MiB, a 2 MiB Drive file is stored with `scan` `too_large` and `Fake` was given nothing; with `virusscan.Off`, a file is stored with `scan` `off`.
- AV-13 `TestComposerRefusesInfectedAttachment`, `TestComposerRefusesInfectedDriveFile`, `TestForwardWithVirusStaysDraft`, `TestSendWhileMilterDownStaysDraft` (`internal/webmail/virus_test.go`): uploading `eicar.zip` to a draft answers 422 with "eicar.zip carries a virus (TeamUp.Test.EICAR.UNOFFICIAL) and was not added."; attaching a Drive file stored before stage 11 that carries it answers the same; forwarding a message that holds it (delivered before the milter was configured) is refused at sending with "Not sent: eicar.zip carries a virus (TeamUp.Test.EICAR.UNOFFICIAL).", and the draft is still in Drafts; with the milter pointed at a closed port, sending a clean draft is refused with "Not sent: TeamUp cannot check mail for viruses right now. Your message is in Drafts; try again in a few minutes.", the draft kept, Mailpit empty.
- AV-14 `TestImportSkipsInfected`, `TestImportPausesWhileScannerDown`: from the fake IMAP server with 5 messages, one carrying EICAR, the import writes 4, `infected` 1, and the problem row has reason `infected`, `signature` `TeamUp.Test.EICAR.UNOFFICIAL`, folder, date, size and subject; running again writes nothing and lists it again; with `Fake.Down(true)` after 2 messages, the import pauses with "Paused: TeamUp cannot check mail for viruses right now; continues by itself.", the engine holds 2, and with the scanner back the next run writes the rest; a duplicate is never scanned (`Fake`'s count).
- AV-15 `TestMonitorAlertsAfterTenMinutes`, `TestMonitorAlertsOnceBack`, `TestMonitorStaleSignatures`, `TestMonitorOneInstance`: with `Fake.Down(true)`, after 9 minutes no notification exists, after 10 every holder of `mail.manage` (and of `*`) has one "Virus scanning has stopped" naming the time, and nobody else; at 60 minutes there is still one each; once it answers, one "Virus scanning is working again" each; a `VERSION` date 4 days old gives one "Virus signatures are out of date" each; two monitors running at once against one database send each notice once.
- AV-16 `TestTurnOnNeedsScanner`, `TestTurnOnWithoutScannerWhenAllowed`: "Turn on mailboxes" answers 409 with "Virus scanning must be working first." while `TEAMUP_CLAMD_ADDR` or `TEAMUP_CLAMAV_MILTER` is empty or the monitor last saw either not answering; with both answering it succeeds; with `TEAMUP_MAIL_REQUIRE_SCANNER=false` it succeeds without them.
- AV-17 `TestVirusScanningCard`, `TestVirusScanningCardNeedsManage`: `GET /api/mail/virus-scanning` answers `state` `working`, the engine and database versions and the date, and counts per source for the last 30 days (a block 31 days old not counted); a member without `mail.manage` gets 403; the answer holds no file name, subject, address or user id.
- AV-18 `TestOldFilesNotScanned`, `TestOldMailNotScanned`: a file recorded before the scanner was configured (its `scan` NULL) is downloaded, forwarded to another channel and exported with `Fake`'s count staying 0, and its `scan` stays NULL; reading, downloading an attachment of and exporting a message delivered before the milter was configured gives `Fake` nothing.

UI (`meetings.y-virus-scan.spec.ts`; the server under test is given `TEAMUP_CLAMD_ADDR` and `TEAMUP_CLAMAV_MILTER` for the test services' ClamAV, and writes `eicar.png` and `eicar.zip` at run time):
Built in 11b: the server under test is given `TEAMUP_CLAMD_ADDR` alone, and `TEAMUP_MAIL_REQUIRE_SCANNER=false`, since a milter Apply writes would scan all of the shared test engine's mail over the Go tests' scoped ones (spec, "Mail on needs the scanner"); an item that needs the milter in the browser tests (AV-21's Mail sent count) gives it a milter of its own, scoped.

- AV-19 Dropping `eicar.png` into a channel shows "eicar.png carries a virus (TeamUp.Test.EICAR.UNOFFICIAL) and was not added." in the file's row and no message is posted; uploading it to Drive shows the same in the upload panel and the folder lists nothing new.
- AV-20 In the composer, attaching `eicar.zip` shows the sentence in place of the attachment chip; removing it and sending delivers the message to Mailpit without it.
- AV-21 Organization, Mail, "Virus scanning" shows "Working", the engine version, the signature version and date, and the Chat and tasks, Drive and Mail sent counts at least 1 after AV-19 and AV-20 ran in the same spec; phone and dark screenshots.
- AV-22 A Drive file stored with `scan` `too_large` (the server under test given `TEAMUP_VIRUS_SCAN_MAX_BYTES` of 50 MiB, and a file just over it) shows "This file was too large to check for viruses." above Download in its preview.

## Fixed here

- Settings: `TEAMUP_CLAMD_ADDR` (`clamav:3310` in production, empty is off), `TEAMUP_CLAMAV_MILTER` (`clamav:7357`, empty writes no milter), `TEAMUP_VIRUS_SCAN_MAX_BYTES` (268435456), `TEAMUP_MAIL_REQUIRE_SCANNER` (true); for tests `TEAMUP_TEST_CLAMD`.
- Test service ports: `+78` `clamd`, `+79` the milter, in `web/e2e/test-services.env` as `E2E_CLAMD_PORT` and `E2E_CLAMAV_MILTER_PORT`, container `<prefix>-clamav`.
- The test signature: `TeamUp.Test.EICAR` in `scripts/clamav/test-db/teamup-test.ndb`.
- Error codes: `INFECTED` (422) and `SCANNER_UNAVAILABLE` (503), in `pkg/errors` beside `FILE_MISMATCH`, in capitals as it is.
- Sentences: "<file> carries a virus (<name>) and was not added."; "TeamUp cannot check files for viruses right now, so it is not taking this file. Try again in a few minutes."; "Not sent: <attachment> carries a virus (<name>)."; "Not sent: TeamUp cannot check mail for viruses right now. Your message is in Drafts; try again in a few minutes."; "Paused: TeamUp cannot check mail for viruses right now; continues by itself."; "Not copied: it carries a virus (<name>)."; "Virus scanning must be working first."; "This file was too large to check for viruses."; "This file was not checked for viruses."; the milter's "Message refused: it carries a virus (%v)."
- Notifications (kind `mail.virus_scanning`, opening `/admin?tab=mail`): "Virus scanning has stopped", "Virus scanning is working again", "Virus signatures are out of date".
- `virus_blocks.source` values: `mail_in`, `mail_out`, `mail_import`, `compose`, `chat`, `tasks`, `meeting`, `drive`, `picture`.

## UI: test ids, labels and words

- A refused upload's row (chat, Drive, the composer's chip): `role="alert"` with the sentence, inside the row's `data-testid` as each screen already names it.
- Organization, Mail card "Virus scanning": `data-testid="virus-scanning"` with `data-state` (`working`, `down`, `off`), the text "Signatures <version>, <date>", and one `data-testid="virus-blocked-<count>"` per count on the card, `<count>` being `mail-in`, `mail-sent`, `imports`, `chat-tasks`, `meetings`, `drive` or `pictures` (seven counts from the nine sources).
- The download warning: inside the existing risky-download warning (PR #237), `data-testid="virus-unscanned"`.

## What CI can and cannot prove

CI proves everything above with one test signature and the real `clamd`, `clamav-milter` and engine.
It cannot prove the following, which are checked by hand at the first install on t3.large and written into the spec's section 11 as "Found while building":

- the real database's memory: `clamd` after loading, `freshclam`'s test load and the peak during a reload, read from `docker stats` over a day, against the 3 GiB limit;
- how long a reload blocks scans with `ConcurrentDatabaseReload no`, and whether the 3-minute timeouts cover it;
- whether `freshclam` from the Mumbai Elastic IP is rate limited, and how often;
- a real virus sample rather than EICAR (the owner may send one EICAR test mail from Gmail, which Gmail itself may refuse to send);
- how scans share the 2 vCPUs with a live call (one call while a 200 MB Drive file uploads, CPU and call quality noted, in the load test's style).

## Built in 11c (31 December 2026)

- AV-7: `TestChatFileWithVirusRefused` (the real `clamd`; a task's file too), `TestMultipartFileWithVirusRefused`, `TestCleanFileMarkedClean`, `TestBlockCountsNothingPersonal`, and `TestRecordCannotSkipTheScan` (a request cannot claim its file is a copy).
- AV-8: `TestDriveUploadWithVirusRefused` (the real `clamd`), `TestDriveMultipartWithVirusRefused`, `TestSaveToDriveWithVirusRefused` (Save to Drive called with the attachment's bytes, as the mail engine streams them), `TestMeetingFileWithVirusRefused` (the calls service's own fake store, which answers as `CheckStored` does), `TestMailToChatWithVirusRefused`.
- AV-9: `TestAvatarWithVirusRefused` (the real `clamd`), `TestLogoWithVirusRefused`, `TestCallBackgroundWithVirusRefused`, `TestCallPictureWithVirusRefused`.
- AV-10: `TestUnrecordedKeyNotDownloadable`, `TestRecordedFilesStillDownload`.
- AV-11: `TestScannerDownRefusesUploads`, `TestRetryAfterScannerReturns`, `TestDriveCompletionWhileScannerDown` (simple and in parts), `TestMeetingFileWhileScannerDown`, `TestPictureWhileScannerDown`; and `TestScanFailuresAreNeverClean` for clamd's size limit (too_large), a stored copy not read whole (storage trouble, retried, the staging bytes kept), and an error nobody knows (503).
- The overwrite after a scan (review of 11c): `TestOverwriteAfterRecordServesScannedBytes` (a chat file: the old URL put again with EICAR of the same length, the download still gives the scanned bytes, the staging key answers 404, and a forged record of it is checked and refused), `TestDriveOverwriteAfterCompleteKeepsScannedBytes`, `TestMeetingFileOverwriteAfterSend`; and `TestRecordingARecordedKey` (somebody else's recorded key: 403, nothing touched; the uploader's own: the same row, never scanned again).
- The meeting file tests run against the real files service and object storage, with `Fake` as the scanner; a forwarded file is tested through chat's own forward (`TestForwardedFileStillDownloads`, in `internal/drive`, where chat is wired in).
- Pictures added in the review: `TestCheckInPhotoWithVirusRefused` (`internal/fieldwork`) and `TestBIMILogoWithVirusRefused` (`internal/mailsetup`).
- AV-12: `TestTooLargeFileMarked`, `TestScannerOffFileMarked`, `TestDriveTooLargeFileMarked`.
- AV-18: `TestOldFilesNotScanned` (downloaded and copied, `Fake` given nothing, `scan` NULL), `TestCopiesKeepTheirMark` (Drive into chat, chat into Drive), and `TestMailToChatWithVirusRefused` (reading and downloading a mail's attachment scans nothing).
- AV-19 and AV-22: `meetings.y-virus-files.spec.ts`, with phone and dark screenshots of both; `web/e2e/run.sh` gives the server under test `TEAMUP_CLAMD_ADDR` from `TEAMUP_TEST_CLAMD` and `TEAMUP_VIRUS_SCAN_MAX_BYTES` of 50 MiB, above every file the other specs send, and AV-22 sends a Drive file just over it, in parts.
- The words AV-22 expects show for `too_large` and `off` only, not for NULL (owner decision of 31 December 2026, spec "Data model").

## Built in 11d (31 December 2026)

- AV-15: `TestMonitorAlertsAfterTenMinutes` (down 9 minutes tells nobody; at 10 the owner, an admin and a holder of `mail.manage` through a role of its own each have one "Virus scanning has stopped" naming the time, a plain member none; an hour later still one each), `TestMonitorAlertsOnceBack` (one "Virus scanning is working again" each; an outage under 10 minutes tells nobody; the milter's port closed is down too), `TestMonitorStaleSignatures` (4 days old tells once, fresh and then old again tells again, no date never), `TestMonitorOneInstance` (two monitors at once send each notice once; a count over a year old is pruned), `TestMonitorSeesTheTestScanner` (the real clamd and the milter at `TEAMUP_TEST_CLAMAV_MILTER_CHECK`: both answering, engine 1.4.7 and no database, and "Turn on mailboxes" then does not wait; a milter not answering, it does), `TestFailedScanWakesTheMonitor` (a scan answering `ErrUnavailable` makes `Run` look at once, a cancelled one does not).
- AV-17: `TestVirusScanningCard` (state, versions, date and the nine counts of 30 days, a block 31 days old and another organization's not counted, nothing personal in the answer), `TestVirusScanningCardNeedsManage` (403 without `mail.manage`, also with `mail.access`; 200 with `*`, on a server without the engine), `TestVirusScanningCardStates` (down before any look, while clamd or the milter does not answer, or with the last look 3 minutes old; working with the engine alone; a server without the milter; off without clamd).
- The mail counts: `TestMilterRefusalsCountedBySpan` (the events as the engine posts them: one `mail_in` per organization with a recipient, `mail_out` for a sender of an organization, nothing for outside or a domain not proved, a refusal before its addresses, two messages in one session, nothing without the milter) and `TestMilterRefusalsCounted` (the real engine and milter refuse a message on port 25 and one over 465, and their events count one `mail_in` and one `mail_out`); `TestApplyWritesMilter` also checks the webhook listens for `mailhost.MilterEvents` with the milter and not without.
- The sweep of unheld objects: `TestSweepRemovesUnheldUploads` (orphans under chat, tasks, meetings and Drive and a staging key put again are removed, in batches of 2; every holder kept; recordings, avatars, mail imports, exports, `mail/` and another organization's untouched) and `TestSweepKeepsYoungObjects`.
- AV-21: `meetings.y-virus-scan.spec.ts`, after AV-20 in the same serial spec: a chat file and a Drive file carrying the virus are refused through the API, then Mia sees "Working", ClamAV 1.4.7, the test signature's own words, "Mail is not scanned on this server", and Chat and tasks, Drive and Mail sent at least 1, the seven test ids, laptop light and phone dark, with screenshots of the card.
  Mail sent is the composer's refusals (`compose`), since the browser tests' server has no milter.
- The composer chip's Retry: a test in the same spec answers the first upload with the server's 503 `SCANNER_UNAVAILABLE`, sees the sentence and Retry on the chip, presses it, and the same file is attached and sent to Mailpit.
  Found by it: the scanner's sentence names no file, so a chip refused while the scanner did not answer said nothing of which file it was; the chip now puts the file's name before a sentence that does not hold it ("figures.csv: TeamUp cannot check files ...").
- The card's words: `web/src/features/mail/admin/virusScanning.test.ts`.

Changed in review of 11d (coordinator's decisions): `TestSweepMovesUnheldUploadsToTrash` (move mode: orphans to `trash/`, every holder kept, including `call_message_files`, `mail_imports`, `mail_exports` and `call_recordings` under a swept prefix; a `trash/` key never downloadable; trash 30 days old deleted), `TestSweepLogsByDefault`, `TestSweepStopsPastItsCap` (more than the most, or than 10% of what it listed: nothing moved), `TestSweepMovesNothingWhenHoldersCannotBeRead` (a holder table locked, a cancelled run), `TestSweepKeepsYoungObjects` and `TestEveryObjectKeyColumnHoldsItsObjects` replace the two sweep tests; `TestMonitorTellsPastAFailingOrganization`; `TestMilterSessionsAreBounded`; `TestMilterRefusalsCounted` now uses two organizations and asserts each has only its own source; AV-21 makes its own composer refusal; the Retry test answers with `web/e2e/fixtures/mail-upload-scanner-down.json`, which `TestComposerRefusesInfectedAttachment` asserts is the server's 503.
