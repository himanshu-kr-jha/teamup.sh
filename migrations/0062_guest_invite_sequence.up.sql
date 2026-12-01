-- The version of the calendar invitation each guest from outside was last sent
-- (iCalendar SEQUENCE). The event keeps one UID per meeting; every change sent
-- after the first, a new time, a new name or a cancellation, goes out with a
-- higher number, so the guest's calendar replaces the event rather than adding
-- another one.
ALTER TABLE call_guest_invites ADD COLUMN IF NOT EXISTS ics_sequence INTEGER NOT NULL DEFAULT 0;
