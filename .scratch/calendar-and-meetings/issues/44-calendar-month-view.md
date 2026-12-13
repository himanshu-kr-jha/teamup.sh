# Month, week and day views on the calendar

Status: resolved
Severity: Low
Asked for by: the user, "in calendar, have monthly view, weekly and daily view".

## Comments

2026-11-08, orchestrator: decision 54.
`web/src/features/calendar/MonthGrid.tsx`, `layout.ts` (`viewFrom`, month days, `itemsOnDay`), and the switch in `CalendarPage.tsx`.
Found by the end-to-end test and fixed before it shipped: the list of a day's items covered the day, so clicking the space between them did nothing.
Verified: unit tests in `layout.test.ts`, and the end-to-end test (switch, address, next and previous month, details, opening a day, reload, no sideways scroll on a phone).

2026-12-13, audit: done.
`web/src/features/calendar/MonthGrid.tsx`, `layout.ts:54` (`viewFrom`) and `:96` (`itemsOnDay`), and the month, week and day switch in `CalendarPage.tsx:331-341` (a day opens from the month).
Tests: `web/src/features/calendar/layout.test.ts` and `web/e2e/meetings.y-more.spec.ts:295` ("month, week and day, with the choice kept in the address, and a day opened from the month").
