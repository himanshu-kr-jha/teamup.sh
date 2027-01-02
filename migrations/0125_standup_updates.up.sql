-- A stand-up that writes itself: before each day's call, everybody a stand-up
-- is for gets a draft "Yesterday / Today / Blocked" update written from their
-- own activity. They edit it and post it, or skip it. A draft is theirs alone;
-- a posted update is read by the stand-up's audience, and kept per day.

-- Whoever manages a stand-up may switch the drafts off for it. On by default.
ALTER TABLE standing_meetings ADD COLUMN IF NOT EXISTS drafts_on BOOLEAN NOT NULL DEFAULT TRUE;

CREATE TABLE IF NOT EXISTS standup_updates (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id              UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    standing_meeting_id UUID NOT NULL REFERENCES standing_meetings(id) ON DELETE CASCADE,
    occurrence_date     DATE NOT NULL,
    user_id             UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    yesterday           TEXT NOT NULL DEFAULT '',
    today               TEXT NOT NULL DEFAULT '',
    blocked             TEXT NOT NULL DEFAULT '',
    -- What the draft was built from, for "Built from" under it: a list of
    -- {kind, text, at, link}. Only ever things the person may see.
    sources             JSONB NOT NULL DEFAULT '[]'::jsonb,
    -- 'ai' when the note-taker's model wrote it, 'list' when it is the plain
    -- list written without one.
    written_by          VARCHAR(10) NOT NULL DEFAULT 'list',
    -- 'drafting' while a server writes it (the row is the claim that keeps two
    -- servers from writing the same draft), then 'draft', 'posted' or 'skipped'.
    state               VARCHAR(10) NOT NULL DEFAULT 'drafting',
    -- The activity it was written from starts here.
    since               TIMESTAMPTZ NOT NULL,
    drafted_at          TIMESTAMPTZ,
    posted_at           TIMESTAMPTZ,
    notified_at         TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT standup_updates_state_check CHECK (state IN ('drafting', 'draft', 'posted', 'skipped')),
    CONSTRAINT standup_updates_written_by_check CHECK (written_by IN ('ai', 'list')),
    UNIQUE (standing_meeting_id, occurrence_date, user_id)
);

CREATE INDEX IF NOT EXISTS idx_standup_updates_day ON standup_updates (standing_meeting_id, occurrence_date);
CREATE INDEX IF NOT EXISTS idx_standup_updates_user ON standup_updates (user_id, standing_meeting_id, posted_at DESC);
