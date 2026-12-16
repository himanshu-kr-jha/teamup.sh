# QA report: call recording

Tester: independent QA, 15 Dec 2026.
Branch `call-recording` at `8381f20`, plus QA's test commit.

## Verdict: PASS

All 63 criteria are covered: 60 green, 0 red, 3 manual (F10 deferred by owner decision 2, I3 and I4 are for the orchestrator and the booked deploy).
There is no blocker.
There are six low or nit findings and two notes, below.

## Test integrity

- Every acceptance test file written before the build is unchanged by the builder (`git diff ab01af3 HEAD` is empty for them). No assertion was weakened, skipped or deleted.
- The builder's changes to `calls_test.go`, `participant_test.go`, `status_test.go` and the `.golangci.yml` exclusion are agreed (see `qa-notes.md`).
- The builder reported five browser tests that cannot pass as written. QA checked each one, agrees all were defects in QA's own tests (a strict-mode double match on a toast, a stale button name since #190, a stop that needs the last person out because nobody can end a call for everybody else, a call that ended under the second theme, rings and seeded rows carrying into the next test), and rewrote them with the same or stricter assertions. Each change is listed in `qa-notes.md`.
- Mutation checks: making `MayWatchRecording` ignore the organization, and making `mayWatch` always say yes, each turn the QA tests red (`TestAnotherOrganizationCannotReachARecording`, `TestWhoMayWatchARecording`, `TestARecordingKeyFollowsTheCallsWatchRuleNotTheOrg`).

## Runs

- Go (`internal/calls/...`, `internal/files`, `internal/status`, `scripts`, `cmd/teamup`): green. Every Go test named in the matrix passed by name, none skipped.
- Vitest: 797 of 797 green. `tsc`, `eslint`, `gofmt`, `go vet` clean.
- Playwright `meetings.y-recording.spec.ts`: 25 of 25 green in one run, F9 and H3 included.
- Added by QA: `internal/calls/recording_orgscope_test.go` (another organization cannot list, watch, download, delete, start, stop or change anything of a recording; settings are per organization), the browser test "a host stopping it from elsewhere tells everybody", and `web/e2e/meetings.y-recording-shots.spec.ts` (screenshots, runs only with `QA_SHOTS=1`).
- Not run by QA, by instruction: `make check`, the whole e2e suite, the production smoke test (F10).

## Findings

1. LOW, UI. The REC mark crowds the corner window's title. With a recording, the call's name shows as "Rec..." and "Wai..." where an idle call shows "Idle call de..." and "Waiting for ...". The mark is rendered at `web/src/features/calls/ActiveCallProvider.tsx:1112` (`RecMark`, `web/src/features/calls/Recording.tsx`). Suggest hiding the mark's text for a dot, or dropping the subtitle, so the name keeps room. Screenshots: `.scratch/call-recording-live/screens/corner-desktop-light.png` against `corner-idle-desktop-light.png` (and `-dark`).
2. LOW, robustness. The minute sweep fails a recording whenever LiveKit's job is not starting, active or ending (`internal/calls/media.go:117`, used at `internal/calls/recording.go:833`). A job that is already COMPLETE (its file uploaded, its webhook lost) is treated as lost, marked "The recorder lost this recording.", and later removed with the file by the expiry sweep. Suggest asking for the job's status and, for COMPLETE, finishing it as ready from the job's file result. No test: the fake LiveKit cannot say COMPLETE for a job without a webhook.
3. LOW, behaviour. A stop that is not Stop pressed in the call (the last person leaving, the empty-room sweep, the length limit) is sent to Egress at once even while the job is still starting (`internal/calls/recording.go:479`, `stopLater` is only for `reason == ""`). Egress throws such a job away, so a call that ends within a few seconds of the start shows "Not saved: Start signal not received" rather than a short file. Seen in the first QA run of "everybody is told when recording stops": Egress log `egress_aborted ... "Start signal not received" ... "End reason: StopEgress API"`. Related, and by design: Egress only starts when somebody is publishing a track, so a call where nobody has a camera or microphone on stays "starting" until the 30 second give-up. The room is told honestly in both cases.
4. NIT, pre-existing. `DELETE /api/calls/:id/record` by an organization admin for a call that does not exist (or is another organization's) answers 200 "recording stopped" (`internal/calls/routes.go:465`, the admin branch of `mayRecord` skips the existence check). It does nothing, since every query is scoped by organization, which `TestAnotherOrganizationCannotReachARecording` proves. A 404 would match the start.
5. NIT, UI. A guest is told on the meeting page in a muted grey box ("By joining you agree that this meeting is recorded."), where a member is told in a red box. Both are visible and the wording is right, but the guest one is easier to miss. Screenshots: `guest-desktop-light.png`, `prejoin-desktop-light.png`.
6. NIT, UI. On a phone, a failed recording's Delete button wraps onto its own line, while a saving recording's Delete sits at the right (`log-phone-light.png`, `log-phone-dark.png`).
7. NOTE, API. `POST /calls/:id/end` with somebody else still in the call now answers 200 `{"ended": false}` instead of 409 (`internal/calls/routes.go:678`). Documented by the builder; the web page ignores the answer. Check that no other client relies on the 409.
8. NOTE, spec. C2 says "ended by a host", but TeamUp has never let anybody end a call for everybody else. The call ends when the last person leaves, which is what the build and the rewritten test do. The spec line should say so.

## Screens checked

Every changed screen, at 1280x800 and 375x812, light and dark: Organization settings "Call recording", the Start recording confirmation, the call with the Start button idle, the pre-join screen, the prompt "This call is now being recorded", the call with the notice, the call log's recordings list (ready, saving, failed, recording), the Delete confirmation, the corner window, the Calls history mark, and the guest join page.
Alignment, spacing, contrast and overflow are fine apart from findings 1, 5 and 6.
Worth showing the owner: `screens/prompt-desktop-light.png`, `screens/in-call-desktop-dark.png`, `screens/log-phone-dark.png`, `screens/settings-desktop-light.png`, `screens/corner-desktop-light.png` (finding 1).

All screenshots: `.scratch/call-recording-live/screens/<screen>-<desktop|phone>-<light|dark>.png`.
