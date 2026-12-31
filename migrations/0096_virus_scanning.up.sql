-- Mail stage 11, slice 11a: virus scanning (.scratch/mail/spec.md, section
-- 11, "Data model"). What the scanner said is kept as facts about files and
-- counts of what was blocked, never what was blocked: no file name, subject,
-- address or person.

-- One row for the server: what the monitor last saw.
CREATE TABLE virus_scanner_state (
    id                 BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    checked_at         TIMESTAMPTZ,
    answering          BOOLEAN NOT NULL DEFAULT FALSE,
    milter_answering   BOOLEAN NOT NULL DEFAULT FALSE,
    down_since         TIMESTAMPTZ,
    told_down_at       TIMESTAMPTZ,          -- the 10-minute notice of this outage
    engine_version     VARCHAR(40),
    database_version   VARCHAR(40),
    database_date      TIMESTAMPTZ,
    told_stale_at      TIMESTAMPTZ
);

-- A count of what was blocked, never what it was. The signature is NULL for
-- mail the milter refused: the engine's event for that carries no reply
-- text, so the virus's name never reaches TeamUp (fact test AV-1).
CREATE TABLE virus_blocks (
    id          BIGSERIAL PRIMARY KEY,
    org_id      UUID REFERENCES organizations(id) ON DELETE CASCADE,
    source      VARCHAR(20) NOT NULL CHECK (source IN
                ('mail_in', 'mail_out', 'mail_import', 'compose', 'chat', 'tasks', 'meeting', 'drive', 'picture')),
    signature   VARCHAR(200),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX virus_blocks_org_time ON virus_blocks (org_id, created_at);

-- What the scanner said of a stored file. NULL is a file from before stage 11.
ALTER TABLE attachments ADD COLUMN scan VARCHAR(10) CHECK (scan IN ('clean', 'too_large', 'off'));
ALTER TABLE drive_items ADD COLUMN scan VARCHAR(10) CHECK (scan IN ('clean', 'too_large', 'off'));
ALTER TABLE call_message_files ADD COLUMN scan VARCHAR(10) CHECK (scan IN ('clean', 'too_large', 'off'));

ALTER TABLE mail_imports ADD COLUMN infected INT NOT NULL DEFAULT 0;
ALTER TABLE mail_import_problems DROP CONSTRAINT mail_import_problems_reason_check;
ALTER TABLE mail_import_problems ADD CONSTRAINT mail_import_problems_reason_check
    CHECK (reason IN ('too_large', 'unreadable', 'refused', 'infected'));
ALTER TABLE mail_import_problems ADD COLUMN signature VARCHAR(200);
