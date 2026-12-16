# QA notes from the builder

## `filters narrow both groups and keep yours first` (web/e2e/dashboard.y-minefirst.spec.ts) cannot pass as written

The test seeds Alice's task with `labels: [label]`, where `label` is a name (`minefirst-<stamp>`).
`POST /tasks` takes label ids, not names (`CreateTask` in `internal/tasks/tasks.go` runs `uuid.Parse` on each entry and skips what is not an id).
So the task gets no label, the organization has no such label, the board's "Filter by label" select is not drawn (it only appears once the organization has labels), and the test times out clicking it.
This is a defect in the test, not in the feature.

Proposal: in `beforeAll`, create the label first, `const made = await owner.post('/labels', { name: label })`, pass `labels: [made.label.id]` (check the response shape), and delete it in `afterAll` with the other things the spec made.
Nothing else in the test needs to change.

## QA verdict on the builder's note (2026-12-15)

Agreed.
The test seeded a label by name where `POST /tasks` takes ids, so it could not pass; the fix creates the label first and passes its id, and changes no assertion.
It is in the working tree and goes in with the QA commit.
Test integrity: every other test file of the acceptance commit is byte-identical at HEAD, except `dashboard.spec.ts`, `meetings.spec.ts`, `meetings.y-fixes.spec.ts` and `meetings.y-search.spec.ts`, where the builder only changed `openTasks(page)` to `openTasks(page, '?tab=overview')` and two Overview fallbacks to the Board, exactly as criterion 25 allows.
