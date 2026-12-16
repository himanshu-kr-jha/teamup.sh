# 28 — Fix main.go: Variable naming and missing imports

**What to build:** Fix the variable naming issues and missing imports in main.go.

**Blocked by:** 25 — Fix main.go: Config struct mismatch

**Status:** resolved

- [x] Fix wsHub variable declaration (currently undefined)
- [x] Add redis import to main.go
- [x] Ensure wsHub variable is correctly passed to websocket.NewHub
- [x] Fix any other undefined variables

**Type:** task

## Comments

2026-12-13, audit: done.
`wsHub := websocket.NewHub(...)` is declared in `cmd/teamup/main.go:574`, redis is imported and used by `connectRedis` (line 1215), and `go build ./...` passes.
