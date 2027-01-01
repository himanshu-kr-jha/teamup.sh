-- TeamUp Mail, stage 6: mail and the rest of TeamUp
-- (.scratch/mail/spec.md, section 6).

-- A task made from a mail remembers where it came from.
CREATE TABLE task_mail_sources (
    task_id       UUID PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    email_id      VARCHAR(64) NOT NULL,       -- JMAP id
    message_id    TEXT NOT NULL,              -- the Message-ID header, which survives moves
    subject       TEXT NOT NULL,
    from_address  VARCHAR(320) NOT NULL,
    created_by    UUID REFERENCES users(id) ON DELETE SET NULL
);

CREATE TABLE mail_out_of_office (
    user_id       UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    source        VARCHAR(10) NOT NULL CHECK (source IN ('manual', 'leave')),
    leave_id      UUID,
    starts_on     DATE NOT NULL,
    ends_on       DATE NOT NULL,
    subject       VARCHAR(200) NOT NULL,
    body          TEXT NOT NULL,
    enabled       BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
