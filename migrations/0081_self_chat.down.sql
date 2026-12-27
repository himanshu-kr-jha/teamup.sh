DROP TRIGGER IF EXISTS drive_item_leaves_chat ON drive_items;
DROP FUNCTION IF EXISTS drive_item_leaves_chat();
DROP INDEX IF EXISTS attachments_drive_item;
ALTER TABLE attachments DROP COLUMN IF EXISTS drive_item_id;
-- Without the type nothing can show these conversations. Their files stay in
-- their owners' Drive, where each is a file of its own.
DELETE FROM channels WHERE type = 'self';
DROP INDEX IF EXISTS channels_one_self_chat;
