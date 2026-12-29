-- Mail stage 10, slice 10d: the organization's own connection to its old
-- Google Workspace (a service account with domain-wide delegation) or
-- Microsoft 365 (a single-tenant app with Mail.Read), used by mail.manage
-- to copy everybody's mail at once. The key or client secret is sealed with
-- the server's secret and kept until an administrator removes it.

CREATE TABLE mail_import_connections (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    provider      VARCHAR(20) NOT NULL CHECK (provider IN ('google_workspace', 'microsoft_365')),
    label         VARCHAR(100) NOT NULL,
    secret        BYTEA NOT NULL,
    created_by    UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    checked_at    TIMESTAMPTZ,
    check_error   TEXT
);
CREATE INDEX mail_import_connections_org ON mail_import_connections (org_id, created_at);

ALTER TABLE mail_imports ADD CONSTRAINT mail_imports_connection_fk
    FOREIGN KEY (connection_id) REFERENCES mail_import_connections(id) ON DELETE SET NULL;
CREATE INDEX mail_imports_connection ON mail_imports (connection_id) WHERE connection_id IS NOT NULL;
