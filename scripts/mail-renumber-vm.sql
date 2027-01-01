-- Moves a database that ran mail's OLD migration numbers onto the renumbered
-- ones. Only for a server that ran the long-lived mail branch before it was
-- merged with main (the test VM). There main's 0080 to 0086 were never
-- applied, because mail had used those numbers for its own.
--
-- The renumbering (.scratch/mail/spec.md, "Stages"): mail's migrations keep
-- their names and order and follow main's 0086.
--
--   old 0080_mail_domains ... 0089_hide_guest_list        ->  new 0087 ... 0096
--   old 0090_mail_import, 0091_mail_import_gmail_window    ->  new 0097, 0098
--   old 0093_mail_import_connections ... 0096_virus_scanning ->  new 0099 ... 0102
--   old 0097_attachments_thumbnail_key (stage 11d)         ->  new 0103
--
-- Before, schema_migrations (golang-migrate: one row, version and dirty) is
-- one of these, and nothing of main's 0080 to 0086 is there:
--
--   96 clean   mail's old numbers up to 0096_virus_scanning;
--   97 clean   the same and stage 11d's old 0097_attachments_thumbnail_key
--              (the test VM);
--   97 dirty   old 96, then the renumbered build's migrate step ran first and
--              stopped on the new 0097_mail_import, whose table the old 0090
--              made already (nothing of it was applied);
--   98 dirty   old 97, then the renumbered build's migrate step ran first and
--              stopped on the new 0098_mail_import_gmail_window, whose table
--              the old 0091 made already (nothing of it was applied).
--
-- After, it is at 102 clean: main's 0080 to 0086 applied here, as main ships
-- them, and mail's new 0087 to 0102, which the database already has under
-- their old numbers. Then `teamup migrate up` (the next deploy does it)
-- applies 0103_attachments_thumbnail_key, whose CREATE INDEX IF NOT EXISTS
-- changes nothing where the old 0097 made the index already, and the
-- database is at 103 clean with nothing left over.
--
-- Run it once, by hand, with the app stopped (or nobody using it), before
-- the renumbered build is deployed, or after, if that build was deployed
-- first and left the database dirty as above, for example:
--
--   docker compose exec -T postgres \
--     psql -U teamup -d teamup -v ON_ERROR_STOP=1 -f - < scripts/mail-renumber-vm.sql
--
-- then deploy (or run `teamup migrate up`). Forcing a version by hand first
-- is never needed.
--
-- It is one transaction, and it refuses (and changes nothing) for any other
-- state: running it twice, or on a server that never ran mail's old numbers
-- (production has main's migrations), does nothing. None of the seven uses
-- CREATE INDEX CONCURRENTLY, so all of it fits in the one transaction; on the
-- test VM's small tables it takes seconds.
--
-- Never run it on production or on any database migrated from main alone.

BEGIN;

DO $$
DECLARE
    v BIGINT;
    d BOOLEAN;
    thumbnails BOOLEAN := to_regclass('public.attachments_thumbnail_key') IS NOT NULL;
BEGIN
    SELECT version, dirty INTO v, d FROM schema_migrations;
    -- Mail's old 0096 made virus_blocks. Main's 0083 makes task_views, its 0085
    -- channel_slug_renames and its 0086 channel_members.hidden_at: the
    -- database this is for has the first and none of the others.
    IF to_regclass('public.virus_blocks') IS NULL
        OR to_regclass('public.task_views') IS NOT NULL
        OR to_regclass('public.channel_slug_renames') IS NOT NULL
        OR EXISTS (SELECT 1 FROM information_schema.columns
                   WHERE table_schema = 'public' AND table_name = 'channel_members' AND column_name = 'hidden_at') THEN
        RAISE EXCEPTION 'version % (dirty %): not a database that ran mail''s old numbers and none of main''s 0080 to 0086, or one moved already', v, d;
    END IF;
    IF NOT (
        (v = 96 AND NOT d AND NOT thumbnails)
        OR (v = 97 AND NOT d AND thumbnails)
        OR (v = 97 AND d AND NOT thumbnails)
        OR (v = 98 AND d AND thumbnails)
    ) THEN
        RAISE EXCEPTION 'schema_migrations is at version % (dirty %), not one of 96 clean, 97 clean, 97 dirty or 98 dirty from mail''s old numbers', v, d;
    END IF;
END
$$;

-- ==========================================================================
-- migrations/0080_message_search_by_conversation.up.sql, as main ships it.
-- ==========================================================================

-- Search reads one conversation at a time, so its indexes lead with the
-- conversation.
--
-- Search finds the conversations the caller may read first and then their
-- matching messages. With the word indexes covering the whole table, Postgres
-- had two ways to do the second step and no good one:
--
--   * Look the word up across the whole organization and then drop what the
--     caller cannot see. For a common word and a caller in a few conversations
--     that read every message in the company: 36,000 rows to keep 900, about
--     4 s per search under load. Which way Postgres chose flipped whenever it
--     refreshed its statistics, so search was fast or slow by luck.
--   * Read every message of each conversation and test the word on each. For a
--     rare word in a company whose history is all public that read the whole
--     history: 3.5 s instead of 50 ms.
--
-- With the conversation as the first column, one index lookup per conversation
-- returns only that conversation's matching messages, whatever the word and
-- however many conversations the caller sees.
--
-- They replace the old indexes rather than sit beside them: a GIN index over
-- several columns still answers a lookup on the word alone, and search is the
-- only query that matches message text, so every message write keeps updating
-- two text indexes, not four.
--
-- Built under a lock rather than CONCURRENTLY, because golang-migrate runs each
-- migration in a transaction. A deployment with millions of messages should
-- build them concurrently by hand first; IF NOT EXISTS then makes this a no-op.
-- btree_gin, which lets a GIN index hold the conversation id, has been
-- installed since the initial schema.
--
-- fastupdate is off so a new message's entries go straight into the index.
-- With it on they wait in a pending list until vacuum files them, every
-- lookup has to scan that list, and the planner, seeing it, priced the index
-- above reading each conversation in full: 110 to 200 ms instead of 3 to 5 ms
-- for a rare word across 100 conversations. Messages are written at the pace
-- people type, so filing each one at once costs nothing anyone notices.
CREATE INDEX IF NOT EXISTS idx_messages_channel_search
    ON messages USING GIN (channel_id, content_search) WITH (fastupdate = off);

CREATE INDEX IF NOT EXISTS idx_messages_channel_content_trgm
    ON messages USING GIN (channel_id, content gin_trgm_ops) WITH (fastupdate = off);

DROP INDEX IF EXISTS idx_messages_search;
DROP INDEX IF EXISTS idx_messages_content_trgm;

-- ==========================================================================
-- migrations/0081_self_chat.up.sql, as main ships it.
-- ==========================================================================

-- Your own chat (owner, 27 Dec 2026): every person has one conversation with
-- themselves, type 'self', with them as its only member. Made the first time
-- their conversations are listed, or opened; this index keeps it to one even
-- when two requests make it at once.
CREATE UNIQUE INDEX IF NOT EXISTS channels_one_self_chat
    ON channels(created_by) WHERE type = 'self' AND deleted_at IS NULL;

-- A file sent in your own chat is also a file in your Drive, in "Sent to
-- myself": one stored object, whose Drive item owns the bytes and counts
-- against its owner as My files; the chat's attachment points at it and
-- counts for nothing while it does.
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS drive_item_id UUID REFERENCES drive_items(id) ON DELETE SET NULL;
CREATE UNIQUE INDEX IF NOT EXISTS attachments_drive_item ON attachments(drive_item_id) WHERE drive_item_id IS NOT NULL;

-- However a Drive file goes (deleted forever, swept from the trash, with its
-- folder, or with a team's space), the chat file that is the same object goes
-- with it: removed, so every link to it answers that, and its bytes taken by
-- Drive, so nothing tries to delete them a second time. Chat, deleting a file
-- from its side, lets go of the Drive item first and so is not seen here.
CREATE OR REPLACE FUNCTION drive_item_leaves_chat() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    UPDATE attachments
    SET removed_at = COALESCE(removed_at, NOW()),
        removed_by = COALESCE(removed_by, OLD.owner_id),
        bytes_deleted_at = COALESCE(bytes_deleted_at, NOW())
    WHERE drive_item_id = OLD.id;
    RETURN OLD;
END;
$$;

DROP TRIGGER IF EXISTS drive_item_leaves_chat ON drive_items;
CREATE TRIGGER drive_item_leaves_chat
    BEFORE DELETE ON drive_items
    FOR EACH ROW WHEN (OLD.kind = 'file')
    EXECUTE FUNCTION drive_item_leaves_chat();

-- ==========================================================================
-- migrations/0082_channels_open_by_org.up.sql, as main ships it.
-- ==========================================================================

-- The conversation list starts from what the caller can see: their
-- memberships, and their organization's open channels. This finds the second
-- without reading every conversation in the organization, or every open
-- channel on the server (idx_channels_type covers all organizations).
CREATE INDEX IF NOT EXISTS idx_channels_org_open
    ON channels(org_id) WHERE type IN ('public', 'announcement') AND deleted_at IS NULL;

-- ==========================================================================
-- migrations/0083_task_views.up.sql, as main ships it.
-- ==========================================================================

-- Saved board views: a person's own named set of filters and display choices
-- for the task board. Each belongs to one person in one organization and is
-- seen by nobody else. The config is the board's own JSON, which the server
-- keeps as given, bounded in size.
CREATE TABLE IF NOT EXISTS task_views (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    config     JSONB NOT NULL,
    position   INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One name once per person, whatever its case.
CREATE UNIQUE INDEX IF NOT EXISTS idx_task_views_user_name ON task_views(user_id, LOWER(name));
CREATE INDEX IF NOT EXISTS idx_task_views_org_user ON task_views(org_id, user_id);

-- ==========================================================================
-- migrations/0084_task_search_trgm.up.sql, as main ships it.
-- ==========================================================================

-- Task search reads only the tasks that hold the words typed.
--
-- The Blocked-on picker, the top-bar search and the board's search box all
-- match every typed word with ILIKE '%word%' against a task's title or key
-- (filterWhere in internal/tasks). No index could answer that, so each search
-- read every task of the organization and tested the words on each: about
-- 0.27 s at 700,000 tasks in one organization on two cores, growing with every task ever
-- filed, finished ones included.
--
-- A trigram index answers ILIKE '%word%' for a word of three letters or digits
-- in a row; shorter words are matched without it (matchWord). The organization
-- leads each index, as on messages (0080), so a lookup returns only the
-- caller's organization's matches and, which matters as much, Postgres takes
-- the index for a prepared statement's generic plan too, not only when it
-- plans for the word itself. btree_gin, which lets a GIN index hold the
-- organization id, and pg_trgm have been installed since the initial schema.
--
-- Two indexes, not one over both columns, so the search's "title OR key"
-- becomes one lookup in each, joined. Only live tasks are indexed: every
-- search skips deleted ones.
--
-- fastupdate is off so a new or renamed task is findable through the index at
-- once, rather than waiting in a pending list every lookup has to scan.
--
-- Built under a lock rather than CONCURRENTLY, because golang-migrate runs each
-- migration in a transaction; at a few thousand tasks that takes well under a
-- second, and at a million about 6 s on two cores. A deployment with millions of tasks should build them concurrently
-- by hand first; IF NOT EXISTS then makes this a no-op.
CREATE INDEX IF NOT EXISTS idx_tasks_title_trgm
    ON tasks USING GIN (org_id, title gin_trgm_ops)
    WITH (fastupdate = off) WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_tasks_key_trgm
    ON tasks USING GIN (org_id, task_key gin_trgm_ops)
    WITH (fastupdate = off) WHERE deleted_at IS NULL;

-- ==========================================================================
-- migrations/0085_channel_name_slugs.up.sql, as main ships it.
-- ==========================================================================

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

-- ==========================================================================
-- migrations/0086_hidden_conversations.up.sql, as main ships it.
-- ==========================================================================

-- A person can hide a conversation with somebody, or with a feed, from their
-- own list (owner, 31 Dec 2026). Nothing is deleted and the other side sees
-- nothing change: it is a mark on the hider's membership only.
--
-- hidden_at is when it was hidden, or rather the newest of that moment and the
-- conversation's latest message then. The conversation is hidden while no
-- message on its timeline is newer than hidden_at, so the next message brings
-- it back by itself: no write on every send to clear a flag, and no race
-- between a hide and a message arriving at the same moment. Opening the
-- person again, or Undo, sets it back to NULL.
--
-- Nullable with no default, so adding it rewrites nothing.
ALTER TABLE channel_members ADD COLUMN IF NOT EXISTS hidden_at TIMESTAMPTZ;

-- ============================================================================
-- Mail's migrations, already applied under their old numbers, are 0087 to
-- 0102 now. 0103 is left to `teamup migrate up`.
-- ============================================================================

UPDATE schema_migrations SET version = 102, dirty = false;

COMMIT;
