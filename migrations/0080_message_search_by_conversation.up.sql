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
