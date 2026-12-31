# Project filter for tasks

Status: ready-for-agent
Asked for: 29 Dec 2026, by the owner.

## What people get

On the task board, a Project filter sits beside Label, Priority and Due.
It lists every project with its key, plus No project, and any number can be ticked.
The board then shows only tasks in the ticked projects, and the column counts match.
The choice is kept on the device and in the page address, so a filtered board can be bookmarked or sent to someone.
Each project on the Projects page gets View tasks, which opens the board filtered to that project.
The task dashboard (Overview, By person, Scrum, Contribution, History) can be narrowed to projects the same way.

## Owner decisions (29 Dec 2026)

- Several projects at once, not one.
- No project is offered, for tasks that belong to no project.
- Also on the Projects page (View tasks), on the dashboard and scrum, remembered on the device and shareable by link.

## How it works

The board already asks `GET /api/tasks` with one optional `projectId`, and the SQL filters `t.project_id = $n` (internal/tasks/tasks.go, `Filters.ProjectID`).
That becomes a list: `projectId` may repeat, and the value `none` means tasks with no project.
Several ids are one `t.project_id = ANY($n)`, and with `none` it is `(t.project_id = ANY($n) OR t.project_id IS NULL)`.
The index `idx_tasks_project` already covers it.
Every id must be a project of the caller's organization; an unknown or foreign id answers 400, never an empty board that hides the mistake.
At most 50 ids in one request.
The single `projectId` that scripts and API keys send today keeps working, so nothing changes for them.

The project filter combines with every other filter (scope, mine, team, person, label, priority, due, search) as AND.

In the address it is `?projects=PHO,TEA,none`, using project keys rather than ids, so the link reads well.
A key that no longer exists (a project renamed or deleted) is dropped quietly, and the filter shows what is left.
On the device it is kept per user, like the board scope (`teamup.tasks.projects.<userId>`).
The address wins over what the device remembers.

## Details to get right

- The filter is a searchable multi-select, since an organization can have many projects: the trigger reads All projects, the project's key and name when one is ticked, or "3 projects".
- No project is listed first, apart from the projects.
- On a phone the filter sits in the filter row with the others and the list opens as a sheet; nothing may overflow at 390px.
- Clear filters, where it exists, clears projects too.
- Creating a task while exactly one project is ticked starts the new task in that project.
- A task moved out of the filtered projects leaves the board live, as a status change does.
- When the filter hides everything, the empty board says so and offers to clear the project filter.

## Out of scope

Saved filter sets with names, and a per-project board of its own, are not part of this.

## Tickets

1. `issues/01-server-several-projects.md`
2. `issues/02-board-project-filter.md`
3. `issues/03-projects-page-view-tasks.md`
4. `issues/04-dashboard-project-filter.md`
5. `issues/05-whats-new-and-docs.md`
