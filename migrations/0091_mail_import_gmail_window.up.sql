-- Mail stage 10, slice 10b: Google lets one account download about 2,500 MB
-- of IMAP a day across all its clients, so an import counts what it read
-- per old address, in a window that starts at the first byte and lasts 24
-- hours. It holds a byte count and a time, nothing else about the account.

CREATE TABLE mail_import_windows (
    source_address VARCHAR(255) PRIMARY KEY,
    window_start   TIMESTAMPTZ NOT NULL,
    bytes          BIGINT NOT NULL DEFAULT 0
);
