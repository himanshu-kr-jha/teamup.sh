# Call recording, live in production

Status: ready-for-agent (owner decisions of 13 Dec 2026 below; acceptance tests written first, see `test-matrix.md`).

Supersedes the open parts of `.scratch/feature-services/issues/12-call-recording.md` and `.scratch/v1-gaps/issues/14-call-recording-in-the-deployment.md`.
Builds on `.scratch/calendar-and-meetings/issues/29-recording-ignores-who-may-read-a-call.md` (done) and the recording section of `.scratch/teamup-platform/issues/02-livekit-integration.md`.

## Context

### What exists today (audit of 13 Dec 2026)

The server side is built and unit-tested against a fake LiveKit.
`POST /calls/:id/record` and `DELETE /calls/:id/record` (`internal/calls/routes.go:32`, `:41`) start and stop a LiveKit Egress RoomComposite job that writes an MP4 straight to object storage (`StartRecording`, `internal/calls/calls.go:672`; `StopRecording`, `:737`).
Who may record is `mayRecord` (`internal/calls/routes.go:443`): the `calls.record` permission, then org admin or `MayJoin`, else 404.
By default only the owner, admin and manager roles have `calls.record` (`internal/auth/permissions.go:95`).
The object key carries a timestamp, `org-<org>/recordings/<call>/<call>-<unixnano>.mp4` (`calls.go:693`), so a reopened call does not overwrite the first file.
Ending a call stops a running recording (`calls.go:1924`).
Starting a recording sends a WebSocket relay `{callId, recording: true}` to the call's channel (`calls.go:725`), which only signed-in members receive and nothing in the web app reads.
Guests already see "By joining you agree that this meeting is recorded." on the guest pre-join screen (`web/src/features/calls/guestWaiting.ts:80`, `GuestPreJoin.tsx:360`), and the guest invitation email carries a recording notice (`internal/calls/guest_email.go:412`).
Tests: `TestStartRecordingWithoutEgressReportsUnavailable`, `TestStartRecordingOnAnEndedCallIsRefused`, `TestStopRecordingIsANoOpWhenNotRecording` (`internal/calls/calls_test.go:254-284`) and `internal/calls/defects_test.go:604-676`.

### What is missing or wrong

1. No UI: `callsApi.startRecording` (`web/src/shared/api/client.ts:767`) has no caller, there is no stop call in the client at all, and nothing in a call says it is being recorded.
2. No Egress in production: `docker-compose.prod.yml` has none (only the nginx alias comment near line 308), the Helm chart has none, and `docs/DEPLOYMENT.md` ("Recording") says it is unavailable and untested.
   The dev `docker-compose.yml:99-121` runs `livekit/egress:latest` unpinned, with `SYS_ADMIN`.
3. Wrong error: `egressService` is created whenever LiveKit is configured (`calls.go:171`), so the "not configured" branch at `calls.go:684` never fires on a LiveKit server without Egress.
   The start then fails inside LiveKit and the user gets a generic 500 "failed to start recording".
4. No lifecycle: the app never hears from Egress.
   `HandleWebhook` drops events without a room name (`internal/calls/webhook.go:66`), so `egress_started`, `egress_updated` and `egress_ended` are ignored.
   `StopRecording` marks the call `completed` before the file is uploaded, and a recording that fails mid-way is never noticed.
5. One recording per call row: `calls.recording_url` and `calls.recording_status` hold only the latest file, so a call recorded twice loses the pointer to the first file.
6. Download hole: `requireParentAccess` case `recordings` (`internal/files/files.go:572`) only checks that the call is in the caller's organization, so any member can fetch any recording by its key.
   The key itself is exposed as `recordingUrl` in the call JSON (`calls.go:134`, `:1013`) to everyone who can read the call.
7. No retention: files are kept forever, and the production bucket `teamup-cognecto-files` has versioning on, so a plain delete would only add a delete marker.
8. No list of recordings on the call page or in call history, and no player.

### Production

One AWS EC2 t3.medium (2 vCPU, 4 GB, burstable, Unlimited credits, 30 GB gp3) in ap-south-1.
Files live in the private S3 bucket `teamup-cognecto-files` (`FILES_ENDPOINT=s3.ap-south-1.amazonaws.com`, IAM user `teamup-files`), and MinIO is off.
Deploys go through `make deploy` / `scripts/deploy.sh` from `main` only, which already waits until nobody is in a call (`scripts/deploy.sh:196`).
Container limits in `docker-compose.prod.yml` today: LiveKit 2 CPU / 4 GB, app 1 CPU / 2 GB, Postgres 1 CPU / 2 GB, Redis 0.5 CPU / 1 GB, nginx 0.25 CPU / 256 MB.
The limits already add up to more than the machine; they are ceilings, not reservations.

## Owner decisions

The owner asked, in these words:

> "Build the recording. Turn it on in production and have a start and stop recording button, with a prompt that this call is being recorded, so that everyone gets the message."

On 13 Dec 2026 the owner answered the open questions ("go with your recommendations", and recording off by default until an admin turns it on).
These replace the earlier "Questions for the owner":

1. Recording is an organization setting, and it is OFF by default.
   An organization admin (whoever holds `org.settings`) turns it on in Organization settings, next to a short explanation of what it means: everyone in a call is told when it is recorded, and recordings are kept for 90 days unless the admin changes that.
   While it is off, nobody gets a working Start recording button: members and managers see no button at all, and organization admins see it disabled with "Turn on recording in Organization settings".
   The server refuses a start with 409 and a message that names the setting.
2. The production server is NOT resized now, and LiveKit Egress is NOT started in production now.
   `docker-compose.prod.yml` gains a `livekit-egress` service behind the compose profile `recording`, so a plain `docker compose up -d` (and so `make deploy`) never starts it.
   Its limits and the docs for turning it on later, on a bigger server or on a separate recording server, are written now.
   With the organization setting on but no recorder on the server, a start answers 503 "Recording is not available on this server yet."
3. Retention: 90 days by default, which an organization admin can change (30, 90, 180 or 365 days, or keep forever).
4. Deleting a recording for good: `docs/DEPLOYMENT.md` carries the exact AWS console steps for the owner to give the `teamup-files` IAM user `s3:ListBucketVersions` and `s3:DeleteObjectVersion`, limited to the recordings prefix.
   The code must work without those permissions: a delete then still hides the recording (the row is `deleted`) and logs a warning, and when the permissions exist it removes every version of the object.
5. Everything else is the design below: the button, everybody told (guests and late joiners included), the prompt with OK and Leave call, the REC mark, the `call_recordings` table, who may watch and download, closing the organization-wide download hole, and the error statuses.

Read as:

- There is a Start recording and a Stop recording button in the call, for organizations that turned recording on, on a server that has a recorder.
- Everybody in the call is told, clearly, that it is being recorded ("everyone gets the message"), which includes guests and people who join after the recording started.
- "Turn it on in production" happens later, when the owner chooses a server size; until then production is ready but the recorder is not running.

Standing user rules that apply: only `main` is deployed, every finished feature ships, no deploy while anybody is in a call, `make check` before every PR, and E2E with the real stack for anything touching calls.

## Capacity on the t3.medium

Verdict: video recording does not fit safely next to the app on the current t3.medium, so (decision 2) the recorder is not started there.

Why:

- Egress RoomComposite runs headless Chrome to render the call plus a GStreamer x264 encoder.
  In practice that is about 1.5 to 2.5 CPUs and 1 to 2 GB of RAM for one 720p recording.
- Egress itself refuses work it thinks it cannot carry: its `cpu_cost.room_composite_cpu_cost` defaults to about 3 CPUs in current releases (check the pinned version), so on a 2-vCPU host it would turn every request down unless that guard is lowered.
  Lowering it does not create CPU, it only removes the guard.
- LiveKit alone used about 1 CPU typical and 1.6 at peak for a 50-camera meeting in the 14 Nov sizing, and the app and Postgres each run up to 1 CPU under load (load test, 13 Nov).
  Recording a busy meeting on the same 2 vCPUs would starve the SFU, and the people in the very call being recorded would lose video.
- A t3.medium's baseline is 20% per vCPU (0.4 vCPU sustained).
  With Unlimited credits it will not throttle, but every hour above baseline is billed as surplus credits, and a one-hour recording plus the call itself sits well above baseline.
- Memory: 4 GB total, with LiveKit allowed up to 4 GB on its own.
  Chrome adding 1 to 2 GB makes the kernel OOM killer likely during a big call, and killing LiveKit drops every call.
- Disk: Egress writes the MP4 to local disk and uploads it at the end.
  At Egress's default 720p preset (about 3 Mbit/s) that is about 1.3 GB per hour, which 30 GB of gp3 shared with Docker images and Postgres can carry for one recording but not for several.

How to turn it on later (written into `docs/DEPLOYMENT.md`, criterion F11):

- Option A: resize the one VM to 4 vCPU / 8 GB or more (for example c7i-flex.xlarge or m7i-flex.xlarge), start the stack with `--profile recording`, and give Egress hard limits of 2 CPUs and 3 GB, so LiveKit keeps its own 2 CPUs.
- Option B: a second small VM (2 vCPU / 4 GB) running only Egress, talking to LiveKit's Redis over the VPC's private network.
- On either: at most one recording at a time on the instance (`TEAMUP_RECORDING_MAX_CONCURRENT=1` by default), checked by the app before it asks Egress, and Egress's own `cpu_cost` left at a value that agrees with its container limit.

## Design

### Organization setting

- Each organization has a recording setting: `enabled` (default `false`) and `retentionDays` (default `90`; one of 30, 90, 180, 365, or `null` for keep forever).
- `GET /api/recording-settings`, for any signed-in member, answers `{enabled, retentionDays, mayChange, available}`.
  `mayChange` is whether the caller holds `org.settings`.
  `available` is whether this server can record at all: `TEAMUP_RECORDING_ENABLED` is on, LiveKit is configured and a storage bucket is configured.
- `PUT /api/recording-settings` with `{enabled, retentionDays}` changes it, for `org.settings` holders only (403 for anybody else, 400 for a retention that is not one of the choices), and answers the same shape.
- Both routes are mounted by `calls.RegisterRoutes`.
- Organization settings (`/organization?tab=calls`) has a "Call recording" section: a switch "Record calls" with the explanation, and "Keep recordings for" with the five choices.

### Server

- New table `call_recordings` (migration `0067_call_recordings`): `id`, `org_id`, `call_id`, `egress_id` (unique), `object_key`, `status` (`starting`, `recording`, `finalising`, `ready`, `failed`, `deleted`), `started_by`, `stopped_by`, `started_at`, `ended_at`, `duration_ms`, `size_bytes`, `error`, `expires_at`, `deleted_at`.
  A call has any number of recordings, and at most one in `starting` or `recording` at a time (partial unique index).
- `calls.recording_status` and `calls.recording_url` stop being written.
  Everything that read them (`guests.go:374`, `guest_email.go:74`, the call JSON) reads "is a recording running" from `call_recordings` instead, and the call JSON gets `recording: { active, startedBy, startedByName, startedAt } | null` and never an object key.
  The two columns are dropped in a later migration once nothing reads them.
- Start: checks `mayRecord`, then the organization setting, then that the call is not over and not already recorded, then that the server can record, then the instance's limit on running recordings, then asks Egress.
  The row is written as `starting` with the egress id; it becomes `recording` on `egress_started` / `egress_updated` (status ACTIVE) from LiveKit's webhook.
  Egress errors are translated (see the error table in AC-E).
- Stop: stops this call's own egress by its stored id (not every egress in the room), marks the row `finalising`, and the row becomes `ready` or `failed` only on `egress_ended`, with the duration and size from the event's file result.
- `HandleWebhook` handles `egress_*` events by egress id, which do not carry a room name.
- Announcing: every change of recording state is sent to the room as a server data packet on a new topic `teamup.recording` (`{callId, active, startedBy, startedByName, at, reason}`), as the note-taker already does on `teamup.meeting-notes` (`internal/calls/notes.go:275`).
  Packets reach members and guests alike, which the existing WebSocket relay does not.
- The truth for "is this call being recorded" is the server's row.
  The browser shows the notice when either the server says so or LiveKit's own `room.isRecording` is true, so a missed packet can only over-announce, never under-announce.
- Stopping by itself: when the call ends, when nobody but the recorder has been in the room for 2 minutes, when Egress never confirms a start within 30 seconds, or when the recording reaches the maximum length (3 hours by default, `TEAMUP_RECORDING_MAX_MINUTES`).
  The person who started it leaving does not stop it.
  Every stop, pressed or not, waits while Egress is still starting and is sent once it records, since Egress throws away a job stopped before its recorder joined; a short call keeps a short file.
  A recording stopped before the recorder joined, which Egress then never records or gives up on, says "It was stopped before the recorder had joined the call, so nothing was recorded."
  Egress records only once somebody has a camera, microphone or screen on, so a start in a call where nobody has is given up after 30 seconds saying exactly that.
  `Service.SweepRecordings(ctx)` does the timed parts (empty room, maximum length, unconfirmed start, rows whose egress LiveKit no longer knows, jobs LiveKit says ended or started whose webhook never came, expired recordings); it runs once at server start and then every minute.
- Watching: `GET /calls/:id/recordings` lists them as `{"recordings": [...]}` (never with an object key); `GET /calls/:id/recordings/:rid/url` answers `{url, expiresAt}` with a short-lived presigned URL (15 minutes) for playing inline, and with `?download=1` one that downloads with a readable file name.
  `DELETE /calls/:id/recordings/:rid` removes one.
- Who may watch or download a recording (`MayWatchRecording`): whoever may read the call's log (`MayReadLog`, `internal/calls/webhook.go:429`), plus anybody who was connected to the call at any time while that recording ran, plus whoever started it.
  Guests never, since they have no account afterwards.
  Anybody else gets 404, as for a call that does not exist.
  The files service asks the calls service this same question for any key under `recordings/`, through a small interface (`files.RecordingAccess`), so `files.go` no longer decides it on its own, and refuses every recording key when nothing answers.
- Who may delete one: whoever started it, and organization admins and owners.

### Web app

- Record button in the call bar (`CallControls` children in `ActiveCallProvider.tsx`), only for people who hold `calls.record` and may record this call.
  It reads "Start recording" or "Stop recording", has `aria-pressed`, and shows a red dot while recording.
  While the organization has recording off, it is not shown at all, except to organization admins, who see it disabled with the description "Turn on recording in Organization settings".
  While the server cannot record (`available: false`), it is shown disabled with the description "Recording is not available on this server yet".
  Starting asks for confirmation in a dialog named "Start recording?" ("Everybody in the call, including guests, will be told."), with "Start recording" and "Cancel"; stopping does not.
- A recording notice at the top of the call stage (`data-testid="recording-notice"`), for the whole time the call is recorded: a red dot and "This call is being recorded" with "Started by <name> at <time>" on wider screens, and "Recording" alone on a phone.
  It is `role="status"`, uses colour tokens that read in light and dark mode, and does not cover the call controls on a phone.
- The corner window, the popped-out window (`CallPopout.tsx`) and a companion device show a compact red "REC" mark (`data-testid="rec-mark"`) in their title bar, since the full notice is hidden there (as `NotesBanner` is when `compact`).
- When a recording starts, everybody in the call sees a prompt in the middle of the call: a dialog named "This call is now being recorded", who started it, and two buttons, "OK" and "Leave call".
  The call keeps running behind it, and the prompt does not take the microphone or camera.
  A short chime plays with it, unless that device's sound is off (companion mode).
  When it stops, a toast says "Recording stopped" and who stopped it, or why it stopped by itself.
- Joining a call that is already being recorded: the pre-join screen for members (`PreJoinScreen.tsx`) says "This call is being recorded. By joining you agree to be recorded." next to the Join button, as the guest pre-join already does.
  Somebody who joins without a pre-join screen (answering a ring, a rejoin, "go straight in") gets the same prompt as above the moment they connect.
- The meeting chat gets a line from the system for each start and stop ("Recording started by Asha at 10:05"), so the call's own record says so.
- Recordings section (`data-testid="call-recordings"`) on the call page and in the call log dialog (`CallLogDialog.tsx`), for people who may watch: date and time, length, size, who started it, "Deleted on <date>" (or "Kept until deleted"), and Play and Download.
  Play opens an inline `<video>` player; a recording still being saved shows "Saving..." and one that failed shows why.
  The call history list shows a small recording icon (`aria-label="Recorded"`) on calls that have at least one recording the viewer may watch.
- The person who started a recording gets a notification in the bell when it is ready or has failed.
- Pure browser logic lives in `web/src/features/calls/recording.ts`: `RECORDING_TOPIC`, `recordingFromPacket(payload, from, topic)`, `recordingShown(server, roomIsRecording)` and `afterStartFailed(err)`.

### Production stack

- A `livekit-egress` service in `docker-compose.prod.yml`, in the compose profile `recording`, on the same compose network, reaching LiveKit at `ws://livekit:7880` and Redis with its password, with no published ports.
  Nothing else depends on it, so a plain `docker compose up -d` neither starts it nor needs it.
- `TEAMUP_RECORDING_ENABLED` on the app defaults to `false` in production, so the server says recording is not available until the owner turns the recorder on.
- Egress uploads to whatever storage the app uses: the S3 bucket in production (credentials passed per request by the app, as today), MinIO elsewhere.
- Egress temporary files on a named volume (`egress-tmp`), not the container's writable layer.

### Retention

- A recording is kept for the organization's retention (90 days by default) after it ends, then deleted from storage with every version.
  An organization admin can change it on Organization settings to 30, 90, 180 or 365 days, or keep forever.
- Deleting removes all versions of the object, because the bucket is versioned; that needs `s3:ListBucketVersions` and `s3:DeleteObjectVersion` for `org-*/recordings/*` on the `teamup-files` IAM user, which is a human step in the AWS console (decision 4).
  Without them the recording is still hidden from everybody, and a warning is logged.

### Test contract

The tests in `test-matrix.md` were written before the build, from this spec.
They fix these names, so the build has to use them:

- `calls.Config` gains `RecordingEnabled bool`, `RecordingMaxConcurrent int` (0 means 1) and `RecordingMaxMinutes int` (0 means 180), read from `TEAMUP_RECORDING_ENABLED`, `TEAMUP_RECORDING_MAX_CONCURRENT` and `TEAMUP_RECORDING_MAX_MINUTES`.
- `calls.RecordingStore` with `PresignGet(ctx, key string, expiry time.Duration, downloadName string) (string, error)` (an empty `downloadName` is for playing inline) and `RemoveAllVersions(ctx, key string) error`, wired with `(*calls.Service).SetRecordingStore`.
- `(*calls.Service).SweepRecordings(ctx) error`, as above.
- `mediaServer` gains `StopRecording(ctx, egressID string) error` (an egress LiveKit does not know is not an error) and `EgressRunning(ctx, egressID string) (bool, error)`.
- `files.RecordingAccess` with `MayWatchRecording(ctx, orgID, userID uuid.UUID, objectKey string) (bool, error)`, wired with `(*files.Service).SetRecordingAccess`.
- A recording in the list JSON has `id`, `status`, `startedBy`, `startedByName`, `startedAt`, `endedAt`, `durationMs`, `sizeBytes`, `error`, `expiresAt` (null for keep forever) and `mayDelete`.
- The bell notification for a ready recording has the title "Recording of <call name> is ready", and for a failed one a title containing "failed".
- The real-stack Playwright specs expect `web/e2e/run.sh` to start the server with `TEAMUP_RECORDING_ENABLED=true` and `scripts/test-services.sh` to run an Egress container named `<prefix>-egress`.

## Acceptance criteria

Each criterion names the test that proves it.
Go tests run with the fake LiveKit (`mediaServer`) unless marked real stack.
Playwright specs marked "real stack" run under `web/e2e/run-meetings.sh` with an Egress container added to `scripts/test-services.sh` (`teamup-cal-test-egress`).
Unit tests for browser logic live beside the code in `web/src/features/calls/recording.test.ts`.

### AC-S The organization setting

S1.
Given a new organization, then recording is off and recordings are kept for 90 days: `GET /api/recording-settings` answers `enabled: false`, `retentionDays: 90`.
Proof: `TestRecordingIsOffForANewOrganization` (`internal/calls/recording_test.go`).

S2.
Given an organization admin, when they `PUT /api/recording-settings`, then it is saved; a manager or member gets 403 and nothing changes; a retention other than 30, 90, 180, 365 or null gets 400.
Proof: `TestOnlyAnOrganizationAdminTurnsRecordingOn` (`internal/calls/recording_test.go`).

S3.
Given the organization has recording off, when anybody who may record starts a recording, then the answer is 409 with "Recording is turned off for this organization. An admin can turn it on in Organization settings.", Egress is not asked and no row is written.
Proof: `TestStartingWhileTheOrganizationHasRecordingOffIs409` (`internal/calls/recording_test.go`).

S4.
Given an organization admin on Organization settings (`/organization?tab=calls`), then a "Call recording" section has a "Record calls" switch, off, with the explanation that everybody in a call is told and recordings are kept for 90 days; turning it on is saved; a member does not see the section.
Proof: `meetings.y-recording.spec.ts` "an admin turns recording on in Organization settings".

S5.
Given the organization has recording off, when a manager is in a call, then there is no record button; when an organization admin is in a call, then the button is shown disabled with the description "Turn on recording in Organization settings".
Proof: `meetings.y-recording.spec.ts` "while recording is off for the organization, only admins see why".

### AC-A Starting and stopping

A1.
Given the organization has recording on and a manager who is in an active call, when they open the call bar, then they see a "Start recording" button.
Proof: `meetings.y-recording.spec.ts` "a manager in the call sees Start recording" (real stack).

A2.
Given a member without `calls.record`, or a guest, when they look at the call bar, then there is no record button at all.
Proof: `meetings.y-recording.spec.ts` "a member and a guest see no record button" (real stack).

A3.
Given a person with `calls.record` in an organization with recording on, on a server that cannot record (`TEAMUP_RECORDING_ENABLED` unset, or no LiveKit or no bucket), when they open the call bar, then the button is shown disabled with "Recording is not available on this server yet" as its tooltip and accessible description.
Proof: `TestRecordingAvailabilityIsReportedInTheRecordingSettings` (`internal/calls/recording_test.go`); `meetings.y-recording.spec.ts` "the button says why when the server cannot record".

A4.
Given the manager presses Start recording, when they confirm, then the server answers 200, a `call_recordings` row exists in `starting` or `recording` with `started_by` set, and the button turns into "Stop recording" with `aria-pressed="true"`.
Proof: `TestStartingARecordingWritesARowAndAsksEgressOnce` (`internal/calls/recording_test.go`); `meetings.y-recording.spec.ts` "start, then stop, records a playable file" (real stack).

A5.
Given the manager cancels the confirmation, then no request is sent and nothing changes.
Proof: `meetings.y-recording.spec.ts` "cancelling the confirmation starts nothing".

A6.
Given a call being recorded, when anybody allowed to record it presses Stop recording, then the egress started for this recording (by its stored id) is stopped, the row goes to `finalising`, and to `ready` with `duration_ms` and `size_bytes` when `egress_ended` arrives with status COMPLETE.
Proof: `TestStoppingStopsOnlyThisRecordingsEgress`, `TestEgressEndedCompleteMarksTheRecordingReadyWithLengthAndSize` (`internal/calls/recording_test.go`).

A7.
Given a call already being recorded, when a second person presses Start, then the server answers 409 "This call is already being recorded." and their button simply shows the running recording.
Proof: `TestASecondStartOnTheSameCallIs409` (`internal/calls/recording_test.go`); `recording.test.ts` "a 409 on start shows the recording as running".

A8.
Given a call recorded, stopped and recorded again, then both recordings are listed and both files exist under different keys.
Proof: `TestRecordingAReopenedCallDoesNotOverwriteTheFirstFile` (existing, `internal/calls/defects_test.go`) and `TestRecordingAReopenedCallListsBothRecordings` (`internal/calls/recording_test.go`).

A9.
Given the existing rules, a manager with no link to a private call still gets 404 on start and stop, and an admin may record any call.
Proof: `TestAManagerWithNoLinkToAPrivateCallCannotRecordIt`, `TestAManagerOnTheCallAndAnAdminMayRecordIt` (existing, `internal/calls/defects_test.go`; `recordingEnv` turns the organization setting on).

### AC-B Everybody is told

B1.
Given three people in a call (a manager, a member and a guest), when the manager starts a recording, then within 3 seconds all three see the prompt "This call is now being recorded" with the starter's name, and the persistent notice "This call is being recorded" at the top of the stage.
Proof: `meetings.y-recording.spec.ts` "everybody, guests included, is told when recording starts" (real stack).

B2.
Given the prompt is showing, when a person presses OK, then it closes and the persistent notice stays; when they press Leave call, they leave the call.
Proof: `meetings.y-recording.spec.ts` "OK keeps the notice, Leave call leaves".

B3.
Given the server's data packet on `teamup.recording` is lost or arrives before the page listens, when LiveKit reports `room.isRecording`, then the notice still shows.
Proof: `recording.test.ts` "the notice shows when either the server or LiveKit says recording"; `TestRecordingStateIsSentOnTheRecordingTopic` (`internal/calls/recording_test.go`).

B4.
Given a data packet on `teamup.recording` sent by a participant rather than the server, then the browser ignores it, so nobody can fake or hide the notice.
Proof: `recording.test.ts` "only the server's packets change the recording state".

B5.
Given a call already being recorded, when a member opens its pre-join screen, then it says "This call is being recorded. By joining you agree to be recorded." before they press Join.
Proof: `meetings.y-recording.spec.ts` "the pre-join screen says the call is being recorded".

B6.
Given a call already being recorded, when a guest opens its link, then the guest pre-join shows "By joining you agree that this meeting is recorded." (existing `consentLine`), now driven by `call_recordings`.
Proof: `TestTheGuestMeetingSaysRecordingFromTheRecordingsTable` (`internal/calls/recording_test.go`); `meetings.y-recording.spec.ts` "a guest is told before joining".

B7.
Given a call already being recorded, when somebody joins without a pre-join screen (answering a ring, or a rejoin after a refresh), then they get the same prompt as soon as they connect and the notice for the rest of the recording.
Proof: `meetings.y-recording.spec.ts` "somebody who joins later is told on joining".

B8.
Given the call is shown in the corner window, the popped-out window or on a companion device, then a red "REC" mark shows in its title bar for the whole recording.
Proof: `meetings.y-recording.spec.ts` "the corner window and pop-out show REC".

B9.
Given a recording starts or stops, then a system line appears in the meeting chat ("Recording started by <name> at <time>", "Recording stopped by <name> at <time>", or the reason it stopped by itself).
Proof: `TestRecordingStartAndStopAreWrittenToTheMeetingChat` (`internal/calls/recording_test.go`).

B10.
Given recording starts and stops, then a screen reader hears it: the notice is `role="status"` and the start and stop are announced once each.
Proof: `meetings.y-recording.spec.ts` "the notice is announced to screen readers" (asserts the live region text).

B11.
Given a recording stops for any reason, then everybody sees a toast "Recording stopped" with who stopped it or why, and the notice and REC marks disappear within 3 seconds.
Proof: `meetings.y-recording.spec.ts` "everybody is told when recording stops" (real stack).

### AC-C The recorder leaves, the call ends, things fail

C1.
Given the person who started the recording leaves while others stay, then the recording keeps running and the notice stays.
Proof: `TestTheStarterLeavingDoesNotStopTheRecording` (`internal/calls/recording_test.go`); `meetings.y-recording.spec.ts` "the recording outlives its starter leaving" (real stack).

C2.
Given a call being recorded, when the call ends, which is when the last person leaves (nobody can end a call for everybody else), then the recording is stopped and becomes `ready` once Egress reports the upload.
Proof: `TestEndingACallStopsAndFinalisesItsRecording` (`internal/calls/recording_test.go`).

C3.
Given a call that stays open with nobody but the recorder in its room for 2 minutes (a standing meeting), then the recording stops by itself with the reason "Nobody was left in the call".
Proof: `TestARecordingOfAnEmptyRoomStopsAfterTwoMinutes` (`internal/calls/recording_test.go`, with the fake clock).

C4.
Given a recording reaches the maximum length (default 180 minutes), then it stops by itself, everybody is told "Recording stopped after 3 hours, the longest a recording can be", and what was recorded is kept.
Proof: `TestARecordingStopsAtTheMaximumLength` (`internal/calls/recording_test.go`).

C5.
Given Egress ends a recording with status FAILED or ABORTED, then the row is `failed` with Egress's error, everybody in the call is told "Recording stopped because of a problem", and the starter gets a bell notification saying it failed.
Proof: `TestEgressFailureMarksTheRecordingFailedAndTellsTheRoom` (`internal/calls/recording_test.go`).

C6.
Given Egress never confirms a start within 30 seconds, then the row is marked `failed`, the notice is withdrawn, and the starter sees "The recording did not start. Try again."
Proof: `TestAStartEgressNeverConfirmsIsGivenUpAfterThirtySeconds` (`internal/calls/recording_test.go`).

C7.
Given the egress container is restarted during a recording, then the recording ends as `failed` or `ready` (whatever Egress reports), never stays `recording` forever; a sweep on server start marks any `starting`, `recording` or `finalising` row whose egress LiveKit no longer knows as `failed`.
Proof: `TestStaleRecordingRowsAreSweptOnStart` (`internal/calls/recording_test.go`).

### AC-D Where recordings appear and who may watch them

D1.
Given a call with a ready recording, when somebody who may watch it opens the call page or the call log, then a Recordings section lists it with date and time, length, size and who started it, with Play and Download.
Proof: `meetings.y-recording.spec.ts` "start, then stop, records a playable file" (real stack: plays at least 1 second in the inline player and the download is a valid MP4 with the expected file name).

D2.
Given a recording still being saved, then it is listed as "Saving..." without Play; given a failed one, it is listed with the reason and no Play.
Proof: `meetings.y-recording.spec.ts` "saving and failed recordings say so" (rows seeded with SQL).

D3.
Given the rule `MayWatchRecording`, then: an org admin may; the starter may; a member of a private call may; somebody connected while that recording ran may (standing meetings included); a manager over a member may (as `MayReadLog`); an org member who is none of these may not, and gets 404.
Proof: `TestWhoMayWatchARecording` (table test, `internal/calls/recording_access_test.go`).

D4.
Given an org member who may not watch a recording, when they ask the files service for its key directly (`/files/download?key=org-<org>/recordings/<call>/...`), then they get 403 and no URL.
This closes the org-wide download hole at `internal/files/files.go:572`.
Proof: `TestARecordingKeyFollowsTheCallsWatchRuleNotTheOrg` (`internal/files/recording_access_test.go`).

D5.
Given any call JSON (`GET /calls`, `GET /calls/:id`, start's answer, the guest meeting), then it never contains a recording's object key.
Proof: `TestCallJSONNeverCarriesARecordingKey` (`internal/calls/recording_test.go`).

D6.
Given somebody who may watch, when they ask for the play URL, then it is a presigned GET valid for at most 15 minutes; with `?download=1` it carries `Content-Disposition: attachment` and a file name like `<call name> 2026-12-13 10.05.mp4`.
Proof: `TestRecordingURLsAreShortLivedAndNamed` (`internal/calls/recording_test.go`).

D7.
Given the call history list, then a call with at least one recording the viewer may watch shows a recording icon, and one they may not watch shows none.
Proof: `meetings.y-recording.spec.ts` "call history marks recorded calls only for those who may watch".

D8.
Given a ready recording, then the starter gets a bell notification "Recording of <call name> is ready" that opens the call page at its Recordings section.
Proof: `TestTheStarterIsToldWhenTheRecordingIsReady` (`internal/calls/recording_test.go`).

D9.
Given the starter or an org admin presses Delete on a recording and confirms, then the object and every version of it is removed from storage, the row is `deleted`, and it disappears from the list; anybody else gets no Delete button and 404 from the API.
Proof: `TestDeletingARecordingRemovesEveryVersion` (`internal/calls/recording_test.go`, fake store that records version deletes); `meetings.y-recording.spec.ts` "the starter can delete a recording".

### AC-E Errors

Each error is a real HTTP status with a sentence a person can act on, shown as the toast text, never "failed to start recording".

| Situation | Status | Message |
|---|---|---|
| The organization has recording off | 409 | "Recording is turned off for this organization. An admin can turn it on in Organization settings." |
| This server cannot record (`TEAMUP_RECORDING_ENABLED` off, or no LiveKit) | 503 | "Recording is not available on this server yet." |
| LiveKit up, no Egress answering (unavailable, deadline, "no response from egress") | 503 | "The recorder is not running right now, so this call cannot be recorded. Try again in a few minutes." |
| Egress refuses for lack of CPU, or the instance limit is reached | 503 | "Another call is being recorded. This server records one call at a time." |
| Storage not configured | 503 | "Recording storage is not set up on this server. Ask your administrator." |
| Call already recorded | 409 | "This call is already being recorded." |
| Call ended | 400 | "This call has ended." |
| No permission | 403 | "You may not record calls." |
| No link to the call | 404 | as today |

E1.
Given the organization has recording on and LiveKit is configured but Egress is not running, when somebody starts a recording, then the answer is 503 with the "recorder is not running" message, no row is left behind, and nobody in the call is told it is recorded; on a server with recording not set up at all, the answer is 503 "Recording is not available on this server yet."
Proof: `TestStartWithNoEgressAnsweringIs503WithTheReason`, `TestStartOnAServerThatCannotRecordIs503` (`internal/calls/recording_test.go`); real stack: `meetings.y-recording.spec.ts` "without Egress the button explains, not a 500" (runs with the Egress container stopped).

E2.
Given the instance already has `TEAMUP_RECORDING_MAX_CONCURRENT` recordings running, when somebody in another call starts one, then the answer is 503 with the "one call at a time" message and Egress is not asked.
Proof: `TestTheInstanceRecordsOnlyAsManyCallsAsAllowed` (`internal/calls/recording_test.go`).

E3.
Given each row of the table above, then the handler answers that status and message.
Proof: `TestRecordingErrorsAreTranslated` (table test over the fake LiveKit's twirp errors, `internal/calls/recording_test.go`).

E4.
Given a 503 on start, then the browser shows the message as a toast, the button returns to "Start recording", and no prompt or notice appears.
Proof: `recording.test.ts` "a refused start shows the server's words and changes nothing".

### AC-F Production stack

F1.
`docker-compose.prod.yml` has a `livekit-egress` service in the compose profile `recording`: image `livekit/egress` pinned by tag and digest to a release at least two weeks old that supports `livekit-server v1.13.11`, `restart: unless-stopped`, no published ports, `pids` limit, `no-new-privileges`, and limits `cpus: '2'`, `memory: 3G` for the bigger server it is meant for.
Proof: `TestProductionComposeRunsAPinnedLimitedEgress` (new `scripts/compose_test.go`, parsing the YAML), plus `docker compose -f docker-compose.prod.yml config` in `make check`.

F2.
Egress is the only service with `cap_add: [SYS_ADMIN]`, which headless Chrome needs; it keeps `no-new-privileges`, and the comment says why it differs from the rest.
Proof: `TestOnlyEgressGetsSysAdmin` (`scripts/compose_test.go`).

F3.
Egress's config (`EGRESS_CONFIG_BODY`) takes `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET` and `REDIS_PASSWORD` from `.env` with `:?` guards, `ws_url: ws://livekit:7880`, `health_port`, a `cpu_cost` block that agrees with the container limit, and writes temporary files to the `egress-tmp` volume.
No storage secret is written into compose; the app passes the bucket's credentials with each request, as now.
Proof: `TestEgressConfigTakesSecretsFromEnvOnly` (`scripts/compose_test.go`).

F4.
Egress has a healthcheck on its health port, and the app's status page (`internal/status`) shows "Recording" as up, down or off without making the app unready, or the whole page an outage, when only the recorder is down.
Proof: `TestStatusShowsTheRecorderWithoutFailingReadiness` (`internal/status/status_test.go`).

F5.
`TEAMUP_RECORDING_ENABLED` (default `false` in production), `TEAMUP_RECORDING_MAX_CONCURRENT` (default 1) and `TEAMUP_RECORDING_MAX_MINUTES` (default 180) are app settings in `docker-compose.prod.yml` and `.env.example`, and recording is offered only when enabled.
Proof: `TestRecordingSettingsAreInComposeAndOffByDefault` (`scripts/compose_test.go`); `TestRecordingAvailabilityIsReportedInTheRecordingSettings` (`internal/calls/recording_test.go`).

F6.
`scripts/deploy.sh` treats a running recording like a person in a call: it waits, and `--during-calls` is still the only way past.
Proof: `TestAnActiveRecordingHoldsTheDeploy` (`scripts/scripts_test.go`, running the `in_calls` query against the test database).

F7.
`docker-compose.yml` (development) pins the same Egress image and config shape as production, so development tests what ships.
Proof: `TestDevAndProdComposeUseTheSameEgressImage` (`scripts/compose_test.go`).

F8.
A plain deploy does not start the recorder: no service outside the `recording` profile depends on `livekit-egress`, and `scripts/deploy.sh` does not pass `--profile recording` unless the server's `.env` asks for it (`COMPOSE_PROFILES=recording`).
Proof: `TestAPlainDeployDoesNotStartTheRecorder` (`scripts/compose_test.go`).

F9.
No secret appears in the Egress or app logs at info level during a recording (the S3 secret travels in the request).
Proof: real stack `meetings.y-recording.spec.ts` "no secret is logged" (greps both containers' logs for the test secret), repeated by hand in F10.

F10.
Deferred until the owner turns the recorder on (decision 2): on the server that records, Egress connects to LiveKit (LiveKit advertises its public address with `use_external_ip: true`, so the recorder's WebRTC path from inside Docker is checked for real; if it fails, LiveKit's `rtc` config gets an internal candidate for the compose network), and a smoke test runs: two people and one guest in a call on teamup.cognecto.com, record 2 minutes, stop, and confirm the notice, the prompt, the chat line, a playable file in the call's Recordings, the object in `teamup-cognecto-files` under `org-<org>/recordings/`, and peak CPU and memory of the egress and livekit containers (`docker stats`) within their limits.
Proof: written up as a comment on this spec with the numbers, when it happens.

F11.
`docs/DEPLOYMENT.md` "Recording" says how to turn the recorder on later: on a bigger server (`--profile recording`, or `COMPOSE_PROFILES=recording` in `.env`, and `TEAMUP_RECORDING_ENABLED=true`) or on a separate recording server, with the limits and what each costs.
Proof: `TestTheDeploymentDocsSayHowToTurnRecordingOn` (`scripts/compose_test.go`).

### AC-G Retention

G1.
Given a ready recording, then `expires_at` is `ended_at` plus the organization's retention (default 90 days), and the Recordings list shows "Deleted on <date>".
Proof: `TestARecordingExpiresAfterTheOrganizationsRetention` (`internal/calls/recording_test.go`).

G2.
Given a recording past `expires_at`, when the sweep runs, then it deletes every version of the object and marks the row `deleted`.
Proof: `TestTheSweepDeletesExpiredRecordingsWithEveryVersion` (`internal/calls/recording_test.go`, fake clock and fake store).

G3.
Given an org admin, when they set retention on Organization settings to 30, 90, 180, 365 days or "Keep forever", then new and existing recordings get the new expiry, and a shorter one never deletes anything sooner than 7 days after the change (so a mistake can be undone).
Proof: `TestChangingRetentionMovesExpiriesWithAWeeksGrace` (`internal/calls/recording_test.go`); `meetings.y-recording.spec.ts` "an admin sets how long recordings are kept".

G4.
Given the bucket user lacks `s3:ListBucketVersions` or `s3:DeleteObjectVersion`, when a recording is deleted (by a person or by the sweep), then the row is still `deleted`, it disappears from every list and its URL is refused, and a warning is logged naming the missing permission.
Proof: `TestDeletingWithoutVersionPermissionsStillHidesTheRecording` (`internal/calls/recording_test.go`).

G5.
`docs/DEPLOYMENT.md` has the exact AWS console steps for the owner: the IAM user `teamup-files`, a policy allowing `s3:ListBucketVersions` on the bucket (with a `s3:prefix` condition `org-*/recordings/*`) and `s3:DeleteObjectVersion` on `arn:aws:s3:::teamup-cognecto-files/org-*/recordings/*`, and how to check it worked.
Proof: `TestTheDeploymentDocsGiveTheVersionDeleteSteps` (`scripts/compose_test.go`).

### AC-H Phone width, dark mode, look

H1.
Given a 375 x 812 phone viewport, then the record button fits in the call bar without horizontal scroll, the notice is one line ("Recording" with the red dot), and neither the notice nor the prompt covers the call controls.
Proof: `meetings.y-recording.spec.ts` "recording on a phone" (layout boxes, plus screenshots for review).

H2.
Given dark mode and light mode, then the notice, the prompt, the REC mark and the Recordings list use the theme's tokens, and the notice's text meets 4.5:1 contrast on its background.
Proof: `meetings.y-recording.spec.ts` "the notice reads in light and dark" (computed colours).

H3.
Given the inline player on a phone, then it fits the screen width and plays.
Proof: `meetings.y-recording.spec.ts` "the player fits a phone" (real stack).

### AC-I Docs and done

I1.
`docs/DEPLOYMENT.md` "Recording" is rewritten: what Egress does, that it is off until turned on and why, the size of server it needs, the settings, how to turn recording off, where files go, retention, the IAM permissions the bucket user needs, and how to check it works.
Proof: `TestTheDeploymentDocsSayHowToTurnRecordingOn` and `TestTheDeploymentDocsGiveTheVersionDeleteSteps` (`scripts/compose_test.go`); reviewed in the PR.

I2.
`docs/BUILD-AND-DEPLOY.md` says a running recording holds a deploy like a call does.
Proof: `TestBuildAndDeploySaysARecordingHoldsTheDeploy` (`scripts/compose_test.go`).

I3.
Tickets 12 (`feature-services`) and 14 (`v1-gaps`) get a closing comment pointing here, and this spec's criteria are ticked with the commit that proves each.
Proof: the tickets (manual).

I4.
`make check` passes, the real-stack recording spec passes locally with Egress, and the change ships to production with a booked deploy when nobody is in a call (the recorder itself stays off there, decision 2).
Proof: CI on `main` and the deploy log (manual).

## Defaults chosen without asking

- Joining a call that is being recorded means agreeing to be recorded; nobody's consent is collected one by one, and there is no way to be in the call but not recorded.
  The prompt offers "Leave call" instead.
- Only the owner, admin and manager roles can record by default (the existing `calls.record`); admins can give it to other roles on the Roles page.
- Anybody allowed to record the call may stop it, not only the person who started it.
- The person who started it leaving does not stop the recording.
- Starting asks for confirmation; stopping does not.
- A recording stops by itself when the call ends, after 2 minutes with nobody left, or after 3 hours.
- One recording at a time on the whole instance.
- Grid layout at Egress's default 720p preset, video and audio, MP4.
- Whoever may read the call's log, whoever was in the call while it was recorded, and whoever started it may watch and download; guests may not.
- Only the starter and org admins may delete.
- The starter alone is notified when it is ready; others find it on the call page.
- A start chime and a system line in the meeting chat, in addition to the prompt and the notice.
- Recording is a separate thing from the note-taker; turning one on does not turn on the other.

## Out of scope

- Resizing the production server or starting Egress in production (decision 2; F10 happens when the owner chooses).
- Helm chart Egress (no deployment uses Helm today); ticket 14's Helm item stays open there.
- Recording only some people, per-track recordings, or a speaker layout instead of the grid.
- Transcripts or minutes from recordings (the note-taker does minutes).
- Live streaming (RTMP) to YouTube or elsewhere.
- Recording on phones' native app beyond what the web view shows.
- Sharing a recording with people outside the organization, or public links.
- Trimming or editing recordings.
- Pausing a recording (stop and start again makes a second file).
- Several recordings at once on one server, and autoscaling Egress.
