-- Idea 16: a weekly health check for administrators.

-- Each organization's weekly email: on unless switched off, and the weekday
-- (0 Sunday to 6 Saturday) and local time it goes out in the organization's
-- time zone. No row is the default: on, Monday at 09:00.
CREATE TABLE IF NOT EXISTS org_health_settings (
    org_id      UUID PRIMARY KEY REFERENCES organizations(id) ON DELETE CASCADE,
    email_on    BOOLEAN NOT NULL DEFAULT TRUE,
    weekday     SMALLINT NOT NULL DEFAULT 1 CHECK (weekday BETWEEN 0 AND 6),
    send_at     TIME NOT NULL DEFAULT '09:00',
    updated_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- One row per organization per week the email went out. The row is the
-- claim: the server whose insert wins sends it, so two servers send it once.
CREATE TABLE IF NOT EXISTS health_report_sends (
    org_id      UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    week_of     DATE NOT NULL,
    claimed_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    sent_to     INT NOT NULL DEFAULT 0,
    PRIMARY KEY (org_id, week_of)
);

-- Failures nothing else keeps a record of, counted per day: a web push the
-- push service refused or never took, and an email TeamUp could not send.
-- Only counts, never who or what.
CREATE TABLE IF NOT EXISTS health_failures (
    org_id  UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    kind    VARCHAR(20) NOT NULL CHECK (kind IN ('push', 'email', 'mail')),
    day     DATE NOT NULL,
    n       INT NOT NULL DEFAULT 0,
    PRIMARY KEY (org_id, kind, day)
);
