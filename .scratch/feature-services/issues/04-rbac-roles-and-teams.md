# 04 — RBAC roles and team membership

**What to build:** An admin can see who is in the organization, change what someone is allowed to do, and put people into teams — and the change takes effect.

The setup wizard already creates the four default roles and makes the first admin an owner, but there is no way to assign a role to anyone else or to build the team hierarchy, so the RBAC model exists in the schema and nowhere else.

**Blocked by:** 03 — Organization profile and configuration.

**Status:** resolved

- [ ] An admin can list the organization's members with their current roles
- [ ] An admin can assign a role to a member, and the member's effective permissions change accordingly
- [ ] Assigning a role the member already holds is harmless rather than an error
- [ ] An admin can add a member to a team and see the team's membership
- [ ] A member cannot assign roles or change team membership
- [ ] A user can be looked up by email within the organization, and the lookup does not cross organization boundaries
- [ ] An action gated on a permission is refused before the change and allowed after it

## Comments

2026-12-13, audit: done.
Members with roles: GET /users (internal/org/routes.go:74) and ListUsers (internal/org/org.go:229), test TestListUsersReportsRoles.
Assigning and removing roles: routes.go:90-91 gated on roles.manage, AssignRole org.go:599 is idempotent (TestAssignRoleIsIdempotentAndScoped).
Permissions are read from the database on every request, not from the token (internal/auth/permissions.go:147 PermissionsOf, used by internal/auth/auth.go:637), so a change takes effect on the next request (TestTakingARoleAwayTakesItsPermissionsAway, TestAMadeUpRoleDoesExactlyWhatItsPermissionsSay in internal/org/permissions_test.go).
Teams and membership: routes.go:93-110, tests TestTeamLifecycleAndMembership, TestAddTeamMemberRefusesAnotherOrganizationsUser.
A member is refused: TestNobodyGrantsMoreThanTheyHold, TestUpdateTeamEndpointRefusesANonAdministrator (internal/org/routes_test.go).
Email lookup is scoped: GetUserByEmail org.go:224, TestGetUserByEmailDoesNotCrossOrganizations.
The UI is the Organization page (web/src/features/admin/AdminPage.tsx, RolesTab.tsx), with e2e coverage in web/e2e/meetings.y-roles.spec.ts.
