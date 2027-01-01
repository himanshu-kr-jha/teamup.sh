-- TeamUp Mail, stage 2: mailboxes, addresses and mail apps
-- (.scratch/mail/spec.md, section 2).
--
-- TeamUp's tables are the truth for who has which address; the mail engine
-- (Stalwart) is told through the outbox, mail_engine_jobs. Nothing here is
-- used until an administrator turns mailboxes on, and every mail route still
-- answers 404 on a server with no engine installed.

-- One mailbox per person while mailboxes are on (and, from stage 5, one per
-- shared inbox). Its account in the engine is named after its main address
-- (owner decision 6), so TeamUp links to it by the engine's id, never by name.
CREATE TABLE IF NOT EXISTS mailboxes (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    kind             VARCHAR(10) NOT NULL CHECK (kind IN ('personal', 'shared', 'noreply')),
    user_id          UUID REFERENCES users(id) ON DELETE SET NULL,   -- personal only
    name             VARCHAR(255) NOT NULL,                          -- shown in screens: the person's or the inbox's name
    -- The engine's id of the account, once the outbox has made it.
    engine_id        VARCHAR(64),
    state            VARCHAR(10) NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'leaver', 'closed')),
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((kind = 'personal') = (user_id IS NOT NULL) OR state <> 'active')
);
CREATE UNIQUE INDEX IF NOT EXISTS mailbox_per_person ON mailboxes(user_id) WHERE kind = 'personal' AND state <> 'closed';
CREATE UNIQUE INDEX IF NOT EXISTS mailbox_noreply ON mailboxes(org_id) WHERE kind = 'noreply' AND state <> 'closed';
CREATE UNIQUE INDEX IF NOT EXISTS mailbox_engine_id ON mailboxes(engine_id) WHERE engine_id IS NOT NULL AND state <> 'closed';
CREATE INDEX IF NOT EXISTS mailboxes_org ON mailboxes(org_id, state);

CREATE TABLE IF NOT EXISTS mail_addresses (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    domain_id     UUID NOT NULL REFERENCES mail_domains(id),
    local_part    VARCHAR(64) NOT NULL,
    address       VARCHAR(320) NOT NULL,          -- local_part@domain, lower case
    kind          VARCHAR(10) NOT NULL CHECK (kind IN ('main', 'old', 'alias', 'team', 'noreply')),
    mailbox_id    UUID REFERENCES mailboxes(id),  -- main, old, noreply, and an alias to one mailbox
    -- Reserved: once used, never given to somebody else without the admin agreeing.
    reserved      BOOLEAN NOT NULL DEFAULT TRUE,
    released_by   UUID REFERENCES users(id) ON DELETE SET NULL,
    released_at   TIMESTAMPTZ,
    created_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    removed_at    TIMESTAMPTZ
);
-- One owner for an address on the whole server, while it is live or reserved.
CREATE UNIQUE INDEX IF NOT EXISTS mail_address_taken ON mail_addresses(address) WHERE released_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS mail_address_main ON mail_addresses(mailbox_id) WHERE kind = 'main' AND removed_at IS NULL AND released_at IS NULL;
CREATE INDEX IF NOT EXISTS mail_addresses_mailbox ON mail_addresses(mailbox_id);
CREATE INDEX IF NOT EXISTS mail_addresses_domain ON mail_addresses(domain_id) WHERE removed_at IS NULL;

-- Labels of app passwords; the secret lives only in the engine, hashed.
CREATE TABLE IF NOT EXISTS mail_app_passwords (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    label         VARCHAR(60) NOT NULL,
    engine_id     VARCHAR(64),                  -- the engine's AppPassword id, once made
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at    TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS mail_app_passwords_live ON mail_app_passwords(mailbox_id) WHERE revoked_at IS NULL;

-- Bytes each mailbox holds, as the engine last reported them, and the quota
-- last set on its account (engine_quota_known false: never set; a NULL
-- quota once known: no limit).
CREATE TABLE IF NOT EXISTS mail_usage (
    mailbox_id          UUID PRIMARY KEY REFERENCES mailboxes(id) ON DELETE CASCADE,
    org_id              UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    bytes               BIGINT NOT NULL DEFAULT 0,
    measured_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    engine_quota_bytes  BIGINT,
    engine_quota_known  BOOLEAN NOT NULL DEFAULT FALSE
);

-- Messages sent from TeamUp's screens, for the daily cap (stage 4 writes them).
CREATE TABLE IF NOT EXISTS mail_sends (
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    sent_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    sent_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS mail_sends_recent ON mail_sends(mailbox_id, sent_at);
