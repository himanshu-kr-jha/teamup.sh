DROP INDEX IF EXISTS idx_tasks_key_trgm;
DROP INDEX IF EXISTS idx_tasks_title_trgm;
-- pg_trgm and btree_gin stay: the initial schema installed them and message
-- and file search use them.
