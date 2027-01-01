-- Channel names become slugs, as in Slack: lowercase letters a-z, digits and
-- single hyphens between them, at most 80 characters, like team-design.
--
-- From now on the browser converts a name as it is typed and the server
-- refuses anything else (ValidChannelName in internal/chat/channelname.go).
-- This converts the names made before the rule, once, by the same steps as
-- ChannelNameSlug there: capitals A-Z made lowercase, every run of anything
-- else one hyphen, no hyphen at either end, cut to 80 and trimmed again. A
-- name with nothing of a-z or 0-9 in it (only Hindi, only emoji) becomes
-- "channel".
--
-- Names stay unique in each organization, compared as the server compares
-- them. A name that is a slug already is kept first, so a channel nobody needs
-- to rename never is; among the rest the oldest channel (created_at, then id)
-- keeps the plain slug and later ones get -2, -3 and so on, still within 80
-- characters and never onto a name another channel holds.
--
-- Only channels people name are converted: not a direct message ('dm') or a
-- person's own chat ('self'), which are shown with a person's name, nor a
-- person's conversation with a feed ('feed'), named after the feed. Deleted
-- channels are left as they were: nobody sees them, nothing restores them, and
-- the name check skips them, so converting them would only have taken slugs
-- from the live channels.
--
-- Each change is kept in channel_slug_renames, which says what a channel was
-- called before, and is what the down migration puts back.

CREATE TABLE channel_slug_renames (
    channel_id UUID PRIMARY KEY REFERENCES channels(id) ON DELETE CASCADE,
    old_name   TEXT,
    new_name   TEXT NOT NULL,
    renamed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

DO $$
DECLARE
    r         RECORD;
    base      TEXT;
    candidate TEXT;
    suffix    TEXT;
    n         INT;
BEGIN
    CREATE TEMP TABLE channel_name_claims (
        org_id UUID NOT NULL,
        name   TEXT NOT NULL,
        PRIMARY KEY (org_id, name)
    ) ON COMMIT DROP;

    FOR r IN
        SELECT c.id, c.org_id, c.name,
               (c.name IS NOT NULL AND length(c.name) <= 80
                AND c.name ~ '^[a-z0-9]+(-[a-z0-9]+)*$') AS is_slug
        FROM channels c
        WHERE c.deleted_at IS NULL AND c.type NOT IN ('dm', 'feed', 'self')
        ORDER BY c.org_id, 4 DESC, c.created_at, c.id
    LOOP
        base := btrim(regexp_replace(
                    translate(COALESCE(r.name, ''), 'ABCDEFGHIJKLMNOPQRSTUVWXYZ', 'abcdefghijklmnopqrstuvwxyz'),
                    '[^a-z0-9]+', '-', 'g'), '-');
        base := btrim(left(base, 80), '-');
        IF base = '' THEN
            base := 'channel';
        END IF;

        candidate := base;
        n := 1;
        WHILE EXISTS (SELECT 1 FROM channel_name_claims WHERE org_id = r.org_id AND name = candidate) LOOP
            n := n + 1;
            suffix := '-' || n;
            candidate := rtrim(left(base, 80 - length(suffix)), '-') || suffix;
        END LOOP;

        INSERT INTO channel_name_claims (org_id, name) VALUES (r.org_id, candidate);
        IF r.name IS DISTINCT FROM candidate THEN
            INSERT INTO channel_slug_renames (channel_id, old_name, new_name) VALUES (r.id, r.name, candidate);
            UPDATE channels SET name = candidate WHERE id = r.id;
        END IF;
    END LOOP;
END $$;
