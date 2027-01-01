-- TeamUp Mail, stage 3: reading mail (.scratch/mail/spec.md, section 3).
--
-- Mail itself is read live from Stalwart over JMAP (ADR 0005); TeamUp keeps
-- only the notification choice and the senders whose pictures a person
-- always wants to see.

-- How much of a person's incoming mail notifies them: every message, only
-- mail from inside the organization (the default), or none.
CREATE TABLE IF NOT EXISTS mail_notify_prefs (
    user_id     UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    level       VARCHAR(10) NOT NULL DEFAULT 'inside' CHECK (level IN ('all', 'inside', 'none')),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Senders whose pictures a person always shows.
CREATE TABLE IF NOT EXISTS mail_trusted_senders (
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    address     VARCHAR(320) NOT NULL,
    PRIMARY KEY (user_id, address)
);
