-- Gives back the names migration 0085 converted, to each channel whose name is
-- still the one 0085 gave it; a channel renamed since keeps its new name.
UPDATE channels c
SET name = r.old_name
FROM channel_slug_renames r
WHERE c.id = r.channel_id AND c.name = r.new_name;

DROP TABLE channel_slug_renames;
