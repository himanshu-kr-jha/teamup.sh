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

| Criterion | Test (file: name) | Kind | Red now |
|---|---|---|---|
| 1.1 | internal/chat/search_test.go: TestSearchSaysWhichThreadAReplyIsIn | go | yes: no `threadRootId` on the reply |
| 1.2 | internal/chat/search_test.go: TestSearchCanBeNarrowedToADateRange | go | yes: dates ignored, all 7 hits come back |
| 1.3 | internal/chat/search_test.go: TestSearchRefusesAnImpossibleDateRange | go | yes: 200 instead of 400 with `fields.dateFrom`/`dateTo` |
| 1.4 | internal/chat/search_test.go: TestSearchIsPaged (extended) | go | yes: no `hasMore` in the answer |
| 1.5 | internal/chat/history_days_test.go: TestHistoryAroundAMessageIsItsDay | go | yes: `around` ignored, the newest day comes back, no `hasNewer` |
| 1.6 | internal/chat/history_days_test.go: TestHistoryAroundAMessageOnABusyDayStillHoldsIt | go | yes: `after` ignored, messages come back twice |
| 1.7 | internal/chat/history_days_test.go: TestHistoryReadsForwardADayAtATime | go | yes: `after` ignored, the newest day comes back |
| 1.8 | internal/chat/history_days_test.go: TestHistoryAroundAReplyIsItsRootsDay | go | yes: the newest day comes back, not the root's |
| 1.9 | internal/chat/history_days_test.go: TestHistoryAroundIsRefusedWhereTheMessageCannotBeRead | go | yes: 200 with the channel's newest day instead of 404 |
| 1.10 | web/e2e/meetings.y-msgsearch.spec.ts: an old message opens where it was written, highlighted | e2e | yes: no highlighted message; the page opens at the newest day |
| 1.11 | web/e2e/meetings.y-msgsearch.spec.ts: reading history from a found message reaches the newest again | e2e | yes: no jump or older/newer controls |
| 1.12 | web/e2e/meetings.y-msgsearch.spec.ts: a message arriving while reading history waits behind the button | e2e | yes: no "Jump to the newest" button |
| 1.13 | web/e2e/meetings.y-msgsearch.spec.ts: a reply found by search opens its thread at that reply | e2e | yes: thread view does not open at the reply |
| 1.14 | web/e2e/meetings.y-msgsearch.spec.ts: a found reply on a phone, dark | e2e | yes: same, on a phone |
| 1.15 | web/e2e/meetings.y-msgsearch.spec.ts: a link to a deleted message opens the conversation and says so | e2e | yes: no notice for the deleted message |
| 1.16 | web/e2e/meetings.y-msgsearch.spec.ts: the search page narrows by channel, person and date, and keeps them in the address | e2e | yes: no Channel/Person/From/To controls on /search |
| 1.17 | web/e2e/meetings.y-msgsearch.spec.ts: the search page pages through results | e2e | yes: no "Show more results" |
| 1.18 | web/e2e/meetings.y-msgsearch.spec.ts: a failed search says so and can be tried again | e2e | yes: no "Try again" on a failed search |
| 1.19 | web/e2e/meetings.y-msgsearch.spec.ts: the search page on a phone, dark | e2e | yes: no Filters dialog on a phone |
| 1.20 | internal/chat/search_test.go: TestSearchOnlyReturnsReadableChannels, TestSearchNeverCrossesOrganizations, TestSearchHighlightDoesNotEmitHTML (each with a dated case) | go | already green: the dates are ignored today, and the guarantees hold; they guard the new parameters |
| 2.1 | internal/httpx/respond_test.go: TestAFieldErrorCarriesItsFields, TestSeveralFieldErrorsAreSummarised, TestAServerErrorNeverCarriesFields | go | yes: no `fields` in the body (stubs drop them) |
| 2.2 | internal/httpx/respond_test.go: TestABindingErrorNamesTheJSONField, TestMalformedJSONIsOneSentence | go | yes: `Bind` is a stub, no 400 |
| 2.3 | internal/chat/chat_test.go: TestAChannelNameIsUniqueInItsOrganization | go | yes: duplicates are created (201) |
| 2.4 | internal/chat/chat_test.go: TestATakenPrivateNameSaysOnlyThatItIsTaken | go | yes: the duplicate is created (201) |
| 2.5 | internal/chat/chat_test.go: TestAChannelNeedsANameOfAtMost80Characters | go | yes: empty, blank and 81-character names are created (201) |
| 2.6 | internal/chat/chat_test.go: TestTwoPeopleCreatingTheSameNameAtOnceGetOneChannel | go | yes: both creates succeed, two channels |
| 2.7 | internal/tasks/routes_test.go: TestCreatingATaskNamesTheFieldThatIsWrong | go | yes: raw validator text, no `fields` |
| 2.8 | internal/org/routes_test.go: TestOrganizationTeamRoleAndProfileNamesAreChecked | go | yes: empty and long names saved (200/201), no `fields` on 409s |
| 2.9 | web/e2e/meetings.y-forms.spec.ts: a taken channel name is said under the name | e2e | yes: no field message or aria-invalid under the name |
| 2.10 | web/e2e/meetings.y-forms.spec.ts: a channel name too long is said before and after sending | e2e | yes: no length check or message under the name |
| 2.11 | web/e2e/meetings.y-forms.spec.ts: every main form shows the server's word under the field | e2e | yes: server word not shown under the field |
| 2.12 | web/e2e/meetings.y-forms.spec.ts: a server failure stays a form-level message | e2e | already green: a server failure is already a banner; guards the new field rule |
| 2.13 | web/e2e/meetings.y-forms.spec.ts: field errors on a phone, dark | e2e | yes: no field error, on a phone |
| 2.14 | web/src/shared/api/errors.test.ts: apiFieldErrors; web/src/shared/components/FormDialog.test.tsx | vitest | yes: a 5xx's fields are returned; `FormField` is a stub, no field message |
| 3.1 | internal/calls/calls_test.go: TestListCallsFiltersByStatusAndChannel (extended) | go | already green: the server already filters by channel and readability |
| 3.2 | internal/calls/calls_test.go: TestListedCallsSayWhoStartedThem | go | already green: `createdBy` and `createdByName` are already listed |
| 3.3 | web/e2e/meetings.y-callslist.spec.ts: the calls list narrows to one channel and keeps it in the address | e2e | yes: no channel filter on the calls list |
| 3.4 | web/e2e/meetings.y-callslist.spec.ts: each call says who started it | e2e | yes: no "Started by" line |
| 3.5 | web/e2e/meetings.y-callslist.spec.ts: leaving a call shows it ended on the list at once | e2e | already green: leaving already updates the list |
| 3.6 | web/e2e/meetings.y-callslist.spec.ts: a call ended elsewhere turns to ended on an open list | e2e | yes: list does not turn to ended |
| 3.7 | web/e2e/meetings.y-callslist.spec.ts: a channel call ends on the list of somebody who was not in it | e2e | yes: list does not turn to ended |
| 3.8 | web/e2e/meetings.y-callslist.spec.ts: the calls list filters on a phone, dark | e2e | yes: no channel filter on a phone |
| 4.1 | internal/org/org_test.go: TestRenamingTheOrganizationTidiesTheNameAndKeepsTheSubdomain | go | yes: the name is saved untidied |
| 4.2 | internal/org/routes_test.go: TestOnlyOrgSettingsMayRenameTheOrganization | go | already green: `PATCH /org` is already gated on org.settings |
| 4.3 | internal/org/permissions_test.go: TestATeamIsRenamedByWhoeverRunsIt | go | already green: `requireRunsTeam` already decides |
| 4.4 | web/e2e/meetings.y-rename.spec.ts: the organization is renamed from Appearance, and its subdomain is shown | e2e | yes: no organization name card in Appearance |
| 4.5 | web/e2e/meetings.y-rename.spec.ts: only whoever holds org.settings sees the organization name | e2e | already green: nobody has the card today, and the gating test guards it |
| 4.6 | web/e2e/meetings.y-rename.spec.ts: a team is renamed from its row, and a taken name is said under the field | e2e | yes: no Rename button on a team row |
| 4.7 | web/e2e/meetings.y-rename.spec.ts: a team's manager may rename their teams and no others | e2e | yes: no Rename button |
| 4.8 | web/e2e/meetings.y-rename.spec.ts: renaming on a phone, dark | e2e | yes: no Rename on a phone |
| 5.1 | web/e2e/meetings.y-taskpresence.spec.ts: an assignee's presence shows on the board and follows them | e2e | yes: no presence dot on the assignee |
| 5.2 | web/e2e/meetings.y-taskpresence.spec.ts: the task page says the assignee's status in words | e2e | yes: no status in words on the task page |
| 5.3 | web/e2e/meetings.y-taskpresence.spec.ts: an assignee on leave shows on leave | e2e | yes: no on-leave dot |
| 5.4 | web/e2e/meetings.y-taskpresence.spec.ts: the board reads presence once | e2e | yes: no presence on the board to count |
| 5.5 | web/e2e/meetings.y-taskpresence.spec.ts: presence on a phone, dark | e2e | yes: no presence dot on a phone |
| 6.1 | internal/calls/names_test.go: TestARenameIsSentIntoTheRoomForGuests | go | yes: no packet on `teamup.call-title` |
| 6.2 | internal/calls/names_test.go: TestARenameSurvivesTheRoomNotHearingIt | go | yes: nothing is sent, so no warning is logged |
| 6.3 | web/src/features/calls/callTitle.test.ts: callTitlePacket | vitest | yes: the stub returns null for the server's packet |
| 6.4 | web/e2e/meetings.y-callnames.spec.ts: a guest in the call sees it renamed at once | e2e | yes: guest bar keeps the old name |
| 6.5 | web/e2e/meetings.y-callnames.spec.ts: a guest who missed a rename while reconnecting catches up | e2e | yes: guest bar keeps the old name after reconnect |
| 6.6 | web/e2e/meetings.y-callnames.spec.ts: a long rename on a guest's phone, dark | e2e | yes: guest bar keeps the old name on a phone |
| 7.1 | internal/files/access_log_test.go: TestARefusedDownloadIsLoggedWithWhoAndWhat | go | yes: no `file_access_refused` line |
| 7.2 | internal/files/access_log_test.go: TestARefusedUploadIsLoggedWithItsParent | go | yes: no line |
| 7.3 | internal/files/access_log_test.go: TestEveryRefusingPathLogs | go | yes: no line on any path |
| 7.4 | internal/files/access_log_test.go: TestFileLogsNeverHoldAPresignedURL | go | already green: nothing logs a URL today; it guards the new lines |
| 7.5 | internal/files/access_log_test.go: TestAnAllowedRequestIsNotLoggedAsRefused, plus internal/files/access_test.go staying green | go | yes: the allowed half passes, the refused request is not logged |
| 8.1 | .scratch/product-gaps-dec/checks/deferred-docs.sh (8.1 checks), and review of the PR | check | yes: no ADR, the two lists do not name either |
| 8.2 | .scratch/product-gaps-dec/checks/deferred-docs.sh (8.2 checks), and review of the PR | check | yes: no ADR |
| 8.3 | .scratch/product-gaps-dec/checks/deferred-docs.sh (8.3 checks) | check | yes: the checkbox is not ticked |
