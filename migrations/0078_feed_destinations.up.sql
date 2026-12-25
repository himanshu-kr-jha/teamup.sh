-- One feed, several destinations, editable later. See
-- .scratch/feeds/design-destinations.md.
--
-- Where a feed posts moves out of the feed into feed_destinations, one row
-- per channel, person or team, each with optional filters of its own on top
-- of the feed's. One event is delivered to each destination on its own:
-- feed_deliveries is what the worker claims, retries and gives up, and the
-- event's own state becomes the summary of its deliveries.

CREATE TABLE IF NOT EXISTS feed_destinations (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    feed_id    UUID NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
    type       VARCHAR(10) NOT NULL CHECK (type IN ('channel', 'person', 'team')),
    -- The target: one of the three, as its type says.
    channel_id UUID REFERENCES channels(id) ON DELETE CASCADE,
    user_id    UUID REFERENCES users(id) ON DELETE CASCADE,
    team_id    UUID REFERENCES teams(id) ON DELETE CASCADE,
    -- Applied after the feed's own: {} adds nothing.
    filters    JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT feed_destinations_target_check CHECK (num_nonnulls(channel_id, user_id, team_id) = 1),
    CONSTRAINT feed_destinations_channel_check CHECK ((type = 'channel') = (channel_id IS NOT NULL)),
    CONSTRAINT feed_destinations_person_check CHECK ((type = 'person') = (user_id IS NOT NULL)),
    CONSTRAINT feed_destinations_team_check CHECK ((type = 'team') = (team_id IS NOT NULL)),
    -- A target is on a feed once: NULLs are distinct, so each holds for its own type.
    CONSTRAINT feed_destinations_channel_key UNIQUE (feed_id, channel_id),
    CONSTRAINT feed_destinations_user_key UNIQUE (feed_id, user_id),
    CONSTRAINT feed_destinations_team_key UNIQUE (feed_id, team_id)
);

CREATE INDEX IF NOT EXISTS idx_feed_destinations_channel ON feed_destinations(channel_id) WHERE channel_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_feed_destinations_user ON feed_destinations(user_id) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_feed_destinations_team ON feed_destinations(team_id) WHERE team_id IS NOT NULL;

-- One event to one destination. Its key is what makes delivering twice nothing.
CREATE TABLE IF NOT EXISTS feed_deliveries (
    event_id        UUID NOT NULL REFERENCES feed_events(id) ON DELETE CASCADE,
    destination_id  UUID NOT NULL REFERENCES feed_destinations(id) ON DELETE CASCADE,
    feed_id         UUID NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
    -- pending: to deliver. delivered: posted. skipped: this destination's
    -- filters leave it out, or its person cannot see the repository. failed:
    -- gave up, or the destination is gone.
    state           VARCHAR(10) NOT NULL DEFAULT 'pending'
                    CHECK (state IN ('pending', 'delivered', 'skipped', 'failed')),
    attempts        INT NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error      TEXT NOT NULL DEFAULT '',
    -- The event's, so claiming keeps the order events came in.
    received_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    delivered_at    TIMESTAMPTZ,
    PRIMARY KEY (event_id, destination_id)
);

CREATE INDEX IF NOT EXISTS idx_feed_deliveries_due ON feed_deliveries(next_attempt_at) WHERE state = 'pending';
CREATE INDEX IF NOT EXISTS idx_feed_deliveries_destination ON feed_deliveries(destination_id);

-- Each feed's one destination, with no filters of its own: the feed's stay on the feed.
INSERT INTO feed_destinations (org_id, feed_id, type, channel_id, user_id, team_id, created_by, created_at)
SELECT org_id, id, destination_type, channel_id, user_id, team_id, created_by, created_at FROM feeds;

-- What each event was to that destination: an event waiting for a retry is
-- retried on the same schedule. A skipped event was never to be delivered.
INSERT INTO feed_deliveries (event_id, destination_id, feed_id, state, attempts, next_attempt_at, last_error,
                             received_at, delivered_at)
SELECT e.id, d.id, e.feed_id, e.state, e.attempts, e.next_attempt_at, e.last_error, e.received_at, e.delivered_at
FROM feed_events e JOIN feed_destinations d ON d.feed_id = e.feed_id
WHERE e.state IN ('pending', 'delivered', 'failed');

-- The feed no longer says where it posts. Its checks on these columns go with them.
DROP INDEX IF EXISTS idx_feeds_personal;
ALTER TABLE feeds DROP CONSTRAINT IF EXISTS feeds_personal_check;
DROP INDEX IF EXISTS idx_feeds_channel;
DROP INDEX IF EXISTS idx_feeds_user;
DROP INDEX IF EXISTS idx_feeds_team;
ALTER TABLE feeds DROP COLUMN IF EXISTS destination_type;
ALTER TABLE feeds DROP COLUMN IF EXISTS channel_id;
ALTER TABLE feeds DROP COLUMN IF EXISTS user_id;
ALTER TABLE feeds DROP COLUMN IF EXISTS team_id;
