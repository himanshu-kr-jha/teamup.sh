# 23 — Fix tasks routes: Add time import

**What to build:** Add missing time import to tasks routes.

**Blocked by:** None — can start immediately

**Status:** resolved

- [x] Add "time" import to tasks/routes.go
- [x] Verify all time.Time usages compile correctly

**Type:** task

## Comments

2026-12-13, audit: done.
`internal/tasks/routes.go:7` imports `time`, and `go build ./...` and `go vet ./internal/tasks/` pass.
