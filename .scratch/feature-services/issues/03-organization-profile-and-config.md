# 03 — Organization profile and configuration

**What to build:** The Settings screen shows the organization and the signed-in user as they actually exist in the database, and edits to them stick.

Right now every read of an organization, a user profile or a stored organization config returns nothing, so Settings can only render placeholders. This also unblocks a quieter problem: the setup wizard writes the OIDC, MinIO, LiveKit, SMTP and VAPID configuration into the organization's config store, but nothing can read it back, so those values are effectively write-only and the running app still depends entirely on environment variables.

**Blocked by:** 01 — Shared database test harness.

**Status:** ready-for-agent

- [ ] Settings shows the organization's real name, subdomain and logo
- [ ] Settings shows the signed-in user's real name, email and avatar
- [ ] Editing the organization name or logo persists and survives a reload
- [ ] Editing the current user's profile persists and survives a reload
- [ ] A stored organization config value can be read back by key, and writing a key twice updates rather than duplicating it
- [ ] Config values marked secret are never returned to the browser
- [ ] Looking up an organization by subdomain works, and a lookup for an unknown subdomain reports not-found rather than an empty organization
- [ ] Reads are scoped to the caller's organization

## Comments

2026-12-13, audit: partly done.
The server side is complete: GetOrganization, GetOrganizationBySubdomain and UpdateOrganization (internal/org/org.go:148-160) return not-found for an unknown organization (scanOrg, org.go:140), and PATCH /org is gated on org.settings (internal/org/routes.go:55).
The config store reads back and upserts (SetConfig org.go:1205, GetConfig org.go:1222, ListPublicConfigs org.go:1258 excludes secrets), and is now used at runtime, for example the stored VAPID keys in cmd/teamup/main.go:1254-1262.
Tests: internal/org/org_test.go TestGetOrganizationUnknownIsNotFound, TestUpdateOrganizationLeavesUnsuppliedFieldsAlone, TestConfigRoundTripAndOverwrite, TestSecretConfigsAreExcludedFromPublicListing, TestGetConfigUnknownKeyIsNotFound, TestGetUserByEmailDoesNotCrossOrganizations.
The user's own profile (name, job title, picture) shows real data and saves from web/src/features/settings/SettingsPage.tsx:61-75 and ProfilePicture.tsx.
The organization's logo is shown and editable in Organization > Appearance (web/src/features/admin/AppearanceTab.tsx) and its name is shown beside the logo (web/src/features/branding/BrandMark.tsx).
Still missing: there is no screen to rename the organization.
orgApi.update (web/src/shared/api/client.ts:349) is never called, so PATCH /org with a new name is reachable only through the API.
The organization's subdomain is not shown anywhere in the UI.

2026-12-13, spec: Criteria in .scratch/product-gaps-dec/spec.md section 4.
