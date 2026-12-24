-- M2 slice 2B-3: the metadata service. Existing instances get the EC2 API's
-- defaults and no user data. User data has its own table, so reading or
-- listing instances never loads it; it goes when its instance goes.
ALTER TABLE instances ADD COLUMN http_endpoint TEXT NOT NULL DEFAULT 'enabled'
    CHECK (http_endpoint IN ('enabled', 'disabled'));
ALTER TABLE instances ADD COLUMN http_tokens TEXT NOT NULL DEFAULT 'optional'
    CHECK (http_tokens IN ('optional', 'required'));
ALTER TABLE instances ADD COLUMN http_put_response_hop_limit INTEGER NOT NULL DEFAULT 1
    CHECK (http_put_response_hop_limit BETWEEN 1 AND 64);
CREATE TABLE instance_user_data (
    instance_id TEXT PRIMARY KEY REFERENCES instances(id) ON DELETE CASCADE,
    data BLOB NOT NULL CHECK (length(data) BETWEEN 1 AND 16384)
);
INSERT INTO schema_migrations(version, applied_at) VALUES (11, unixepoch());
