# QA report: product gaps, December batch

Verdict: **FAIL** (one test I added is red, and there are two medium findings and several low ones).

Every one of the 69 criteria in the matrix has a green test or check.
The red test is a gap I found beyond the written criteria, not a spec criterion.
If the owner decides F1 is acceptable as it is, the verdict is PASS with notes.

Run on 2026-12-15 against `614f9ac`, test services slot 2, one spec at a time.

## Counts

- Criteria: 69. Green: 69. Red: 0. Manual: 0 (the screenshots were looked at by eye, see below).
- Extra tests added by QA: 1 red (F1), 1 screenshot spec (green).
- Go packages run: httpx, chat, tasks, org, calls, files: all ok.
- Vitest: all 800 tests green, `tsc` and lint clean.
- Playwright: y-msgsearch, y-forms, y-callslist, y-rename, y-taskpresence, y-callnames, y-search and the team-name test of y-fixes: all green.
- Four of my own tests (3.6, 4.6, 5.4, 5.5) were wrong, as the builder said, and are fixed.

## Test integrity

No weakened, skipped or deleted assertion.
Only `internal/org/team_names_test.go` and `web/e2e/meetings.y-fixes.spec.ts` changed, for the new team-name wording the spec asks for.
Agreed, and written in `qa-notes.md`.

## Findings

F1. **Medium.** A message the reader sends while reading history from a found message does not appear.
`web/src/features/chat/ChatPage.tsx` (`allMessages` drops `recent` while `reading`, and `waiting` skips pending messages).
The composer clears, nothing shows, and the "Jump to the newest" button just counts it as 1 new.
Sending should go to the newest (as `jumpToNewest` does) or show the message.
Failing test: `web/e2e/meetings.y-qagaps.spec.ts` "a message the reader sends while reading history is not lost from view".
Screenshot of the state: `web/test-results/meetings.y-qagaps-reading--4dc60-story-is-not-lost-from-view-chromium/test-failed-1.png` (not committed; rerun to get it).

F2. **Medium.** `internal/httpx/respond.go` `fieldSentence`: the `required` rule always says "Give it a name.", whatever the field.
An empty message edit (`content`), a missing `email`, `emoji`, `level`, `csv`, or `userId` all answer "Give it a name.", and a client that shows the summary shows that.
Needs a per-field sentence or a neutral "This is required.".
No test covers it; `TestABindingErrorNamesTheJSONField` only checks the key.

F3. **Low.** `internal/chat/chat.go` `UpdateChannel`: a PATCH that resends the channel's own unchanged name while another channel already shares it (old data, which the comment says is "left alone") is refused as taken.
Only a rename to a different name should be checked.

F4. **Low.** Search page, desktop (`web/src/features/search/SearchPage.tsx`, results `max-w-3xl mx-auto`): the results list is centred and narrower than the search box and filters above it, so its left edge (385px) does not line up with theirs (280px).
Screenshot: `.scratch/product-gaps-dec/qa-shots/desktop-dark-search-page.png`.

F5. **Low.** Team rows on a 375px phone wrap their five buttons over three lines (Rename, Set manager, Move, Add member, Members, delete), which is busy now that Rename is added.
Screenshot: `.scratch/product-gaps-dec/qa-shots/phone-light-team-rename-dialog.png`.

F6. **Nit.** `web/src/shared/components/FormDialog.tsx` and `FieldErrors.tsx` were reformatted from single to double quotes, which makes the diff noisy and differs from the rest of the code.

F7. **Nit, pre-existing.** `presenceLabel` and the visibility option "Private — only invited members" still use the em dash, against the writing rule.

F8. **Unrelated or environment, not verified on the base.** `meetings.y-chat.spec.ts` "a file large enough to go up in parts arrives whole" times out in `setInputFiles` (40 MB) on this loaded machine, twice.
No upload code in the web app changed in the diff, and the Go multipart change is only logging.
Worth one rerun on an idle machine.

## What I checked and found sound

- Org scoping: `claimChannelName` filters by `org_id`, the history `around` and `after` reads sit behind the channel's readability check (tests 1.9 and 1.20), search dates are bound parameters, `tidyName` runs before any write.
- Concurrency: the per-organization advisory lock makes two same-name creates give one channel (test 2.6).
- Refused file requests log who and what but never a URL or token (7.4), and the client still gets the uniform "access denied".
- The `tellRoomItsName` packet is best effort and logged, the rename stands (6.2).
- `apiFieldErrors` ignores a 5xx's fields, so a server failure stays a banner (2.12, 2.14).

## Screenshots worth showing the owner

All at `/home/himanshu-kumar-jha/Documents/Ongoing_Projects/teamUp-product-gaps-dec/.scratch/product-gaps-dec/qa-shots/`:

- `desktop-light-found-message.png`, `phone-dark-found-message.png`: a found message lit in place, and the "Jump to the newest" pill.
- `phone-dark-search-filters.png`, `desktop-dark-search-page.png`: the search page and the phone filters dialog.
- `desktop-light-org-appearance.png`, `phone-dark-org-appearance.png`: the Organization card.
- `phone-light-channel-taken-name.png`: a field error under the name.
- `phone-light-task-board.png`, `desktop-dark-task-detail.png`: presence on the assignee.
- `phone-light-team-rename-dialog.png`: team rows after a rename.

The full set (4 views of each screen, 44 images) is produced by `web/e2e/meetings.y-qashots.spec.ts` into `web/test-results/qa-shots/`.
No screen scrolled sideways at 375px, and I saw no contrast, truncation or overflow problem beyond F4 and F5.
