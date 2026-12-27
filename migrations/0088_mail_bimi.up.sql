-- TeamUp Mail: the organization's logo in its recipients' inboxes, BIMI
-- (.scratch/mail/spec.md, "Sender pictures and BIMI").
--
-- An administrator uploads one SVG Tiny PS logo for a proved domain, which
-- TeamUp serves at https://<TeamUp's address>/bimi/<domain>.svg, and may name
-- the VMC or CMC certificate the organization bought elsewhere. The logo is
-- at most 32 KB, so it is kept here, beside the domain, rather than in the
-- files bucket.
CREATE TABLE IF NOT EXISTS mail_bimi (
    domain_id        UUID PRIMARY KEY REFERENCES mail_domains(id) ON DELETE CASCADE,
    org_id           UUID NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    svg              BYTEA NOT NULL CHECK (octet_length(svg) BETWEEN 1 AND 32768),
    -- The certificate's https address, for the record's a= tag; '' for none.
    certificate_url  VARCHAR(2048) NOT NULL DEFAULT '',
    updated_by       UUID REFERENCES users(id) ON DELETE SET NULL,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS mail_bimi_org ON mail_bimi(org_id);

-- The BIMI record is checked with the domain's other records.
ALTER TABLE mail_dns_checks DROP CONSTRAINT IF EXISTS mail_dns_checks_record_check;
ALTER TABLE mail_dns_checks ADD CONSTRAINT mail_dns_checks_record_check
    CHECK (record IN ('verify', 'host', 'ptr', 'mx', 'spf', 'dkim', 'dmarc', 'bimi'));

-- What to do about a record, as the check said it: the BIMI row's advice
-- depends on DMARC as well as on its own record, so it is kept rather than
-- worked out again from what was found.
ALTER TABLE mail_dns_checks ADD COLUMN IF NOT EXISTS advice TEXT NOT NULL DEFAULT '';
