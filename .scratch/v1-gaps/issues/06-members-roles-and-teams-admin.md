# 06 — Members, roles and teams administration

**What to build:** An administrator can see who is in the organization, change what someone is allowed to do, and organise people into teams — from the UI.

The whole API is implemented and tested, including the guards that keep role changes to administrators and confine every change to one organization. There is no screen for any of it, so the RBAC model is currently unreachable except by hand.

**Blocked by:** 01 — Dialog and form primitives.

**Status:** ready-for-agent

- [ ] A members list shows each person's name, email and current roles
- [ ] An administrator can assign and remove a role, and the change is reflected in the list
- [ ] A non-administrator does not see these controls, and is refused if they call the API directly
- [ ] Teams can be created, renamed and deleted, and people added to or removed from them
- [ ] A team shows its members and its manager
- [ ] Deactivating a member removes them from the list
- [ ] Attempting something not permitted produces a clear message rather than a silent no-op
- [ ] Note for whoever picks this up: role changes are carried in the access token, so they take effect on the next token refresh rather than instantly. Either surface that or shorten the wait — do not leave it looking broken.

## Comments

2026-12-13, audit: partly done.
The Organization page (web/src/features/admin/AdminPage.tsx, RolesTab.tsx) lists members with roles, assigns (line 977) and removes (line 274) roles, deactivates members (line 285), creates (1370) and deletes (1153) teams, adds (1426) and removes (1479) team members, sets a manager (1327) and moves a team in the tree (1268).
Controls are shown by permission (AdminPage.tsx:81-86) and the API refuses without it (internal/org/routes.go:75-110; tests in internal/org/permissions_test.go and routes_test.go).
The token-refresh note no longer applies: permissions are read from the database on every request (internal/auth/permissions.go:147).
Still missing: a team cannot be renamed from the UI.
PATCH /teams/:id accepts a name and orgApi.updateTeam takes one (web/src/shared/api/client.ts:431), but AdminPage only ever sends parentId or managerId.

2026-12-13, spec: Criteria in .scratch/product-gaps-dec/spec.md section 4.
