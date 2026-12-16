-- Pictures and files shared in a meeting's chat.
--
-- A file goes up before its message is sent, so a row starts with no message
-- (message_id NULL) and is bound to one when it is sent; one never sent is
-- swept. It is a member's (uploaded_by_user) or a guest's (uploaded_by_guest),
-- never both. Guests have no account, which is why these are not rows in
-- attachments, whose uploaded_by is a user and whose message is a channel's.
--
-- Who may open one is who may read the call's chat, so a file is only ever
-- reached through its call (call_id) in its organization (org_id). The bytes
-- are object_key in the organization's bucket, which never leaves the server.
CREATE TABLE IF NOT EXISTS call_message_files (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id            UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    call_id           UUID NOT NULL REFERENCES calls(id) ON DELETE CASCADE,
    message_id        UUID REFERENCES call_messages(id) ON DELETE CASCADE,
    uploaded_by_user  UUID REFERENCES users(id) ON DELETE SET NULL,
    uploaded_by_guest UUID REFERENCES call_guests(id) ON DELETE SET NULL,
    object_key        TEXT NOT NULL UNIQUE,
    filename          VARCHAR(512) NOT NULL,
    content_type      VARCHAR(128) NOT NULL DEFAULT '',
    size_bytes        BIGINT NOT NULL,
    -- Where it sits among its message's files, as the sender ordered them.
    position          SMALLINT NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (uploaded_by_user IS NULL OR uploaded_by_guest IS NULL)
);

CREATE INDEX IF NOT EXISTS idx_call_message_files_message ON call_message_files(message_id, position) WHERE message_id IS NOT NULL;
-- An unsent file is found by its call and sender, and swept by age.
CREATE INDEX IF NOT EXISTS idx_call_message_files_unsent ON call_message_files(call_id, created_at) WHERE message_id IS NULL;
