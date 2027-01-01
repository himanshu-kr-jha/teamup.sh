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
