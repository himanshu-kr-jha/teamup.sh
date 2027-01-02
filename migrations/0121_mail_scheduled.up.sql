-- Mail: Send later. A draft scheduled to go at a time waits here; the
-- scheduler sends it through the usual send when it is due, so it survives a
-- restart, and deletes the row once sent. Cancel deletes the row and leaves
-- the draft in Drafts. A send the engine refused stays, marked with why, until
-- the person cancels it or sends it again.

CREATE TABLE IF NOT EXISTS mail_scheduled (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    mailbox_id  UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    -- Who scheduled it: the send is made as them, with what they may send as.
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    draft_id    TEXT NOT NULL,
    send_at     TIMESTAMPTZ NOT NULL,
    -- What the Scheduled folder shows, as it was when scheduled.
    subject     TEXT NOT NULL DEFAULT '',
    recipients  TEXT[] NOT NULL DEFAULT '{}',
    -- Taken by a replica sending it; another may take it again after a while.
    claimed_at  TIMESTAMPTZ,
    failed_at   TIMESTAMPTZ,
    failure     TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (mailbox_id, draft_id)
);

CREATE INDEX IF NOT EXISTS mail_scheduled_due ON mail_scheduled(send_at) WHERE failed_at IS NULL;
