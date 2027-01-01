UPDATE roles SET permissions = permissions - 'mail.manage', updated_at = NOW()
WHERE permissions ? 'mail.manage';

DROP TABLE IF EXISTS mail_engine_jobs;
DROP TABLE IF EXISTS mail_dns_checks;
DROP TABLE IF EXISTS mail_domains;
DROP TABLE IF EXISTS org_mail_settings;
