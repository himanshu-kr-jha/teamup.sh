-- Personal API keys, for people's AI agents and scripts: the owner's decisions
-- of 25 December 2026 (.scratch/api-keys/design.md). A key acts as the person
-- who made it, on tasks and projects only, read-only or read-write.
--
-- Only a key's SHA-256 is kept, and its last four characters so a person can
-- tell their keys apart. 0078 is taken by the feed destinations change.
CREATE TABLE IF NOT EXISTS api_keys (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id          UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name             VARCHAR(60) NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 60),
    scope            VARCHAR(8) NOT NULL CHECK (scope IN ('read', 'write')),
    token_hash       BYTEA NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    hint             VARCHAR(4) NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- NULL never expires.
    expires_at       TIMESTAMPTZ,
    last_used_at     TIMESTAMPTZ,
    last_used_ip     TEXT,
    revoked_at       TIMESTAMPTZ,
    revoked_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    -- When the owner was told it expires within a week, so they are told once.
    expiry_warned_at TIMESTAMPTZ
);
-- A person's working keys have names of their own, so a list of them reads
-- clearly. A key that expired gives its name up as one that was revoked does,
-- which an index cannot say (it cannot use the time), so the service checks it
-- with the person's row locked; this only finds the names quickly.
CREATE INDEX IF NOT EXISTS idx_api_keys_name ON api_keys (user_id, lower(name));
CREATE INDEX IF NOT EXISTS idx_api_keys_org ON api_keys (org_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_api_keys_expiring ON api_keys (expires_at)
    WHERE revoked_at IS NULL AND expiry_warned_at IS NULL AND expires_at IS NOT NULL;

-- An organization's switches. No row is the default: keys on, and keys that
-- never expire allowed.
CREATE TABLE IF NOT EXISTS api_key_settings (
    org_id      UUID PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    allow_never BOOLEAN NOT NULL DEFAULT TRUE,
    updated_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- What a key did is its owner's doing, marked with the key: its name is copied
-- so the history still says which key after the key is gone.
ALTER TABLE task_activities ADD COLUMN IF NOT EXISTS api_key_id UUID REFERENCES api_keys(id) ON DELETE SET NULL;
ALTER TABLE task_activities ADD COLUMN IF NOT EXISTS api_key_name VARCHAR(60);
ALTER TABLE task_comments ADD COLUMN IF NOT EXISTS api_key_id UUID REFERENCES api_keys(id) ON DELETE SET NULL;
ALTER TABLE task_comments ADD COLUMN IF NOT EXISTS api_key_name VARCHAR(60);

-- Seeing and revoking everybody's keys, and the switches, is a permission of
-- its own. Administrators have it; the owner has everything already.
UPDATE roles SET permissions = permissions || '["api_keys.manage"]'::jsonb, updated_at = NOW()
WHERE is_system AND name = 'admin' AND NOT permissions ? 'api_keys.manage';
