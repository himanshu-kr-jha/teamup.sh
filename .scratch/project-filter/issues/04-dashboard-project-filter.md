# 04 Dashboard and scrum: narrowed to projects

Status: ready-for-agent
Blocked by: 01

`GET /api/tasks/dashboard`, the scrum endpoints that list tasks, and `GET /api/tasks/contributions` (and its detail) accept the same repeated `projectId` and `none`, with the same checks as ticket 01.
Reuse the parsing from 01; do not copy it.

In web/src/features/tasks/dashboard, the same Project multi-select sits beside the team picker on each tab that shows tasks, kept in the address through useTabParams and shared with the board's device memory.
useDashboard's query key includes the projects.

Decide per tab, and write the decision in this file under ## Comments:
- Overview, By person, Scrum: counts and rows only from tasks in the ticked projects.
- Contribution and History: work done on tasks in the ticked projects.

Tests: HTTP tests for each endpoint with two projects and none; an e2e that narrows the Scrum tab to one project and sees only its tasks; screenshots at 1440px and 390px.

## Comments

Decisions per tab (29 Dec 2026, built on branch task-board-server):

- Overview, By person and Scrum: every count and every list comes only from tasks in the ticked projects, including what somebody was added to.
- Contribution: completed, open, involved and added to count only work on tasks in the ticked projects, and so does a person's detail.
- History is not narrowed: it lists saved scrums, which are records of a meeting, and the project filter is not offered there.
- Saving a scrum (POST /api/scrums) is not narrowed either: a scrum records the whole team's work.
  The web disables Complete scrum while a project filter is on and says why, so a narrowed scrum is never saved by mistake.
- The scrum order endpoints take no project filter; the order is of people and task ids and applies whatever is shown.
- An archived project is not a filter value (400 unknown project); the board drops keys it no longer knows.
