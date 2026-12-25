-- Undoes 0078_feed_destinations. A feed takes back its first destination
-- (the oldest); any others are lost, as the old schema holds one. A feed
-- left with none is deleted. Events still waiting keep waiting.
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS destination_type VARCHAR(10);
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS channel_id UUID REFERENCES channels(id) ON DELETE CASCADE;
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS user_id UUID REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS team_id UUID REFERENCES teams(id) ON DELETE CASCADE;

UPDATE feeds f SET destination_type = d.type, channel_id = d.channel_id, user_id = d.user_id, team_id = d.team_id
FROM (SELECT DISTINCT ON (feed_id) feed_id, type, channel_id, user_id, team_id
      FROM feed_destinations ORDER BY feed_id, created_at, id) d
WHERE d.feed_id = f.id;
DELETE FROM feeds WHERE destination_type IS NULL;
UPDATE feeds SET personal = FALSE WHERE personal AND destination_type <> 'person';

-- A waiting event is due when its first waiting delivery was.
UPDATE feed_events e SET next_attempt_at = p.due
FROM (SELECT event_id, min(next_attempt_at) AS due FROM feed_deliveries WHERE state = 'pending' GROUP BY event_id) p
WHERE p.event_id = e.id AND e.state = 'pending';

ALTER TABLE feeds ALTER COLUMN destination_type SET NOT NULL;
-- The names 0074 gave them, so the schema is 0077's again.
ALTER TABLE feeds ADD CONSTRAINT feeds_destination_type_check
    CHECK (destination_type IN ('channel', 'person', 'team'));
ALTER TABLE feeds ADD CONSTRAINT feeds_check CHECK (num_nonnulls(channel_id, user_id, team_id) = 1);
ALTER TABLE feeds ADD CONSTRAINT feeds_check1 CHECK ((destination_type = 'channel') = (channel_id IS NOT NULL));
ALTER TABLE feeds ADD CONSTRAINT feeds_check2 CHECK ((destination_type = 'person') = (user_id IS NOT NULL));
ALTER TABLE feeds ADD CONSTRAINT feeds_check3 CHECK ((destination_type = 'team') = (team_id IS NOT NULL));
ALTER TABLE feeds ADD CONSTRAINT feeds_personal_check
    CHECK (NOT personal OR (destination_type = 'person' AND user_id IS NOT NULL));
CREATE INDEX IF NOT EXISTS idx_feeds_channel ON feeds(channel_id) WHERE channel_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_feeds_user ON feeds(user_id) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_feeds_team ON feeds(team_id) WHERE team_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_feeds_personal ON feeds(user_id) WHERE personal;

DROP TABLE IF EXISTS feed_deliveries;
DROP TABLE IF EXISTS feed_destinations;
