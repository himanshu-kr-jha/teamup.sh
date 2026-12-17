-- Drive stage 1: storage quotas and usage, and removing a file you sent.
--
-- Usage is never kept in a counter: it is summed from the rows that hold
-- bytes (chat and task comment attachments, meeting chat files), so it cannot
-- drift. Nothing here deletes a file: a person who already uses more than the
-- default is simply full, with every file still there.

-- The organization's storage settings. No row: the defaults below.
CREATE TABLE IF NOT EXISTS org_storage_settings (
    org_id               UUID PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    default_quota_bytes  BIGINT NOT NULL DEFAULT 5368709120 CHECK (default_quota_bytes >= 0),
    -- NULL: the organization has no total limit (the default).
    org_quota_bytes      BIGINT CHECK (org_quota_bytes >= 0),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by           UUID REFERENCES users(id) ON DELETE SET NULL
);

-- A person's own quota. No row: the organization's default.
-- A row with quota_bytes NULL: no limit for this person.
CREATE TABLE IF NOT EXISTS storage_quotas (
    user_id      UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    org_id       UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    quota_bytes  BIGINT CHECK (quota_bytes >= 0),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by   UUID REFERENCES users(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_storage_quotas_org ON storage_quotas(org_id);

-- Summing a person's conversation files quickly.
CREATE INDEX IF NOT EXISTS idx_attachments_uploader_live ON attachments(uploaded_by) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_call_message_files_uploader ON call_message_files(uploaded_by_user) WHERE uploaded_by_user IS NOT NULL;

-- Removing a file you sent: the row stays so the message can say "File
-- removed by the sender", and stops counting from removed_at.
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS removed_at TIMESTAMPTZ;
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS removed_by UUID REFERENCES users(id) ON DELETE SET NULL;
-- Set once the object is confirmed gone from the bucket; until then the sweep keeps trying.
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS bytes_deleted_at TIMESTAMPTZ;
ALTER TABLE call_message_files ADD COLUMN IF NOT EXISTS removed_at TIMESTAMPTZ;
ALTER TABLE call_message_files ADD COLUMN IF NOT EXISTS removed_by UUID REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE call_message_files ADD COLUMN IF NOT EXISTS bytes_deleted_at TIMESTAMPTZ;

-- The sweep finds removed rows whose bytes are still in the bucket.
CREATE INDEX IF NOT EXISTS idx_attachments_removed_pending ON attachments(removed_at) WHERE removed_at IS NOT NULL AND bytes_deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_call_message_files_removed_pending ON call_message_files(removed_at) WHERE removed_at IS NOT NULL AND bytes_deleted_at IS NULL;

-- The new permission reaches existing admin roles, as 0060 did for leave.approve.
UPDATE roles SET permissions = permissions || '["storage.manage"]'::jsonb, updated_at = NOW()
WHERE is_system AND name = 'admin' AND NOT permissions ? 'storage.manage';
