-- Feeds stage 4: filters on what a feed posts, and personal feeds.
-- See .scratch/feeds/design-stage-4.md.
--
-- filters: {"failuresOnly": bool, "environments": [], "branches": [], "projects": []}.
-- {} posts everything the feed's events choose.
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS filters JSONB NOT NULL DEFAULT '{}'::jsonb;
-- A personal feed is one a person made for themselves: they manage it.
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS personal BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE feeds DROP CONSTRAINT IF EXISTS feeds_personal_check;
ALTER TABLE feeds ADD CONSTRAINT feeds_personal_check
    CHECK (NOT personal OR (destination_type = 'person' AND user_id IS NOT NULL));
CREATE INDEX IF NOT EXISTS idx_feeds_personal ON feeds(user_id) WHERE personal;
