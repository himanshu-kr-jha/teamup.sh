# 03 Projects page: View tasks

Status: ready-for-agent
Blocked by: 02

Each project on the Projects page (web/src/features/admin/ProjectsPage.tsx) gets View tasks, a link to `/tasks?projects=<KEY>`.
It sets the board to All tasks scope so nothing is hidden by a remembered My tasks choice, and says so if it changes the scope.

Test: an e2e that clicks View tasks and lands on the board filtered to that project.
