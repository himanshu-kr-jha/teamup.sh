-- Saved board views: a person's own named set of filters and display choices
-- for the task board. Each belongs to one person in one organization and is
-- seen by nobody else. The config is the board's own JSON, which the server
-- keeps as given, bounded in size.
CREATE TABLE IF NOT EXISTS task_views (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    config     JSONB NOT NULL,
    position   INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One name once per person, whatever its case.
CREATE UNIQUE INDEX IF NOT EXISTS idx_task_views_user_name ON task_views(user_id, LOWER(name));
CREATE INDEX IF NOT EXISTS idx_task_views_org_user ON task_views(org_id, user_id);
