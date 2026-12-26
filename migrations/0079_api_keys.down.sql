UPDATE roles SET permissions = permissions - 'api_keys.manage', updated_at = NOW()
WHERE permissions ? 'api_keys.manage';

ALTER TABLE task_comments DROP COLUMN IF EXISTS api_key_name;
ALTER TABLE task_comments DROP COLUMN IF EXISTS api_key_id;
ALTER TABLE task_activities DROP COLUMN IF EXISTS api_key_name;
ALTER TABLE task_activities DROP COLUMN IF EXISTS api_key_id;

DROP TABLE IF EXISTS api_key_settings;
DROP TABLE IF EXISTS api_keys;
