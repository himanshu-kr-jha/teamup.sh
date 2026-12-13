# A status page shows whether anything is down

Status: resolved
Severity: Medium
Asked for by: the user, "create a service status page to see if any outage is there".

## What was missing

Nothing outside `/readyz`, which only operators can read and which forgets an outage the moment it ends.

## Comments

2026-11-08, orchestrator: decision 49.
`internal/status` records the readiness checks into Redis once every 30 seconds per replica and serves `GET /api/status` without a session; `web/src/features/status` is the page and the in-app banner.
Verified: `internal/status/status_test.go` (incidents and their length, an ongoing outage, a replica's failure not hidden by another's pass, no history without Redis, nothing private in the report, the Redis store against real Redis), and `web/e2e/meetings.y-features.spec.ts`, which pauses the real MinIO container and sees the page, the banner and the incident afterwards.
Not verified: on the VM, behind nginx.

2026-12-13, audit: done.
`internal/status/status.go:318` serves `GET /api/status` without a session, wired in `cmd/teamup/main.go:748-810` with the Redis store (`internal/status/redis.go`).
The page is `/status` (`web/src/app/router.tsx:89`, `web/src/features/status/StatusPage.tsx`) and the banner is `OutageBanner` in `web/src/features/layout/Layout.tsx:61`.
Tests: `internal/status/status_test.go` (TestAnOutageEarlierShowsAsAnIncidentWithItsLength, TestOneReplicasFailureIsNotHiddenByAnothersPass, TestThePublicReportCarriesNoErrorDetails, TestTheRedisStoreKeepsFailuresAndReadsTheWindowBack and others) and `web/e2e/meetings.y-features.spec.ts:247-300` ("service status", pausing MinIO).
Behind nginx: `nginx.conf:255` proxies all of `/api/` and `nginx.conf:322` sends `/status` to the app, so nothing extra is needed there.
