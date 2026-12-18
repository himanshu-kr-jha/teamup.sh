-- Drive stage 2: My files.
--
-- Every file and folder is a row in drive_items, in exactly one space (a
-- person's My files now; team and organization folders later), under the
-- space's root folder. A file's bytes are written once under
-- org-<org>/drive/<itemId>/..., and renaming, moving and the trash change only
-- rows, never the key (ADR 0004).

CREATE TABLE IF NOT EXISTS drive_items (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    space_kind       VARCHAR(10) NOT NULL CHECK (space_kind IN ('personal', 'team', 'org')),
    space_user_id    UUID REFERENCES users(id) ON DELETE CASCADE,
    space_team_id    UUID REFERENCES teams(id) ON DELETE CASCADE,
    parent_id        UUID REFERENCES drive_items(id) ON DELETE CASCADE,  -- NULL only for a space's root
    kind             VARCHAR(6) NOT NULL CHECK (kind IN ('folder', 'file')),
    name             VARCHAR(255) NOT NULL,
    owner_id         UUID REFERENCES users(id) ON DELETE SET NULL,      -- NULL for team and organization roots
    object_key       TEXT UNIQUE,                                         -- files only
    content_type     VARCHAR(128) NOT NULL DEFAULT '',
    size_bytes       BIGINT NOT NULL DEFAULT 0,
    link_access      VARCHAR(6) NOT NULL DEFAULT 'none' CHECK (link_access IN ('none', 'viewer')),
    handed_over_from UUID REFERENCES users(id) ON DELETE SET NULL,
    created_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    trashed_at       TIMESTAMPTZ,
    trashed_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    -- The item somebody put in the trash: itself, or the folder it was inside.
    trash_root_id    UUID REFERENCES drive_items(id) ON DELETE CASCADE,
    -- Where a trashed item goes back to.
    trashed_from_id  UUID REFERENCES drive_items(id) ON DELETE SET NULL,
    CHECK ((space_kind = 'personal') = (space_user_id IS NOT NULL)),
    CHECK ((space_kind = 'team') = (space_team_id IS NOT NULL)),
    CHECK ((kind = 'file') = (object_key IS NOT NULL)),
    CHECK (kind = 'file' OR size_bytes = 0)
);

-- One root per space.
CREATE UNIQUE INDEX IF NOT EXISTS drive_root_personal ON drive_items(space_user_id) WHERE parent_id IS NULL AND space_kind = 'personal';
CREATE UNIQUE INDEX IF NOT EXISTS drive_root_team ON drive_items(space_team_id) WHERE parent_id IS NULL AND space_kind = 'team';
CREATE UNIQUE INDEX IF NOT EXISTS drive_root_org ON drive_items(org_id) WHERE parent_id IS NULL AND space_kind = 'org';
-- Names are unique in a folder, ignoring case, among items not in the trash.
CREATE UNIQUE INDEX IF NOT EXISTS drive_name_in_folder ON drive_items(parent_id, lower(name)) WHERE trashed_at IS NULL;
CREATE INDEX IF NOT EXISTS drive_children ON drive_items(parent_id);
CREATE INDEX IF NOT EXISTS drive_owner_files ON drive_items(owner_id) WHERE kind = 'file';
CREATE INDEX IF NOT EXISTS drive_trash ON drive_items(org_id, trashed_at) WHERE trashed_at IS NOT NULL AND trash_root_id = id;
CREATE INDEX IF NOT EXISTS drive_name_search ON drive_items USING gin (lower(name) gin_trgm_ops);

-- An upload asked for and not yet completed. Its id is the item's id to be, so
-- the object key is known before any bytes go up; completing it, or throwing
-- it away, deletes the row. A row a day old is swept with its bytes.
CREATE TABLE IF NOT EXISTS drive_uploads (
    id            UUID PRIMARY KEY,
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    created_by    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    parent_id     UUID NOT NULL REFERENCES drive_items(id) ON DELETE CASCADE,
    name          VARCHAR(255) NOT NULL,
    content_type  VARCHAR(128) NOT NULL DEFAULT '',
    size_bytes    BIGINT NOT NULL CHECK (size_bytes > 0),
    object_key    TEXT NOT NULL UNIQUE,
    -- The generic resumable upload carrying its parts, or NULL for one PUT
    -- (and once its parts are assembled, so completing can be tried again).
    multipart_id  UUID REFERENCES multipart_uploads(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS drive_uploads_created ON drive_uploads(created_at);
