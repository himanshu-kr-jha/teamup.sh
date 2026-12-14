# Call recording: acceptance test matrix

Written by the independent tester on 13 Dec 2026, before the build, from `spec.md` in this folder.
Every test below was run on this branch before any implementation and its state recorded in the last column.
The build is done when every row reads green, except the manual ones, which are done by hand as the row says.

How to run them (only these, never the whole suite):

- Go: `. web/e2e/test-services.env && scripts/with-test-lock.sh go test ./internal/calls/ ./internal/files/ ./internal/status/ ./scripts/ -count=1 -run '<name>'`
- Vitest: `cd web && npx vitest run src/features/calls/recording.test.ts`
- Playwright: `make e2e ARGS="e2e/meetings.y-recording.spec.ts"` (rows marked real stack also need the `<prefix>-egress` container in `scripts/test-services.sh` and `TEAMUP_RECORDING_ENABLED=true` in `web/e2e/run.sh`)

Stubs the tests compile against (signatures only, each marked `TODO(impl)`): `internal/calls/recording.go` (`RecordingStore`, `SetRecordingStore`, `SweepRecordings`), the three `Recording*` fields on `calls.Config`, `internal/files/recording_access.go` (`RecordingAccess`, `SetRecordingAccess`) and `web/src/features/calls/recording.ts`.
The fake LiveKit in `internal/calls/defects_test.go` gained `StopRecording(ctx, egressID)` and `EgressRunning(ctx, egressID)`, which `mediaServer` must gain too, and `recordingEnv` now turns the organization setting on, so the existing recording tests keep passing once recording is off by default.

| Criterion | Test (file: name) | Kind | Red now | Now (QA, 15 Dec) |
|---|---|---|---|---|
| S1 | internal/calls/recording_test.go: TestRecordingIsOffForANewOrganization | go | yes: GET /api/recording-settings is 404 | green |
| S2 | internal/calls/recording_test.go: TestOnlyAnOrganizationAdminTurnsRecordingOn | go | yes: PUT /api/recording-settings is 404, not 403 | green |
| S3 | internal/calls/recording_test.go: TestStartingWhileTheOrganizationHasRecordingOffIs409 | go | yes: start answers 200, Egress asked | green |
| S4 | web/e2e/meetings.y-recording.spec.ts: "an admin turns recording on in Organization settings" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| S5 | web/e2e/meetings.y-recording.spec.ts: "while recording is off for the organization, only admins see why" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| A1 | web/e2e/meetings.y-recording.spec.ts: "a manager in the call sees Start recording" (real stack) | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| A2 | web/e2e/meetings.y-recording.spec.ts: "a member and a guest see no record button" (real stack) | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| A3 | internal/calls/recording_test.go: TestRecordingAvailabilityIsReportedInTheRecordingSettings; web/e2e/meetings.y-recording.spec.ts: "the button says why when the server cannot record" | go, e2e | yes: settings route 404; yes: beforeEach PUT /api/recording-settings is 404 | green |
| A4 | internal/calls/recording_test.go: TestStartingARecordingWritesARowAndAsksEgressOnce; web/e2e/meetings.y-recording.spec.ts: "start, then stop, records a playable file" (real stack) | go, e2e | yes: answer has no `recording` object, recordings list 404; yes: beforeEach PUT /api/recording-settings is 404 | green |
| A5 | web/e2e/meetings.y-recording.spec.ts: "cancelling the confirmation starts nothing" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| A6 | internal/calls/recording_test.go: TestStoppingStopsOnlyThisRecordingsEgress, TestEgressEndedCompleteMarksTheRecordingReadyWithLengthAndSize | go | yes: no egress stopped by id; recordings list 404 | green |
| A7 | internal/calls/recording_test.go: TestASecondStartOnTheSameCallIs409; web/src/features/calls/recording.test.ts: "a 409 on start shows the recording as running" | go, vitest | yes: message "this call is already being recorded" (lower case, no full stop); stub answers recording false | green |
| A8 | internal/calls/defects_test.go: TestRecordingAReopenedCallDoesNotOverwriteTheFirstFile; internal/calls/recording_test.go: TestRecordingAReopenedCallListsBothRecordings | go | partly: the existing test is already green; the new one is red (recordings list 404) | green |
| A9 | internal/calls/defects_test.go: TestAManagerWithNoLinkToAPrivateCallCannotRecordIt, TestAManagerOnTheCallAndAnAdminMayRecordIt | go | no, already green (start and stop both covered; `recordingEnv` turns the setting on so they stay green) | green |
| B1 | web/e2e/meetings.y-recording.spec.ts: "everybody, guests included, is told when recording starts" (real stack) | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| B2 | web/e2e/meetings.y-recording.spec.ts: "OK keeps the notice, Leave call leaves" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| B3 | internal/calls/recording_test.go: TestRecordingStateIsSentOnTheRecordingTopic; web/src/features/calls/recording.test.ts: "the notice shows when either the server or LiveKit says recording" | go, vitest | yes: nothing sent on teamup.recording; stub answers false | green |
| B4 | web/src/features/calls/recording.test.ts: "only the server's packets change the recording state" | vitest | yes: stub answers null for the server's packet | green |
| B5 | web/e2e/meetings.y-recording.spec.ts: "the pre-join screen says the call is being recorded" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| B6 | internal/calls/recording_test.go: TestTheGuestMeetingSaysRecordingFromTheRecordingsTable; web/e2e/meetings.y-recording.spec.ts: "a guest is told before joining" | go, e2e | yes: calls.recording_status is still written; yes: beforeEach PUT /api/recording-settings is 404 | green |
| B7 | web/e2e/meetings.y-recording.spec.ts: "somebody who joins later is told on joining" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| B8 | web/e2e/meetings.y-recording.spec.ts: "the corner window and pop-out show REC" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| B9 | internal/calls/recording_test.go: TestRecordingStartAndStopAreWrittenToTheMeetingChat | go | yes: no system line in the meeting chat | green |
| B10 | web/e2e/meetings.y-recording.spec.ts: "the notice is announced to screen readers" (real stack) | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| B11 | web/e2e/meetings.y-recording.spec.ts: "the notice is announced to screen readers", "everybody is told when recording stops", "a host stopping it from elsewhere tells everybody" (real stack) | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| C1 | internal/calls/recording_test.go: TestTheStarterLeavingDoesNotStopTheRecording; web/e2e/meetings.y-recording.spec.ts: "everybody, guests included, is told when recording starts" (real stack) | go, e2e | yes: recordings list 404; yes: beforeEach PUT /api/recording-settings is 404 | green |
| C2 | internal/calls/recording_test.go: TestEndingACallStopsAndFinalisesItsRecording | go | yes: ending the call stops no egress by id | green |
| C3 | internal/calls/recording_test.go: TestARecordingOfAnEmptyRoomStopsAfterTwoMinutes | go | yes: the sweep stub stops nothing | green |
| C4 | internal/calls/recording_test.go: TestARecordingStopsAtTheMaximumLength | go | yes: the sweep stub stops nothing | green |
| C5 | internal/calls/recording_test.go: TestEgressFailureMarksTheRecordingFailedAndTellsTheRoom | go | yes: recordings list 404, egress_ended ignored | green |
| C6 | internal/calls/recording_test.go: TestAStartEgressNeverConfirmsIsGivenUpAfterThirtySeconds | go | yes: recordings list 404 | green |
| C7 | internal/calls/recording_test.go: TestStaleRecordingRowsAreSweptOnStart | go | yes: recordings list 404 | green |
| D1 | web/e2e/meetings.y-recording.spec.ts: "start, then stop, records a playable file" (real stack) | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| D2 | web/e2e/meetings.y-recording.spec.ts: "saving and failed recordings say so" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| D3 | internal/calls/recording_access_test.go: TestWhoMayWatchARecording | go | yes: recordings list 404 | green |
| D4 | internal/files/recording_access_test.go: TestARecordingKeyFollowsTheCallsWatchRuleNotTheOrg | go | yes: any org member gets a presigned URL | green |
| D5 | internal/calls/recording_test.go: TestCallJSONNeverCarriesARecordingKey | go | yes: recordingUrl carries the object key | green |
| D6 | internal/calls/recording_test.go: TestRecordingURLsAreShortLivedAndNamed | go | yes: recordings list 404 | green |
| D7 | web/e2e/meetings.y-recording.spec.ts: "call history marks recorded calls only for those who may watch" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| D8 | internal/calls/recording_test.go: TestTheStarterIsToldWhenTheRecordingIsReady | go | yes: no bell notification | green |
| D9 | internal/calls/recording_test.go: TestDeletingARecordingRemovesEveryVersion; web/e2e/meetings.y-recording.spec.ts: "the starter can delete a recording" | go, e2e | yes: recordings list 404; yes: beforeEach PUT /api/recording-settings is 404 | green |
| E1 | internal/calls/recording_test.go: TestStartWithNoEgressAnsweringIs503WithTheReason, TestStartOnAServerThatCannotRecordIs503; web/e2e/meetings.y-recording.spec.ts: "without Egress the button explains, not a 500" (real stack) | go, e2e | yes: 500 "failed to start recording"; 200 with recording off on the server; yes: beforeEach PUT /api/recording-settings is 404 | green |
| E2 | internal/calls/recording_test.go: TestTheInstanceRecordsOnlyAsManyCallsAsAllowed | go | yes: a second call's start answers 200 | green |
| E3 | internal/calls/recording_test.go: TestRecordingErrorsAreTranslated | go | yes: 500 "failed to start recording" and old lower-case messages | green |
| E4 | web/src/features/calls/recording.test.ts: "a refused start shows the server's words and changes nothing" | vitest | yes: stub shows no toast | green |
| F1 | scripts/compose_test.go: TestProductionComposeRunsAPinnedLimitedEgress | check (go) | yes: no livekit-egress in docker-compose.prod.yml | green |
| F2 | scripts/compose_test.go: TestOnlyEgressGetsSysAdmin | check (go) | yes: no livekit-egress in docker-compose.prod.yml | green |
| F3 | scripts/compose_test.go: TestEgressConfigTakesSecretsFromEnvOnly | check (go) | yes: no livekit-egress in docker-compose.prod.yml | green |
| F4 | internal/status/status_test.go: TestStatusShowsTheRecorderWithoutFailingReadiness; the healthcheck in TestProductionComposeRunsAPinnedLimitedEgress | go | yes: no "Recording" component on the status page | green |
| F5 | scripts/compose_test.go: TestRecordingSettingsAreInComposeAndOffByDefault; internal/calls/recording_test.go: TestRecordingAvailabilityIsReportedInTheRecordingSettings | check (go), go | yes: no TEAMUP_RECORDING_* in compose or .env.example | green |
| F6 | scripts/scripts_test.go: TestAnActiveRecordingHoldsTheDeploy | go | yes: no call_recordings table (migration 0065) | green |
| F7 | scripts/compose_test.go: TestDevAndProdComposeUseTheSameEgressImage | check (go) | yes: no livekit-egress in docker-compose.prod.yml | green |
| F8 | scripts/compose_test.go: TestAPlainDeployDoesNotStartTheRecorder | check (go) | yes: no livekit-egress in docker-compose.prod.yml | green |
| F9 | web/e2e/meetings.y-recording.spec.ts: "no secret is logged" (real stack) | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| F10 | production smoke test, when the owner turns the recorder on | manual | n/a: deferred by owner decision 2 | manual: deferred by owner decision 2 |
| F11 | scripts/compose_test.go: TestTheDeploymentDocsSayHowToTurnRecordingOn | check (go) | yes: DEPLOYMENT.md still says recording is not available | green |
| G1 | internal/calls/recording_test.go: TestARecordingExpiresAfterTheOrganizationsRetention | go | yes: recordings list 404 | green |
| G2 | internal/calls/recording_test.go: TestTheSweepDeletesExpiredRecordingsWithEveryVersion | go | yes: recordings list 404 | green |
| G3 | internal/calls/recording_test.go: TestChangingRetentionMovesExpiriesWithAWeeksGrace; web/e2e/meetings.y-recording.spec.ts: "an admin sets how long recordings are kept" | go, e2e | yes: recordings list 404; yes: beforeEach PUT /api/recording-settings is 404 | green |
| G4 | internal/calls/recording_test.go: TestDeletingWithoutVersionPermissionsStillHidesTheRecording | go | yes: recordings list 404 | green |
| G5 | scripts/compose_test.go: TestTheDeploymentDocsGiveTheVersionDeleteSteps | check (go) | yes: the Recording section has no AWS console steps | green |
| H1 | web/e2e/meetings.y-recording.spec.ts: "recording on a phone" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| H2 | web/e2e/meetings.y-recording.spec.ts: "the notice reads in light and dark" | e2e | yes: beforeEach PUT /api/recording-settings is 404 | green |
| H3 | web/e2e/meetings.y-recording.spec.ts: "the player fits a phone" (real stack) | e2e | yes: skipped, it needs the recording that "start, then stop" makes (A4) | green |
| I1 | scripts/compose_test.go: TestTheDeploymentDocsSayHowToTurnRecordingOn, TestTheDeploymentDocsGiveTheVersionDeleteSteps; plus review in the PR | check (go) | yes: DEPLOYMENT.md "Recording" not rewritten | green |
| I2 | scripts/compose_test.go: TestBuildAndDeploySaysARecordingHoldsTheDeploy | check (go) | yes: BUILD-AND-DEPLOY.md does not mention recordings | green |
| I3 | closing comments on tickets 12 and 14, criteria ticked | manual | n/a | manual: for the orchestrator |
| I4 | `make check`, the real-stack spec with Egress, the booked deploy | manual | n/a | manual: make check and the booked deploy, not run by QA (see qa-report.md) |

## Totals

- Criteria: 63.
- Red now: 59 (one of them, A8, is partly red: its existing test is already green and its new test is red).
- Already green: 1 (A9).
- Manual: 3 (F10, I3, I4).
- Tests: the Go and Vitest rows were run on 13 Dec 2026 before the build; the 24 Playwright tests were run on the same commit on 13 Dec 2026 (`make e2e ARGS="e2e/meetings.y-recording.spec.ts"`): 23 failed, all on the shared setup's `PUT /api/recording-settings` answering 404, and "the player fits a phone" skipped because no recording exists yet.

## Notes for the builder

- The Go tests pin the JSON of `GET /api/recording-settings`, `GET /api/calls/:id/recordings` and `GET /api/calls/:id/recordings/:rid/url`, the exact error messages of the AC-E table, the `teamup.recording` packet fields, and the bell titles; the spec's "Test contract" lists them.
- `TestRecordingErrorsAreTranslated` expects a twirp `ResourceExhausted` from Egress to read as "one call at a time", and `Unavailable`, `DeadlineExceeded` or any error saying "no response from egress" to read as "the recorder is not running".
- The sweep tests drive `SweepRecordings` with the service clock (`SetClock`), so the sweep must take the time from it.
- `TestWhoMayWatchARecording` reads who was connected from the LiveKit webhooks (call sessions), so "connected while it ran" is the overlap of a session with the recording's start and end.
- The e2e specs that seed a recording with SQL insert into `call_recordings` with the columns in the spec's Design; they need nothing else from the server than reading that table.
- The e2e "call history marks recorded calls" finds the mark with `getByLabel('Recorded')` beside the call's name (the h3 in the history card); "who may not watch sees none" is proven by the list API in `TestWhoMayWatchARecording`.
- `web/e2e/support/fixtures.ts` now allows the deliberate 503 and 409 on `/api/calls/:id/record` in the console.


## QA verification, 15 Dec 2026

Run on branch `call-recording` at `8381f20` plus QA's test changes below, on test slot 0 (`scripts/test-services.sh up` first, which makes the test database from this checkout's 65 migrations).

- Go: `internal/calls/...`, `internal/files`, `internal/status`, `scripts`, `cmd/teamup` all green, 347 tests passed and none skipped in the first four packages. Every Go test named in this matrix passed by name.
- Vitest: `src/features/calls` 279 green; the whole suite 797 green. `tsc --noEmit`, `eslint`, `gofmt` and `go vet` are clean.
- Playwright: `e2e/meetings.y-recording.spec.ts` 25 of 25 green in one run (4 minutes), including "no secret is logged" (F9) and "the player fits a phone" (H3), which are skipped after any earlier failure.
- Added by QA: `TestAnotherOrganizationCannotReachARecording` (cross-organization isolation), the browser test "a host stopping it from elsewhere tells everybody" (B11), and the QA screenshot spec `meetings.y-recording-shots.spec.ts` (runs only with `QA_SHOTS=1`).

Totals now: 63 criteria, 60 green, 0 red, 3 manual (F10, I3, I4).
