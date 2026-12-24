-- name: InsertVPC :exec
INSERT INTO vpcs (
    id, workspace_id, short_index, name, cidr_block,
    enable_dns_support, enable_dns_hostnames, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetVPC :one
SELECT * FROM vpcs WHERE id = ? AND workspace_id = ?;

-- name: GetVPCByName :one
SELECT * FROM vpcs WHERE workspace_id = ? AND name = ?;

-- name: ListVPCPage :many
SELECT * FROM vpcs
WHERE workspace_id = ? AND id > ?
ORDER BY id
LIMIT ?;

-- name: UpdateVPCStatus :exec
UPDATE vpcs
SET state = ?, state_reason = ?, observed_generation = ?, updated_at = ?
WHERE id = ? AND workspace_id = ?;

-- name: UpdateVPCDNS :exec
UPDATE vpcs SET enable_dns_support = ?, enable_dns_hostnames = ?, updated_at = ?
WHERE id = ? AND workspace_id = ? AND deletion_requested = 0;

-- name: DeleteVPC :exec
DELETE FROM vpcs WHERE id = ? AND workspace_id = ?;

-- name: InsertSubnet :exec
INSERT INTO subnets (
    id, workspace_id, vpc_id, short_index, name, cidr_block,
    availability_zone, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSubnet :one
SELECT * FROM subnets WHERE id = ? AND workspace_id = ?;

-- name: GetSubnetByName :one
SELECT * FROM subnets WHERE workspace_id = ? AND name = ?;

-- name: ListSubnetPage :many
SELECT * FROM subnets
WHERE workspace_id = ? AND id > ?
ORDER BY id
LIMIT ?;

-- name: ListSubnetsByVPC :many
SELECT * FROM subnets WHERE vpc_id = ? ORDER BY id;

-- name: UpdateSubnetStatus :exec
UPDATE subnets
SET state = ?, state_reason = ?, observed_generation = ?, updated_at = ?
WHERE id = ? AND workspace_id = ?;

-- name: DeleteSubnet :exec
DELETE FROM subnets WHERE id = ? AND workspace_id = ?;

-- name: InsertEvent :exec
INSERT INTO events (
    workspace_id, resource_type, resource_id, action, state, generation,
    message, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: EventsAfter :many
SELECT * FROM events WHERE id > ? ORDER BY id LIMIT ?;

-- name: GetIdempotency :one
SELECT * FROM idempotency_requests
WHERE workspace_id = ? AND operation = ? AND key = ?;

-- name: PutIdempotency :exec
INSERT INTO idempotency_requests (
    workspace_id, operation, key, payload_hash, resource_id, response_json, created_at, expires_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(workspace_id, operation, key) DO UPDATE SET
    payload_hash = excluded.payload_hash,
    resource_id = excluded.resource_id,
    response_json = excluded.response_json,
    created_at = excluded.created_at,
    expires_at = excluded.expires_at;

-- name: MarkVPCDeleting :exec
UPDATE vpcs SET state = 'deleting', state_reason = '', deletion_requested = 1,
    generation = generation + 1, updated_at = ?
WHERE id = ? AND workspace_id = ? AND deletion_requested = 0;

-- name: MarkSubnetDeleting :exec
UPDATE subnets SET state = 'deleting', state_reason = '', deletion_requested = 1,
    generation = generation + 1, updated_at = ?
WHERE id = ? AND workspace_id = ? AND deletion_requested = 0;

-- name: CountInstancesInSubnet :one
SELECT COUNT(*) FROM instances WHERE subnet_id = ?;

-- name: InsertInstance :exec
INSERT INTO instances(id, workspace_id, subnet_id, short_index, name, instance_type, ami_id, key_name, public_key,
    http_endpoint, http_tokens, http_put_response_hop_limit, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertInstanceUserData :exec
INSERT INTO instance_user_data(instance_id, data) VALUES (?, ?);

-- name: GetInstanceUserData :one
SELECT data FROM instance_user_data WHERE instance_id = ?;

-- name: GetInstanceMetadataByAddress :one
SELECT instances.id, instances.workspace_id, instances.created_at, subnets.availability_zone,
    subnets.cidr_block AS subnet_cidr_block, vpcs.cidr_block AS vpc_cidr_block,
    EXISTS (SELECT 1 FROM instance_user_data WHERE instance_user_data.instance_id = instances.id) AS has_user_data
FROM enis
JOIN instances ON instances.id = enis.instance_id
JOIN subnets ON subnets.id = enis.subnet_id
JOIN vpcs ON vpcs.id = subnets.vpc_id
WHERE subnets.vpc_id = ? AND enis.private_ip = ?;

-- name: ListInstanceTypesForCapacity :many
SELECT instance_type FROM instances
WHERE workspace_id = ? AND state IN ('pending', 'running', 'stopping', 'shutting-down');

-- name: InsertENI :exec
INSERT INTO enis(id, workspace_id, instance_id, subnet_id, short_index, private_ip, mac_address, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetInstance :one
SELECT * FROM instances WHERE id = ? AND workspace_id = ?;

-- name: GetInstanceByName :one
SELECT * FROM instances WHERE workspace_id = ? AND name = ?;

-- name: GetPrimaryENI :one
SELECT * FROM enis WHERE instance_id = ? AND workspace_id = ?;

-- name: ListInstancePage :many
SELECT * FROM instances WHERE workspace_id = ? AND id > ? ORDER BY id LIMIT ?;

-- name: ListENIAddresses :many
SELECT private_ip FROM enis WHERE subnet_id = ? ORDER BY private_ip;

-- name: MarkInstanceTerminating :exec
UPDATE instances SET state = 'shutting-down', state_reason = '', deletion_requested = 1,
    generation = generation + 1, updated_at = ?
WHERE id = ? AND workspace_id = ? AND deletion_requested = 0;

-- name: RecordRuntimeID :execrows
UPDATE instances SET runtime_id = ?
WHERE id = ? AND generation = ? AND deletion_requested = 0
    AND (runtime_id IS NULL OR runtime_id = ?);

-- name: RetainTerminatingRuntimeID :execrows
UPDATE instances SET runtime_id = ?
WHERE id = ? AND deletion_requested = 1 AND runtime_id IS NULL;

-- name: UpdateInstanceStatus :exec
UPDATE instances SET state = ?, state_reason = ?, observed_generation = ?, updated_at = ?, provisioned = ?,
    reboot_requested = ?
WHERE id = ? AND workspace_id = ?;

-- name: SetInstancePower :execrows
UPDATE instances SET stop_requested = ?, reboot_requested = ?, state = ?, state_reason = '',
    generation = generation + 1, updated_at = ?
WHERE id = ? AND workspace_id = ? AND deletion_requested = 0 AND generation = ?;

-- name: RebindRuntimeID :execrows
UPDATE instances SET runtime_id = sqlc.arg(new_runtime_id)
WHERE id = sqlc.arg(instance_id) AND generation = sqlc.arg(generation)
    AND deletion_requested = 0
    AND COALESCE(runtime_id, '') = sqlc.arg(old_runtime_id);

-- name: UpdateInstanceENIStatus :exec
UPDATE enis SET state = ?, state_reason = ?, observed_generation = ?, updated_at = ?
WHERE id = ? AND workspace_id = ?;

-- name: DeleteInstanceENI :exec
DELETE FROM enis WHERE id = ? AND workspace_id = ?;

-- name: DeleteInstance :exec
DELETE FROM instances WHERE id = ? AND workspace_id = ?;

-- name: InsertTerminatedInstance :exec
INSERT INTO terminated_instances(id, workspace_id, name, instance_type, ami_id, key_name, generation, terminated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetTerminatedInstance :one
SELECT * FROM terminated_instances
WHERE id = ? AND workspace_id = ? AND terminated_at >= ?;

-- name: ListTerminatedInstancePage :many
SELECT * FROM terminated_instances
WHERE workspace_id = ? AND id > ? AND terminated_at >= ?
ORDER BY id LIMIT ?;

-- name: ListExpiredTerminatedInstances :many
SELECT * FROM terminated_instances
WHERE workspace_id = ? AND terminated_at < ?
ORDER BY id LIMIT ?;

-- name: DeleteTerminatedInstance :exec
DELETE FROM terminated_instances WHERE id = ? AND workspace_id = ?;

-- name: InsertAMI :exec
INSERT INTO amis(id, name, description, image_id, created_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT(image_id) DO NOTHING;

-- name: GetAMI :one
SELECT * FROM amis WHERE id = ?;

-- name: GetAMIByImageID :one
SELECT * FROM amis WHERE image_id = ?;

-- name: GetNewestAMIByName :one
SELECT * FROM amis WHERE name = ? ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: ListAMIPage :many
SELECT * FROM amis WHERE id > ? ORDER BY id LIMIT ?;

-- name: AdoptUnprovisionedInstances :execrows
UPDATE instances SET ami_id = ? WHERE ami_id IS NULL AND provisioned = 0;

-- name: InsertKeyPair :exec
INSERT INTO key_pairs(id, workspace_id, name, key_type, public_key, fingerprint, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: GetKeyPair :one
SELECT * FROM key_pairs WHERE id = ? AND workspace_id = ?;

-- name: GetKeyPairByName :one
SELECT * FROM key_pairs WHERE workspace_id = ? AND name = ?;

-- name: ListKeyPairPage :many
SELECT * FROM key_pairs WHERE workspace_id = ? AND id > ? ORDER BY id LIMIT ?;

-- name: DeleteKeyPair :execrows
DELETE FROM key_pairs WHERE id = ? AND workspace_id = ?;
