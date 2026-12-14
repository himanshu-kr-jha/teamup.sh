-- Call recording (.scratch/call-recording-live/spec.md).
--
-- Each organization turns recording on for itself; it is off until an admin
-- does. No row is the default: off, and recordings kept for 90 days. A row
-- with retention_days NULL keeps recordings until somebody deletes them.
CREATE TABLE IF NOT EXISTS recording_settings (
    org_id         UUID PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    enabled        BOOLEAN NOT NULL DEFAULT FALSE,
    retention_days INTEGER CHECK (retention_days IN (30, 90, 180, 365)),
    updated_by     UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One row per recording: a call recorded, stopped and recorded again has two.
-- egress_id is LiveKit's job, set once Egress has taken the job. The file is
-- object_key in the organization's bucket, which never leaves the server.
-- empty_since is when the sweep first saw nobody in the room, for stopping a
-- recording of an empty room. confirmed_at is when Egress first said it was
-- recording, so a recording stopped before then is known to hold nothing.
CREATE TABLE IF NOT EXISTS call_recordings (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    call_id     UUID NOT NULL REFERENCES calls(id) ON DELETE CASCADE,
    egress_id   TEXT UNIQUE,
    object_key  TEXT NOT NULL,
    status      VARCHAR(20) NOT NULL DEFAULT 'starting'
                CHECK (status IN ('starting', 'recording', 'finalising', 'ready', 'failed', 'deleted')),
    started_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    stopped_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    started_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at    TIMESTAMPTZ,
    duration_ms BIGINT,
    size_bytes  BIGINT,
    error       TEXT,
    expires_at  TIMESTAMPTZ,
    deleted_at  TIMESTAMPTZ,
    empty_since TIMESTAMPTZ,
    confirmed_at TIMESTAMPTZ
);

-- A call is recorded once at a time.
CREATE UNIQUE INDEX IF NOT EXISTS idx_call_recordings_running
    ON call_recordings (call_id) WHERE status IN ('starting', 'recording');
CREATE INDEX IF NOT EXISTS idx_call_recordings_call ON call_recordings (call_id, started_at);
CREATE INDEX IF NOT EXISTS idx_call_recordings_open
    ON call_recordings (status) WHERE status IN ('starting', 'recording', 'finalising');
CREATE INDEX IF NOT EXISTS idx_call_recordings_expiry
    ON call_recordings (expires_at) WHERE status IN ('ready', 'failed');

-- A file recorded before this table existed is kept, as a recording nobody
-- set an expiry for.
INSERT INTO call_recordings (org_id, call_id, egress_id, object_key, status, started_by, started_at, ended_at)
SELECT c.org_id, c.id, 'legacy-' || c.id, c.recording_url, 'ready', c.created_by,
       COALESCE(c.started_at, c.created_at), COALESCE(c.ended_at, c.updated_at)
FROM calls c
WHERE c.recording_url IS NOT NULL AND c.recording_url <> ''
ON CONFLICT DO NOTHING;

-- The meeting chat carries a line from TeamUp itself when a recording starts or
-- stops, from nobody in the call.
ALTER TABLE call_messages ADD COLUMN IF NOT EXISTS system BOOLEAN NOT NULL DEFAULT FALSE;
