# 02 Board: the Project filter

Status: ready-for-agent
Blocked by: 01

In web/src/features/tasks/BoardView.tsx, add a Project multi-select beside Label, Priority and Due, on the desktop bar and in the phone filter row.
It lists No project first, then every project (key and name), with a search box.
It goes into the board's request (`ask` in BoardView), so counts and paging come from the server.

Keep it in the address as `?projects=PHO,TEA,none` (keys) and on the device per user, with the address first, in web/src/features/tasks/boardFilters.ts beside `rememberedBoardScope`.
Unknown keys are dropped quietly.

Also:
- Creating a task while exactly one project is ticked starts it in that project (CreateTaskDialog).
- The empty board under a project filter says so and offers Clear project filter.
- Clear filters, where it exists, clears projects.

Tests: unit tests for reading and writing the address and the device memory; an e2e that ticks two projects and No project, checks the cards and counts, reloads and keeps the choice, opens a shared link with the keys, and creates a task with one project ticked.
Screenshots at 1440px and 390px, light and dark, looked at by eye: the trigger text, the open list, and nothing overflowing.
