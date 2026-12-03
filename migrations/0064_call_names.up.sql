-- Calls are named for whoever looks at them (decision 66). A call started from a
-- conversation used to be saved with the conversation's name as its caller saw
-- it: from a direct message the other person, so the person called saw their
-- own name over the call, and from a channel the bare channel name. Those titles
-- were never typed by anybody, so they go, and each such call is named again
-- when it is shown ("Call with Olivia", "#design call").
--
-- Only calls made from a conversation, only when the title is still exactly that
-- name, and never a scheduled, standing or recurring meeting, whose names are
-- typed. What is cleared is kept in call_titles_cleared so that going back puts
-- each title back exactly.
CREATE TABLE IF NOT EXISTS call_titles_cleared (
    call_id UUID PRIMARY KEY REFERENCES calls(id) ON DELETE CASCADE,
    title   VARCHAR(500) NOT NULL
);

WITH cleared AS (
    SELECT c.id, c.title
    FROM calls c JOIN channels ch ON ch.id = c.channel_id
    WHERE c.title IS NOT NULL
      AND c.scheduled_start IS NULL AND c.standing_meeting_id IS NULL AND c.series_id IS NULL
      AND (
        (ch.type = 'dm' AND EXISTS (
            SELECT 1 FROM channel_members m JOIN users u ON u.id = m.user_id
            WHERE m.channel_id = ch.id AND BTRIM(u.name) = BTRIM(c.title)))
        OR (ch.type <> 'dm' AND BTRIM(ch.name) = BTRIM(c.title))
      )
), kept AS (
    INSERT INTO call_titles_cleared (call_id, title)
    SELECT id, title FROM cleared
    ON CONFLICT (call_id) DO NOTHING
)
UPDATE calls SET title = NULL WHERE id IN (SELECT id FROM cleared);

-- Renaming a call while it runs is on its log, with the name it was given.
ALTER TABLE call_events ADD COLUMN IF NOT EXISTS detail VARCHAR(500);
ALTER TABLE call_events DROP CONSTRAINT IF EXISTS call_events_type_check;
ALTER TABLE call_events ADD CONSTRAINT call_events_type_check CHECK (type IN (
    'knocked', 'admitted', 'denied', 'joined', 'left',
    'screen_share_started', 'screen_share_stopped', 'camera_on', 'rung', 'renamed')) NOT VALID;
ALTER TABLE call_events VALIDATE CONSTRAINT call_events_type_check;
