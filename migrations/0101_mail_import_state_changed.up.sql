-- Mail stage 10, slice 10g: owner decision of 30 December 2026. The saved
-- password of an import that failed or needs the person is deleted 30 days
-- after the import last changed, so an import keeps when its state last
-- changed. Rows already there count from the last thing they did.

ALTER TABLE mail_imports ADD COLUMN state_changed_at TIMESTAMPTZ;
UPDATE mail_imports SET state_changed_at = COALESCE(finished_at, started_at, created_at);
ALTER TABLE mail_imports ALTER COLUMN state_changed_at SET DEFAULT NOW();
ALTER TABLE mail_imports ALTER COLUMN state_changed_at SET NOT NULL;
