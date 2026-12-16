-- The columns come back empty; the tokens that were dropped are not restored.
ALTER TABLE linked_identities
    ADD COLUMN IF NOT EXISTS access_token  TEXT,
    ADD COLUMN IF NOT EXISTS refresh_token TEXT,
    ADD COLUMN IF NOT EXISTS id_token      TEXT;
