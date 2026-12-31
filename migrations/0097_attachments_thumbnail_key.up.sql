-- Mail stage 11d: the daily sweep of stored objects no row holds asks, for
-- each key it lists, whether an attachment names it as its thumbnail; without
-- an index that is a scan of attachments for every key.
CREATE INDEX IF NOT EXISTS attachments_thumbnail_key ON attachments (thumbnail_key) WHERE thumbnail_key IS NOT NULL;
