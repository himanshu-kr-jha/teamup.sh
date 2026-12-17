# Backend hardening, December 2026 - acceptance criteria

Written 2026-12-13.
No code has been changed for this document.

## Context

The owner asked for the backend hardening batch.
It gathers the open `.scratch/teamup-platform/issues/` tickets that the 2026-12-13 audit left partly done (38, 40, 46, 49, 50, 51, 53, 55, 56, 57) and five findings from the same audit that had no ticket yet.
Every file:line below was re-read on 2026-12-13 against `main` at af62e5d.

Sections are ordered by risk: the live bug first, then cross-tenant and exposure issues, then production-safety, then correctness, then debt and docs.

How each criterion is proven:

- A named Go test means a test in that package that `make check` runs (`make test-go`); it fails on today's `main` and passes after the fix, unless the criterion says it guards existing behaviour.
- A named CI job means `.github/workflows/ci.yml` on `main`.
- A named check means a command anyone can run locally; it is written out in full.

Constraints this batch respects:

- `make check` runs locally before every PR, and the machine cannot run two full suites at once, so PRs are sequential.
- CI runs on `main` only and minutes are limited (private repo, free plan), so nothing here adds a new job; the lint gate is a step in the existing `lint` job.
- Suggested PR grouping, each one `make check` clean: PR A sections 1-3, PR B sections 4-6, PR C sections 7-10, PR D sections 11-15.
  Section 12 (lint) can land in any PR once its findings are cleared, but the CI step flips to blocking only in the PR that clears the last one.

## 1. A JSON null cannot clear a team's parent (ticket 56, live bug)

`UpdateTeam` declares `ParentID *json.RawMessage` (internal/org/routes.go:876).
encoding/json sets a pointer to nil on `null` without calling the RawMessage unmarshaler, so `{"parentId": null}` decodes exactly like a body that never mentioned `parentId` and the team silently stays where it is with a 200.
The web admin page is not affected because it sends `""` (web/src/features/admin/AdminPage.tsx:1271), but any API client that says "make this a root" the JSON way is.

Fix: declare the field as a plain `json.RawMessage` and branch on `len(req.ParentID) > 0`; `parentFromJSON` (routes.go:843) already maps `null` and `""` to "no parent".

1. Given a team filed under a parent, when an admin sends `PATCH /api/teams/:id` with `{"parentId": null}`, then the response is 200 and its `parentId` is absent or null, and a following `GET` of the team agrees.
   Proven by a new `null` case in `TestUpdateTeamEndpointMovesATeamAroundTheTree` (internal/org/routes_test.go:418).
2. Given the same team, when the PATCH body is `{"name": "x"}` with no `parentId`, then the parent is unchanged.
   Guarded by the existing "rename" case in the same test.
3. Given the same team, when the body is `{"parentId": ""}`, then it becomes a root, as today.
   Guarded by the existing "detach" case in the same test.
4. Given the same team, when the body is `{"parentId": 42}` or `{"parentId": "not-a-uuid"}`, then the response is 400 `invalid parentId` and the parent is unchanged.
   Proven by a new case in the same test.
5. The ticket's three-way decode lives in the handler only: `TestParentFromJSONDistinguishesNullFromAnID` (internal/org/parent_null_test.go:13) still passes unchanged.

## 2. Org predicates on the call ring path (ticket 40)

The exploit is closed: `Ring` filters invitees through `inviteesInOrg` (internal/calls/calls.go:447) before anything else.
Three lookups behind it still trust a bare user id, so a future caller that skips `Ring`'s filter reopens the hole:
`DisplayName` (calls.go:1789-1792) reads `users` by id alone, `getSubscriptions` (internal/notifications/notifications.go:347-350) reads `push_subscriptions` by user alone, and `Hub.IsConnected` (internal/websocket/hub.go:401) answers for any user id.
The existing test `TestRingSkipsSomebodyFromAnotherOrganization` (internal/calls/ws_inbound_test.go:298) asserts no frame reaches the outsider but not the push lookup or the `call.reach` frame.

Fix: `DisplayName(ctx, orgID, userID)` with `AND org_id = $2`; `SendToUser(ctx, orgID, userID, payload)` and `getSubscriptions(ctx, orgID, userID)` with `AND org_id = $2`; `Reachable.IsConnected(orgID, userID)`, where the hub counts only local connections whose `orgID` matches and the shared session registry is asked with the org as well.
Every caller already has the call's or the actor's org in hand.

1. Given a call in org A and an invitee id from org B, when `Ring` runs with a recording notifier and a recording reachability fake, then the notifier receives no push for the outsider, the reachability fake is never asked about the outsider, and the caller receives no `call.reach` frame naming the outsider.
   Proven by extending `TestRingSkipsSomebodyFromAnotherOrganization`.
2. Given a user in org B, when `DisplayName` is asked with org A's id, then it returns `""` and logs nothing above Debug.
   Proven by a new `TestDisplayNameIsScopedToTheOrganization` in internal/calls.
3. Given a push subscription stored for a user in org B, when `SendToUser` is called with org A's id, then no request reaches the push endpoint (an `httptest.Server` counts requests).
   Proven by a new `TestSendToUserIgnoresAnotherOrganizationsSubscriptions` in internal/notifications.
4. Given a socket registered for a user under org B's claims, when `Hub.IsConnected` is asked with org A's id, then it is false, and with org B's id it is true.
   Proven by a new `TestIsConnectedIsScopedToTheOrganization` in internal/websocket, next to `TestTheHubKnowsWhoIsConnected` (hub_test.go:483).
5. Check: `grep -rn "SendToUser(ctx, [a-zA-Z.]*\.String()\|DisplayName(ctx, [a-z]*)" internal` returns nothing, that is every caller passes an org.

## 3. `/metrics` is served by the app to anyone who reaches its port (ticket 51)

nginx returns 404 for `/metrics` (nginx.conf:311) and the Helm ingress routes it nowhere, but the app itself registers `router.GET("/metrics", ...)` on the public router (cmd/teamup/main.go:778) with no auth.
Any deployment that reaches the app port directly (a load balancer in front of the container, a `kubectl port-forward` left open, a NodePort) exposes user counts, message volume and per-route error rates.

Fix: serve metrics on a separate listener, `TEAMUP_METRICS_ADDR` (default `127.0.0.1:9091`), and stop registering `/metrics` on the main router.
The metrics listener is started and stopped with the main server inside the same drain.
The Helm chart sets `TEAMUP_METRICS_ADDR=0.0.0.0:9091`, adds a `metrics` container port and Service port, and points the ServiceMonitor at port `metrics`.
nginx's 404 rule stays as defence in depth.

1. Given a running server, when `GET /metrics` is sent to the app port with no credentials, then the answer is 404.
   Proven by a new `TestMetricsAreNotServedOnTheAppPort` in cmd/teamup using the existing server harness (server_harness_test.go).
2. Given the same server, when `GET /metrics` is sent to `TEAMUP_METRICS_ADDR`, then the answer is 200 and the body contains `teamup_http_requests_total`.
   Proven by a new `TestMetricsListenerServesPrometheus` in the same file.
3. Given `TEAMUP_METRICS_ADDR` is not a host:port, when the server starts, then it refuses to boot naming the variable.
   Proven by a new case in `TestServerConfigRejectsUnusableValues` (cmd/teamup/config_test.go:183).
4. Given SIGTERM, when the drain runs, then the metrics listener is closed before `runServer` returns.
   Proven by an assertion added to `TestSIGTERMDrainsInFlightRequestsAndClosesSessions` (cmd/teamup/shutdown_test.go:26) that the metrics port refuses connections after exit.
5. `helm template helm/teamup --set monitoring.serviceMonitor.enabled=true` renders a ServiceMonitor endpoint with `port: metrics`, and no Ingress path routes to the metrics port.
   Proven by the CI `helm` job, which gains one step running that command piped to `grep -q 'port: metrics'`; this runs in the existing job and adds seconds, not a runner.
6. The README "Known gaps" row for `/metrics` is removed (see section 15).

## 4. Secrets at rest in `org_configs` and `linked_identities`

`internal/secretbox` seals values with a key derived from `TEAMUP_AUTH_SECRET`, and only `internal/integrations` uses it.
Everything else marked secret is stored as plain JSON with `is_secret = true`, which only hides it from `ListPublicConfigs`:
the note-taker's speech and LLM API keys (internal/notetaker/routes.go:187), the SMTP password (internal/org/routes.go:478), and the wizard's `vapid`, `minio`, `livekit` and `oidc` rows (internal/wizard/wizard.go:287-306).
A database backup therefore carries working third-party API keys and the Web Push private key.
`linked_identities` has `access_token`, `refresh_token` and `id_token` columns (migrations/0001_initial_schema.up.sql:465-467); nothing outside `internal/auth/auth_test.go` reads or writes them since the provider routes were removed.

Fix:
`org.Service.SetConfig` seals the value with a secretbox for purpose `"teamup org config"` whenever `isSecret` is true and a secret is configured, storing `{"sealed": "<base64>"}` in the JSONB column; `GetConfigInto` and `GetConfig` open a sealed value transparently and still read a legacy plain value.
The wizard's `upsertConfig` goes through the same sealing.
`internal/fieldwork` and `internal/calls/guest_email.go` read non-secret keys directly and are untouched.
At boot, after migrations, a one-shot pass reseals every `is_secret` row that is still plain, logging how many it sealed.
Without `TEAMUP_AUTH_SECRET`, values are stored plain as today outside production; `TEAMUP_ENV=production` refuses to boot without it (owner decision 1).
A new migration drops the three token columns from `linked_identities`; the SSO rebuild stores the provider subject only.

1. Given `TEAMUP_AUTH_SECRET` is set, when an admin saves note-taker settings with an LLM key, then the `org_configs` row's raw `value` does not contain the key as a substring, and `GET` of the settings still reports a key is saved without returning it.
   Proven by a new `TestNoteTakerKeysAreSealedAtRest` in internal/notetaker.
2. Given a row written plain before this change, when `GetConfigInto` reads it, then the value decodes as before.
   Proven by a new `TestGetConfigIntoReadsALegacyPlainSecret` in internal/org.
3. Given plain `is_secret` rows exist and a secret is set, when the boot reseal runs twice, then after the first run no `is_secret` row's value is plain, the second run seals zero rows, and every value still opens to what it was.
   Proven by a new `TestResealingSecretConfigIsIdempotent` in internal/org.
4. Given a row sealed under one secret, when it is read with a different secret, then the read fails with an error naming `TEAMUP_AUTH_SECRET`, not a JSON decode error.
   Proven by a new `TestASealedConfigNamesTheSecretWhenItCannotOpen` in internal/org.
5. Given the wizard finalizes with a secret set, then the `vapid`, `minio`, `livekit` and `smtp` rows are sealed and the server still loads the VAPID keys at boot (`loadStoredVAPIDKeys`, cmd/teamup/main.go:1238).
   Proven by a new assertion in internal/wizard/finalize_test.go and a new `TestStoredVAPIDKeysLoadWhenSealed` in cmd/teamup.
6. Given the new migration, when it runs up and down, then `linked_identities` loses and regains the three token columns and no other column changes.
   Proven by the existing `TestEveryDownMigrationStepsBackCleanly` (cmd/teamup/migrate_test.go:607), which walks every migration, plus a new `TestLinkedIdentitiesKeepNoProviderTokens` asserting the columns are gone after up; the auth test that wrote tokens (internal/auth/auth_test.go:398-426) is updated to the new shape.
7. Given `TEAMUP_ENV=production` and no `TEAMUP_AUTH_SECRET`, when the server starts, then it refuses to boot and the error names `TEAMUP_AUTH_SECRET` (owner decision 1).
   Proven by a new case in `TestServerConfigRejectsUnusableValues` and, end to end, in `TestServerRefusesToBootOnAnUnusableProductionSetting`.

## 5. Configuration validated per environment (ticket 46)

`Config.Validate` (cmd/teamup/config.go:31) already refuses insecure cookies and a weak LiveKit secret on production.
Still unvalidated: `TEAMUP_BASE_URL` at its default `http://localhost:8080` (main.go:202) on production, which breaks every emailed link and the WebSocket origin check; `TEAMUP_ENV` itself (main.go:139), where `prod` or `Production` silently turns off every production check; and `TEAMUP_ALLOWED_WS_ORIGINS` (main.go:207), where a malformed pattern makes nhooyr refuse every cross-origin socket and `*` accepts any origin.
A server without VAPID keys logs at Info (main.go:1259), so a deployment with no phone push looks healthy.

Fix: `TEAMUP_ENV` must be one of `development`, `test`, `production`; on production, `TEAMUP_BASE_URL` must be `https` and its host must not be `localhost`, `127.0.0.1` or `::1`; each `TEAMUP_ALLOWED_WS_ORIGINS` entry must be a valid `path.Match` pattern with no path, and `*` is refused on production; the no-VAPID log becomes Warn, once, at boot.

1. Given `TEAMUP_ENV=production` and `TEAMUP_BASE_URL` unset, when the server starts, then it refuses to boot and the error names `TEAMUP_BASE_URL`.
   Proven by a new case in `TestServerConfigRejectsUnusableValues` (config_test.go:183) and, end to end, in `TestServerRefusesToBootOnAnUnusableSetting` (config_test.go:294).
2. Given `TEAMUP_ENV=production` and `TEAMUP_BASE_URL=http://teamup.example.com`, then it refuses to boot; with `https://teamup.example.com` it boots.
   Proven by cases in the same two tests.
3. Given `TEAMUP_ENV=development` and the localhost default, then it boots, as today.
   Guarded by `TestServerConfigAcceptsUsableValues` (config_test.go:252).
4. Given `TEAMUP_ENV=prod`, then it refuses to boot listing the three accepted values; the migrate subcommand applies the same rule to its own `TEAMUP_ENV` (cmd/teamup/migrate.go:57).
   Proven by a new case in `TestServerConfigRejectsUnusableValues` and one in `TestMigrateDoesNotRequireServiceConfig` (config_test.go:84).
5. Given `TEAMUP_ALLOWED_WS_ORIGINS=app.example.com,[bad`, then it refuses to boot naming the bad entry; given `*` on production it refuses; given `*` in development it boots.
   Proven by new cases in `TestServerConfigRejectsUnusableValues` and `TestServerConfigAcceptsUsableValues`.
6. Given no VAPID keys in the environment or the database, when the server boots, then exactly one Warn line says web push is off and names the two variables.
   Proven by a new `TestMissingVAPIDKeysWarnAtBoot` in cmd/teamup that captures the zerolog output of `loadStoredVAPIDKeys`.
7. Every value the CI, e2e and compose files pass for `TEAMUP_ENV` is one of the three accepted values.
   Check: `grep -rhn "TEAMUP_ENV[=:]" docker-compose*.yml helm .env.example web/e2e scripts .github` lists only `development` or `production`.
8. The ticket's remaining item, unattended setup requiring `oidcProvider`, is closed by section 6.

## 6. Leftovers of the removed OIDC sign-in

The provider routes are gone (internal/auth/routes.go:31-39), but two things still act as if they exist.
`AuthProvider.login(provider)` sends the browser to `/api/auth/login/${provider}` (web/src/features/auth/AuthProvider.tsx:60-62), a route that no longer exists; nothing calls it.
The setup wizard's step 3 requires an OIDC provider (`validate:"required,oneof=google entra custom"`, internal/wizard/wizard.go:94; internal/wizard/state.go:74 and :182) and stores client secrets in an `oidc` row (wizard.go:222-228) that nothing reads.
`scripts/new-server.sh:298` and `scripts/create-org.sh:126` post a dummy `"step3": {"oidcProvider": "custom"}` only to satisfy it, and docs/DEPLOYMENT.md:220 and :642 tell operators to pick a provider and leave it empty.

Fix (decision: remove now, rebuild with SSO): drop `login` from `AuthProvider` and its context type; remove the authentication step from the web wizard; make `oidcProvider` optional in `Data`, the step-3 binding and `Validate`; stop writing the `oidc` row; keep `POST /api/wizard/step3` answering 200 as a no-op so older scripts keep working; drop step 3 from both scripts; drop `TEAMUP_SETUP_OIDC_PROVIDER` from `.env.example` and the OIDC exports from web/e2e/run.sh:79.
The provider plumbing in `internal/auth` and the `TEAMUP_GOOGLE_*`, `TEAMUP_ENTRA_*`, `TEAMUP_CUSTOM_*` variables stay for the SSO rebuild.

1. Given a fresh database, when setup runs unattended from `TEAMUP_SETUP_*` with no OIDC variable set, then it completes and no `oidc` row exists.
   Proven by a new `TestUnattendedSetupNeedsNoIdentityProvider` in cmd/teamup/setup_test.go.
2. Given the wizard over HTTP, when step 3 is skipped entirely, then step 5 completes; when an old client posts step 3 with any body, then it answers 200 and nothing is stored.
   Proven by new cases in internal/wizard/routes_test.go.
3. Given the web wizard, then it shows four steps and no "Set up authentication (OIDC)" text.
   Proven by a new vitest `WizardPage.test.tsx` next to web/src/features/wizard/WizardPage.tsx (run by `make test-web`); there is no wizard Playwright spec today.
4. Given web/e2e/run.sh with its OIDC exports removed, then `make e2e` still auto-provisions and every spec passes (CI `e2e` job).
5. Check: `grep -rn "auth/login/\${provider}\|login: (provider" web/src` returns nothing, and `npx tsc --noEmit` in `web/` passes (part of `make test-web`).
6. docs/DEPLOYMENT.md no longer tells operators to choose a provider (lines 220 and 642).

## 7. WebSocket clients get a close frame on shutdown and on token expiry (ticket 38)

The drain itself is fixed and tested.
What is left: `sessions.CloseAll` (cmd/teamup/shutdown.go:83) only cancels each request context; `ReadLoop` then reaches `Connection.finish` (internal/websocket/hub.go:773-779), whose `WS.Close(StatusNormalClosure)` runs after the read context is cancelled, and nhooyr has already torn the connection down, so clients see 1006 (abnormal closure).
The token-expiry timer calls `conn.cancel()` before `wsConn.Close(StatusPolicyViolation, "token expired")` (hub.go:1032-1034), so that frame is lost the same way.
No `StatusGoingAway` exists anywhere in `internal/websocket` or `cmd/teamup`.

Fix: add `Hub.CloseAll(ctx, status, reason)`, which sends the close frame on every local connection concurrently (bounded by the drain context) and only then cancels; `runServer` calls it with `StatusGoingAway, "server restarting"` before `sessions.CloseAll`.
In the expiry timer, close first and cancel second.
The web client renews its session before reconnecting when it sees code 1008, not only when the socket never opened (web/src/features/websocket/WSProvider.tsx:119-147).

1. Given three open sockets, when the server receives SIGTERM, then each client's read returns a close error whose `websocket.CloseStatus` is 1001 (`StatusGoingAway`), and the process still exits within the grace period.
   Proven by tightening `TestSIGTERMDrainsInFlightRequestsAndClosesSessions` (cmd/teamup/shutdown_test.go:26), which today accepts EOF.
2. Given a socket opened with an access token that expires in two seconds, when it expires, then the client's read returns close status 1008 with reason `token expired`.
   Proven by a new `TestAnExpiredTokenClosesTheSocketWithPolicyViolation` in internal/websocket/limits_test.go, in the style of `TestASocketSendingFlatOutIsClosed` (limits_test.go:22).
3. Given a hundred registered connections whose clients never answer the close handshake, when `Hub.CloseAll` runs with a 2s context, then it returns within 2.5s.
   Proven by a new `TestCloseAllIsBoundedByItsContext` in internal/websocket.
4. Given presence, when sessions end on shutdown, then each user is still published offline before Redis closes.
   Guarded by the presence assertion already in the shutdown test (`presenceStatus`, shutdown_test.go:149).
5. Given a close with code 1008, then the web client calls `authApi.me()` before scheduling the reconnect.
   Proven by a new vitest case next to web/src/features/websocket/backoff.ts (run by `make test-web`).

## 8. Bulk import within its time budget, and recoverable when cut off (ticket 55)

`maxImportRows` is 50 (internal/org/org.go:1477) against a 30s `WriteTimeout` (cmd/teamup/main.go:905), from a single measurement.
The work is bounded by rows only, the handler then emails every created person (internal/org/routes.go:343 onwards) inside the same request, and an import whose response is lost still leaves accounts whose only password copy was in that response; re-running reports them all as duplicates.

Fix:
the handler gives `ImportMembers` a context deadline of half the server's `WriteTimeout` for row work, and the remaining emailing stops at 80% of it;
a row not started before the deadline is reported with a new status `not_attempted` and the message "time ran out; import the file again to add the rest";
re-running a file is safe because created rows come back as duplicates and the rest are attempted;
a duplicate row whose account has never signed in (`must_change_password` still true and no refresh token ever issued) and that the admin `MayActOn` gets a fresh temporary password and the status `reissued`, so a lost response is recovered by importing the same file again.
`WriteTimeout` is passed to the org handler from `cmd/teamup` rather than duplicated as a constant.

1. Given 50 valid rows on the test machine, when the import runs, then it completes in under 50% of `WriteTimeout` and every row is `created`.
   Proven by a new `TestAFullSizeImportFitsHalfTheWriteTimeout` in internal/org, which reports the measured duration with `t.Logf` so a slower runner shows its margin.
2. Given a deadline that expires after the third row (an injected short budget), when 10 rows are imported, then rows 1-3 are `created` with passwords, rows 4-10 are `not_attempted`, and no account exists for rows 4-10.
   Proven by a new `TestAnImportStopsCleanlyAtItsDeadline` in internal/org.
3. Given a file that was imported but whose response was discarded, when the same file is imported again, then every row is `reissued` with a new temporary password, each new password signs in, and each old one no longer does.
   Proven by a new `TestReimportingRecoversAccountsNobodyHasUsed` in internal/org.
4. Given an imported account that has since signed in, when the file is imported again, then its row is `duplicate` with no password and its password is unchanged.
   Proven by a case in the same test.
5. Given an import by an admin who may not act on an owner-level account in the file, when it is re-imported, then that row is `duplicate` and the owner's password is unchanged.
   Proven by a case in the same test, using `MayActOn` (org.go:463).
6. Given a broken SMTP server, when 50 rows are imported, then the HTTP response still arrives within `WriteTimeout`.
   Proven by a new `TestImportAnswersInTimeWhenMailIsDown` in internal/org/routes_test.go with an SMTP stub that accepts and never answers.
7. The web import screen shows `not_attempted` and `reissued` rows with their messages and passwords.
   Proven by a vitest case for the import results table (run by `make test-web`).

## 9. Team tree: reachability test and repair of an existing loop (ticket 53)

`UpdateTeam` now serialises on a per-org advisory lock (internal/org/org.go:849, :908) and `TestConcurrentReparentsCannotFormACycle` (internal/org/reparent_race_test.go:25) passes.
Not yet covered: that every team is still reachable from a root after concurrent moves, and any install that formed a loop before the fix (f9b3088) still has it, silently making everyone in the loop a manager of everyone else.

Fix: a reachability assertion in the race test; a migration that finds every live team whose ancestry never reaches a team with `parent_id IS NULL` and breaks each loop by making the loop member with the smallest `created_at` (then smallest id) a root; one Warn at boot if any live team is unreachable afterwards.

1. Given 25 rounds of opposing concurrent re-parents across three or more teams, when they finish, then walking `parent_id` from every live team reaches a team with no parent within the number of teams in the org.
   Proven by a new `TestEveryTeamStillReachesARootAfterConcurrentMoves` in internal/org/reparent_race_test.go.
2. Given a seeded two-team loop and a seeded three-team loop written directly with SQL, when the migration runs, then each loop has exactly one new root, chosen by the rule above, and no team outside a loop changes.
   Proven by a new `TestTheLoopRepairMigrationBreaksEachLoopOnce` in cmd/teamup/migrate_test.go.
3. Given a tree with no loop, when the migration runs, then no row changes, and running it twice changes nothing the second time.
   Proven by a case in the same test.
4. Given the down migration, then it is a no-op with a comment saying a repaired loop is not restored.
   Checked in review.

## 10. Malformed history cursors answer 400 (ticket 57)

`ListMessages` (internal/chat/routes.go:503-515) drops a `before` that is not RFC 3339 and a `beforeId` that is not a UUID, and serves the newest page instead, so a client bug looks like duplicate history.

Fix: a non-empty `before` that does not parse, a non-empty `beforeId` that does not parse, or a `beforeId` without a `before` answers 400 with a message naming the parameter.

1. Given a channel member, when they request `GET /api/channels/:id/messages?before=yesterday`, then the answer is 400 naming `before`.
2. When `beforeId=abc` is sent with a valid `before`, then the answer is 400 naming `beforeId`.
3. When `beforeId` is sent with no `before`, then the answer is 400.
4. When both are valid, or both are absent, then the answer is 200, as today, for both the plain and `unit=day` forms.
   Criteria 1-4 are proven by a new table test `TestListMessagesRefusesAMalformedCursor` in internal/chat, using the router setup in threads_test.go; criterion 4 is also guarded by `TestPagingDoesNotSkipMessagesSharingATimestamp` (internal/chat/history_index_test.go:81).
5. The web client never sends a malformed cursor: `olderPosition` (web/src/features/chat/history.ts:39) always returns both halves together.
   Guarded by the existing web/src/features/chat/history.test.ts.

## 11. Refresh-token lifetime: keep 30 days, make it configurable, document it (ticket 49)

`RefreshTokenTTL` is compiled in as 30 days (cmd/teamup/main.go:310) with the reason in a comment, and no operator doc states it.
Rotation issues each new refresh token with a full TTL (internal/auth/auth.go:358), so the 30 days is an idle limit: a session used at least once a month never ends by itself.
Ticket 48 is resolved (grace window plus family revocation on reuse), so this can be decided alone.

Fix (owner's proposal): `TEAMUP_REFRESH_TOKEN_TTL`, a Go duration defaulting to `720h`, bounded to 1h-2160h (90 days); the Helm chart and `.env.example` show it; docs/DEPLOYMENT.md and docs/ARCHITECTURE.md state the access token lifetime (15 minutes), the refresh lifetime, that it is an idle limit, and the 30-second reuse grace window.

1. Given no `TEAMUP_REFRESH_TOKEN_TTL`, when a user signs in, then the refresh cookie's `Max-Age` is 2592000 and the stored token's `expires_at` is 30 days out.
   Proven by a new `TestRefreshLifetimeDefaultsToThirtyDays` in internal/auth.
2. Given `TEAMUP_REFRESH_TOKEN_TTL=168h`, then both are 7 days out.
   Proven by a case in the same test and a parse case in `TestServerConfigParsesCompleteEnvironment` (cmd/teamup/config_test.go:147).
3. Given `30m` or `2200h` or `thirty days`, then the server refuses to boot naming the variable and the bounds.
   Proven by cases in `TestServerConfigRejectsUnusableValues`.
4. Given a refresh with an expired refresh token, then the answer is 401 and the session is gone.
   Guarded by the existing refresh tests in internal/auth.
5. Check: `grep -n "TEAMUP_REFRESH_TOKEN_TTL" docs/DEPLOYMENT.md .env.example helm/teamup/values.yaml` finds all three, and `grep -n "idle" docs/DEPLOYMENT.md` finds the sentence explaining it.
6. `.scratch/teamup-platform/map.md` line 36 and the code agree on 30 days, and the ticket records the decision.

## 12. golangci-lint blocks in CI on a clean tree (ticket 50)

CI no longer runs golangci-lint (.github/workflows/ci.yml:127-128) and `make lint-go` judges only new issues (`--new-from-rev=origin/main`, Makefile:216-219).
Measured on 2026-12-13 with v2.15.0 and the repo's `.golangci.yml`: 42 findings, 33 `errcheck`, 8 `staticcheck`, 1 `unused`.
errcheck by file: cmd/teamup/migrate.go 9, cmd/teamup/main.go 3, internal/chat/chat.go 3, internal/websocket/hub.go 3, internal/files/multipart.go 2, internal/integrations/bitbucket.go 2, internal/mail/mail.go 2, internal/wizard/wizard.go 2, and one each in cmd/teamup/healthcheck.go, internal/integrations/github.go, internal/notifications/notifications.go, internal/observability/readiness.go, internal/presence/presence.go, internal/testsupport/db.go, internal/websocket/fanout.go.
staticcheck: `ReverseProxy.Director` deprecated (cmd/teamup/main.go:855-856), LiveKit `File` egress output deprecated (internal/calls/calls.go:698 and its test), QF1001 (internal/calls/standing.go:875), ST1005 (internal/gcal/gcal.go:378), QF1002 (internal/gcal/sync.go:386).
unused: `getContentType` (cmd/teamup/main.go:1193).

Fix: triage each errcheck individually (presence `SetOnline`/`SetOffline` at hub.go:279 and :378 and `UpdateStatus` at presence.go:532 are the likely real defects and get a logged error; deferred `Close` on read paths gets `_ =` or a logged error with a one-line reason); move the proxy to `Rewrite`; move recording to the non-deprecated egress output; fix the three style findings; delete `getContentType`.
Then drop `--new-from-rev` from `make lint-go`, update the comment in `.golangci.yml`, and add a golangci-lint step to the existing CI `lint` job (no new job, no new runner) using `golangci/golangci-lint-action` pinned by commit SHA at v2.15.0 with its result cache, so a warm run costs well under a minute.

1. Check: `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run ./...` exits 0 with "0 issues" on the merged tree.
2. `make lint-go` runs that full check (no `--new-from-rev`) and is part of `make check`, as today.
3. The CI `lint` job on `main` runs golangci-lint over the whole repo and fails the run on any finding; no `only-new-issues` appears anywhere in `.github/workflows/`.
   Proven by the first `main` run after merge showing the step green, recorded in the ticket with its duration.
4. Given a presence write fails, then the hub logs it at Warn with the user id instead of dropping it.
   Proven by a new `TestAPresenceFailureIsLoggedNotSwallowed` in internal/websocket with a failing presence fake.
5. Given the recording path after the egress change, then `TestRecordingAReopenedCallDoesNotOverwriteTheFirstFile` (internal/calls/defects_test.go) and the other recording tests in internal/calls still pass against the new output type.
6. Check: `grep -rn "nolint" --include=*.go cmd internal pkg` shows no new blanket `//nolint` added by this section; any added one names the linter and a reason.

## 13. Remove the dead `HandleCallSignaling`

`calls.Service.HandleCallSignaling` (internal/calls/calls.go:978-985) unmarshals the payload and discards it, yet it is wired through the hub's dispatch (internal/websocket/hub.go:882-883), the `Services` interface (internal/websocket/interfaces.go:31) and `combinedService` (cmd/teamup/main.go:71, :107-108).
No client sends `call.signaling`; real signalling is browser to LiveKit.
`TypeCallSignalingRelay` is a different message, used for the recording notice (calls.go:730), and stays.

Fix: delete the method, the interface method, the dispatch case, the `combinedService` passthrough, the test stub (internal/chat/ws_inbound_test.go:94), `TypeCallSignaling` and `CallSignalingPayload` (pkg/protocol/messages.go:48, :336), and `'call.signaling'` from the frontend union (web/src/shared/types/protocol.ts:12).

1. Given a socket, when it sends a `call.signaling` frame, then the connection stays open, nothing is broadcast, and the frame is counted as an unknown type at Debug.
   Proven by a new case in internal/websocket/inbound_test.go.
2. Check: `grep -rn "HandleCallSignaling\|TypeCallSignaling\b\|CallSignalingPayload\|'call.signaling'" cmd internal pkg web/src` returns nothing, while `call.signaling.relay` still appears.
3. `go build ./...` and `npx tsc --noEmit` pass (part of `make check`).
4. docs/ARCHITECTURE.md drops the "WS call signalling" stub row (see section 15).

## 14. Correlation IDs: wire them

`observability.WithCorrelationID`, `WithUserID` and `WithOrgID` (internal/observability/observability.go:143-170) have no callers, so `Logger(ctx)` never adds `correlation_id`, `user_id` or `org_id`, and an nginx log line cannot be matched to an app log line.

Decision: wire them rather than delete, because `Logger(ctx)` is already used on request paths (internal/auth/auth.go:391, :617) and correlating a 5xx across nginx and the app is the first thing an operator needs.
Fix: a middleware before `GinLogger` takes `X-Request-ID` from the request when it is 1-64 characters of `[A-Za-z0-9-]`, otherwise generates one, stores it with `WithCorrelationID`, and echoes it in the response header; `GinLogger` logs it as `correlation_id`; `AuthMiddleware` adds the user and org with `WithUserID` and `WithOrgID`; nginx sets `proxy_set_header X-Request-ID $request_id;` on every proxied location and adds `$request_id` to the `noquery` log format (nginx.conf:32-34).

1. Given a request with no `X-Request-ID`, then the response carries a generated one and the access log line has the same value as `correlation_id`.
   Proven by a new `TestEveryRequestCarriesACorrelationID` in internal/observability.
2. Given `X-Request-ID: abc-123`, then the response and log echo `abc-123`; given a 200-character or `<script>` value, then a generated one is used instead.
   Proven by cases in the same test.
3. Given an authenticated request, then a line logged through `observability.Logger(c.Request.Context())` carries `user_id` and `org_id`.
   Proven by a new `TestAuthenticatedRequestsLogWhoAndWhere` in internal/auth.
4. Check: `grep -c 'X-Request-ID $request_id' nginx.conf` equals the number of `proxy_pass` lines in it, and the production compose stack's nginx starts with the changed file (`docker compose -f docker-compose.prod.yml up -d nginx` reaches running), recorded in the PR because no automated test loads nginx.conf today.
5. Check: `grep -rn "WithCorrelationID(" internal cmd | grep -v _test` finds at least one caller.

## 15. Bring README "Known gaps" and docs/ARCHITECTURE.md up to date

These now say the opposite of the code:

- README.md:150 "OIDC sign-in is a stub": the routes were removed (internal/auth/routes.go:31-39).
- README.md:151 and ARCHITECTURE.md:143-144, :373, :467 "No typing indicators": the UI sends and renders them (web/src/features/chat/typing.ts).
- README.md:154 "No login rate limit in the app": the app answers 429 after repeated wrong passwords (internal/auth/routes.go:73) and uses internal/ratelimit.
- README.md:153 and ARCHITECTURE.md:389 `/metrics` at `main.go:507`: it is main.go:778 today and moves off the app port in section 3.
- README.md:164 and ARCHITECTURE.md:404 "guest access" not built: guest call access exists (internal/calls/guests.go).
- ARCHITECTURE.md:404 "AI features" not built: the note-taker produces minutes with an LLM (internal/notetaker).
- ARCHITECTURE.md:371 and :476 "Multipart upload is fictional": it is real (internal/files/multipart.go:197 onwards).
- ARCHITECTURE.md:375 "Wizard OIDC step", :381 "OIDC sign-in" and :382 "Back-channel logout" stubs: removed, and section 6 removes the wizard step.
- ARCHITECTURE.md:383 "WS call signalling": removed in section 13.
- ARCHITECTURE.md:372 and :471 "Correlation IDs: no middleware calls them": wired in section 14.
- ARCHITECTURE.md:385 "Threads: no thread endpoint": `GET /messages/:id/thread` exists (internal/chat/routes.go:46).
- ARCHITECTURE.md:70-71, :239, :320, :336 cite `main.go`/`auth.go` line numbers that no longer match.

Still true and kept: thumbnails are a stub (internal/files/files.go:612), recording is not in docker-compose.prod.yml, PWA offline is partial.

Fix: rewrite each stale row to what the code does, replace `file.go:NNN` references with symbol names (`runServer`, `RotateRefreshToken`) so they cannot drift again, and re-point the "If you want to contribute" list at work that is actually open.

1. Check: `grep -n "stub\|Stub" README.md docs/ARCHITECTURE.md` lists only thumbnails and items still true on the merged tree, each verified by the reviewer against the code.
2. Check: `grep -nE "main\.go:[0-9]+|auth\.go:[0-9]+|routes\.go:[0-9]+" docs/ARCHITECTURE.md README.md` returns nothing.
3. Check: `grep -n "typing\|rate limit\|multipart\|guest\|AI features\|Threads" README.md docs/ARCHITECTURE.md` shows no line claiming any of them is missing.
4. Every relative link in the changed sections resolves, checked by the reviewer opening each one; the repo has no automated link check.
5. Both files keep one sentence per line in any paragraph this section rewrites.

## Defaults chosen without asking

- Section 1: the handler keeps accepting `""` for "make this a root", so the web admin page needs no change.
- Section 2: org-scoping is done by adding an `orgID` parameter, not by a separate lookup, because every caller already holds the org.
- Section 3: metrics move to a second listener on `127.0.0.1:9091` by default rather than gaining a token, so nothing scrapes it on the single-VM deploy until an operator opts in; Helm opts in on `0.0.0.0:9091` inside the cluster.
- Section 4: without `TEAMUP_AUTH_SECRET` secrets stay plain outside production, rather than refusing to store them; production refuses to boot without it (owner decision 1).
- Section 4: the `linked_identities` token columns are dropped, not sealed, because nothing writes them and a login-only SSO does not need provider tokens.
- Section 4: existing `oidc` rows are resealed, not deleted, so the data is protected and nothing is destroyed.
- Section 5: accepted `TEAMUP_ENV` values are `development`, `test` and `production`; there is no `staging`, because no file in the repo uses one.
- Section 6: OIDC leftovers are removed, not hidden behind a flag, and the step-3 endpoint stays as a no-op for one release so older provisioning scripts do not break.
- Section 8: the row budget is half of `WriteTimeout`, the mail budget runs to 80% of it, and recovery is "import the same file again", which reissues passwords only for accounts nobody has used.
- Section 9: a loop is broken at its oldest member, and it is repaired by migration rather than by a boot-time fix-up, so it runs once and is tested like any migration.
- Section 10: `limit` and `tz` keep their lenient parsing; only the cursor is tightened.
- Section 11: the TTL is bounded to 1h-90d, and it stays an idle limit; an absolute session cap is not added.
- Section 12: the CI lint gate is a step in the existing `lint` job with the action's cache, not a new job.
- Section 14: correlation IDs are wired, not deleted, and `X-Request-ID` from outside is trusted only when it is short and plain.

## Owner decisions

Recorded 2026-12-13.
They answer the questions this spec asked and change sections 4 and 5 where they differed from the defaults.

1. `TEAMUP_ENV=production` refuses to boot without `TEAMUP_AUTH_SECRET`.
   The error names the variable and how to generate one.
   This replaces the Warn the spec proposed in section 4, and adds criterion 4.7.
2. `TEAMUP_ENV=production` refuses a plain-http `TEAMUP_BASE_URL`, and one whose host is `localhost`, `127.0.0.1` or `::1`.
   This is the rule in section 5 as written.
3. Everything else follows the spec's own defaults, listed under "Defaults chosen without asking".

## Out of scope

- An absolute session lifetime or "sign out everywhere after N days", beyond the idle TTL in section 11.
- Key rotation for `TEAMUP_AUTH_SECRET` and resealing under a new key.
- Rebuilding SSO (Google, Entra, custom OIDC) and account linking.
- Moving `/readyz` off the public router; nginx and Helm already block it from outside.
- Recording in `docker-compose.prod.yml`, thumbnails, and PWA offline, which the docs section keeps listing as gaps.
- Stricter parsing of `limit` and `tz` on the history route.
- Raising `WriteTimeout` or moving the bulk import to a background job.
- Making the admin page send `null` instead of `""` for a root team.
