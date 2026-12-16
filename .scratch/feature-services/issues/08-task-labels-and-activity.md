# 08 — Task labels and activity feed

**What to build:** Tasks can be labelled, and a task's detail page shows the history of what happened to it.

Label creation already works; listing labels, attaching and detaching them, and reading a task's activity trail do not.

**Blocked by:** 07 — Task board and detail.

**Status:** resolved

- [ ] The organization's labels can be listed, with their names and colours
- [ ] A label can be attached to a task and shows on the task card and detail page
- [ ] A label can be removed from a task
- [ ] Attaching a label a task already has is harmless rather than an error
- [ ] Filtering the board by label returns only tasks carrying it
- [ ] A task's detail page shows an activity trail in reverse-chronological order
- [ ] Status changes, reassignment, and comments each produce an activity entry naming who did it and when
- [ ] Labels and activity are scoped to the caller's organization

## Comments

2026-12-13, audit: done.
Labels: ListLabels and AddLabel (internal/tasks/tasks.go:1667, 1734), routes internal/tasks/routes.go:42-49.
Labels show on the card (web/src/features/tasks/BoardView.tsx:673) and the detail page (TaskDetailPage.tsx:421, LabelsCard at 682), and the board filters to one label (BoardView.tsx:130, 215).
Activity: recordActivity (tasks.go:1376) runs for creation, field changes including status and assignee (tasks.go:1271) and comments (tasks.go:1503); GetActivities returns newest first, scoped to the organization (tasks.go:1770-1778).
Tests: TestLabelLifecycleOnATask, TestLabelFromAnotherOrganizationIsRefused, TestActivityTrailRecordsWhatChanged, TestUnchangedFieldsDoNotCreateActivity, TestTypingALabelAgainFindsTheOneAlreadyMade (internal/tasks/tasks_test.go); e2e web/e2e/meetings.y-tasklong.spec.ts exercises the activity card.
