-- TeamUp Mail: invitations list everyone (.scratch/mail/spec.md,
-- "Invitations list everyone"). Every guest's invitation names everybody
-- taking part unless the organizer hides the guest list: for one meeting on
-- the meeting, for a recurring one on its series, as its guest link and its
-- invitations are.
--
-- 0094, not 0093: mail-sender-pictures takes 0093 (0093_mail_bimi), and
-- stage 10 planned 0093 too and moves past both.
ALTER TABLE calls ADD COLUMN IF NOT EXISTS hide_guest_list BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE meeting_series ADD COLUMN IF NOT EXISTS hide_guest_list BOOLEAN NOT NULL DEFAULT FALSE;
