# 01 Server: tasks for several projects, and for no project

Status: ready-for-agent
Blocked by: none

`GET /api/tasks` (paged board and the old full list) accepts `projectId` repeated, plus the value `none`.
Read it in internal/tasks/routes.go where `projectID` is read today, and turn `Filters.ProjectID` into a list with a `NoProject` flag.
SQL: `t.project_id = ANY($n)`, or with none `(t.project_id = ANY($n) OR t.project_id IS NULL)`, and only `t.project_id IS NULL` for none alone.

Checks:
- An id that is not a project of the caller's organization answers 400.
- More than 50 values answers 400.
- One `projectId`, as scripts and API keys send it, works exactly as before.
- Column counts on the paged board follow the filter.
- The API key / MCP tools that list tasks keep their behaviour; add the list form to the MCP tool only if it is a one-line change.

Tests (HTTP level, real test Postgres): two projects, none, a mix, a foreign id, 51 ids, the old single form, and an EXPLAIN plan test that the filter uses `idx_tasks_project` on a large organization (see internal/chat/list_channels_plan_test.go for the pattern).
