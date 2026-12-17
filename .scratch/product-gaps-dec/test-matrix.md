# Test matrix: product gaps, December batch

Written by the QA tester on 2026-12-13, before any implementation, from `spec.md` alone.
Every criterion has a test or a check; the builder is done when every row is green.
"Red now" is the state on this branch before the build, with the reason it fails.

How to run them:

- Go: `. web/e2e/test-services.env && scripts/with-test-lock.sh go test ./internal/<pkg>/ -run '<Name>'`.
- Vitest: `cd web && npx vitest run <file>`.
- Playwright: `make e2e ARGS="<spec file>"` (the guest tests: `make e2e ARGS="meetings.y-callnames.spec.ts:211"`).
- Section 8: `.scratch/product-gaps-dec/checks/deferred-docs.sh`.

Stubs added so the tests compile (signature only, marked `TODO(impl)`): `apperrors.Field` and `apperrors.Fields` in `pkg/errors/errors.go`, `httpx.Bind` in `internal/httpx/respond.go`, `FormField` in `web/src/shared/components/FormField.tsx`, `CALL_TITLE_TOPIC` and `callTitlePacket` in `web/src/features/calls/callTitle.ts`.

## What the e2e tests expect the UI to offer

The spec leaves some names open, so the tests pick these; the builder should use them or change the test and say why.

- A found message carries `data-found="true"` while highlighted and is focused; the thread view is an `aside` with the heading "Thread".
- "Jump to the newest" is a button whose name starts with those words and contains the count.
- The header box's last row is a button "See all results for “...”".
- `/search`: comboboxes (or selects) named "Channel" and "Person", date inputs labelled "From" and "To", results in a list named "Search results" (one `listitem` per hit), buttons "Show more results", "Clear filters", "Try again"; on a phone a button whose name starts with "Filters" and contains the count, opening a `dialog`.
- Field errors: the control has `aria-invalid="true"` and its `aria-describedby` names the element holding the message; a form-level message is `role="alert"`.
- Calls: the channel filter's accessible name contains "channel"; the muted line on a card reads "Started by ..." or "Organized by ...", with "you" for oneself.
- Organization > Appearance: a card with the heading "Organization" (level 3, a `CardTitle`), a "Name" field, a "Save" button, the subdomain as its own element in a monospace font, and the hint "Chosen at setup. It cannot be changed here."; the toast "Organization renamed.".
- Teams: a "Rename" button on a row, opening a dialog with "Name" and "Description" and a submit button named "Rename" or "Save".
- Presence: the existing `PresenceDot` (`role="img"`, named by its label) inside the assignee's avatar; on the task page the status in words in the Assignee card.
- Guest bar: the name in the bar's `span.truncate`.

## Matrix

| Criterion | Test (file: name) | Kind | Red now | Now (QA, 2026-12-15) |
|---|---|---|---|---|
| 1.1 | internal/chat/search_test.go: TestSearchSaysWhichThreadAReplyIsIn | go | yes: no `threadRootId` on the reply | green |
| 1.2 | internal/chat/search_test.go: TestSearchCanBeNarrowedToADateRange | go | yes: dates ignored, all 7 hits come back | green |
| 1.3 | internal/chat/search_test.go: TestSearchRefusesAnImpossibleDateRange | go | yes: 200 instead of 400 with `fields.dateFrom`/`dateTo` | green |
| 1.4 | internal/chat/search_test.go: TestSearchIsPaged (extended) | go | yes: no `hasMore` in the answer | green |
| 1.5 | internal/chat/history_days_test.go: TestHistoryAroundAMessageIsItsDay | go | yes: `around` ignored, the newest day comes back, no `hasNewer` | green |
| 1.6 | internal/chat/history_days_test.go: TestHistoryAroundAMessageOnABusyDayStillHoldsIt | go | yes: `after` ignored, messages come back twice | green |
| 1.7 | internal/chat/history_days_test.go: TestHistoryReadsForwardADayAtATime | go | yes: `after` ignored, the newest day comes back | green |
| 1.8 | internal/chat/history_days_test.go: TestHistoryAroundAReplyIsItsRootsDay | go | yes: the newest day comes back, not the root's | green |
| 1.9 | internal/chat/history_days_test.go: TestHistoryAroundIsRefusedWhereTheMessageCannotBeRead | go | yes: 200 with the channel's newest day instead of 404 | green |
| 1.10 | web/e2e/meetings.y-msgsearch.spec.ts: an old message opens where it was written, highlighted | e2e | yes: no highlighted message; the page opens at the newest day | green |
| 1.11 | web/e2e/meetings.y-msgsearch.spec.ts: reading history from a found message reaches the newest again | e2e | yes: no jump or older/newer controls | green |
| 1.12 | web/e2e/meetings.y-msgsearch.spec.ts: a message arriving while reading history waits behind the button | e2e | yes: no "Jump to the newest" button | green |
| 1.13 | web/e2e/meetings.y-msgsearch.spec.ts: a reply found by search opens its thread at that reply | e2e | yes: thread view does not open at the reply | green |
| 1.14 | web/e2e/meetings.y-msgsearch.spec.ts: a found reply on a phone, dark | e2e | yes: same, on a phone | green |
| 1.15 | web/e2e/meetings.y-msgsearch.spec.ts: a link to a deleted message opens the conversation and says so | e2e | yes: no notice for the deleted message | green |
| 1.16 | web/e2e/meetings.y-msgsearch.spec.ts: the search page narrows by channel, person and date, and keeps them in the address | e2e | yes: no Channel/Person/From/To controls on /search | green |
| 1.17 | web/e2e/meetings.y-msgsearch.spec.ts: the search page pages through results | e2e | yes: no "Show more results" | green |
| 1.18 | web/e2e/meetings.y-msgsearch.spec.ts: a failed search says so and can be tried again | e2e | yes: no "Try again" on a failed search | green |
| 1.19 | web/e2e/meetings.y-msgsearch.spec.ts: the search page on a phone, dark | e2e | yes: no Filters dialog on a phone | green |
| 1.20 | internal/chat/search_test.go: TestSearchOnlyReturnsReadableChannels, TestSearchNeverCrossesOrganizations, TestSearchHighlightDoesNotEmitHTML (each with a dated case) | go | already green: the dates are ignored today, and the guarantees hold; they guard the new parameters | green |
| 2.1 | internal/httpx/respond_test.go: TestAFieldErrorCarriesItsFields, TestSeveralFieldErrorsAreSummarised, TestAServerErrorNeverCarriesFields | go | yes: no `fields` in the body (stubs drop them) | green |
| 2.2 | internal/httpx/respond_test.go: TestABindingErrorNamesTheJSONField, TestMalformedJSONIsOneSentence | go | yes: `Bind` is a stub, no 400 | green |
| 2.3 | internal/chat/chat_test.go: TestAChannelNameIsUniqueInItsOrganization | go | yes: duplicates are created (201) | green |
| 2.4 | internal/chat/chat_test.go: TestATakenPrivateNameSaysOnlyThatItIsTaken | go | yes: the duplicate is created (201) | green |
| 2.5 | internal/chat/chat_test.go: TestAChannelNeedsANameOfAtMost80Characters | go | yes: empty, blank and 81-character names are created (201) | green |
| 2.6 | internal/chat/chat_test.go: TestTwoPeopleCreatingTheSameNameAtOnceGetOneChannel | go | yes: both creates succeed, two channels | green |
| 2.7 | internal/tasks/routes_test.go: TestCreatingATaskNamesTheFieldThatIsWrong | go | yes: raw validator text, no `fields` | green |
| 2.8 | internal/org/routes_test.go: TestOrganizationTeamRoleAndProfileNamesAreChecked | go | yes: empty and long names saved (200/201), no `fields` on 409s | green |
| 2.9 | web/e2e/meetings.y-forms.spec.ts: a taken channel name is said under the name | e2e | yes: no field message or aria-invalid under the name | green |
| 2.10 | web/e2e/meetings.y-forms.spec.ts: a channel name too long is said before and after sending | e2e | yes: no length check or message under the name | green |
| 2.11 | web/e2e/meetings.y-forms.spec.ts: every main form shows the server's word under the field | e2e | yes: server word not shown under the field | green |
| 2.12 | web/e2e/meetings.y-forms.spec.ts: a server failure stays a form-level message | e2e | already green: a server failure is already a banner; guards the new field rule | green |
| 2.13 | web/e2e/meetings.y-forms.spec.ts: field errors on a phone, dark | e2e | yes: no field error, on a phone | green |
| 2.14 | web/src/shared/api/errors.test.ts: apiFieldErrors; web/src/shared/components/FormDialog.test.tsx | vitest | yes: a 5xx's fields are returned; `FormField` is a stub, no field message | green |
| 3.1 | internal/calls/calls_test.go: TestListCallsFiltersByStatusAndChannel (extended) | go | already green: the server already filters by channel and readability | green |
| 3.2 | internal/calls/calls_test.go: TestListedCallsSayWhoStartedThem | go | already green: `createdBy` and `createdByName` are already listed | green |
| 3.3 | web/e2e/meetings.y-callslist.spec.ts: the calls list narrows to one channel and keeps it in the address | e2e | yes: no channel filter on the calls list | green |
| 3.4 | web/e2e/meetings.y-callslist.spec.ts: each call says who started it | e2e | yes: no "Started by" line | green |
| 3.5 | web/e2e/meetings.y-callslist.spec.ts: leaving a call shows it ended on the list at once | e2e | already green: leaving already updates the list | green |
| 3.6 | web/e2e/meetings.y-callslist.spec.ts: a call ended elsewhere turns to ended on an open list | e2e | yes: list does not turn to ended | green (test fixed: Olivia now joins the call first) |
| 3.7 | web/e2e/meetings.y-callslist.spec.ts: a channel call ends on the list of somebody who was not in it | e2e | yes: list does not turn to ended | green |
| 3.8 | web/e2e/meetings.y-callslist.spec.ts: the calls list filters on a phone, dark | e2e | yes: no channel filter on a phone | green |
| 4.1 | internal/org/org_test.go: TestRenamingTheOrganizationTidiesTheNameAndKeepsTheSubdomain | go | yes: the name is saved untidied | green |
| 4.2 | internal/org/routes_test.go: TestOnlyOrgSettingsMayRenameTheOrganization | go | already green: `PATCH /org` is already gated on org.settings | green |
| 4.3 | internal/org/permissions_test.go: TestATeamIsRenamedByWhoeverRunsIt | go | already green: `requireRunsTeam` already decides | green |
| 4.4 | web/e2e/meetings.y-rename.spec.ts: the organization is renamed from Appearance, and its subdomain is shown | e2e | yes: no organization name card in Appearance | green |
| 4.5 | web/e2e/meetings.y-rename.spec.ts: only whoever holds org.settings sees the organization name | e2e | already green: nobody has the card today, and the gating test guards it | green |
| 4.6 | web/e2e/meetings.y-rename.spec.ts: a team is renamed from its row, and a taken name is said under the field | e2e | yes: no Rename button on a team row | green (test fixed: exact button name) |
| 4.7 | web/e2e/meetings.y-rename.spec.ts: a team's manager may rename their teams and no others | e2e | yes: no Rename button | green |
| 4.8 | web/e2e/meetings.y-rename.spec.ts: renaming on a phone, dark | e2e | yes: no Rename on a phone | green |
| 5.1 | web/e2e/meetings.y-taskpresence.spec.ts: an assignee's presence shows on the board and follows them | e2e | yes: no presence dot on the assignee | green |
| 5.2 | web/e2e/meetings.y-taskpresence.spec.ts: the task page says the assignee's status in words | e2e | yes: no status in words on the task page | green |
| 5.3 | web/e2e/meetings.y-taskpresence.spec.ts: an assignee on leave shows on leave | e2e | yes: no on-leave dot | green |
| 5.4 | web/e2e/meetings.y-taskpresence.spec.ts: the board reads presence once | e2e | yes: no presence on the board to count | green (test fixed: counts GET of the roster only) |
| 5.5 | web/e2e/meetings.y-taskpresence.spec.ts: presence on a phone, dark | e2e | yes: no presence dot on a phone | green (test fixed: dot parent as avatar, footer measured with and without the dot) |
| 6.1 | internal/calls/names_test.go: TestARenameIsSentIntoTheRoomForGuests | go | yes: no packet on `teamup.call-title` | green |
| 6.2 | internal/calls/names_test.go: TestARenameSurvivesTheRoomNotHearingIt | go | yes: nothing is sent, so no warning is logged | green |
| 6.3 | web/src/features/calls/callTitle.test.ts: callTitlePacket | vitest | yes: the stub returns null for the server's packet | green |
| 6.4 | web/e2e/meetings.y-callnames.spec.ts: a guest in the call sees it renamed at once | e2e | yes: guest bar keeps the old name | green |
| 6.5 | web/e2e/meetings.y-callnames.spec.ts: a guest who missed a rename while reconnecting catches up | e2e | yes: guest bar keeps the old name after reconnect | green |
| 6.6 | web/e2e/meetings.y-callnames.spec.ts: a long rename on a guest's phone, dark | e2e | yes: guest bar keeps the old name on a phone | green |
| 7.1 | internal/files/access_log_test.go: TestARefusedDownloadIsLoggedWithWhoAndWhat | go | yes: no `file_access_refused` line | green |
| 7.2 | internal/files/access_log_test.go: TestARefusedUploadIsLoggedWithItsParent | go | yes: no line | green |
| 7.3 | internal/files/access_log_test.go: TestEveryRefusingPathLogs | go | yes: no line on any path | green |
| 7.4 | internal/files/access_log_test.go: TestFileLogsNeverHoldAPresignedURL | go | already green: nothing logs a URL today; it guards the new lines | green |
| 7.5 | internal/files/access_log_test.go: TestAnAllowedRequestIsNotLoggedAsRefused, plus internal/files/access_test.go staying green | go | yes: the allowed half passes, the refused request is not logged | green |
| 8.1 | .scratch/product-gaps-dec/checks/deferred-docs.sh (8.1 checks), and review of the PR | check | yes: no ADR, the two lists do not name either | green |
| 8.2 | .scratch/product-gaps-dec/checks/deferred-docs.sh (8.2 checks), and review of the PR | check | yes: no ADR | green |
| 8.3 | .scratch/product-gaps-dec/checks/deferred-docs.sh (8.3 checks) | check | yes: the checkbox is not ticked | green |

## QA run, 2026-12-15

Run on test-services slot 2 (slot 0 was queued behind other worktrees for over 40 minutes), one spec at a time.

- Go: `./internal/httpx ./internal/chat ./internal/tasks ./internal/org ./internal/calls ./internal/files` all ok (`pkg/errors` has no test files).
- Vitest: the whole web suite, 98 files, 800 tests, green; `tsc --noEmit` and lint clean.
- Playwright, all green: y-msgsearch (10), y-forms (5), y-callslist (6), y-rename (5), y-taskpresence (5), y-callnames (6), and the two older specs the build changed, y-fixes (team name test) and y-search (5).
- Four tests of mine were wrong, not the product (3.6, 4.6, 5.4, 5.5), as the builder said; I fixed them in the specs and they pass.
- `deferred-docs.sh`: ok.

Added by QA:

| Test | Kind | Now |
|---|---|---|
| web/e2e/meetings.y-qagaps.spec.ts: a message the reader sends while reading history is not lost from view | e2e | RED (finding F1 in qa-report.md) |
| web/e2e/meetings.y-qashots.spec.ts: screenshots at desktop and 375px, light and dark | e2e | green (it only guards against sideways scroll; the screenshots are for the eye) |

Not green and not caused by this branch as far as can be told: `meetings.y-chat.spec.ts` "a file large enough to go up in parts arrives whole" times out in `setInputFiles` on this loaded machine (two runs); no upload code changed in the diff.
