-- TeamUp Mail, stage 9: signing in with the work address
-- (.scratch/mail/spec.md, section 9).
--
-- A person who signs in with a work address keeps users.email as their
-- recovery email, where password reset links go. Changing it takes a link
-- sent to the new email: until that link is opened nothing changes, so a
-- stolen session cannot point somebody's way back in at another address.
-- Only a hash of each link's token is kept; only the newest link works.
CREATE TABLE IF NOT EXISTS recovery_email_changes (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    new_email   VARCHAR(255) NOT NULL,
    token_hash  BYTEA NOT NULL UNIQUE,
    expires_at  TIMESTAMPTZ NOT NULL,
    used_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS recovery_email_changes_live ON recovery_email_changes(user_id) WHERE used_at IS NULL;
