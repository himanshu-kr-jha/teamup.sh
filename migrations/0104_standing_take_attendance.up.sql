-- A standing meeting can be held without taking attendance: the room, its ring,
-- its notes and its schedule stay, and nobody is marked present or absent.
-- Every meeting made before this took attendance, so they all keep doing so.
ALTER TABLE standing_meetings ADD COLUMN IF NOT EXISTS take_attendance BOOLEAN NOT NULL DEFAULT TRUE;

-- Whether attendance was taken is kept with each schedule, from the moment it
-- took effect, so switching it off does not hide the days it was on, and
-- switching it back on does not make anybody absent from the days it was off.
ALTER TABLE standing_meeting_schedules ADD COLUMN IF NOT EXISTS take_attendance BOOLEAN NOT NULL DEFAULT TRUE;

-- Two versions can take effect at the same moment (switched off and straight
-- back on): the one written last is the one in force.
ALTER TABLE standing_meeting_schedules ADD COLUMN IF NOT EXISTS recorded_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp();
