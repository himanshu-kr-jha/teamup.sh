-- TeamUp Mail, stage 5: shared inboxes, aliases and team addresses
-- (.scratch/mail/spec.md, section 5).
--
-- A shared inbox is a mailboxes row of kind 'shared' with no credentials; who
-- may open it is in mail_inbox_grants. Aliases to several people and team
-- addresses are mail_lists rows, each owning one mail_addresses row.

CREATE TABLE mail_inbox_grants (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,  -- a shared inbox
    user_id       UUID REFERENCES users(id) ON DELETE CASCADE,
    team_id       UUID REFERENCES teams(id) ON DELETE CASCADE,
    role          VARCHAR(10) NOT NULL CHECK (role IN ('read', 'reply')),
    granted_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((user_id IS NULL) <> (team_id IS NULL))
);
CREATE UNIQUE INDEX mail_grant_user ON mail_inbox_grants(mailbox_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX mail_grant_team ON mail_inbox_grants(mailbox_id, team_id) WHERE team_id IS NOT NULL;

-- Who handled or replied to a conversation in a shared inbox.
CREATE TABLE mail_handled (
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    thread_id     VARCHAR(64) NOT NULL,           -- JMAP thread id
    state         VARCHAR(10) NOT NULL CHECK (state IN ('replied', 'handled')),
    by_user       UUID REFERENCES users(id) ON DELETE SET NULL,
    at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (mailbox_id, thread_id, state, at)
);

-- Who switched on notifications for a shared inbox.
CREATE TABLE mail_inbox_watchers (
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id) ON DELETE CASCADE,
    user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (mailbox_id, user_id)
);

-- Aliases to several people, and team addresses.
CREATE TABLE mail_lists (
    address_id    UUID PRIMARY KEY REFERENCES mail_addresses(id) ON DELETE CASCADE,
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    team_id       UUID REFERENCES teams(id) ON DELETE SET NULL,   -- team addresses
    engine_id     VARCHAR(64)                     -- the engine's id of the list, once made (owner decision 6)
);
CREATE TABLE mail_list_people (
    address_id    UUID NOT NULL REFERENCES mail_lists(address_id) ON DELETE CASCADE,
    user_id       UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (address_id, user_id)
);
