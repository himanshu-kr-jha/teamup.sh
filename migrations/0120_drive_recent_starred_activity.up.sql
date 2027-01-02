-- Drive's Recent and Starred places and a file's activity (the revamp boards).
--
-- drive_activity is what was done to an item and by whom: uploaded, made,
-- renamed, moved, shared, sent, trashed, restored, and opened. A person's
-- Recent is the files they did any of these to lately, newest first. Rows go
-- with their item.

CREATE TABLE IF NOT EXISTS drive_activity (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    item_id     UUID NOT NULL REFERENCES drive_items(id) ON DELETE CASCADE,
    actor_id    UUID REFERENCES users(id) ON DELETE SET NULL,
    action      VARCHAR(16) NOT NULL CHECK (action IN
                  ('uploaded', 'created', 'renamed', 'moved', 'shared', 'sent', 'trashed', 'restored', 'opened')),
    -- In words: the old name of a rename, the folder of a move, where it was sent.
    detail      VARCHAR(255) NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS drive_activity_item ON drive_activity(item_id, created_at DESC);
CREATE INDEX IF NOT EXISTS drive_activity_actor ON drive_activity(actor_id, created_at DESC);

-- A person's stars: private to them, on files and folders alike.
CREATE TABLE IF NOT EXISTS drive_stars (
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    item_id     UUID NOT NULL REFERENCES drive_items(id) ON DELETE CASCADE,
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, item_id)
);

CREATE INDEX IF NOT EXISTS drive_stars_item ON drive_stars(item_id);

-- A folder's file count reads its children that are files and not trashed.
CREATE INDEX IF NOT EXISTS drive_children_files ON drive_items(parent_id) WHERE kind = 'file' AND trashed_at IS NULL;
