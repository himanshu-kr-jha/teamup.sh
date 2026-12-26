DELETE FROM feeds WHERE source IN ('github', 'bitbucket');
DROP INDEX IF EXISTS idx_feeds_connection;
ALTER TABLE feeds DROP CONSTRAINT IF EXISTS feeds_gitlab_verify_check;
ALTER TABLE feeds DROP CONSTRAINT IF EXISTS feeds_hook_token_check;
ALTER TABLE feeds DROP CONSTRAINT IF EXISTS feeds_code_repository_check;
ALTER TABLE feeds DROP CONSTRAINT IF EXISTS feeds_code_connection_check;
ALTER TABLE feeds DROP COLUMN IF EXISTS dashboard_url;
ALTER TABLE feeds DROP COLUMN IF EXISTS repository_id;
ALTER TABLE feeds DROP COLUMN IF EXISTS connection_id;
