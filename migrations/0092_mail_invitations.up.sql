-- TeamUp Mail, stage 7: calendar invitations by mail
-- (.scratch/mail/spec.md, section 7).

-- An invitation that arrived by mail and was put on somebody's calendar.
-- The row is the calendar event itself: the calendar reads it as an item
-- with source 'mail', so there is no event of its own to point at (the
-- spec's event_id is not needed; see "Settled while building").
CREATE TABLE mail_calendar_invites (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id         UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id        UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    mailbox_id     UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE, -- where it arrived, which answers it
    ical_uid       TEXT NOT NULL,
    sequence       INT NOT NULL DEFAULT 0,
    first_sequence INT NOT NULL DEFAULT 0,                -- the SEQUENCE it first came with
    organizer      VARCHAR(320) NOT NULL,
    organizer_name TEXT NOT NULL DEFAULT '',
    attendee       VARCHAR(320) NOT NULL,                 -- the address of the mailbox it was sent to
    title          TEXT NOT NULL DEFAULT '',
    location       TEXT NOT NULL DEFAULT '',
    description    TEXT NOT NULL DEFAULT '',
    -- An event of whole days keeps its dates at midnight UTC, and is placed
    -- on its person's own days when read.
    starts_at      TIMESTAMPTZ NOT NULL,
    ends_at        TIMESTAMPTZ NOT NULL,
    all_day        BOOLEAN NOT NULL DEFAULT FALSE,
    time_zone      TEXT NOT NULL DEFAULT 'UTC',           -- the zone a repeating event repeats in
    rrule          TEXT NOT NULL DEFAULT '',              -- RRULE value, '' for a one-off
    repeat_until   TIMESTAMPTZ,                           -- the last start the rule gives; NULL when it never ends
    exdates        TIMESTAMPTZ[] NOT NULL DEFAULT '{}' CHECK (cardinality(exdates) <= 500),
    cancelled_at   TIMESTAMPTZ,                           -- a CANCEL took it off the calendar
    response       VARCHAR(10) CHECK (response IN ('accepted', 'declined', 'tentative')),
    responded_at   TIMESTAMPTZ,
    answer_cleared BOOLEAN NOT NULL DEFAULT FALSE,        -- a new time cleared the answer given to the old one
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, ical_uid)
);
CREATE INDEX mail_calendar_invites_calendar ON mail_calendar_invites (org_id, user_id, starts_at) WHERE cancelled_at IS NULL;
CREATE INDEX mail_calendar_invites_mailbox ON mail_calendar_invites (mailbox_id);

-- Replies from outside guests to a TeamUp meeting.
ALTER TABLE call_guest_invites ADD COLUMN response VARCHAR(10) CHECK (response IN ('accepted', 'declined', 'tentative'));
ALTER TABLE call_guest_invites ADD COLUMN responded_at TIMESTAMPTZ;
ALTER TABLE meeting_series_guest_invites ADD COLUMN response VARCHAR(10) CHECK (response IN ('accepted', 'declined', 'tentative'));
ALTER TABLE meeting_series_guest_invites ADD COLUMN responded_at TIMESTAMPTZ;
