-- One thread per change in each conversation: the first event of a change is
-- the thread's root, and later events of the change are its replies. The
-- root's card carries the change's badge.
CREATE TABLE IF NOT EXISTS feed_threads (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    channel_id      UUID NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    root_message_id UUID NOT NULL UNIQUE REFERENCES messages(id) ON DELETE CASCADE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- A thread is joined while its last event is less than 14 days old.
    last_event_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- Set when its root was found deleted: the change's next event starts a
    -- new thread.
    ended_at        TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_feed_threads_age ON feed_threads(last_event_at);

-- What joins a thread: its pull request, commits and versions, as
-- "pull:...", "commit:..." and "version:..." keys. A key belongs to one
-- thread of a conversation at a time; an ended or expired thread's keys are
-- forgotten before another thread takes them.
CREATE TABLE IF NOT EXISTS feed_thread_keys (
    thread_id  UUID NOT NULL REFERENCES feed_threads(id) ON DELETE CASCADE,
    channel_id UUID NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
    key        TEXT NOT NULL CHECK (char_length(key) BETWEEN 1 AND 300),
    PRIMARY KEY (thread_id, key),
    UNIQUE (channel_id, key)
);
