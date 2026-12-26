-- Feeds stage 2: GitHub and Bitbucket feeds read a connection, one of its
-- repositories or every one (repository_id NULL); a GitLab feed always checks
-- the secret token GitLab sends; a Tekton feed may know its dashboard.
--
-- Disconnecting a provider deletes its connection, and with it its feeds
-- (their messages stay). A repository is never deleted while its connection
-- lives, only marked not present, so a feed of one simply receives nothing.
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS connection_id UUID REFERENCES code_connections(id) ON DELETE CASCADE;
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS repository_id UUID REFERENCES code_repositories(id) ON DELETE CASCADE;
-- Tekton Dashboard's address, for a link on events that carry none.
ALTER TABLE feeds ADD COLUMN IF NOT EXISTS dashboard_url VARCHAR(500) NOT NULL DEFAULT '';

ALTER TABLE feeds ADD CONSTRAINT feeds_code_connection_check
    CHECK ((source IN ('github', 'bitbucket')) = (connection_id IS NOT NULL));
ALTER TABLE feeds ADD CONSTRAINT feeds_code_repository_check
    CHECK (repository_id IS NULL OR connection_id IS NOT NULL);
-- A feed with an address of its own (the universal hook, GitLab) has a token.
ALTER TABLE feeds ADD CONSTRAINT feeds_hook_token_check
    CHECK (source NOT IN ('webhook', 'gitlab') OR token_hash IS NOT NULL);
-- GitLab sends its secret token in X-Gitlab-Token: always checked.
ALTER TABLE feeds ADD CONSTRAINT feeds_gitlab_verify_check
    CHECK (source <> 'gitlab' OR (verify = 'header' AND verify_header = 'X-Gitlab-Token'));

CREATE INDEX IF NOT EXISTS idx_feeds_connection ON feeds(connection_id) WHERE connection_id IS NOT NULL;
