-- Drive stage 5: team folders and the organization folder.
--
-- Deleting a team hands its folder's whole tree to a receiver's My files.
-- Every item of a handed-over tree names the team it came from, so the page
-- can say "From the Sales team folder". Teams are soft-deleted, so the name
-- is still there to read; if a team's row is ever really deleted, the items
-- stay and only forget where they came from.
ALTER TABLE drive_items ADD COLUMN handed_over_from_team UUID REFERENCES teams(id) ON DELETE SET NULL;
