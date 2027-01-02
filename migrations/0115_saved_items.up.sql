-- Save for later (owner decision, 2 January 2027): anything a person can open
-- (a chat message, a task, a Drive file, an email) kept on a private list of
-- their own, with an optional time to be reminded of it. Nobody else, in the
-- organization or out of it, sees what somebody saved.
--
-- item_id is text because an email's id is the mail engine's, not a uuid.
-- place holds what opens the item again and is not the item's own id: the
-- conversation a message is in, the mailbox an email is in.
-- label is what the person saw when they saved it, shown when the item's own
-- name cannot be read again cheaply (an email's subject).
CREATE TABLE IF NOT EXISTS saved_items (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind        VARCHAR(10) NOT NULL CHECK (kind IN ('message', 'task', 'file', 'email')),
    item_id     VARCHAR(200) NOT NULL,
    place       VARCHAR(200) NOT NULL DEFAULT '',
    label       VARCHAR(300) NOT NULL DEFAULT '',
    remind_at   TIMESTAMPTZ,
    reminded_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Saving the same thing twice keeps the one entry.
CREATE UNIQUE INDEX IF NOT EXISTS idx_saved_items_person_item ON saved_items(user_id, kind, item_id);
CREATE INDEX IF NOT EXISTS idx_saved_items_org_person ON saved_items(org_id, user_id, created_at DESC);
-- The reminder sweep reads only what is still to be reminded of.
CREATE INDEX IF NOT EXISTS idx_saved_items_due ON saved_items(remind_at) WHERE remind_at IS NOT NULL AND reminded_at IS NULL;
