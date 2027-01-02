-- Yes / Maybe / No to a TeamUp meeting (the owner's decisions of 2 January
-- 2027): each invitee's own answer, and when they gave it. Empty is no answer
-- yet; the organizer is going unless they say otherwise.
ALTER TABLE call_participants ADD COLUMN IF NOT EXISTS rsvp TEXT CHECK (rsvp IN ('yes', 'maybe', 'no'));
ALTER TABLE call_participants ADD COLUMN IF NOT EXISTS rsvp_at TIMESTAMPTZ;
