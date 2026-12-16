-- A linked identity says "this person is that subject at that provider" and
-- nothing more. The provider's access, refresh and ID tokens were never read
-- back by anything once the provider routes were removed, and a login-only SSO
-- does not need them, so they stop being kept: a database backup should not
-- hold working tokens for somebody else's service.
ALTER TABLE linked_identities
    DROP COLUMN IF EXISTS access_token,
    DROP COLUMN IF EXISTS refresh_token,
    DROP COLUMN IF EXISTS id_token;
