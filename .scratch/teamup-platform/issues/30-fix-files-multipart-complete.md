# 30 — Fix files package: Complete multipart upload stub implementation

**What to build:** Complete the files package multipart upload stub implementation and remove unused imports.

**Blocked by:** 21 — Fix files package: Unused imports and MinIO API

**Status:** resolved

- [x] Complete CompleteMultipartUpload implementation using minio-go v7 API
- [x] Remove unused "net/http" import from files.go
- [x] Fix routes.go unused imports ("context", "github.com/google/uuid")
- [x] Ensure CompleteMultipartUpload uses minio.CompleteMultipartUpload correctly

**Type:** task

## Comments

2026-12-13, audit: done.
`CompleteMultipartUpload` is real: `internal/files/multipart.go` completes the upload through minio-go's `Core` with the parts storage reports, and checks the result.
`net/http` in `files.go` is now used for presigning, and `go build ./...` and `go vet ./internal/files/` pass.
