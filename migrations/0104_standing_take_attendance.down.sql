ALTER TABLE standing_meeting_schedules DROP COLUMN IF EXISTS recorded_at;
ALTER TABLE standing_meeting_schedules DROP COLUMN IF EXISTS take_attendance;
ALTER TABLE standing_meetings DROP COLUMN IF EXISTS take_attendance;
