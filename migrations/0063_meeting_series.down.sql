-- Going back leaves every occurrence already made as an ordinary scheduled
-- meeting, and each guest invited to a series invited to every occurrence of it
-- still to come. Occurrences not made yet, and the series' guest links, go.
INSERT INTO call_guest_invites (call_id, email, time_zone, invited_by, created_at, emailed_at, last_emailed_at)
SELECT c.id, i.email, i.time_zone, i.invited_by, i.created_at, i.emailed_at, i.last_emailed_at
FROM meeting_series_guest_invites i
JOIN calls c ON c.series_id = i.series_id AND c.status = 'scheduled' AND c.scheduled_end > NOW()
ON CONFLICT (call_id, email) DO NOTHING;

DROP INDEX IF EXISTS idx_calls_one_per_recurrence;
ALTER TABLE calls DROP COLUMN IF EXISTS recurrence_id, DROP COLUMN IF EXISTS series_id;
DROP TABLE IF EXISTS meeting_series_guest_invites;
DROP TABLE IF EXISTS meeting_series_invitees;
DROP TABLE IF EXISTS meeting_series;
DROP TABLE IF EXISTS meeting_series_guest_links;
