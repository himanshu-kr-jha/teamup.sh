-- TeamUp Mail, stage 5: shared inboxes, aliases and team addresses
-- (.scratch/mail/spec.md, section 5). Children before parents.

DROP TABLE IF EXISTS mail_list_people;
DROP TABLE IF EXISTS mail_lists;
DROP TABLE IF EXISTS mail_inbox_watchers;
DROP TABLE IF EXISTS mail_handled;
DROP TABLE IF EXISTS mail_inbox_grants;
