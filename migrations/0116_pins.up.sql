-- Pinned (owner decision, 2 January 2027): a person's own short list at the
-- top of the sidebar of conversations, channels, projects and saved task
-- views, in the order they dragged them into. Private to each person.
CREATE TABLE IF NOT EXISTS pins (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       VARCHAR(12) NOT NULL CHECK (kind IN ('conversation', 'channel', 'project', 'view')),
    item_id    UUID NOT NULL,
    position   INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_pins_person_item ON pins(user_id, kind, item_id);
CREATE INDEX IF NOT EXISTS idx_pins_org_person ON pins(org_id, user_id, position);
