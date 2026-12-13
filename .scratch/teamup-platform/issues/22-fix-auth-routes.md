# 22 — Fix auth routes: Unused variables and base64 import

**What to build:** Fix the auth routes by removing unused variables and adding base64 import.

**Blocked by:** 14 — Fix chat package (WSConnection interface must be defined first)

**Status:** wontfix

- [x] Remove unused 'verifier' variable in routes.go line 115
- [x] Remove unused 'userID' variable in routes.go line 273
- [x] Remove unused 'rt' variable in routes.go line 340
- [x] Add "encoding/base64" import for parseLogoutToken function
- [x] Fix userID type conversion in UnlinkAccount (string → uuid.UUID)

**Type:** task

## Comments

2026-12-13, audit: the code this ticket fixed is gone.
`internal/auth/routes.go` no longer has `parseLogoutToken`, `UnlinkAccount` or the provider callback; those handlers were removed as unsafe stubs (comment at `internal/auth/routes.go:32`).
Only password login, refresh, logout, password reset and session routes remain, and `go build ./...` passes.
Provider sign-in is tracked under ticket 12.
