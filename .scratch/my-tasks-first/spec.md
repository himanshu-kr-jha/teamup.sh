# My tasks first on the board

Status: ready-for-agent
Date: 2026-12-13
Resolves: `.scratch/task-dashboard/issues/33-all-tasks-tab-shows-every-task-to-everyone.md`

## Context

The Tasks page (`web/src/features/tasks/TasksPage.tsx`) opens on Overview and has a Board tab (`?tab=board`).
The Board (`web/src/features/tasks/BoardView.tsx`) has three scope tabs: "My tasks" (the default today), "Team tasks" (only for people who manage somebody) and "All tasks".
"All tasks" calls `GET /api/tasks` with no `scope`, and the server (`internal/tasks/routes.go` `ListTasks`, `internal/tasks/tasks.go` `ListTasks`) applies no person filter, so every member sees every non-deleted task in the organization.
`GetTaskFor` (`internal/tasks/tasks.go`) lets any member open any task by its id.
"My tasks" has a "Which of my tasks" choice (All of mine, Assigned to me, Created by me, Added to), kept per person on the device (`boardFilters.ts` `rememberedMineAs`).
On "All of mine" each card carries chips (`data-testid="task-mine"`) saying how it is yours, from the `mine` array the server fills in `attachMine` with one extra statement (PR #134, migration 0054).
Today `mine` is only filled when the caller asked for `scope=mine`; the "All tasks" and "Team tasks" lists carry no `mine`, so the board cannot tell your cards from anybody else's.
Followers are rows in `task_watchers`; the detail page calls this "Follow this task" / "Stop following", and the board calls it "Added".
The list is capped at `maxListedTasks = 1000`, chosen open work first, then the most recent finished work, with no paging.
On a phone the board shows one column at a time, picked from pills with counts.
Theme tokens live in `web/src/styles/globals.css` (`--primary: 239 84% 67%` in both themes, `--card`, `--muted-foreground`, `--border`), and dark mode is the `dark` class (`tailwind.config.ts` `darkMode: 'class'`).

## Owner decisions

Quoted from the owner's request of 2026-12-13 (lightly cleaned):

> "Any member can see and open every task in the organization [this is intended - keep it]."

> "In the Tasks tab, a person's own tasks should come first, at the top."

> "The first screen, where we see all the tasks, should contain the tasks he has been assigned, tasks he assigned to himself, and tasks he follows (watches)."

> "Those should be there, but coloured differently from someone else's task, so the user clearly understands which are their tasks. Do the UX/UI design."

This settles ticket 33: an unscoped `GET /api/tasks` returning the whole organization, and any member opening any task, are the intended product, not a bug.

Decided by the owner on 2026-12-13, answering the open question about where the Tasks tab lands:

- The Tasks tab itself opens on the Board, scope "All tasks", with the person's own tasks on top and styled as theirs (the design below).
  Overview stays reachable as a tab (`?tab=overview`) but is no longer the landing page.
  This holds for everybody, an employee (`self` scope) and a manager alike, and an unknown or not-allowed `tab` falls back to the Board too.
- Every member may see and open every task in their organization (as above).
- Everything else follows this spec's own defaults ("Defaults chosen without asking").

## Design

### Where it applies

The Board opens on "All tasks" instead of "My tasks", because that is the screen where everybody's tasks are seen and the owner wants yours on top of it.
The scope tab order stays "My tasks", "Team tasks", "All tasks"; only the selected default changes.
The scope you pick is kept per person on this device, the same way "Which of my tasks" is kept, so somebody who prefers "My tasks" gets it back next time.
The board also reads and writes the scope in the address, `?tab=board&scope=mine|team|all`, so a link or a test can open a given scope; the address wins over the remembered choice.
"Yours first" and the "yours" styling apply on "All tasks" and on "Team tasks", the two scopes that mix your work with other people's.
"My tasks" is unchanged: every card there is yours, so painting every card would say nothing; its chips keep saying how each is yours on "All of mine".
The Tasks page itself now opens on the Board (owner decision 2026-12-13): `/tasks` with no `tab` shows the Board on "All tasks"; Overview is the first tab still, reached with a click or `?tab=overview`.

### What counts as yours

A task is yours, for ordering and colour, when either of these holds for the person looking:

1. **Assigned to you**: its assignee is you, or you raised it and nobody is assigned yet.
   This is the existing `assigned` reason in `mineOf`, and it covers "assigned to himself" in both forms (picking yourself as assignee, or creating it with nobody on it).
2. **Following**: you are in its `task_watchers`, whether you followed it yourself or somebody added you.
   This is the existing `added` reason.

A task you **created for somebody else** (the `created` reason) does **not** count as yours on "All tasks" or "Team tasks".
Why: the owner listed exactly three kinds and this is not one of them.
It is also the problem PR #134 fixed: a manager hands out dozens of tasks, and if those counted, the top of every column would fill with other people's work under the manager's colour, burying what is actually theirs to do.
A creator who wants a handed-out task on top can press "Follow this task" on it, and "My tasks" > "Created by me" still lists them all.

### Order

Within every column on the wide board, in the wide list view, and in the phone's one-column list, cards come in three groups:

1. Assigned to you (including ones you also follow).
2. Following, and not assigned to you.
3. Everyone else.

Inside each group the order the server returns today is kept (position, then newest first), so the sort is a stable partition and nothing else moves.
Every filter (search, status, label, priority, due date, team, person) narrows first and the grouping applies to what is left, so filters work exactly as today.
Column counts and the phone pills' counts stay the total of the column, not just yours.
When a column has cards in group 1 or 2 and also in group 3, a divider reading "Everyone else" sits between your last card and the first of everyone else's.
When a column has only yours or only everyone else's, there is no divider.

### How yours look

A card that is yours gets three things, so colour is never the only signal:

- **A stripe**: a 4px bar in `primary` down the card's left edge, inside its rounded corner.
  It is drawn without shifting the card's content (for example an absolutely placed `before:` bar), so titles of your cards and others' line up.
- **A tint**: the card stays opaque `bg-card`, with `primary` laid over it at 4% in light mode and 12% in dark mode (for example a `background-image: linear-gradient(hsl(var(--primary) / 0.04), ...)` over `bg-card`).
  The column's own colour must not show through the card.
  4% in light mode is chosen because `--muted-foreground` (#64748b) on white is 4.8:1 and on a 6% indigo tint drops to about 4.4:1, under WCAG AA; at 4% it stays about 4.6:1.
- **A chip** saying why, placed first in the card's chip row, before priority:
  - "Assigned to you" with a `UserRound` icon.
  - "Following" with an `Eye` icon.
  - A task that is both shows both, "Assigned to you" first.
  The chip is `variant="outline"`, `border-primary/40`, `bg-primary/10`, text in `text-foreground`, icon in `text-primary` and `aria-hidden`.
  The text is `text-foreground` rather than `text-primary` because `primary` (#6366f1) on white is only about 4.5:1, and less on its own tint.
  It keeps `data-testid="task-mine"`.

Other people's cards look exactly as they do today.
A card that is yours and restricted (for example one you follow but may not edit) keeps its dashed border, lock icon and restriction note, gets the stripe and chip, and the tint replaces `bg-muted/40`.
The drag preview of your card keeps the stripe, tint and chip.

Accessibility:

- The card's title link gets `aria-describedby` pointing at its chips, so a screen reader hears "Assigned to you" or "Following" after the title.
- The divider is `role="separator"` with the visible text "Everyone else".
- Contrast targets, in both themes: chip text at least 4.5:1 on the chip; the stripe at least 3:1 against the card and against the column behind it; muted text (description, assignee, due date, project) at least 4.5:1 on the tinted card.

### Vocabulary

The same words are used everywhere a task says how it is yours, so `MINE_WORDS` in `boardFilters.ts` becomes `assigned: 'Assigned to you'`, `created: 'Created by you'`, `added: 'Following'`.
The "Which of my tasks" option "Added to" is renamed "Following", matching the detail page's "Follow this task".
The Overview's "Added to" column is not changed here (see "Out of scope").

### Phone width

At 390px the scope tabs already scroll; "All tasks" being selected adds no toolbar row (it has no extra filters).
Chips wrap inside the card; nothing scrolls sideways.
The stripe, tint, chips and divider look the same as on the wide board.

### Server and performance

The server works out the reasons and the client does the ordering.

- `ListTasks` fills `mine` for the viewer on every board list (`Filters.Viewer` set), not only for `scope=mine`; it uses the existing `attachMine`, one statement for the whole page whatever its size.
  An internal list with no viewer still carries no `mine`.
  `mine` keeps returning `created` too; the client ignores it for ordering and colour outside "My tasks".
- The 1000-row cap must not drop your work: when a viewer is set and no `Mine` filter is, the inner `ORDER BY` becomes `t.status = 'done'`, then "yours" (assignee is the viewer, or reporter is the viewer with no assignee, or an `EXISTS` on `task_watchers` for the viewer) first, then the existing recency.
  All open work still outranks all finished work, as the cap does today; among open work, yours survives first.
- The client does a stable partition per column in a small pure function (for example `ownFirst` in `boardFilters.ts`), so it is unit tested and runs once per render over at most 1000 cards.
- No new endpoint, no new column, no migration.

## Acceptance criteria

Go tests live in `internal/tasks`; Playwright specs in `web/e2e`; Vitest in `web/src/features/tasks`.
Every criterion names the test that proves it; a new test name is the one to create, an existing one is to be kept or updated as stated.

### Ticket 33: visibility is intended

1. Given Alice, a member who manages nobody and is not an organization admin, and a task between two other people in her organization,
   When she calls `GET /api/tasks` with no scope and `GET /api/tasks/:id` for that task,
   Then the list contains the task and the read answers 200, each carrying `can` with `delete` and `reassign` false (she has no authority over its people).
   `can.edit` stays true as today: any member may change a task's own fields (`attachAbilities`), and this work does not change that.
   Test: `TestEveryMemberMayListAndOpenEveryTaskInTheirOrganization` (`internal/tasks/routes_test.go`).
2. Given the same task,
   When a member of another organization lists tasks or asks for it by id,
   Then it is absent from the list and the read answers 404.
   Test: same test as 1.
3. Given the decision above,
   When this work merges,
   Then `docs/adr/0002-every-member-reads-every-task.md` records that every member may list and open every task in their organization (owner decision 2026-12-13), that the dashboard's "own work only" (`.scratch/task-dashboard/spec.md`) is about `GET /tasks/dashboard` and stays, and that ticket 33 is resolved by it.
   Proof: review of the ADR in the PR.

### Server

4. Given Mia with one task assigned to her, one she raised with no assignee, one she follows, one she follows and is assigned, one she created for Alice, and one she has nothing to do with,
   When the board lists with no scope and Mia as viewer,
   Then the reasons are `[assigned]`, `[assigned]`, `[added]`, `[assigned, added]`, `[created]` and absent (or empty) respectively, and each task appears once.
   Test: `TestTheWholeBoardSaysWhichTasksAreTheViewers` (`internal/tasks/mine_all_test.go`).
5. Given the same tasks,
   When the board lists with `scope=team` for a manager who is the viewer,
   Then every returned task carries the viewer's reasons in the same way.
   Test: same test as 4.
6. Given a list with no viewer (an internal read),
   When it is made,
   Then no task carries `mine`.
   Test: the existing last block of `TestAllOfMineHasEveryKindAndSaysWhichEachIs` (`internal/tasks/mine_all_test.go`), kept passing unchanged.
7. Given an organization with 1000 open tasks of other people, all newer than one open task assigned to Mia and one open task Mia follows,
   When the board lists with no scope and Mia as viewer,
   Then both of Mia's tasks are in the 1000 returned.
   And given 1000 open tasks plus finished tasks of Mia's, the finished ones do not push out any open task.
   Test: `TestTheTaskListCapKeepsTheViewersOpenWorkFirst` (`internal/tasks/tasks_test.go`), seeding with `generate_series` as `TestTheTaskListCapDropsOldFinishedWorkBeforeOpenWork` does; that existing test keeps passing.
8. Given boards of 40 and of 400 cards with a mix of the viewer's and other people's tasks,
   When each is listed with no scope and a viewer,
   Then both cost the same number of statements, at most one more than the budget of `TestABoardResolvesItsAbilitiesInOnePassNotOnePerCard` today.
   Test: `TestTheWholeBoardSaysWhichAreMineWithoutAStatementPerCard` (`internal/tasks/tasks_test.go`), using `countingTracer`.
9. Given `GET /api/tasks?scope=mine&as=...` for every `as`,
   When it is called,
   Then the tasks and reasons are exactly as today.
   Test: `TestAllOfMineHasEveryKindAndSaysWhichEachIs` and the existing `routes_test.go` list tests, unchanged and passing.

### Client logic

10. Given a column's tasks in server order with reasons `[]`, `[added]`, `[assigned]`, `[created]`, `[assigned, added]`, `[]`,
    When `ownFirst` orders them,
    Then the result is the two assigned (in their original relative order), then the followed one, then the rest in original order, and `[created]` counts as everyone else.
    Test: `ownFirst keeps order inside each group` (`web/src/features/tasks/boardFilters.test.ts`).
11. Given no remembered scope and no `scope` in the address,
    When the board opens,
    Then "All tasks" is selected; given a remembered "My tasks", "My tasks" is selected; given `?scope=team` for somebody who manages nobody, "All tasks" is selected.
    Test: `the board's scope comes from the address, then what you chose last, then All tasks` (`web/src/features/tasks/boardFilters.test.ts`, on the pure helper that resolves it).

### Board, wide screen

12. Given Mia with a task assigned to her, a task she follows, a task she created for Alice, and tasks of other people in To Do,
    When she opens `/tasks?tab=board` with nothing remembered,
    Then "All tasks" is selected, and the To Do column lists her assigned task first, her followed task second, then the divider "Everyone else", then the others including the one she created for Alice.
    Test: `the board opens on All tasks with yours on top` (`web/e2e/dashboard.y-minefirst.spec.ts`).
13. Given the same board,
    When she looks at her cards,
    Then each has a chip reading "Assigned to you" or "Following", its title link's accessible description contains that text, and other people's cards (including the one created for Alice) have no `task-mine` chip.
    Test: `your cards say why they are yours, in words` (`web/e2e/dashboard.y-minefirst.spec.ts`).
14. Given the same board in light mode,
    When the computed styles are read,
    Then each of her cards has a primary-coloured stripe 4px wide on its left edge and a background that differs from `--card` and is opaque, others' cards have neither, and the title of her card starts at the same x as the title of an other's card in the same column.
    Test: `your cards are striped and tinted, and nothing shifts` (`web/e2e/dashboard.y-minefirst.spec.ts`).
15. Given the board in light and in dark mode (`as('mia', { theme: 'dark' })`),
    When contrast is measured from computed colours with a small WCAG helper in the spec,
    Then chip text is at least 4.5:1 on the chip, muted card text at least 4.5:1 on the tinted card, and the stripe at least 3:1 against both the card and the column body.
    And a screenshot of each theme is saved to `test-results/mine-first-{light,dark}.png` for review.
    Test: `yours reads clearly in light and dark` (`web/e2e/dashboard.y-minefirst.spec.ts`).
16. Given the same board,
    When she searches for a word in one of her tasks and in one of somebody else's, then filters by priority, label and due date in turn,
    Then only matching cards show, hers still first with the divider only when both groups remain, and the column counts equal the visible cards.
    Test: `filters narrow both groups and keep yours first` (`web/e2e/dashboard.y-minefirst.spec.ts`).
17. Given the list layout,
    When she switches from board to list,
    Then her cards come first across the whole list, followed by the "Everyone else" divider and the rest.
    Test: `the list layout puts yours first too` (`web/e2e/dashboard.y-minefirst.spec.ts`).
18. Given Mia on "Team tasks",
    When the board shows her team's work and one task of the team (assigned to Alice) is one she follows,
    Then that card is first in its column, striped and chipped "Following", as on "All tasks".
    (The e2e seed has Mia manage Backend without being a member of it, so a team task cannot be assigned to her there; "assigned" on Team tasks is proven by criterion 5.)
    Test: `Team tasks puts yours first too` (`web/e2e/dashboard.y-minefirst.spec.ts`).
19. Given Mia on "My tasks" with "All of mine",
    When the board shows,
    Then no card has the stripe or tint, and the chips read "Assigned to you", "Created by you" and "Following".
    Test: the existing `a manager's own list is their own work, and what they handed out is apart` (`web/e2e/meetings.y-mytasks.spec.ts`), updated to open `?tab=board&scope=mine`, to expect the new chip words, the option name "Following" instead of "Added to", and no stripe.
20. Given an other person's task on "All tasks",
    When the owner assigns it to Mia, or Mia presses "Follow this task" on its detail page and returns to the board,
    Then without a manual reload it moves to the top of its column with the matching chip; when she presses "Stop following" and returns, it goes back among everyone else.
    Test: `becoming yours moves a card up, and letting go moves it back` (`web/e2e/dashboard.y-minefirst.spec.ts`).
21. Given Mia drags her own card to another column,
    When the drag is under way and after it lands,
    Then the drag preview shows the stripe and chip, and the card lands among hers at the top of the new column.
    Test: `a card of yours keeps its look while dragged and lands among yours` (`web/e2e/dashboard.y-minefirst.spec.ts`).
22. Given Mia picks "My tasks" and reloads,
    When the board opens again,
    Then "My tasks" is selected; and opening `/tasks?tab=board&scope=all` selects "All tasks" whatever is remembered.
    Test: `the scope you pick is kept, and the address wins` (`web/e2e/dashboard.y-minefirst.spec.ts`).

### Board, phone

23. Given Mia on a phone (`as('mia', { phone: 'android' })`, 390px),
    When she opens the board,
    Then "All tasks" is selected, no extra toolbar row appears for it, the To Do list has her cards first, then the divider, then the rest, each of hers with stripe and chip, and the page has no horizontal scroll (`document.documentElement.scrollWidth <= innerWidth`).
    And a screenshot is saved to `test-results/mine-first-phone.png`.
    Test: `on a phone yours come first, and nothing scrolls sideways` (`web/e2e/dashboard.y-minefirst.spec.ts`).
24. Given the same phone board,
    When she picks another column's pill,
    Then that column is ordered the same way, and each pill's count is the total of its column.
    Test: same test as 23.

### No regressions

25. Given the existing board, dashboard and task specs,
    When `make check` runs,
    Then they pass; a spec that asserted the counts or contents of the old default ("My tasks") is changed only to open `?tab=board&scope=mine`, and a spec that relied on `/tasks` landing on Overview is changed only to open `?tab=overview`, with their assertions otherwise unchanged.
    Tests: `web/e2e/dashboard.spec.ts` sections 5a and 7, `web/e2e/dashboard.y-blockedon.spec.ts`, `web/e2e/meetings.y-mytasks.spec.ts`, `web/e2e/meetings.y-tasknews.spec.ts`, `web/e2e/meetings.y-tasklong.spec.ts`, `web/e2e/meetings.y-ux.spec.ts`, `web/e2e/meetings.y-shortcuts.spec.ts`, `web/e2e/responsive.spec.ts`, and all of `go test ./internal/tasks/...`.
26. Given the Overview, By person, Scrum, History and Contribution tabs,
    When this ships,
    Then they are unchanged once opened by their `tab` (Overview now by `?tab=overview`), and `GET /tasks/dashboard` still limits an employee to their own work.
    Test: `web/e2e/dashboard.spec.ts` section 1 (`Alice: two tabs, her tasks, nobody else` and `asking the API for somebody else's work shows nothing of theirs`) and `internal/tasks/dashboard_test.go`, unchanged and passing.
27. Given the new spec runs alongside the others on one seeded server,
    When it creates tasks,
    Then it names them with a timestamp, finds cards by those names rather than by counts of the whole organization, and deletes what it made in `afterAll`, as `meetings.y-mytasks.spec.ts` does.
    Test: review of `web/e2e/dashboard.y-minefirst.spec.ts`, and it passing three times in a row with `--repeat-each=3`.

### Tasks page lands on the Board (owner decision 2026-12-13)

28. Given an address with no `tab`, an unknown `tab`, or a `tab` the person's scope does not allow,
    When the Tasks page resolves which tab to show,
    Then it is the Board; a known, allowed `tab` (including `overview`) is still honoured, and with the scope still unknown a real tab is honoured.
    Test: `opens on the Board` in `web/src/features/tasks/dashboard/logic.test.ts` (replacing the old `opens on Overview`), plus the existing resolveTab cases there updated from `overview` to `board` as the fallback.
29. Given Alice, an employee, and Mia, a manager, with nothing remembered,
    When each opens `/tasks` with no query,
    Then the "Task views" tab strip has "Board" selected, the Board's "All tasks" scope is selected, Mia's own task is first in its column with its chip, and "Overview" is still a tab that, when clicked, shows the Overview and puts `tab=overview` in the address.
    Test: `the Tasks tab opens on the Board, and Overview is a tab away` (`web/e2e/dashboard.y-minefirst.spec.ts`).
30. Given the phone (`as('mia', { phone: 'android' })`),
    When she opens `/tasks` with no query,
    Then the Board with "All tasks" is what she sees, with no horizontal scroll.
    Test: same test as 23 (it opens `/tasks` with no query).

## Defaults chosen without asking

- The Board opens on "All tasks" (it was "My tasks"), and the choice is remembered per person per device.
- (Superseded by the owner decision of 2026-12-13: the Tasks page lands on the Board, not Overview.)
- "Created by you for somebody else" is not yours for ordering and colour on "All tasks" and "Team tasks"; follow it to bring it up.
- "Assigned to you" includes a task you raised that nobody is assigned to yet, as "My tasks" already does.
- Yours first and the colour apply on "All tasks" and "Team tasks", not on "My tasks".
- Assigned to you ranks above Following.
- Colour comes from the existing `primary` token: a 4px stripe, a 4% (light) / 12% (dark) tint over `card`, and an outline chip with foreground text; no new colour token.
- The chip words are "Assigned to you", "Created by you" and "Following" everywhere, replacing "Assigned", "Created" and "Added"; the "Added to" filter option becomes "Following".
- A divider reading "Everyone else" separates yours from others' in a column; column and pill counts stay totals.
- The board's scope is in the address as `scope=`.
- The server fills the reasons (one statement per page) and keeps your open work inside the 1000-row cap; the client orders.

## Out of scope

- Restricting who may see or open a task; the owner has decided everyone may (ticket 33).
- Paging or virtualising the board beyond the 1000-row cap.
- An "Only mine" toggle on "All tasks"; "My tasks" is that view.
- Renaming the Overview's "Added to" column or other dashboard wording.
- Changing what "following" notifies, or making the creator an automatic follower.
- Manual reordering of cards inside a column.
- The mobile app shell (`mobile/`) beyond what the web board already does at phone width.
