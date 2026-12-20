-- M2: a terminated instance stays visible for an hour, as in AWS. Its
-- container, ENI, private IP and kernel indexes are released at termination,
-- so the record keeps only what a learner still sees: no subnet, address or
-- interface. Names are not unique here; a terminated name may be reused.
CREATE TABLE terminated_instances (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE RESTRICT,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 255),
    instance_type TEXT NOT NULL,
    generation INTEGER NOT NULL CHECK (generation >= 1),
    terminated_at INTEGER NOT NULL
);
CREATE INDEX terminated_instances_workspace_order ON terminated_instances(workspace_id, id);
CREATE INDEX terminated_instances_expiry ON terminated_instances(terminated_at);
INSERT INTO schema_migrations(version, applied_at) VALUES (8, unixepoch());
