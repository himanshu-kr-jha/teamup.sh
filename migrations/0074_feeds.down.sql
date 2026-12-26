-- Undoes 0074_feeds. Bot messages have no author, and messages.user_id is NOT
-- NULL again below, so they go first; so do the feed conversations, whose
-- type the earlier code does not know.
DELETE FROM messages WHERE kind = 'bot';
ALTER TABLE messages DROP CONSTRAINT IF EXISTS messages_bot_sender_check;
ALTER TABLE messages DROP CONSTRAINT IF EXISTS messages_bot_author_check;
DROP INDEX IF EXISTS idx_messages_feed;
ALTER TABLE messages DROP COLUMN IF EXISTS card;
ALTER TABLE messages DROP COLUMN IF EXISTS sender_name;
ALTER TABLE messages DROP COLUMN IF EXISTS feed_id;
ALTER TABLE messages ALTER COLUMN user_id SET NOT NULL;
DROP TABLE IF EXISTS feed_inboxes;
DELETE FROM channels WHERE type = 'feed';
DROP TABLE IF EXISTS feed_events;
DROP TABLE IF EXISTS feeds;
