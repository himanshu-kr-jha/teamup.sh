# An organization has its own colour and logo

Status: resolved
Severity: Low
Asked for by: the user, "create custom theme settings for the site for the organisation and logo, and default can be current".

## Comments

2026-11-08, orchestrator: decision 50.
`internal/org/branding.go` (public `GET /api/branding` and `/api/branding/logo`, admin `PUT /api/org/branding`), `web/src/shared/branding.ts`, `web/src/features/branding`, and `web/src/features/admin/AppearanceTab.tsx`.
Verified: `internal/org/branding_test.go`, `web/src/shared/branding.test.ts` (including that index.html paints the remembered colour exactly as the app does), and the end-to-end test, which saves teal and a logo, sees them signed out on the sign-in page and on a reload with the branding request blocked, then goes back to the default.

2026-12-13, audit: done.
`internal/org/branding.go:226-229` (public `GET /api/branding` and `/api/branding/logo`) and `internal/org/routes.go:61` (`PUT /org/branding`, needs `PermOrgSettings`).
Web: `web/src/shared/branding.ts`, `web/src/features/branding/BrandMark.tsx` and `useBranding.ts`, and `AppearanceTab` in `web/src/features/admin/AdminPage.tsx:163`.
Tests: `internal/org/branding_test.go` (TestTheDefaultLookIsTeamUpsOwn, TestAnAdministratorSetsAColourAndLogoAndEverybodySeesThem, TestOnlyPicturesOfASensibleSizeAreLogos, TestOnlyAnAdministratorChangesTheLook), `web/src/shared/branding.test.ts`, and `web/e2e/meetings.y-features.spec.ts:192-245` ("appearance").
