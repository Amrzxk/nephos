-- M2 slice 2B-1: AMIs. An AMI maps an ami- ID to the Podman image ID (the
-- OCI config digest) it launches; the ami- ID is the first 17 hex characters
-- of that digest, so identical builds keep their ID. AMIs are appliance-wide
-- and never deleted while the appliance volume lives. Instances record the AMI
-- they launched from; NULL marks an M1 instance whose root predates AMIs.
CREATE TABLE amis (
    id TEXT PRIMARY KEY CHECK (length(id) = 21 AND id GLOB 'ami-[0-9a-f]*'),
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 128),
    description TEXT NOT NULL DEFAULT '',
    image_id TEXT NOT NULL UNIQUE CHECK (length(image_id) = 64),
    created_at INTEGER NOT NULL
);
CREATE INDEX amis_name_newest ON amis(name, created_at, id);
ALTER TABLE instances ADD COLUMN ami_id TEXT REFERENCES amis(id) ON DELETE RESTRICT;
ALTER TABLE terminated_instances ADD COLUMN ami_id TEXT;
INSERT INTO schema_migrations(version, applied_at) VALUES (9, unixepoch());
