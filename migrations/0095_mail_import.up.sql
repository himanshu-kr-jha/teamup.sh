-- Mail stage 10, slice 10a: bringing old mail into a TeamUp mailbox.
-- These tables are facts about copies, never copies (ADR 0005): no body,
-- address, subject or Message-ID is kept, except the first 80 characters of
-- a problem message's subject, for its own person, for 30 days.

CREATE TABLE mail_imports (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    mailbox_id      UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    started_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    source          VARCHAR(20) NOT NULL CHECK (source IN ('gmail_password', 'imap', 'google_workspace', 'microsoft_365', 'file')),
    -- The organization's connection (slice 10d adds its table and the key).
    connection_id   UUID,
    source_address  VARCHAR(255),
    imap_host       VARCHAR(255),
    imap_port       INT,
    secret          BYTEA,
    upload_key      TEXT,
    options         JSONB NOT NULL DEFAULT '{}',
    state           VARCHAR(20) NOT NULL DEFAULT 'queued'
                    CHECK (state IN ('queued', 'running', 'paused', 'needs_you', 'done', 'cancelled', 'failed')),
    state_reason    TEXT,
    resume_at       TIMESTAMPTZ,
    lease_until     TIMESTAMPTZ,
    -- Connection failures in a row with no message written in between.
    failures        INT NOT NULL DEFAULT 0,
    estimate_count  INT,
    estimate_bytes  BIGINT,
    found           INT NOT NULL DEFAULT 0,
    written         INT NOT NULL DEFAULT 0,
    duplicates      INT NOT NULL DEFAULT 0,
    too_large       INT NOT NULL DEFAULT 0,
    unreadable      INT NOT NULL DEFAULT 0,
    bytes_written   BIGINT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    started_at      TIMESTAMPTZ,
    finished_at     TIMESTAMPTZ,
    catch_up_until  TIMESTAMPTZ
);
CREATE INDEX mail_imports_work ON mail_imports (state, resume_at) WHERE state IN ('queued', 'running', 'paused');
CREATE INDEX mail_imports_mailbox ON mail_imports (mailbox_id, created_at DESC);
CREATE INDEX mail_imports_org ON mail_imports (org_id, created_at DESC);

CREATE TABLE mail_import_folders (
    import_id     UUID NOT NULL REFERENCES mail_imports(id) ON DELETE CASCADE,
    source_name   TEXT NOT NULL,
    target_ids    TEXT[] NOT NULL,
    validity      BIGINT,
    last_uid      BIGINT,
    delta_link    TEXT,
    file_offset   BIGINT,
    found         INT NOT NULL DEFAULT 0,
    written       INT NOT NULL DEFAULT 0,
    PRIMARY KEY (import_id, source_name)
);

CREATE TABLE mail_import_keys (
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    key           BYTEA NOT NULL CHECK (length(key) = 32),
    email_id      TEXT,
    PRIMARY KEY (mailbox_id, key)
);

CREATE TABLE mail_import_problems (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    import_id     UUID NOT NULL REFERENCES mail_imports(id) ON DELETE CASCADE,
    reason        VARCHAR(20) NOT NULL CHECK (reason IN ('too_large', 'unreadable', 'refused')),
    folder        TEXT NOT NULL,
    received_at   TIMESTAMPTZ,
    size          BIGINT,
    subject       VARCHAR(80),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX mail_import_problems_import ON mail_import_problems (import_id, created_at);
