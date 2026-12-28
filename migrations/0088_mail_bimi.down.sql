ALTER TABLE mail_dns_checks DROP COLUMN IF EXISTS note;
ALTER TABLE mail_dns_checks DROP COLUMN IF EXISTS advice;
DELETE FROM mail_dns_checks WHERE record = 'bimi';
ALTER TABLE mail_dns_checks DROP CONSTRAINT IF EXISTS mail_dns_checks_record_check;
ALTER TABLE mail_dns_checks ADD CONSTRAINT mail_dns_checks_record_check
    CHECK (record IN ('verify', 'host', 'ptr', 'mx', 'spf', 'dkim', 'dmarc'));
DROP TABLE IF EXISTS mail_bimi;
ALTER TABLE mail_domains DROP CONSTRAINT IF EXISTS mail_domains_id_org;
