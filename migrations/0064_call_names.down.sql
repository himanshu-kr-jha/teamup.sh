-- Going back puts back every title that was cleared, unless the call has been
-- given a name since, and takes renaming off the log.
UPDATE calls c SET title = k.title
FROM call_titles_cleared k
WHERE k.call_id = c.id AND c.title IS NULL;
DROP TABLE IF EXISTS call_titles_cleared;

DELETE FROM call_events WHERE type = 'renamed';
ALTER TABLE call_events DROP CONSTRAINT IF EXISTS call_events_type_check;
ALTER TABLE call_events ADD CONSTRAINT call_events_type_check CHECK (type IN (
    'knocked', 'admitted', 'denied', 'joined', 'left',
    'screen_share_started', 'screen_share_stopped', 'camera_on', 'rung'));
ALTER TABLE call_events DROP COLUMN IF EXISTS detail;
