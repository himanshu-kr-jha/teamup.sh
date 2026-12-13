# Test matrix: my tasks first on the board

Written by the independent tester on 2026-12-13, before any implementation, from `spec.md` alone.
Every red test below was run and fails on an assertion, not on a build error.
The Go stub-free tests go through `Service.ListTasks` and the HTTP routes; the only non-test code added is two stubs in `web/src/features/tasks/boardFilters.ts` (`ownFirst`, `resolveBoardScope`, marked `TODO(impl)`).

How to run only these:

- Go: `. web/e2e/test-services.env && scripts/with-test-lock.sh go test ./internal/tasks/ -count=1 -run 'TestEveryMemberMayListAndOpenEveryTaskInTheirOrganization|TestTheWholeBoardSaysWhichTasksAreTheViewers|TestTheTaskListCapKeepsTheViewersOpenWorkFirst|TestTheWholeBoardSaysWhichAreMineWithoutAStatementPerCard|TestAllOfMineHasEveryKindAndSaysWhichEachIs'`
- Vitest: `cd web && npx vitest run src/features/tasks/boardFilters.test.ts src/features/tasks/dashboard/logic.test.ts`
- Playwright: `make e2e ARGS="e2e/dashboard.y-minefirst.spec.ts e2e/meetings.y-mytasks.spec.ts"`
- ADR: `.scratch/my-tasks-first/check-adr.sh`

| Criterion | Test file : test name | Kind | Red now |
| --- | --- | --- | --- |
| 1 | `internal/tasks/routes_test.go` : `TestEveryMemberMayListAndOpenEveryTaskInTheirOrganization` | go | no, already green (criterion reworded: `can.delete`/`can.reassign` false; `can.edit` is true for every member today and stays so) |
| 2 | `internal/tasks/routes_test.go` : `TestEveryMemberMayListAndOpenEveryTaskInTheirOrganization` | go | no, already green |
| 3 | `.scratch/my-tasks-first/check-adr.sh` | check | yes: `docs/adr/0002-every-member-reads-every-task.md` missing |
| 4 | `internal/tasks/mine_all_test.go` : `TestTheWholeBoardSaysWhichTasksAreTheViewers/all_tasks` | go | yes: `mine` empty on an unscoped list with a viewer |
| 5 | `internal/tasks/mine_all_test.go` : `TestTheWholeBoardSaysWhichTasksAreTheViewers/team_tasks` | go | yes: `mine` empty on `scope=team` |
| 6 | `internal/tasks/mine_all_test.go` : `TestAllOfMineHasEveryKindAndSaysWhichEachIs` (last block) | go | no, already green |
| 7 | `internal/tasks/tasks_test.go` : `TestTheTaskListCapKeepsTheViewersOpenWorkFirst` (and `TestTheTaskListCapDropsOldFinishedWorkBeforeOpenWork` kept) | go | yes: the cap drops the viewer's two old open tasks |
| 8 | `internal/tasks/tasks_test.go` : `TestTheWholeBoardSaysWhichAreMineWithoutAStatementPerCard` | go | yes: no card marked as the viewer's (budget 5, equal cost at 40 and 400) |
| 9 | `internal/tasks/mine_all_test.go` : `TestAllOfMineHasEveryKindAndSaysWhichEachIs`; existing `routes_test.go` list tests | go | no, already green |
| 10 | `web/src/features/tasks/boardFilters.test.ts` : `ownFirst keeps order inside each group`, `treats a card with no reasons at all as everybody else, and leaves its input alone` | vitest | yes: stub returns server order |
| 11 | `web/src/features/tasks/boardFilters.test.ts` : `the board's scope comes from the address, then what you chose last, then All tasks` | vitest | yes: stub returns `mine` |
| 12 | `web/e2e/dashboard.y-minefirst.spec.ts` : `the board opens on All tasks with yours on top` | e2e | yes: "My tasks" is selected by default |
| 13 | `web/e2e/dashboard.y-minefirst.spec.ts` : `your cards say why they are yours, in words`; `boardFilters.test.ts` : `are the same everywhere a task says so` | e2e, vitest | yes: no `task-mine` chip on All tasks; `MINE_WORDS` still "Assigned/Created/Added" |
| 14 | `web/e2e/dashboard.y-minefirst.spec.ts` : `your cards are striped and tinted, and nothing shifts` | e2e | yes: no stripe |
| 15 | `web/e2e/dashboard.y-minefirst.spec.ts` : `yours reads clearly in light and dark (light)`, `(dark)` | e2e | yes: no stripe (contrast checked once it exists) |
| 16 | `web/e2e/dashboard.y-minefirst.spec.ts` : `filters narrow both groups and keep yours first` | e2e | yes: no "Everyone else" divider |
| 17 | `web/e2e/dashboard.y-minefirst.spec.ts` : `the list layout puts yours first too` | e2e | yes: no divider in the list |
| 18 | `web/e2e/dashboard.y-minefirst.spec.ts` : `Team tasks puts yours first too` | e2e | yes: no "Following" chip on Team tasks (criterion reworded to a followed team task: Mia manages Backend but is not on it in the e2e seed) |
| 19 | `web/e2e/meetings.y-mytasks.spec.ts` : `a manager's own list is their own work, and what they handed out is apart` (desktop and phone), updated | e2e | yes: no "Following" option in "Which of my tasks" |
| 20 | `web/e2e/dashboard.y-minefirst.spec.ts` : `becoming yours moves a card up, and letting go moves it back` | e2e | yes: no divider |
| 21 | `web/e2e/dashboard.y-minefirst.spec.ts` : `a card of yours keeps its look while dragged and lands among yours` | e2e | yes: drag preview has no chip |
| 22 | `web/e2e/dashboard.y-minefirst.spec.ts` : `the scope you pick is kept, and the address wins` | e2e | yes: no `scope=` in the address |
| 23 | `web/e2e/dashboard.y-minefirst.spec.ts` : `on a phone yours come first, and nothing scrolls sideways` | e2e | yes: `/tasks` does not land on the Board |
| 24 | `web/e2e/dashboard.y-minefirst.spec.ts` : `on a phone yours come first, and nothing scrolls sideways` | e2e | yes: same test |
| 25 | existing specs listed in the criterion, plus `go test ./internal/tasks/...` | manual | no: green on main; the builder runs them after the change (see note) |
| 26 | `web/e2e/dashboard.spec.ts` section 1; `internal/tasks/dashboard_test.go` | e2e, go | no, already green on main (see note) |
| 27 | review of `web/e2e/dashboard.y-minefirst.spec.ts`, and `--repeat-each=3` | manual | no: review item; the spec stamps titles, reads order relative to its own cards and deletes them in `afterAll` |
| 28 | `web/src/features/tasks/dashboard/logic.test.ts` : `opens on the Board`, `keeps a deep link`, `turns an employee away from a manager tab` | vitest | yes: `resolveTab` falls back to `overview` |
| 29 | `web/e2e/dashboard.y-minefirst.spec.ts` : `the Tasks tab opens on the Board, and Overview is a tab away` | e2e | yes: "Board" is not the selected task view |
| 30 | `web/e2e/dashboard.y-minefirst.spec.ts` : `on a phone yours come first, and nothing scrolls sideways` | e2e | yes: same test as 23 |

Totals: 30 criteria; 23 red, 5 already green (1, 2, 6, 9, 26), 2 manual (25, 27).

Notes for the builder:

- The e2e look checks are in `web/e2e/support/mineLook.ts` and read computed styles only.
  The stripe may be a `::before`/`::after` bar, a left border, an inset box shadow or a child bar, as long as it is about 4px of `--primary` down the left edge.
  The tint is read as `background-color` with any gradient composited over it; the card's own `background-color` must be opaque.
  These helpers were checked against a hand-made card built exactly as the spec describes (4%/12% tint, `before:` stripe, outline chip), in light and dark, and pass there.
- The owner decision makes `/tasks` land on the Board, so existing specs that open `/tasks` with no `tab` and expect Overview have to open `?tab=overview` instead (criterion 25).
  Candidates: `web/e2e/dashboard.spec.ts` (`openTasks(page)` calls, including `Alice: a deep link to the scrum tab falls back to Overview`, which now falls back to the Board), `meetings.spec.ts` around lines 995-1080, `meetings.y-fixes.spec.ts`, `meetings.y-callmarks.spec.ts`, `meetings.y-addpeople.spec.ts`, `meetings.y-effects.spec.ts`, `meetings.y-loading.spec.ts`, `meetings.y-deploy.spec.ts`; only those that assert Overview content need the change.
- Criterion 1 originally asked for `can.edit` false; the server gives every member `edit: true` on every task by design (`attachAbilities`), so the criterion now checks `delete` and `reassign`, which is what a member without authority actually lacks.
