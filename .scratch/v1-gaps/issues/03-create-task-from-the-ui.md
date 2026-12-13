# 03 — Create a task from the UI

**What to build:** The "New Task" button on the board actually creates a task.

The button exists with an empty click handler, so today the only way to get a task into the system is the API. Creation is implemented and tested server-side, including assignment notifications.

**Blocked by:** 01 — Dialog and form primitives.

**Status:** resolved

- [ ] "New Task" opens a form for title, description, priority, type, assignee and due date
- [ ] Only the title is required; the rest fall back to sensible defaults
- [ ] The assignee list offers the organization's members
- [ ] A created task appears in the correct board column without a manual refresh
- [ ] Assigning it to someone else raises a notification for them
- [ ] Validation failures are reported in the form, not swallowed

## Comments

2026-12-13, audit: done.
"New task" opens web/src/features/tasks/CreateTaskDialog.tsx with title, description, priority, type, project, assignee and due date (lines 86-149); only the title is required (line 67).
The assignee list comes from /tasks/assignable-users, the people the creator may assign to, which is the later authority rule (internal/tasks/tasks_test.go TestAssignableUsersMatchesWhoMayActuallyBeAssigned).
The task appears without a refresh because ['tasks'] is invalidated (line 79), and failures show in the dialog through FormDialog.
Assigning someone else notifies them (internal/tasks/tasks.go:48-55); e2e web/e2e/meetings.y-search.spec.ts "assigning a task".
