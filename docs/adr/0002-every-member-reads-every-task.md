# 2. Every member reads every task in their organization

Date: 2026-12-13

Status: accepted

## Context

The Board's "All tasks" scope calls `GET /api/tasks` with no `scope`, and the server applies no person filter, so every member sees every task in their organization that is not deleted.
`GET /api/tasks/:id` (`GetTaskFor`) lets any member open any task of their organization by its id.
Ticket 33 (`.scratch/task-dashboard/issues/33-all-tasks-tab-shows-every-task-to-everyone.md`) asked whether this was a bug, because the task dashboard's spec (`.scratch/task-dashboard/spec.md`) says an employee sees their own work only.

## Decision

The owner decided on 13 December 2026 that every member may list and open every task in their organization.
This is the intended product, not a leak: a team works in the open, and anybody can find a task, read it and follow it.

The "own work only" rule of `.scratch/task-dashboard/spec.md` is about the dashboard, `GET /tasks/dashboard`, and it stays: an employee's Overview, By person, Scrum, History and Contribution views count only the work they may manage.
Seeing a task is not the same as having authority over it: `can.delete` and `can.reassign` are still false for a member who has no authority over the task's people.

Ticket 33 is resolved by this decision.

## Consequences

The Board puts the viewer's own tasks first on "All tasks" and "Team tasks", and marks them, so that seeing everybody's work does not bury one's own (`.scratch/my-tasks-first/spec.md`).
Tasks never cross organizations: a member of another organization gets nothing in a list and a 404 for a task's id.
Restricting who may see or open a task would need a new decision that supersedes this one.
