# 33 - "All tasks" returns the whole organisation's tasks to any employee

Status: resolved
Type: bug
Severity: medium

## What is wrong

`spec.md` says the server decides scope and an employee sees only their own work.
`GET /tasks` does the opposite when `scope` is omitted:

- `internal/tasks/routes.go:108-113` `switch c.Query("scope")` has cases for `team` and `mine` and no default, so no `Involving` / `ManagedBy` filter is applied and `ListTasks` (`internal/tasks/tasks.go:196`) returns every non-deleted task in the org.
- `web/src/features/tasks/TasksPage.tsx:155` shows the "All tasks" tab to everybody, and `:101-103` sends no scope for it.

## How a user hits it

Any employee clicks "All tasks" and reads every colleague's tasks, including titles and descriptions, with their `can` flags. Calling `GET /api/tasks` directly does the same.

## Simple fix

Give the switch a `default` that, for a caller who is not an org admin, sets `filters.Involving = &cl.UserID`. Optionally hide the "All tasks" tab for non-admins. Check `internal/tasks/routes_test.go` for tests that rely on the unscoped list.

## Comments

2026-12-13, audit: still as described; needs the owner's decision.
`internal/tasks/routes.go:144-163` still applies no filter when `scope` is empty, so `GET /api/tasks` returns every task in the organization to any member.
The board still shows "All tasks" to everybody (`web/src/features/tasks/BoardView.tsx:318`) and sends no scope for it (`:162-163`, commented "'all' is everything in the organization"), so the code treats this as intended.
`GetTaskFor` (`internal/tasks/tasks.go:780`) also lets any member open any task by its id.
The dashboard spec (`.scratch/task-dashboard/spec.md:12-16`) limits an employee to their own work, but it is about `GET /tasks/dashboard`, not the board.
The owner must decide whether every member may read every task on the board; if not, add the default filter suggested above, hide the tab for members, and decide the same for opening a task by id.

2026-12-13, owner decision: every member may see and open every task in the organization; this is intended and stays.
The unscoped `GET /api/tasks`, the "All tasks" tab for everybody, and `GetTaskFor` opening any task are the product, not a bug, so no default filter is added.
The follow-up design (your own tasks first on the board, coloured and labelled as yours, with a test pinning this visibility) is in `.scratch/my-tasks-first/spec.md`.
Resolved.
