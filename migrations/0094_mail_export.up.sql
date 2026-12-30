-- Mail stage 10, slice 10e: taking mail out. An export is a row with its
-- state, its size and its dates; the zip itself lives in the bucket under
-- mail-exports/<org id>/<export id>.zip and is deleted 7 days after it is
-- ready. The row stays afterwards, with its size and dates (owner decision
-- 10). No mail body, address, subject or Message-ID is kept here (ADR 0005).

CREATE TABLE mail_exports (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    requested_by  UUID NOT NULL REFERENCES users(id),
    kind          VARCHAR(10) NOT NULL CHECK (kind IN ('own', 'admin', 'all')),
    mailbox_ids   UUID[] NOT NULL,
    folders       TEXT[],                   -- NULL is every folder but Spam
    reason        TEXT CHECK (kind = 'own' OR length(reason) >= 10),
    state         VARCHAR(10) NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'ready', 'failed', 'deleted')),
    state_reason  TEXT,                     -- the sentence shown when it failed
    object_key    TEXT,                     -- NULL once the file is deleted
    size          BIGINT,
    messages      INT,
    lease_until   TIMESTAMPTZ,
    lease_token   UUID,                     -- whose lease it is; only that worker settles it
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ready_at      TIMESTAMPTZ,
    expires_at    TIMESTAMPTZ,
    deleted_at    TIMESTAMPTZ
);

CREATE INDEX mail_exports_due ON mail_exports (created_at) WHERE state IN ('queued', 'running');
CREATE INDEX mail_exports_requester ON mail_exports (org_id, requested_by, created_at DESC);
CREATE INDEX mail_exports_expiring ON mail_exports (expires_at) WHERE state = 'ready';
-- One download of a person's own mail is prepared at a time.
CREATE UNIQUE INDEX mail_exports_one_own_active ON mail_exports (requested_by) WHERE kind = 'own' AND state IN ('queued', 'running');
