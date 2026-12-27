CREATE INDEX IF NOT EXISTS idx_messages_search
    ON messages USING GIN (content_search);

CREATE INDEX IF NOT EXISTS idx_messages_content_trgm
    ON messages USING GIN (content gin_trgm_ops);

DROP INDEX IF EXISTS idx_messages_channel_content_trgm;
DROP INDEX IF EXISTS idx_messages_channel_search;
-- btree_gin is left in place: the initial schema already relies on it.
