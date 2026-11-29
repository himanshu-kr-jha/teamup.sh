UPDATE roles SET permissions = permissions - 'leave.approve';
DROP TABLE IF EXISTS leave_allowance_changes;
ALTER TABLE leave_changes DROP COLUMN IF EXISTS type_id;
DELETE FROM leave_changes WHERE action NOT IN ('added', 'changed', 'removed');
ALTER TABLE leave_changes DROP CONSTRAINT IF EXISTS leave_changes_action_check;
ALTER TABLE leave_changes ADD CONSTRAINT leave_changes_action_check CHECK (action IN ('added', 'changed', 'removed'));
-- Leave that was turned down or withdrawn was not leave; going back, it goes.
UPDATE leave_periods SET removed_at = COALESCE(removed_at, NOW()) WHERE status IN ('rejected', 'withdrawn');
DROP INDEX IF EXISTS idx_leave_periods_pending;
ALTER TABLE leave_periods DROP COLUMN IF EXISTS decision_note;
ALTER TABLE leave_periods DROP COLUMN IF EXISTS decided_at;
ALTER TABLE leave_periods DROP COLUMN IF EXISTS decided_by;
ALTER TABLE leave_periods DROP CONSTRAINT IF EXISTS leave_periods_status_check;
ALTER TABLE leave_periods DROP COLUMN IF EXISTS status;
ALTER TABLE leave_periods DROP COLUMN IF EXISTS type_id;
DROP TABLE IF EXISTS leave_settings;
DROP TABLE IF EXISTS leave_types;
