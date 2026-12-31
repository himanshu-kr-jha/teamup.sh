-- Moves a database that ran mail's OLD migration numbers onto the renumbered
-- ones. Only for a server that ran the long-lived mail branch before
-- 31 December 2026 (the test VM). There main's 0080 to 0084 were never
-- applied, because mail had used those numbers for its own.
--
-- The renumbering (.scratch/mail/spec.md, "Stages"): mail's migrations keep
-- their names and order and follow main's 0084.
--
--   old 0080_mail_domains ... 0091_mail_import_gmail_window  ->  new 0085 ... 0096
--   old 0093_mail_import_connections ... 0096_virus_scanning ->  new 0097 ... 0100
--   old 0097_attachments_thumbnail_key (stage 11d)           ->  new 0101
--
-- Before, schema_migrations (golang-migrate: one row, version and dirty) is
-- one of these, and nothing of main's 0080 to 0084 is there:
--
--   96 clean   mail's old numbers up to 0096_virus_scanning;
--   97 clean   the same and stage 11d's old 0097_attachments_thumbnail_key;
--   97 dirty   old 96, then the renumbered build's migrate step ran first and
--              stopped on the new 0097_mail_import_connections, whose table
--              the old 0093 made already (nothing of it was applied);
--   98 dirty   old 97, then the renumbered build's migrate step ran first and
--              stopped on the new 0098_mail_export, whose table the old 0094
--              made already (nothing of it was applied).
--
-- After, it is at 100 clean: main's 0080 to 0084 applied here, as main ships
-- them, and mail's new 0085 to 0100, which the database already has under
-- their old numbers. Then `teamup migrate up` (the next deploy does it)
-- applies 0101_attachments_thumbnail_key, whose CREATE INDEX IF NOT EXISTS
-- changes nothing where the old 0097 made the index already, and the
-- database is at 101 clean with nothing left over.
--
-- Run it once, by hand, with the app stopped (or nobody using it), before
-- the renumbered build is deployed, or after, if that build was deployed
-- first and left the database dirty as above, for example:
--
--   docker compose exec -T postgres \
--     psql -U teamup -d teamup -v ON_ERROR_STOP=1 -f - < scripts/mail-renumber-vm.sql
--
-- then deploy (or run `teamup migrate up`). Forcing by hand (`teamup migrate
-- force 96` or `force 97`) is never needed first, but does no harm.
--
-- It is one transaction, and it refuses (and changes nothing) for any other
-- state: running it twice, or on a server that never ran mail's old numbers
-- (production is at 84 or below), does nothing. None of the five uses CREATE
-- INDEX CONCURRENTLY, so all of it fits in the one transaction; on the test
-- VM's small tables the indexes build in seconds.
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
    -- Mail's old 0096 made virus_blocks, and main's 0083 makes task_views: the
    -- database this is for has the first and not the second.
    IF to_regclass('public.virus_blocks') IS NULL OR to_regclass('public.task_views') IS NOT NULL THEN
        RAISE EXCEPTION 'version % (dirty %): not a database that ran mail''s old numbers and none of main''s 0080 to 0084, or one moved already', v, d;
    END IF;
    IF NOT (
        (v = 96 AND NOT d)
        OR (v = 97 AND NOT d AND thumbnails)
        OR (v = 97 AND d AND NOT thumbnails AND to_regclass('public.mail_import_connections') IS NOT NULL)
        OR (v = 98 AND d AND thumbnails AND to_regclass('public.mail_exports') IS NOT NULL)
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

-- ============================================================================
-- Mail's migrations, already applied under their old numbers, are 0085 to
-- 0100 now. 0101 is left to `teamup migrate up`.
-- ============================================================================

UPDATE schema_migrations SET version = 100, dirty = false;

COMMIT;
