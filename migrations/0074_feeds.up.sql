-- Feeds stage 1: events from any tool (Tekton, Harbor, deploy scripts, anything
-- that can send a web request) posted into a channel, a person's own feed
-- conversation, or each member of a team. See .scratch/feeds/design.md.
--
-- A feed joins one source and the events chosen from it to one destination:
-- a channel, a person, or each member of a team.
CREATE TABLE IF NOT EXISTS feeds (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id             UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    -- Also the name its messages are shown from: "Tekton", "Harbor", "Deploys".
    name               VARCHAR(80) NOT NULL,
    -- Only 'webhook' is created in stage 1; stage 2 adds GitHub and Bitbucket feeds.
    source             VARCHAR(20) NOT NULL DEFAULT 'webhook'
                       CHECK (source IN ('webhook', 'github', 'bitbucket', 'gitlab')),
    -- The project an event is shown under when it names none itself.
    project            VARCHAR(120) NOT NULL DEFAULT '',
    destination_type   VARCHAR(10) NOT NULL CHECK (destination_type IN ('channel', 'person', 'team')),
    channel_id         UUID REFERENCES channels(id) ON DELETE CASCADE,
    user_id            UUID REFERENCES users(id) ON DELETE CASCADE,
    team_id            UUID REFERENCES teams(id) ON DELETE CASCADE,
    -- '{*}' is everything; otherwise names from the catalogue, and 'other'
    -- for any name the catalogue does not have.
    events             TEXT[] NOT NULL DEFAULT '{*}',
    -- sha256 of the token in the URL. Never the token itself.
    token_hash         BYTEA UNIQUE,
    -- The token's last four characters, so people can tell URLs apart.
    token_hint         VARCHAR(8) NOT NULL DEFAULT '',
    token_set_at       TIMESTAMPTZ,
    -- What else a request must carry: nothing, a header, or an HMAC signature.
    verify             VARCHAR(10) NOT NULL DEFAULT 'none' CHECK (verify IN ('none', 'header', 'hmac')),
    verify_header      VARCHAR(100) NOT NULL DEFAULT '',
    -- verify = 'header': sha256 of the header's value.
    header_value_hash  BYTEA,
    -- verify = 'hmac': the signing key, sealed with internal/secretbox (purpose "feeds").
    hmac_secret_sealed BYTEA,
    created_by         UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_event_at      TIMESTAMPTZ,
    CHECK (num_nonnulls(channel_id, user_id, team_id) = 1),
    CHECK ((destination_type = 'channel') = (channel_id IS NOT NULL)),
    CHECK ((destination_type = 'person') = (user_id IS NOT NULL)),
    CHECK ((destination_type = 'team') = (team_id IS NOT NULL)),
    CHECK (source <> 'webhook' OR token_hash IS NOT NULL),
    CHECK (verify <> 'header' OR (verify_header <> '' AND header_value_hash IS NOT NULL)),
    CHECK (verify <> 'hmac' OR hmac_secret_sealed IS NOT NULL),
    CHECK (cardinality(events) > 0)
);

CREATE INDEX IF NOT EXISTS idx_feeds_org ON feeds(org_id, created_at);
CREATE INDEX IF NOT EXISTS idx_feeds_channel ON feeds(channel_id) WHERE channel_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_feeds_user ON feeds(user_id) WHERE user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_feeds_team ON feeds(team_id) WHERE team_id IS NOT NULL;

-- The queue, and the record of what each feed was sent. A delivery id is
-- stored once per feed, which is what makes a repeat post nothing.
CREATE TABLE IF NOT EXISTS feed_events (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    feed_id         UUID NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
    delivery_id     VARCHAR(200) NOT NULL,
    event_name      VARCHAR(100) NOT NULL,
    -- The normalised event as cards render it (section 5).
    card            JSONB NOT NULL,
    -- pending: to deliver. delivered: posted everywhere it goes.
    -- skipped: an event this feed does not post. failed: gave up.
    state           VARCHAR(10) NOT NULL DEFAULT 'pending'
                    CHECK (state IN ('pending', 'delivered', 'skipped', 'failed')),
    attempts        INT NOT NULL DEFAULT 0,
    -- When it is next due. Claiming a row moves this on by the lease, so a
    -- server that dies mid-delivery leaves it to be picked up again.
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error      TEXT NOT NULL DEFAULT '',
    is_test         BOOLEAN NOT NULL DEFAULT FALSE,
    received_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    delivered_at    TIMESTAMPTZ,
    UNIQUE (feed_id, delivery_id)
);

CREATE INDEX IF NOT EXISTS idx_feed_events_due ON feed_events(next_attempt_at) WHERE state = 'pending';
CREATE INDEX IF NOT EXISTS idx_feed_events_recent ON feed_events(feed_id, received_at DESC);
CREATE INDEX IF NOT EXISTS idx_feed_events_age ON feed_events(received_at);

-- A person's own conversation with one feed: where a feed for a person, or
-- for a team, posts for that person. A channel of type 'feed' with that one
-- member. Written only by internal/chat.
CREATE TABLE IF NOT EXISTS feed_inboxes (
    feed_id    UUID NOT NULL REFERENCES feeds(id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    channel_id UUID NOT NULL UNIQUE REFERENCES channels(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (feed_id, user_id)
);

-- Bot messages: no author, the name they are shown from, the feed they came
-- from, and the card they render as.
ALTER TABLE messages ALTER COLUMN user_id DROP NOT NULL;
ALTER TABLE messages ADD COLUMN IF NOT EXISTS feed_id UUID REFERENCES feeds(id) ON DELETE SET NULL;
ALTER TABLE messages ADD COLUMN IF NOT EXISTS sender_name VARCHAR(80);
ALTER TABLE messages ADD COLUMN IF NOT EXISTS card JSONB;
ALTER TABLE messages ADD CONSTRAINT messages_bot_author_check
    CHECK ((kind = 'bot') = (user_id IS NULL));
ALTER TABLE messages ADD CONSTRAINT messages_bot_sender_check
    CHECK (kind <> 'bot' OR sender_name IS NOT NULL);
CREATE INDEX IF NOT EXISTS idx_messages_feed ON messages(feed_id) WHERE feed_id IS NOT NULL;
