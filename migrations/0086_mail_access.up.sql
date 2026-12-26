-- TeamUp Mail, stage 8: audited access to another person's mailbox, the
-- append-only audit trail that records it, and the leaver columns on
-- mailboxes (spec, "8. Audited access and leavers").
--
-- mail.access is a permission string on roles, not a row in a table, so
-- nothing is inserted here: it is added to the Go catalogue and given to no
-- role. Only the owner role (which holds "*") can use it until somebody ticks
-- it for a role on the Roles screen.

CREATE TABLE IF NOT EXISTS mail_access_sessions (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    actor_id      UUID NOT NULL REFERENCES users(id),
    mailbox_id    UUID NOT NULL REFERENCES mailboxes(id),
    reason        TEXT NOT NULL CHECK (length(reason) >= 10),
    started_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ends_at       TIMESTAMPTZ NOT NULL
);

-- Audit rows about mail access can be added, never changed or deleted.
-- Other rows pass through unchanged: an UPDATE goes on with NEW, a DELETE
-- with OLD (returning OLD from an UPDATE would silently undo it).
-- TRUNCATE fires no row trigger, so only somebody who may truncate the whole
-- table (the test support, the server's operator) can empty it.
CREATE FUNCTION mail_audit_append_only() RETURNS trigger AS $$
BEGIN
    IF OLD.resource_type = 'mail_access' THEN
        RAISE EXCEPTION 'mail access audit rows cannot be changed or deleted';
    END IF;
    IF TG_OP = 'DELETE' THEN
        RETURN OLD;
    END IF;
    RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER mail_audit_append_only BEFORE UPDATE OR DELETE ON audit_logs
    FOR EACH ROW EXECUTE FUNCTION mail_audit_append_only();

ALTER TABLE mailboxes ADD COLUMN leaver_mode VARCHAR(10) CHECK (leaver_mode IN ('forward', 'keep', 'close'));
ALTER TABLE mailboxes ADD COLUMN leaver_receiver UUID REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE mailboxes ADD COLUMN leaver_forward_until TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS mail_access_sessions_actor ON mail_access_sessions (actor_id, ends_at);
CREATE INDEX IF NOT EXISTS mail_access_sessions_org ON mail_access_sessions (org_id, started_at DESC);
CREATE INDEX IF NOT EXISTS mailboxes_leaver_receiver ON mailboxes (leaver_receiver) WHERE leaver_receiver IS NOT NULL;

-- A session is fixed once made: only its end can move, and only sooner (it
-- is ended early, or because its holder lost mail.access). What the audit
-- list shows comes from the audit rows, which cannot change at all.
CREATE FUNCTION mail_access_sessions_fixed() RETURNS trigger AS $$
BEGIN
    IF NEW.id <> OLD.id OR NEW.org_id <> OLD.org_id OR NEW.actor_id <> OLD.actor_id
       OR NEW.mailbox_id <> OLD.mailbox_id OR NEW.reason <> OLD.reason
       OR NEW.started_at <> OLD.started_at OR NEW.ends_at > OLD.ends_at THEN
        RAISE EXCEPTION 'a mail access session can only be ended sooner';
    END IF;
    RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER mail_access_sessions_fixed BEFORE UPDATE ON mail_access_sessions
    FOR EACH ROW EXECUTE FUNCTION mail_access_sessions_fixed();
