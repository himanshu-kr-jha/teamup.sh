# Backend hardening, December 2026 - QA report

Verdict: FAIL (one blocking finding, everything else green).

Tested 2026-12-13 on branch `backend-hardening-dec` at ab47e1d.

## Result

- 84 criteria: 80 green, 0 red, 4 manual (all reviewed and fine).
  Three green rows have a caveat: `helm template` is not run (helm is not installed here), nginx under compose is not started, and the first `main` CI run is the owner's to watch.
- Test integrity: no assertion in the acceptance tests was weakened, skipped or deleted.
  The edits to older tests in `qa-notes.md` are justified and I agree with them.
- Go (run under the test lock): `cmd/teamup`, `internal/{org,calls,notifications,websocket,wizard,auth,chat,notetaker,observability}` and `pkg/...` all ok.
- Vitest: 21 files, 127 tests ok.
  `tsc --noEmit`, eslint, gofmt and `golangci-lint` (0 findings on the whole tree) are clean.
- Playwright, one spec at a time: `web/e2e/meetings.y-qahardening.spec.ts` (new, 9 tests, including a real import then re-import that reissues the password) and `web/e2e/meetings.y-whatsnew.spec.ts` (4 tests) pass.
- Screens (desktop 1280 and phone 375, light and dark) of the five wizard steps and the import result dialog are in `.scratch/backend-hardening-dec/screens/`.
  No overflow, clipping or contrast problem.
  The wizard shows "Step N of 5: <name>" on a phone and the old authentication step is gone everywhere.

## Findings

1. HIGH - `cmd/teamup/teamup` is a 94 MB compiled binary committed in 5c42208.
   `.gitignore:3` only ignores `/teamup` at the repository root, so a `go build ./cmd/teamup` inside the folder was swept in by `git add`.
   It bloats history for every clone and ships an unreviewed executable.
   Fix: delete the file, ignore `/cmd/teamup/teamup`, and drop it from history (the branch is not pushed, so 5c42208 can be rewritten).
   Proof: `git ls-files cmd/teamup/teamup`; `git diff e66d34b HEAD --stat | grep Bin`.
2. LOW - `README.md:462` still lists `GET /metrics` among the app's Ops endpoints, but the app port no longer serves it (spec 3.6 only checked the Known gaps table).
3. LOW - `web/src/shared/api/client.ts:366-374` types the import response with only `created | duplicate | invalid | failed` and no `reissued` count, while the server and `AdminPage.tsx` now use `reissued` and `not_attempted`.
   It compiles because `AdminPage` has its own type, but the API type is wrong.
4. LOW - two rewritten lines still carry the em dash: `README.md:141` ("Ops —") and the heading at `docs/ARCHITECTURE.md:385` ("Placeholders —").
5. INFO - on a phone the import result dialog truncates a long email in its list row (`again-with-a-rather-long-a...`), so an admin cannot read the whole address of a reissued account.
   The same truncation existed before this batch.
   See `screens/import-result-phone-light.png`.

## What the tests do not catch, and I looked at

- Org scoping: `DisplayName`, `SendToUser`, `IsConnected`, the reachability lookup and the session registry (`org:user` subject) are all org-scoped; check 2.5 finds no un-scoped call.
- Import reissue: only for an account with `must_change_password`, no refresh token ever, and within the importer's reach (`MayActOn`); a second row for the same address in one file cannot cancel the first password.
- Sealed settings: `{"sealed": ...}` only when exactly that one key; reseal is guarded by `value = $4` so a concurrent save is not overwritten; an unreadable value names `TEAMUP_AUTH_SECRET`.
- Metrics listener: loopback by default, validated, closed on shutdown; a bind failure is logged and the server still boots (accepted choice).
- Correlation id: 1-64 chars of `[A-Za-z0-9-]`, no header or log injection.
- Loop repair migration: recursion ends (UNION), idempotent, down is a documented no-op.
