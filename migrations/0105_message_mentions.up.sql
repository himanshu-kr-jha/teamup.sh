-- Who each message names. Worked out once, when the message is written or
-- edited, so the conversation list can say how many unread messages name you
-- (the red count) without reading every message's text on every load.
--
-- Messages written before this existed are not read back for names: their
-- mentions were notified when they were sent, and a count that grew on the day
-- this shipped would point at old conversations nobody is waiting on.
CREATE TABLE IF NOT EXISTS message_mentions (
    message_id UUID NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    channel_id UUID NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    -- The thread the message is a reply in, or NULL on the timeline. A reply
    -- is read by reading its thread, not the conversation.
    root_id    UUID REFERENCES messages(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (message_id, user_id)
);

-- The list's question: my mentions in this conversation after a point in time.
CREATE INDEX IF NOT EXISTS message_mentions_user_channel
    ON message_mentions (user_id, channel_id, created_at);
