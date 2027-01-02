-- The Threads panel lists a conversation's threads, the one that moved last
-- first: its replies by conversation and time, which idx_messages_reply (by
-- root alone) cannot give without reading every reply the conversation has.
CREATE INDEX IF NOT EXISTS idx_messages_channel_replies
    ON messages (channel_id, created_at DESC) WHERE reply_to IS NOT NULL;
