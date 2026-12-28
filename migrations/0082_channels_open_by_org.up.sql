-- The conversation list starts from what the caller can see: their
-- memberships, and their organization's open channels. This finds the second
-- without reading every conversation in the organization, or every open
-- channel on the server (idx_channels_type covers all organizations).
CREATE INDEX IF NOT EXISTS idx_channels_org_open
    ON channels(org_id) WHERE type IN ('public', 'announcement') AND deleted_at IS NULL;
