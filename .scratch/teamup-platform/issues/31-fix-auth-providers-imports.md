# 31 — Fix auth providers: Remove unused imports

**What to build:** Clean up unused imports in auth providers.

**Blocked by:** None — can start immediately

**Status:** resolved

- [x] Remove unused "encoding/json" import from providers.go
- [x] Remove unused "fmt" import from providers.go
- [x] Remove unused "net/http" import from providers.go
- [x] Remove unused "github.com/google/uuid" import from providers.go

**Type:** task

## Comments

2026-12-13, audit: done.
Duplicate of ticket 24; `internal/auth/providers.go` has no unused imports and `go build ./...` passes.
