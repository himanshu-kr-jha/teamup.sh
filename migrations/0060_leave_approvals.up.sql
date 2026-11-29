-- Leave is asked for and approved, and counted against allowances: the owner's
-- decision of 29 November 2026.
--
-- A leave type is set by an administrator: a name, how many days a year it
-- gives (NULL for no limit) and how many unused days carry over into the next
-- year. Days are earned a twelfth a month, credited on the 1st, over a January
-- to December year. An archived type can no longer be picked, and what was taken
-- under it stays.
CREATE TABLE IF NOT EXISTS leave_types (
    id             UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    org_id         UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    name           VARCHAR(60) NOT NULL,
    days_per_year  NUMERIC(6,2) CHECK (days_per_year IS NULL OR (days_per_year >= 0 AND days_per_year <= 366)),
    carry_over_max NUMERIC(6,2) NOT NULL DEFAULT 0 CHECK (carry_over_max >= 0 AND carry_over_max <= 366),
    created_by     UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    archived_at    TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_leave_types_name ON leave_types (org_id, lower(name)) WHERE archived_at IS NULL;

-- The days of the week leave is counted on, ISO numbered (1 is Monday, 7 is
-- Sunday). No row is Monday to Friday.
CREATE TABLE IF NOT EXISTS leave_settings (
    org_id       UUID PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    working_days SMALLINT[] NOT NULL DEFAULT '{1,2,3,4,5}',
    updated_by   UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Where a request stands. Leave recorded before this was never asked for, so
-- it is approved, has no type and counts against nothing.
ALTER TABLE leave_periods ADD COLUMN IF NOT EXISTS type_id UUID REFERENCES leave_types(id) ON DELETE RESTRICT;
ALTER TABLE leave_periods ADD COLUMN IF NOT EXISTS status VARCHAR(16) NOT NULL DEFAULT 'approved';
ALTER TABLE leave_periods DROP CONSTRAINT IF EXISTS leave_periods_status_check;
ALTER TABLE leave_periods ADD CONSTRAINT leave_periods_status_check
    CHECK (status IN ('pending', 'approved', 'rejected', 'withdrawn'));
ALTER TABLE leave_periods ADD COLUMN IF NOT EXISTS decided_by UUID REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE leave_periods ADD COLUMN IF NOT EXISTS decided_at TIMESTAMPTZ;
ALTER TABLE leave_periods ADD COLUMN IF NOT EXISTS decision_note TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_leave_periods_pending ON leave_periods (org_id, created_at) WHERE status = 'pending' AND removed_at IS NULL;

-- The history also says when a request was asked for, approved, turned down or
-- withdrawn, with the note that came with the decision.
ALTER TABLE leave_changes DROP CONSTRAINT IF EXISTS leave_changes_action_check;
ALTER TABLE leave_changes ADD CONSTRAINT leave_changes_action_check
    CHECK (action IN ('added', 'changed', 'removed', 'asked', 'approved', 'rejected', 'withdrawn'));
ALTER TABLE leave_changes ADD COLUMN IF NOT EXISTS type_id UUID REFERENCES leave_types(id) ON DELETE SET NULL;

-- One person's own yearly days for a type ('rate'; NULL days goes back to the
-- type's), or days added or taken away with a reason ('adjustment'), such as an
-- opening balance or a day off for a weekend worked. Never changed or deleted:
-- the latest rate is the one in force, and adjustments add up per leave year.
CREATE TABLE IF NOT EXISTS leave_allowance_changes (
    id         UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    org_id     UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    type_id    UUID NOT NULL REFERENCES leave_types(id) ON DELETE CASCADE,
    kind       VARCHAR(16) NOT NULL CHECK (kind IN ('rate', 'adjustment')),
    days       NUMERIC(6,2),
    leave_year INT NOT NULL,
    reason     TEXT NOT NULL DEFAULT '',
    actor_id   UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (kind = 'rate' OR days IS NOT NULL)
);
CREATE INDEX IF NOT EXISTS idx_leave_allowance_changes_person ON leave_allowance_changes (org_id, user_id, type_id, created_at);

-- Approving leave is a permission of its own, meant for HR. Administrators have
-- it; the owner has everything already.
UPDATE roles SET permissions = permissions || '["leave.approve"]'::jsonb, updated_at = NOW()
WHERE is_system AND name = 'admin' AND NOT permissions ? 'leave.approve';
