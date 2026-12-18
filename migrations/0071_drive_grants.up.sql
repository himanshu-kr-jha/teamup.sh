-- Drive stage 4: sharing.
--
-- A grant gives one person, or one team's direct members, a role on an item
-- and on everything under it. Who may open an item is still decided only
-- from rows (ADR 0004): its space, its owner, grants on it and on the folders
-- above it, and link access on it or above it (drive_items.link_access).
CREATE TABLE drive_grants (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    item_id     UUID NOT NULL REFERENCES drive_items(id) ON DELETE CASCADE,
    user_id     UUID REFERENCES users(id) ON DELETE CASCADE,
    team_id     UUID REFERENCES teams(id) ON DELETE CASCADE,
    role        VARCHAR(6) NOT NULL CHECK (role IN ('viewer', 'editor')),
    granted_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((user_id IS NULL) <> (team_id IS NULL))
);
CREATE UNIQUE INDEX drive_grant_user ON drive_grants(item_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX drive_grant_team ON drive_grants(item_id, team_id) WHERE team_id IS NOT NULL;
CREATE INDEX drive_grants_for_user ON drive_grants(user_id) WHERE user_id IS NOT NULL;
CREATE INDEX drive_grants_for_team ON drive_grants(team_id) WHERE team_id IS NOT NULL;
