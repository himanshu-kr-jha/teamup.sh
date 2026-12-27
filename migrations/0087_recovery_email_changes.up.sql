-- TeamUp Mail, stage 9: signing in with the work address
-- (.scratch/mail/spec.md, section 9).
--
-- A person who signs in with a work address keeps users.email as their
-- recovery email, where password reset links go. Changing it takes a link
-- sent to the new email: until that link is opened nothing changes, so a
-- stolen session cannot point somebody's way back in at another address.
-- The old email is told when the change is asked for, with a link that
-- stops it. Only hashes of the links' tokens are kept; only the newest
-- request works.
CREATE TABLE IF NOT EXISTS recovery_email_changes (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    old_email          VARCHAR(255) NOT NULL,
    new_email          VARCHAR(255) NOT NULL,       -- lower case
    token_hash         BYTEA NOT NULL UNIQUE,
    cancel_token_hash  BYTEA NOT NULL UNIQUE,
    requested_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    expires_at         TIMESTAMPTZ NOT NULL,
    used_at            TIMESTAMPTZ,
    cancelled_at       TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS recovery_email_changes_live ON recovery_email_changes(user_id) WHERE used_at IS NULL;

-- Somebody without a mailbox signs in with their email, so changing it moves
-- their sign-in address; for 30 days the old one, with the right password,
-- is told the new one, as an old work address is. It is not given to
-- anybody else as a work address meanwhile.
CREATE TABLE IF NOT EXISTS previous_sign_in_emails (
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email       VARCHAR(255) NOT NULL,              -- lower case
    until       TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS previous_sign_in_emails_email ON previous_sign_in_emails(email);

-- Whether each person was told where they sign in now, so the administrator
-- sees who could not be told (a notice that could not be sent).
CREATE TABLE IF NOT EXISTS sign_in_notices (
    id          BIGSERIAL PRIMARY KEY,
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    address     VARCHAR(320) NOT NULL,
    sent        BOOLEAN NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS sign_in_notices_org ON sign_in_notices(org_id, user_id, created_at DESC);

-- A work address is never anybody's email: proposing one reads everybody's
-- email on a domain.
CREATE INDEX IF NOT EXISTS users_email_domain ON users (LOWER(split_part(email, '@', 2))) WHERE deleted_at IS NULL;
