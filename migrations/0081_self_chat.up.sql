-- Your own chat (owner, 27 Dec 2026): every person has one conversation with
-- themselves, type 'self', with them as its only member. Made the first time
-- their conversations are listed, or opened; this index keeps it to one even
-- when two requests make it at once.
CREATE UNIQUE INDEX IF NOT EXISTS channels_one_self_chat
    ON channels(created_by) WHERE type = 'self' AND deleted_at IS NULL;

-- A file sent in your own chat is also a file in your Drive, in "Sent to
-- myself": one stored object, whose Drive item owns the bytes and counts
-- against its owner as My files; the chat's attachment points at it and
-- counts for nothing while it does.
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS drive_item_id UUID REFERENCES drive_items(id) ON DELETE SET NULL;
CREATE UNIQUE INDEX IF NOT EXISTS attachments_drive_item ON attachments(drive_item_id) WHERE drive_item_id IS NOT NULL;

-- However a Drive file goes (deleted forever, swept from the trash, with its
-- folder, or with a team's space), the chat file that is the same object goes
-- with it: removed, so every link to it answers that, and its bytes taken by
-- Drive, so nothing tries to delete them a second time. Chat, deleting a file
-- from its side, lets go of the Drive item first and so is not seen here.
CREATE OR REPLACE FUNCTION drive_item_leaves_chat() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    UPDATE attachments
    SET removed_at = COALESCE(removed_at, NOW()),
        removed_by = COALESCE(removed_by, OLD.owner_id),
        bytes_deleted_at = COALESCE(bytes_deleted_at, NOW())
    WHERE drive_item_id = OLD.id;
    RETURN OLD;
END;
$$;

DROP TRIGGER IF EXISTS drive_item_leaves_chat ON drive_items;
CREATE TRIGGER drive_item_leaves_chat
    BEFORE DELETE ON drive_items
    FOR EACH ROW WHEN (OLD.kind = 'file')
    EXECUTE FUNCTION drive_item_leaves_chat();
