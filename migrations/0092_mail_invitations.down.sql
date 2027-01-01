-- TeamUp Mail, stage 7: calendar invitations by mail
-- (.scratch/mail/spec.md, section 7).

ALTER TABLE meeting_series_guest_invites DROP COLUMN IF EXISTS responded_at;
ALTER TABLE meeting_series_guest_invites DROP COLUMN IF EXISTS response;
ALTER TABLE call_guest_invites DROP COLUMN IF EXISTS responded_at;
ALTER TABLE call_guest_invites DROP COLUMN IF EXISTS response;
DROP TABLE IF EXISTS mail_calendar_invites;
