-- M2 slice 2C: the two VPC DNS attributes, with AWS's defaults for a VPC that
-- is not a default VPC. Existing VPCs get the same.
ALTER TABLE vpcs ADD COLUMN enable_dns_support INTEGER NOT NULL DEFAULT 1
    CHECK (enable_dns_support IN (0, 1));
ALTER TABLE vpcs ADD COLUMN enable_dns_hostnames INTEGER NOT NULL DEFAULT 0
    CHECK (enable_dns_hostnames IN (0, 1));
INSERT INTO schema_migrations(version, applied_at) VALUES (12, unixepoch());
