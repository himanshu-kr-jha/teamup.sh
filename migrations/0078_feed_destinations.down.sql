-- Undoes 0078_feed_destinations. A feed's own destination columns were
-- kept holding its first destination (the oldest); they are set from it
-- once more, and any other destinations are lost, as the old schema holds
-- one. Events still waiting keep waiting.
UPDATE feeds f SET destination_type = d.type, channel_id = d.channel_id, user_id = d.user_id, team_id = d.team_id
FROM (SELECT DISTINCT ON (feed_id) feed_id, type, channel_id, user_id, team_id
      FROM feed_destinations ORDER BY feed_id, created_at, id) d
WHERE d.feed_id = f.id;

-- A waiting event is due when its first waiting delivery was.
UPDATE feed_events e SET next_attempt_at = p.due
FROM (SELECT event_id, min(next_attempt_at) AS due FROM feed_deliveries WHERE state = 'pending' GROUP BY event_id) p
WHERE p.event_id = e.id AND e.state = 'pending';

DROP TABLE IF EXISTS feed_deliveries;
DROP TABLE IF EXISTS feed_destinations;
