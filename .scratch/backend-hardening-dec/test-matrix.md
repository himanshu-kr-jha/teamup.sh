# Backend hardening, December 2026 - test matrix

Written 2026-12-13 by the independent tester, before any implementation.
Every row is one numbered criterion of `spec.md` in this folder.
"Red now" was measured on this branch on 2026-12-13.

How to run what is listed here:

- Go: `. web/e2e/test-services.env && scripts/with-test-lock.sh go test -count=1 ./<package>/ -run '<TestName>'`.
- Vitest: `cd web && npx vitest run <file>`.
- Checks: `.scratch/backend-hardening-dec/checks.sh [criterion]` (prints PASS, FAIL or SKIP per check; `RUN_LINT=1` for 12.1).

Contracts the tests fix that the spec left open:

- `org.Service.SetConfigSecret(secret string) error` gives the org service `TEAMUP_AUTH_SECRET`, and `org.Service.ResealSecretConfigs(ctx) (int, error)` is the boot-time reseal.
  Both exist as stubs in `internal/org/config_seal.go` (marked `TODO(impl)`).
- The wizard seals with the secret it already holds as `auth.Config.SigningKeySecret`.
- `observability.CorrelationIDMiddleware() gin.HandlerFunc` is the correlation id middleware; it exists as a stub in `internal/observability/correlation.go`.
- `Hub.CloseAll(ctx, status, reason)`, `Hub.IsConnected(orgID, userID string) bool`, `calls.Reachable.IsConnected(orgID, userID string) bool`, `calls.Service.DisplayName(ctx, orgID, userID)` and `notifications.Service.SendToUser(ctx, orgID, userID, payload)` are reached by reflection, so the packages compile before they exist; an org id may be a `uuid.UUID` or a `string`.
- `ImportMembers` checks `ctx.Err()` before it starts each row (the test's row budget answers through `Err`).
  `RegisterRoutes` for org assumes the server's 30s `WriteTimeout` when no option says otherwise.
- `AdminPage.tsx` exports `ImportResultDialog` (the vitest looks it up by name).
- The new migrations come after 0064 (`lastMigrationBeforeTheBatch` in cmd/teamup/hardening_test.go).
- `auth.Config.RefreshTokenTTL` of zero means 30 days.
- The cmd/teamup server harness now runs with `TEAMUP_ENV=test`, because production refuses its plain-http `127.0.0.1` base URL (owner decision 2).

Existing tests whose expectations this batch changes, updated here: `TestFinalizeSetupCreatesOrgAdminAndRoles` no longer expects an `oidc` row (still green), and `TestStep5RefusesToFinalizeIncompleteSetup` now expects missing steps `[2 4]` (red).
`TestLinkedIdentityRoundTrip` in internal/auth/auth_test.go writes provider tokens through `LinkedIdentity`; the builder updates it with the struct when the columns go (spec 4.6).

| Criterion | Test file:test name | Kind | Red now |
| --- | --- | --- | --- |
| 1.1 | internal/org/routes_test.go:TestUpdateTeamEndpointMovesATeamAroundTheTree/a_null_parentId_makes_it_a_root | go | yes - `null` leaves the team under its parent |
| 1.2 | internal/org/routes_test.go:TestUpdateTeamEndpointMovesATeamAroundTheTree (rename step) | go | no - already green (guard) |
| 1.3 | internal/org/routes_test.go:TestUpdateTeamEndpointMovesATeamAroundTheTree (detach step) | go | no - already green (guard) |
| 1.4 | internal/org/routes_test.go:TestUpdateTeamEndpointMovesATeamAroundTheTree/a_parentId_of_42_is_refused, /a_parentId_of_not-a-uuid_is_refused | go | no - already green |
| 1.5 | internal/org/parent_null_test.go:TestParentFromJSONDistinguishesNullFromAnID | go | no - already green (guard) |
| 2.1 | internal/calls/ws_inbound_test.go:TestRingSkipsSomebodyFromAnotherOrganization (helpers in internal/calls/org_scope_test.go) | go | yes - SetReachability does not take an org-scoped check |
| 2.2 | internal/calls/org_scope_test.go:TestDisplayNameIsScopedToTheOrganization | go | yes - DisplayName takes no org |
| 2.3 | internal/notifications/org_scope_test.go:TestSendToUserIgnoresAnotherOrganizationsSubscriptions | go | yes - SendToUser takes no org |
| 2.4 | internal/websocket/hardening_test.go:TestIsConnectedIsScopedToTheOrganization | go | yes - IsConnected takes no org |
| 2.5 | .scratch/backend-hardening-dec/checks.sh 2.5 | check | yes - 14 calls without an org |
| 3.1 | cmd/teamup/hardening_test.go:TestMetricsAreNotServedOnTheAppPort | go | yes - app port answers 200 |
| 3.2 | cmd/teamup/hardening_test.go:TestMetricsListenerServesPrometheus | go | yes - nothing listens on TEAMUP_METRICS_ADDR |
| 3.3 | cmd/teamup/hardening_test.go:TestServerConfigRejectsUnusableEnvironmentValues (metrics cases), TestServerConfigAcceptsAMetricsAddress | go | yes - a bad TEAMUP_METRICS_ADDR is accepted |
| 3.4 | cmd/teamup/shutdown_test.go:TestSIGTERMDrainsInFlightRequestsAndClosesSessions (metrics listener up before, closed after) | go | yes - metrics listener never up |
| 3.5 | checks.sh 3.5 (helm template; CI helm step) | check | yes - no CI step; helm template SKIP without helm locally |
| 3.6 | checks.sh 3.6 | check | yes - README still lists /metrics |
| 4.1 | internal/notetaker/sealed_test.go:TestNoteTakerKeysAreSealedAtRest; internal/org/hardening_test.go:TestASecretConfigIsSealedAtRest | go | yes - keys stored in the clear |
| 4.2 | internal/org/hardening_test.go:TestGetConfigIntoReadsALegacyPlainSecret | go | no - already green (plain is all there is today) |
| 4.3 | internal/org/hardening_test.go:TestResealingSecretConfigIsIdempotent | go | yes - reseal stub seals nothing |
| 4.4 | internal/org/hardening_test.go:TestASealedConfigNamesTheSecretWhenItCannotOpen | go | yes - opens under another secret |
| 4.5 | internal/wizard/hardening_test.go:TestFinalizeSealsTheSecretRowsWhenASecretIsSet; cmd/teamup/hardening_test.go:TestStoredVAPIDKeysLoadWhenSealed | go | yes - wizard and VAPID rows plain |
| 4.6 | cmd/teamup/hardening_test.go:TestLinkedIdentitiesKeepNoProviderTokens; guard cmd/teamup/migrate_test.go:TestEveryDownMigrationStepsBackCleanly | go | yes - token columns still there (the guard is green) |
| 4.7 | cmd/teamup/config_test.go:TestServerConfigRejectsUnusableValues/production_with_no_auth_secret; cmd/teamup/hardening_test.go:TestServerRefusesToBootOnAnUnusableProductionSetting/no_auth_secret | go | yes - production boots without the secret |
| 5.1 | config_test.go:TestServerConfigRejectsUnusableValues/production_on_the_localhost_default_base_URL; hardening_test.go:TestServerRefusesToBootOnAnUnusableProductionSetting/no_base_URL | go | yes - accepted |
| 5.2 | config_test.go:TestServerConfigRejectsUnusableValues/production_on_a_plain-http_base_URL, /production_on_https_localhost, /production_on_https_127.0.0.1, /production_on_https_::1; hardening_test.go:TestServerRefusesToBootOnAnUnusableProductionSetting/a_plain-http_base_URL, /a_localhost_base_URL; TestAProperProductionSettingGetsPastValidation | go | yes - accepted (the https half is green) |
| 5.3 | config_test.go:TestServerConfigAcceptsUsableValues/development_on_the_localhost_default | go | no - already green (guard) |
| 5.4 | config_test.go:TestServerConfigRejectsUnusableValues/an_environment_called_prod, /Production, /staging; hardening_test.go:TestAnUnknownEnvironmentListsTheAcceptedValues, TestMigrateRefusesAnUnknownEnvironment, TestServerRefusesToBootOnAnUnusableProductionSetting/an_environment_called_prod | go | yes - any TEAMUP_ENV accepted |
| 5.5 | config_test.go:TestServerConfigRejectsUnusableValues/a_websocket_origin_that_is_not_a_pattern, /a_websocket_origin_with_a_path, /any_websocket_origin_in_production; TestServerConfigAcceptsUsableValues/any_websocket_origin_in_development, /websocket_origins_that_are_patterns | go | yes - bad origins accepted (the accepting cases are green) |
| 5.6 | cmd/teamup/hardening_test.go:TestMissingVAPIDKeysWarnAtBoot | go | yes - no Warn line |
| 5.7 | checks.sh 5.7 | check | no - already green |
| 5.8 | closed by section 6 (6.1) | manual | n/a - no test of its own |
| 6.1 | cmd/teamup/hardening_test.go:TestUnattendedSetupNeedsNoIdentityProvider; internal/wizard/hardening_test.go:TestSetupDataNeedsNoIdentityProvider | go | yes - oidcProvider is required |
| 6.2 | internal/wizard/hardening_test.go:TestSetupCompletesWithoutTheAuthenticationStep, TestAnOldClientPostingStep3StoresNothing; routes_test.go:TestStep5RefusesToFinalizeIncompleteSetup | go | yes - step 3 required, old body 400 and stored |
| 6.3 | web/src/features/wizard/WizardPage.test.tsx | vitest | yes - five steps listed, OIDC shown |
| 6.4 | checks.sh 6.4; then CI `e2e` job (make e2e) | check | yes - run.sh, .env.example and scripts still carry OIDC/step 3 |
| 6.5 | checks.sh 6.5 (npx tsc --noEmit runs in make test-web) | check | yes - login(provider) still in AuthProvider |
| 6.6 | checks.sh 6.6 | check | yes - DEPLOYMENT.md still asks for a provider |
| 7.1 | cmd/teamup/shutdown_test.go:TestSIGTERMDrainsInFlightRequestsAndClosesSessions (1001 per session); internal/websocket/hardening_test.go:TestCloseAllSendsGoingAwayToEveryClient | go | yes - clients see EOF; no CloseAll |
| 7.2 | internal/websocket/limits_test.go:TestAnExpiredTokenClosesTheSocketWithPolicyViolation | go | yes - socket ends with EOF, no close frame |
| 7.3 | internal/websocket/hardening_test.go:TestCloseAllIsBoundedByItsContext | go | yes - Hub has no CloseAll |
| 7.4 | cmd/teamup/shutdown_test.go:TestSIGTERMDrainsInFlightRequestsAndClosesSessions (presence offline) | go | no - already green (guard) |
| 7.5 | web/src/features/websocket/WSProvider.test.tsx | vitest | yes - no authApi.me() after 1008 (the 1006 guard is green) |
| 8.1 | internal/org/hardening_test.go:TestAFullSizeImportFitsHalfTheWriteTimeout | go | no - already green (50 rows in about 2.6s) |
| 8.2 | internal/org/hardening_test.go:TestAnImportStopsCleanlyAtItsDeadline | go | yes - rows 4-10 created, not not_attempted |
| 8.3 | internal/org/hardening_test.go:TestReimportingRecoversAccountsNobodyHasUsed/accounts_nobody_has_used_are_reissued | go | yes - duplicate, no new password |
| 8.4 | internal/org/hardening_test.go:TestReimportingRecoversAccountsNobodyHasUsed/an_account_somebody_has_used_is_a_plain_duplicate | go | no - already green (guard) |
| 8.5 | internal/org/hardening_test.go:TestReimportingRecoversAccountsNobodyHasUsed/an_account_the_admin_may_not_act_on_is_left_alone | go | no - already green (guard) |
| 8.6 | internal/org/hardening_test.go:TestImportAnswersInTimeWhenMailIsDown | go | yes - no answer within 30s |
| 8.7 | web/src/features/admin/ImportResultDialog.test.tsx | vitest | yes - ImportResultDialog not exported, statuses unknown |
| 9.1 | internal/org/hardening_test.go:TestEveryTeamStillReachesARootAfterConcurrentMoves | go | no - already green |
| 9.2 | cmd/teamup/hardening_test.go:TestTheLoopRepairMigrationBreaksEachLoopOnce | go | yes - no migration breaks the loops |
| 9.3 | cmd/teamup/hardening_test.go:TestTheLoopRepairMigrationBreaksEachLoopOnce (untouched teams, second run) | go | yes - same test, fails on 9.2 first |
| 9.4 | down migration is a no-op with a comment | manual | n/a - review |
| 10.1 | internal/chat/cursor_test.go:TestListMessagesRefusesAMalformedCursor/a_before_that_is_not_a_time (+ unit=day) | go | yes - 200 |
| 10.2 | internal/chat/cursor_test.go:TestListMessagesRefusesAMalformedCursor/a_beforeId_that_is_not_an_id (+ unit=day) | go | yes - 200 |
| 10.3 | internal/chat/cursor_test.go:TestListMessagesRefusesAMalformedCursor/a_beforeId_without_a_before (+ unit=day) | go | yes - 200 |
| 10.4 | internal/chat/cursor_test.go:TestListMessagesRefusesAMalformedCursor/both_valid, /neither, /only_a_valid_before (+ unit=day); internal/chat/history_index_test.go:TestPagingDoesNotSkipMessagesSharingATimestamp | go | no - already green (guard) |
| 10.5 | web/src/features/chat/history.test.ts | vitest | no - already green (guard) |
| 11.1 | internal/auth/hardening_test.go:TestRefreshLifetimeDefaultsToThirtyDays; cmd/teamup/hardening_test.go:TestServerConfigParsesTheRefreshLifetime/default | go | yes - a zero TTL gives Max-Age 0 (the 720h and default-env cases are green) |
| 11.2 | internal/auth/hardening_test.go:TestRefreshLifetimeDefaultsToThirtyDays/a_week; cmd/teamup/hardening_test.go:TestServerConfigParsesTheRefreshLifetime/a_week | go | yes - TEAMUP_REFRESH_TOKEN_TTL is ignored (the auth half is green) |
| 11.3 | cmd/teamup/hardening_test.go:TestServerConfigRejectsUnusableEnvironmentValues (refresh cases) | go | yes - 30m, 2200h and words accepted |
| 11.4 | existing refresh tests in internal/auth (auth_test.go, security_test.go) | go | no - already green (guard) |
| 11.5 | checks.sh 11.5 | check | yes - not documented |
| 11.6 | checks.sh 11.6; the ticket records the decision | check | no - already green (map says 30d); the ticket note is manual |
| 12.1 | RUN_LINT=1 checks.sh 12.1 | check | yes - 42 findings measured on 2026-12-13 (SKIP unless RUN_LINT=1) |
| 12.2 | checks.sh 12.2 | check | yes - Makefile still uses --new-from-rev |
| 12.3 | checks.sh 12.3; first `main` run after merge | check | yes - no golangci-lint step in CI; the main run is manual |
| 12.4 | internal/websocket/hardening_test.go:TestAPresenceFailureIsLoggedNotSwallowed | go | yes - nothing logged |
| 12.5 | internal/calls/defects_test.go:TestRecordingAReopenedCallDoesNotOverwriteTheFirstFile and the other recording tests | go | no - already green (guard) |
| 12.6 | checks.sh 12.6 | check | no - already green |
| 13.1 | internal/websocket/hardening_test.go:TestACallSignalingFrameIsAnUnknownType | go | yes - still dispatched to the services |
| 13.2 | checks.sh 13.2 | check | yes - the symbols are still there |
| 13.3 | go build ./... and npx tsc --noEmit (make check) | check | no - already green today; must stay so |
| 13.4 | checks.sh 13.4 | check | yes - the stub row is still there |
| 14.1 | internal/observability/correlation_test.go:TestEveryRequestCarriesACorrelationID/none_sent | go | yes - no X-Request-ID (middleware is a stub) |
| 14.2 | internal/observability/correlation_test.go:TestEveryRequestCarriesACorrelationID/a_plain_one_sent, /one_far_too_long, /one_with_markup | go | yes - nothing echoed or generated |
| 14.3 | internal/auth/hardening_test.go:TestAuthenticatedRequestsLogWhoAndWhere | go | yes - no user_id or org_id |
| 14.4 | checks.sh 14.4; nginx in docker-compose.prod.yml reaches running (recorded in the PR) | check | yes - 0 of 11 locations; the compose start is manual |
| 14.5 | checks.sh 14.5 | check | yes - no caller |
| 15.1 | checks.sh 15.1; reviewer confirms each remaining row against the code | check | yes - stale stub rows |
| 15.2 | checks.sh 15.2 | check | yes - file:line references |
| 15.3 | checks.sh 15.3 | check | yes - typing and rate limit claimed missing |
| 15.4 | relative links in the changed sections resolve | manual | n/a - reviewer opens each |
| 15.5 | one sentence per line in rewritten paragraphs | manual | n/a - review |

Totals: 84 criteria; 61 red now, 19 already green, 4 manual only.
