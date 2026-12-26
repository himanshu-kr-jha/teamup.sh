-- Undoes 0076_feed_filters.
DROP INDEX IF EXISTS idx_feeds_personal;
ALTER TABLE feeds DROP CONSTRAINT IF EXISTS feeds_personal_check;
ALTER TABLE feeds DROP COLUMN IF EXISTS personal;
ALTER TABLE feeds DROP COLUMN IF EXISTS filters;
