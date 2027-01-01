-- TeamUp Mail, stage 1: mail domains, their DNS checks, the outbox that
-- applies TeamUp's changes to the mail engine (Stalwart), and mail.manage.
--
-- TeamUp keeps no copy of mail (ADR 0005). These tables hold only TeamUp's
-- facts about mail: which domains an organization has proved, what the last
-- DNS check found, and which changes the engine has still to be told about.
-- Nothing here is used until an administrator adds a domain, and every mail
-- route answers 404 on a server with no engine installed.

-- An organization's mail settings. No row: the defaults below.
CREATE TABLE IF NOT EXISTS org_mail_settings (
    org_id                 UUID PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    -- Mailboxes exist only when this is true (stage 2 turns it on).
    mailboxes_on           BOOLEAN NOT NULL DEFAULT FALSE,
    -- TeamUp's own messages go out as noreply@ the primary domain through Stalwart.
    noreply_on             BOOLEAN NOT NULL DEFAULT FALSE,
    address_pattern        VARCHAR(20) NOT NULL DEFAULT 'first.last'
                           CHECK (address_pattern IN ('first.last', 'firstinitial.last', 'first', 'firstlast')),
    daily_send_limit       INT NOT NULL DEFAULT 500 CHECK (daily_send_limit BETWEEN 1 AND 10000),
    max_attachment_bytes   BIGINT NOT NULL DEFAULT 26214400 CHECK (max_attachment_bytes BETWEEN 1048576 AND 52428800),
    relay_kind             VARCHAR(10) NOT NULL DEFAULT 'none' CHECK (relay_kind IN ('none', 'ses', 'postmark', 'other')),
    relay_host             VARCHAR(255),
    relay_port             INT,
    relay_username         VARCHAR(255),
    relay_secret           BYTEA,          -- secretbox, never sent back to the browser
    port25_state           VARCHAR(10) NOT NULL DEFAULT 'unknown' CHECK (port25_state IN ('unknown', 'open', 'blocked')),
    port25_checked_at      TIMESTAMPTZ,
    -- The noreply@ account in the engine, and the app password TeamUp signs
    -- in to it with (secretbox). Made the first time it is needed.
    noreply_account_id     VARCHAR(64),
    noreply_secret         BYTEA,
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by             UUID REFERENCES users(id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS mail_domains (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name            VARCHAR(253) NOT NULL,                -- lower case, no trailing dot
    is_primary      BOOLEAN NOT NULL DEFAULT FALSE,
    verify_token    VARCHAR(64) NOT NULL,                 -- teamup-verify=<token>
    verified_at     TIMESTAMPTZ,
    -- The domain's id in the engine, once the outbox has made it there, and
    -- the DKIM keys the engine made for it, as it last reported them:
    -- [{"selector": "...", "algorithm": "...", "publicKey": "..."}].
    engine_id       VARCHAR(64),
    dkim_keys       JSONB NOT NULL DEFAULT '[]',
    created_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    removed_at      TIMESTAMPTZ
);
-- A verified domain belongs to one organization on the whole server.
CREATE UNIQUE INDEX IF NOT EXISTS mail_domain_verified ON mail_domains(name) WHERE verified_at IS NOT NULL AND removed_at IS NULL;
-- An organization lists a domain once.
CREATE UNIQUE INDEX IF NOT EXISTS mail_domain_in_org ON mail_domains(org_id, name) WHERE removed_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS mail_domain_primary ON mail_domains(org_id) WHERE is_primary AND removed_at IS NULL;

CREATE TABLE IF NOT EXISTS mail_dns_checks (
    domain_id        UUID NOT NULL REFERENCES mail_domains(id) ON DELETE CASCADE,
    record           VARCHAR(10) NOT NULL CHECK (record IN ('verify', 'host', 'ptr', 'mx', 'spf', 'dkim', 'dmarc')),
    state            VARCHAR(10) NOT NULL CHECK (state IN ('ok', 'missing', 'wrong', 'error')),
    expected         TEXT NOT NULL,
    found            TEXT NOT NULL DEFAULT '',
    checked_at       TIMESTAMPTZ NOT NULL,
    failing_since    TIMESTAMPTZ,            -- first check of the current failing run
    told_admins_at   TIMESTAMPTZ,            -- the daily recheck's notification, once per failing run
    PRIMARY KEY (domain_id, record)
);

-- Changes TeamUp still has to apply to Stalwart, in order (spec, "Identity").
CREATE TABLE IF NOT EXISTS mail_engine_jobs (
    id            BIGSERIAL PRIMARY KEY,
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    kind          VARCHAR(40) NOT NULL,
    subject_id    UUID,                    -- the domain, mailbox, address or list it is about
    payload       JSONB NOT NULL,
    attempts      INT NOT NULL DEFAULT 0,
    next_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error    TEXT,
    done_at       TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS mail_engine_jobs_due ON mail_engine_jobs(next_at) WHERE done_at IS NULL;

-- The new permission reaches existing admin roles, as 0069 did for storage.manage.
UPDATE roles SET permissions = permissions || '["mail.manage"]'::jsonb, updated_at = NOW()
WHERE is_system AND name = 'admin' AND NOT permissions ? 'mail.manage';
