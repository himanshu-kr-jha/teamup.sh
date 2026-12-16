# Builder notes on the QA tests

Entries are cases where a test looks wrong against the spec, with what was done.
No QA test was edited, skipped or loosened.
Each of these four fails for a reason in the test itself, not in the product.

## 3.6 `a call ended elsewhere turns to ended on an open list` (meetings.y-callslist.spec.ts)

The test starts a call as Pat with Olivia as the only invitee, and Pat ends it.
Nobody ever joins, so the call ends unanswered, and the list has always said "Missed" for a call that ended with no answer (`missedMark`, `missedReason: no_answer`).
The list does refresh: the badge goes from "active" to "Missed" within the test's 10 seconds, which is the behaviour the spec asks for.
The test's `/ended/i` can only match a call that was answered.

Proposal: have Olivia join the call (as `leaving a call shows it ended on the list at once` does) before Pat ends it, or start the call in a channel (as 3.7 does), where there is no "no answer".

## 4.6 `a team is renamed from its row, and a taken name is said under the field` (meetings.y-rename.spec.ts)

The second half finds the row of the team now called "Renamed NNN" and clicks `getByRole('button', { name: 'Rename' })`.
That name is a substring match, and the row's Delete button is called "Delete the team Renamed NNN" (an existing label that `meetings.y-ux.spec.ts` relies on), so the locator matches two buttons and Playwright refuses with a strict-mode violation.
The first half passes because "Throwaway NNN" does not contain "Rename".

Proposal: `getByRole('button', { name: 'Rename', exact: true })`, or a throwaway name that does not contain the word.

## 5.4 `the board reads presence once` (meetings.y-taskpresence.spec.ts)

The test counts every request whose path starts with `/api/presence/`, after a full page load of the board.
The app sends `PUT /api/presence/zone` once on every page load (`useKeepTimeZone`, by design: "once per page load"), and the board needs the roster once, so the floor is 2 and the test's `<= 1` cannot hold.
The board does ask for the roster once, for the whole page, and not per card: the trace shows one `GET /api/presence/availability` for the load and no more.

Proposal: count only `GET` requests to `/api/presence/availability`.

## 5.5 `presence on a phone, dark` (meetings.y-taskpresence.spec.ts)

`const avatar = card.locator('span, div').filter({ has: dot }).first()` is meant to be the avatar's wrapper, but it is the first element in document order that contains the dot, which is the card's footer row, and `dot` is itself a locator scoped to `card`, which Playwright then looks for inside each candidate, so nothing matches and `avatar.boundingBox()` times out.
Even with a working locator, the first ancestor in document order would be the full-width footer, not the avatar, and the dot cannot be at that box's right edge.

Proposal: `const avatar = dot.locator('xpath=..')` (the dot's parent, which is the avatar's wrapper).
The implementation puts the dot in a wrapper the size of the avatar, 8 pixels, at its bottom right corner, with a ring.

## Existing tests changed

Two older tests pinned the old wording of a refused team name, which section 2 changes to "There is already a team called “NAME”." under the Name field:
`internal/org/team_names_test.go` (the sentence, with curly quotes) and `web/e2e/meetings.y-fixes.spec.ts` (looks for the sentence in the dialog, not in a banner).

## QA review of these notes (2026-12-15)

Test integrity: diffed against the acceptance-test commit 4f78295, no assertion was weakened, skipped or deleted by the builder.
The only two older tests the build touched (`internal/org/team_names_test.go`, `web/e2e/meetings.y-fixes.spec.ts`) were changed for the new wording and field placement of a refused team name, which section 2 of the spec requires.
I agree with both changes.

I agree with all four entries above.
Each was a flaw in my test, and I fixed the tests:

- 3.6: Olivia now joins the call before Pat ends it, which is what the spec says ("a call Olivia was in").
- 4.6: the Rename button is found with `exact: true`.
- 5.4: only `GET /api/presence/availability` is counted.
- 5.5: the avatar is the dot's parent, and the "footer does not grow" check now measures the same card with and without the dot (the old baseline, a card with nobody on it, is shorter by the avatar itself).
