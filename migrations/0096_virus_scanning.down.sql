-- Going back forgets what the scanner said. A problem listed as infected has
-- no reason the older schema knows, so it goes; the message was never copied.
DELETE FROM mail_import_problems WHERE reason = 'infected';
ALTER TABLE mail_import_problems DROP COLUMN IF EXISTS signature;
ALTER TABLE mail_import_problems DROP CONSTRAINT mail_import_problems_reason_check;
ALTER TABLE mail_import_problems ADD CONSTRAINT mail_import_problems_reason_check
    CHECK (reason IN ('too_large', 'unreadable', 'refused'));
ALTER TABLE mail_imports DROP COLUMN IF EXISTS infected;

ALTER TABLE call_message_files DROP COLUMN IF EXISTS scan;
ALTER TABLE drive_items DROP COLUMN IF EXISTS scan;
ALTER TABLE attachments DROP COLUMN IF EXISTS scan;

DROP TABLE IF EXISTS virus_blocks;
DROP TABLE IF EXISTS virus_scanner_state;
