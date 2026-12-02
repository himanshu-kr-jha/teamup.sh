-- Recurring meetings (docs/adr/0001-recurring-meetings.md).
--
-- A series is a meeting that repeats: the rule, in the meeting's own time zone,
-- and who is invited. Each occurrence is an ordinary scheduled meeting, a row
-- in calls, made ahead of time up to a rolling horizon, so joining, reminders,
-- the call log, notes and Google Calendar treat it like any other meeting.
-- An occurrence moved or cancelled on its own is that row changed; the row
-- remembers where the rule put it (recurrence_id), which is the iCalendar
-- RECURRENCE-ID a guest's calendar knows it by.
CREATE TABLE IF NOT EXISTS meeting_series (
    id               UUID PRIMARY KEY,
    org_id           UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    created_by       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title            VARCHAR(500) NOT NULL,
    -- The first occurrence's local date and time, in time_zone: 10:00 stays
    -- 10:00 across daylight saving.
    time_zone        VARCHAR(100) NOT NULL,
    first_date       DATE NOT NULL,
    time_of_day      VARCHAR(5) NOT NULL,
    duration_minutes INTEGER NOT NULL CHECK (duration_minutes BETWEEN 1 AND 1440),
    freq             VARCHAR(10) NOT NULL CHECK (freq IN ('daily', 'weekly', 'monthly')),
    interval_count   SMALLINT NOT NULL DEFAULT 1 CHECK (interval_count BETWEEN 1 AND 12),
    -- ISO weekdays, Monday 1 to Sunday 7, for a weekly rule.
    weekdays         SMALLINT[] NOT NULL DEFAULT '{}',
    -- A monthly rule repeats on the same date (day) or the same weekday of the
    -- month: the second Tuesday (weekday) or the last Friday (lastweekday).
    monthly_by       VARCHAR(12) NOT NULL DEFAULT 'day' CHECK (monthly_by IN ('day', 'weekday', 'lastweekday')),
    -- Ends on a date (the last local date it may happen on), after a number of
    -- occurrences, or never; never both.
    until_date       DATE,
    occurrence_count INTEGER CHECK (occurrence_count BETWEEN 1 AND 999),
    notes_on         BOOLEAN,
    -- Occurrences are made from generated_from, and exist up to generated_until,
    -- which a sweep moves on so there is always about a year of them.
    generated_from   TIMESTAMPTZ NOT NULL,
    generated_until  TIMESTAMPTZ NOT NULL,
    cancelled_at     TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (until_date IS NULL OR occurrence_count IS NULL)
);
CREATE INDEX IF NOT EXISTS idx_meeting_series_live ON meeting_series (generated_until) WHERE cancelled_at IS NULL;

-- Who a series invites. Each occurrence has its own call_participants, which
-- start as this list and can be changed for one occurrence alone.
CREATE TABLE IF NOT EXISTS meeting_series_invitees (
    series_id UUID NOT NULL REFERENCES meeting_series(id) ON DELETE CASCADE,
    user_id   UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (series_id, user_id)
);

ALTER TABLE calls
    ADD COLUMN IF NOT EXISTS series_id     UUID REFERENCES meeting_series(id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS recurrence_id TIMESTAMPTZ;
-- One row per occurrence, however many sweeps run at once.
CREATE UNIQUE INDEX IF NOT EXISTS idx_calls_one_per_recurrence
    ON calls (series_id, recurrence_id) WHERE series_id IS NOT NULL;

-- A series has one guest link, which always opens the occurrence that is on or
-- next. It is shared with the series that carry it on when "this and the
-- following" meetings are changed, so a link a guest already has keeps working.
-- Guests are invited by email to one series: one invitation, with the rule in
-- it. Columns as call_guest_links and call_guest_invites.
CREATE TABLE IF NOT EXISTS meeting_series_guest_links (
    id           UUID PRIMARY KEY,
    org_id       UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    token        TEXT NOT NULL UNIQUE,
    direct_token TEXT UNIQUE,
    passcode     TEXT,
    enabled      BOOLEAN NOT NULL DEFAULT TRUE,
    created_by   UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
ALTER TABLE meeting_series
    ADD COLUMN IF NOT EXISTS guest_link_id UUID REFERENCES meeting_series_guest_links(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_meeting_series_guest_link ON meeting_series (guest_link_id) WHERE guest_link_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS meeting_series_guest_invites (
    series_id       UUID NOT NULL REFERENCES meeting_series(id) ON DELETE CASCADE,
    email           TEXT NOT NULL,
    time_zone       TEXT NOT NULL DEFAULT 'UTC',
    invited_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    emailed_at      TIMESTAMPTZ,
    last_emailed_at TIMESTAMPTZ,
    ics_sequence    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (series_id, email)
);
CREATE INDEX IF NOT EXISTS idx_meeting_series_guest_invites_inviter_sent
    ON meeting_series_guest_invites (invited_by, last_emailed_at);
