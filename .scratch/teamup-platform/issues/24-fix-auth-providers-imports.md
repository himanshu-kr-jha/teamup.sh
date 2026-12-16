# 24 — Fix auth providers: Unused imports

**What to build:** Remove unused imports in auth providers.

**Blocked by:** None — can start immediately

**Status:** resolved

- [x] Remove unused "encoding/json" import in providers.go
- [x] Remove unused "fmt" import in providers.go
- [x] Remove unused "net/http" import in providers.go
- [x] Remove unused "github.com/google/uuid" import in providers.go

**Type:** task

## Comments

2026-12-13, audit: done.
`internal/auth/providers.go` imports only `context`, `strings`, go-oidc and oauth2, all used; `go build ./...` passes.
Ticket 31 is a duplicate of this one.
