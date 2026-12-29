DROP INDEX IF EXISTS mail_imports_connection;
ALTER TABLE mail_imports DROP CONSTRAINT IF EXISTS mail_imports_connection_fk;
DROP TABLE IF EXISTS mail_import_connections;
