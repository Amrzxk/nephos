-- M2 slice 2B-2: key pairs. Only the public half is ever stored; a created
-- private key is returned once and forgotten (ADR-0012). public_key is one
-- normalized authorized_keys line. An instance copies the name and public key
-- it launched with, so deleting or recreating a key pair never changes it.
CREATE TABLE key_pairs (
    id TEXT PRIMARY KEY CHECK (length(id) = 21 AND id GLOB 'key-[0-9a-f]*'),
    workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE RESTRICT,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 255),
    key_type TEXT NOT NULL CHECK (key_type IN ('ed25519', 'rsa')),
    public_key TEXT NOT NULL CHECK (public_key GLOB 'ssh-*' AND instr(public_key, char(10)) = 0),
    fingerprint TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (workspace_id, name)
);
CREATE INDEX key_pairs_workspace_id_order ON key_pairs(workspace_id, id);
ALTER TABLE instances ADD COLUMN key_name TEXT NOT NULL DEFAULT '';
ALTER TABLE instances ADD COLUMN public_key TEXT NOT NULL DEFAULT ''
    CHECK ((key_name = '') = (public_key = ''));
ALTER TABLE terminated_instances ADD COLUMN key_name TEXT NOT NULL DEFAULT '';
INSERT INTO schema_migrations(version, applied_at) VALUES (10, unixepoch());
