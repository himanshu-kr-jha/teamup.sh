UPDATE roles SET permissions = permissions - 'storage.manage';

DROP INDEX IF EXISTS idx_call_message_files_removed_pending;
DROP INDEX IF EXISTS idx_attachments_removed_pending;

ALTER TABLE call_message_files DROP COLUMN IF EXISTS bytes_deleted_at;
ALTER TABLE call_message_files DROP COLUMN IF EXISTS removed_by;
ALTER TABLE call_message_files DROP COLUMN IF EXISTS removed_at;
ALTER TABLE attachments DROP COLUMN IF EXISTS bytes_deleted_at;
ALTER TABLE attachments DROP COLUMN IF EXISTS removed_by;
ALTER TABLE attachments DROP COLUMN IF EXISTS removed_at;

DROP INDEX IF EXISTS idx_call_message_files_uploader;
DROP INDEX IF EXISTS idx_attachments_uploader_live;

DROP TABLE IF EXISTS storage_quotas;
DROP TABLE IF EXISTS org_storage_settings;
