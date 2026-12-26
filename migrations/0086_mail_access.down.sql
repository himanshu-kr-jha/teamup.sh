-- The trigger goes first: it guards audit_logs, and dropping the function
-- would fail while the trigger still uses it.
DROP TRIGGER IF EXISTS mail_audit_append_only ON audit_logs;
DROP FUNCTION IF EXISTS mail_audit_append_only();

ALTER TABLE mailboxes DROP COLUMN IF EXISTS leaver_forward_until;
ALTER TABLE mailboxes DROP COLUMN IF EXISTS leaver_receiver;
ALTER TABLE mailboxes DROP COLUMN IF EXISTS leaver_mode;

DROP TRIGGER IF EXISTS mail_access_sessions_fixed ON mail_access_sessions;
DROP FUNCTION IF EXISTS mail_access_sessions_fixed();
DROP TABLE IF EXISTS mail_access_sessions;

-- No role gets mail.access from the up migration, but a role may have been
-- given it since: take it back so no role keeps a permission that no longer exists.
UPDATE roles SET permissions = permissions - 'mail.access', updated_at = NOW()
WHERE permissions ? 'mail.access';
