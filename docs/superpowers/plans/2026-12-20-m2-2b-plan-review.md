# M2 slice 2B: plan review before implementation

**Date:** 2026-12-20. **Reviewer:** Claude. **Reviews:** the 2B row and design
decisions 1–5 of the [M2 plan](2026-11-13-m2-real-machines.md), against
[SP4](../../spikes/SP4-cloud-init-imds.md), ARCHITECTURE §5.1/§6, ADR-0004,
ADR-0008, RISKS and the code on `main` after slice 2A.

**Verdict:** the plan's shape is right, and SP4 de-risked the hardest part:
stock cloud-init accepts a Nephos IMDS. However, the plan has **one
contradiction, one silent-failure gap, four naming conflicts with the
project's own rules, and several unstated decisions**. Each would surface
mid-implementation. Two of the decisions belong to the maintainer (§4).

## 1. Problems found (must fix before coding)

| # | Problem | Evidence | Proposed resolution |
|---|---|---|---|
| P1 | **Private keys would be stored.** Plan item 4 says "Nephos never stores" a created private key. But every create accepts `Idempotency-Key`, and replays save the full response JSON in SQLite for 24 h (`internal/service/idempotency.go` `saveReplay`). A key-pair create with a key would persist the private key. | Code | Key-pair *create* takes no `Idempotency-Key` (AWS's `CreateKeyPair` has no client token either). The CLI doesn't retry it. A duplicate name answers `InvalidKeyPair.Duplicate`, so a lost response is recovered by delete and create. *Import* carries only a public key and keeps normal idempotency. A test scans the whole database file for the private key bytes after a create. |
| P2 | **A late IMDS fails silently.** If an instance boots before its VPC's IMDS listener is up, cloud-init falls back to `DataSourceNone` and reports `status: done` with no user data and no key. SP4 finding 1 is the same trap by another route. The plan gives the listener lifecycle to the VPC reconciler but never gates instance start on it. | SP4; `cmd/nephosd/instance_network.go` `Ready` checks only VPC/subnet convergence | The VPC records that its DNS/IMDS listeners are serving as part of convergence. `Ready` (and the hook's prerequisite check) requires it, so no instance boots without its metadata service. A smoke boots an instance right after creating its VPC. |
| P3 | **The hop limit doesn't come for free.** Plan item 3 says "the router already decrements TTL, so the default hop limit of 1 behaves as in AWS". It doesn't: IMDS replies originate on the router, so the reply's TTL is the socket default (64), and a container nested inside the instance would get tokens. | Linux semantics | Set `IP_TTL` = `http_put_response_hop_limit` (default 1) on the connection that answers `PUT /latest/api/token`, as AWS does for the token response. Test from a nested netns inside an instance: the token PUT gets no reply at hop limit 1 and succeeds at 2. |
| P4 | **The VPC teardown order is unstated.** A listener socket holds its VPC namespace alive after unmount. The M1 leak checker treats an unlinked namespace reference as a leak (`TestUnlinkedNamespaceReferenceBlocksClean`), so reset and VPC delete would fail. | `internal/leakcheck` | The VPC reconciler closes listeners *before* deleting the namespace, and orphan collection closes listeners of rowless VPCs. Listener sockets are registered with the lifetime registry so the checker attributes them. |
| P5 | **The hostname is missing.** SP4 says "M2 must set the hostname at container creation"; plan item 3 serves `local-hostname`/`hostname` but never sets them on the instance. | SP4 Outstanding | Create containers with hostname `ip-10-0-1-4` (from the ENI IP, which stop/start keeps). IMDS serves `ip-10-0-1-4.local-1.compute.internal`. Instances created before 2B keep their container-ID hostname. |

## 2. Naming conflicts with the project's own rules

Principle 6 and ARCHITECTURE §6 say API fields follow Terraform AWS provider
attributes and CLI flags are their kebab-case form. The plan and the roadmap
demo disagree with that:

| Plan / demo says | Terraform `aws_instance` / `aws_key_pair` | Proposal |
|---|---|---|
| `instance run --image-id` (plan item 5) | `ami` (ARCHITECTURE §6 already shows `--ami ubuntu-24.04`) | API `ami`, CLI `--ami`, accepting a name or `ami-` ID |
| `--key-pair me` (roadmap demo, ARCHITECTURE §6) | `key_name` | API `key_name`, CLI `--key-name`; update the demo text |
| IMDS `http_tokens` "per-instance setting" (shape unstated) | `metadata_options { http_tokens, http_put_response_hop_limit, http_endpoint }` | API `metadata_options` object with those three fields, CLI `--metadata-options http-tokens=required,…` or individual flags |
| `user_data` (encoding unstated) | `user_data` (text) and `user_data_base64` | Accept both, mutually exclusive; 16 KiB raw limit as in EC2; CLI `--user-data file://…` (Windows paths tested) |

## 3. Decisions the plan leaves open (my proposed answers)

1. **Split 2B into three PRs.** As written it is the largest slice in M2:
   - **2B-1: the AMI.** `images/amis/ubuntu-24.04`, the `amis` table, the instance's `ami` field and the hostname at create.
   - **2B-2: key pairs.** Create, import, list, describe and delete through the API and CLI, plus `key_name` on run.
   - **2B-3: IMDS and cloud-init end to end.** v1/v2, user data, listener lifecycle and readiness gating, plus the cloud-init and SSH smoke.

   Each slice is testable on its own, and 2B-3 is the one that needs xhigh care.
2. **AMI identity across rebuilds.** Until 2D makes builds reproducible,
   every `make appliance` produces a new image digest.
   - **Proposal:** `ami-` = the first 17 hex characters of the image digest.
   - On import, a new digest adds a new `amis` row, and the name `ubuntu-24.04` resolves to the newest one.
   - Instances keep the AMI they launched from.
   - M1 instances get no AMI rather than a fabricated digest. *(As built in
     2B-1: an M1 instance with a root shows no `ami`; one that never got a
     root launches from the default AMI.)*
3. **The old dev AMI.** It must stay importable so existing M1 roots keep
   working after an upgrade, but new launches use the new AMI.
4. **The public key is captured at launch.** AWS lets you delete a key
   pair that running instances still use. The instance row stores the public
   key it launched with, IMDS serves that copy, and deleting a key pair never
   affects instances.
5. **Key types.** Create defaults to ed25519 (`--key-type rsa` adds RSA
   4096). Import accepts ed25519 and RSA OpenSSH public keys. Fingerprints follow AWS:
   - SHA-256 base64 for created and imported ed25519 keys;
   - the MD5 of the public key's DER, colon-hex, for imported RSA;
   - a SHA-1 of the private key for created RSA (an AWS quirk worth teaching or skipping).

   Proposal: support RSA import but **not** RSA creation, to avoid the SHA-1 quirk.
6. **Private key file on the CLI.** `--output-file` is written owner-only
   on every platform, reusing the appliance credential helper (Unix mode
   0600; Windows owner-only ACL). If the file already exists, the CLI refuses
   rather than overwriting it.
7. **IMDS tokens.**
   - **Binding:** a token is an HMAC over (instance ID, expiry), so one instance can't use another's.
   - **Lifetime:** the HMAC key is random per daemon start, so tokens are invalid after a nephosd restart. Clients get a 401 and fetch a new one, as AWS SDKs do. (The plan's claim that "tokens do not survive a reboot in AWS either" is unverified; the restart deviation should be recorded instead.)
   - **Other AWS behaviors to reproduce:**
     - a token TTL outside 1–21600 seconds answers 400;
     - a `PUT` carrying `X-Forwarded-For` answers 403;
     - `http_endpoint=disabled` answers 403 for everything (corrected on
       2026-12-24, section 7; this first said 404).
8. **Caller identification.** The source IP alone is enough. M1's anti-spoof
   rule (`iifname . ip saddr @eni_sources`) already drops forged sources at
   the router, and each VPC has its own listener. So the lookup key is (VPC,
   source IP). The plan's "plus the incoming veth" would need per-ENI sockets
   or `IP_PKTINFO` for no added safety.
9. **Boot-to-sshd measurement.** The acceptance box needs a defined method:
   - five launches from a cached image;
   - the timer runs from the reconciler's `Start` until a TCP connect to port 22 succeeds from a peer instance;
   - the result is the median, recorded in the smoke output.

   SP1/SP4 measured differently (in-instance), so the number is not comparable without this.
10. **SSH between instances.** The smoke copies the private key into the
    client instance over the console's stdin (never via a file in the
    appliance), then runs `ssh -o StrictHostKeyChecking=accept-new ubuntu@<peer>`.
    Learner SSH from the host stays M3 (through `nx-edge`).
11. **Netplan noise (SP4 deviation).** The AMI disables cloud-init's network
    stage (`network: {config: disabled}`), so `netplan apply` doesn't fail
    on every boot. The ENI is configured by the hook.
12. **RISKS update.** Add the IMDS boundary to S2/S4:
    - IMDS reachable only from the instance's own VPC namespace;
    - no secrets served;
    - user data visible to every process in the instance, as in AWS;
    - private keys never stored.

## 4. Decisions for the maintainer

**Decided 2026-12-20 by the maintainer:** `http_tokens` defaults to
`optional`, and the flag is `--key-name`. Both follow the recommendations below.

- **Default `http_tokens`.** The AWS API and Terraform default to
  `optional`; the AWS console's launch wizard now defaults to `required` and
  it is the security best practice. Recommendation: **`optional`**, matching
  the API Nephos models, with `required` taught by a lab.
- **Key flag name.** `--key-name` (consistent with the rule) or keep the
  demo's `--key-pair` as a documented exception. Recommendation:
  **`--key-name`**.

## 5. What stays as planned

One process with per-VPC listeners via a `netns` listen helper (the only
package allowed to switch namespaces; `internal/network/netns` has no such
helper yet). The dated API versions at `/`. No IAM credential paths. The AMI
built locally and imported offline. Publishing deferred to M8.

## 6. Check before slice 2B-2 (2026-12-24)

Sections 1 to 4 were checked again against the code before key pairs were
implemented. No decision was left for the maintainer; the project's documents
or AWS's settle each open point.

| Open point | Resolution |
|---|---|
| P1 contradicts ADR-0008, which gives every create an `Idempotency-Key`; accepted ADRs change only through an ADR | [ADR-0012](../../adr/0012-key-pair-creation-is-not-idempotent.md). The header is refused, not ignored |
| Does `reset` delete key pairs? | Yes: ARCHITECTURE §7 says it leaves the workspace empty. They go after the instances, and a create during a reset answers `ResetInProgress` |
| Names of the resource's own fields | `id` and `name`, as on every Nephos resource (ADR-0008). `key_name` is the reference on an instance, as in Terraform |
| An imported key reaches `authorized_keys` through cloud-init | Exactly one key; options, extra lines and private keys are refused. The line is rebuilt, with the key pair's name as its comment, as EC2 does |
| Which names? | Printable ASCII, up to 255 characters (EC2: "up to 255 ASCII characters") |
| Which RSA sizes on import? | 1024, 2048 and 4096 bits, as in EC2 |
| Fingerprint format | ed25519: base64 SHA-256 with `=` padding and no `SHA256:` prefix. RSA import: MD5 of the DER public key, colon-separated hex |
| `create` without a place for the private key | `--output-file` is required unless `-o json` prints the response. The file is created before the request, so an unusable path never costs a key pair |
| The key isn't installed until 2B-3 | `key_name` and the public key are recorded now; the documentation says that SSH works only from 2B-3 |

## 7. Check before slice 2B-3 (2026-12-24)

Sections 1 to 4 were checked again against the code and the
[EC2 metadata documentation](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/instancedata-data-retrieval.html).
P2, P3 and P4 stand. No decision is left for the maintainer.

**Corrections to this review:**

- §3 item 7 said a disabled endpoint answers 404. EC2 answers **403**
  ("the IMDS is turned off"). 404 is for a path that does not exist,
  including `user-data` when none was given.

**Problems found in the code:**

| # | Problem | Resolution |
|---|---|---|
| P6 | The router refuses any address on `nxr0` that is not labeled as a gateway (`reconcileGateways`, `validateOrphanRouter`), so adding 169.254.169.254 would fail every VPC and block reset | A second owned label, `nxr0:svc`, with an exact allowed address. Gateway reconciliation, orphan validation and the inventory know both labels |
| P7 | A VPC CIDR may cover 169.254.169.254 (`ParseCIDR` accepts any IPv4 range), so an instance could be given the metadata address | New VPCs that overlap 169.254.0.0/16 are refused with `InvalidVpc.Range`. An existing one goes to `failed` with that reason |
| P8 | A namespace deleted by hand is recreated by the 60 s resync, but a listener would stay bound to the old one, with the VPC shown as `available` | A listener records its namespace's inode. `Ensure` replaces it when the inode differs or when serving has stopped, and a listener that stops by itself re-enqueues its VPC |
| P9 | `IP_TTL` applies when a segment is sent, so restoring it after the token response would let a retransmission past the hop limit | The TTL is lowered before the token response and never raised again on that connection |
| P10 | One instance looping on IMDS could occupy the single SQLite connection that the control plane uses | At most 32 open connections per source address, short timeouts and 8 KiB of headers |
| P11 | Found by the first end-to-end run: cloud-init uses IMDSv2 tokens only on a machine it recognizes as EC2, never in a container, so an instance with `http_tokens=required` booted without user data or a key ([SP4](../../spikes/SP4-cloud-init-imds.md) had misread its own result) | The AMI adds `DataSourceNephos.py`, the Ec2 datasource with the platform name fixed to AWS, through cloud-init's `datasource_pkg_list`. cloud-init now always uses a token, as on EC2 |
| P12 | The AMI's cloud-init settings were partly ignored since 2B-1: `90-nephos.cfg` sorts before Ubuntu's `90_dpkg.cfg`, whose `datasource_list` won, so every boot probed about 20 other clouds | Renamed to `99-nephos.cfg`. The AMI build now checks the merged configuration and fails if the datasource is not exactly ours |
| P13 | cloud-init warned about two differences from an EC2 instance: no `network/interfaces/macs/` metadata and no `lsb_release` command | The service serves that tree for the ENI (without public IPs, IPv6 and security groups, which Nephos does not have yet), and the AMI installs `lsb-release` |

**Open points:**

| Open point | Resolution |
|---|---|
| Where does the code live? | `internal/network/imds` (ARCHITECTURE §13). It takes a lookup interface, so it never imports the store or a service. The VPC reconciler's engine opens listeners after the namespace converges and closes them before deleting it, including for orphans |
| Instance start gate (P2) | Opening the listener is part of `EnsureVPC`, so a VPC is `available` only when its metadata service is serving. `Ready` and the hook already require that |
| Field names | API `metadata_options` with `http_endpoint`, `http_tokens` and `http_put_response_hop_limit` (1 to 64), as in Terraform. The CLI uses one flag per field: `--http-endpoint`, `--http-tokens`, `--http-put-response-hop-limit` |
| Changing the options or user data after launch | Not in M2. They are set at launch |
| User data | `user_data` (text) or `user_data_base64`, not both; at most 16 KiB before encoding. The CLI always sends base64, so binary files work. Bytes are never changed; the CLI warns when a script starts with `#!` and has Windows line endings |
| Is user data returned by the API? | No, as in EC2's DescribeInstances. It is kept in its own table, so lists and idempotency replays never carry it, and it is deleted with the instance |
| Token errors | A missing or out-of-range TTL answers 400 and a `PUT` with `X-Forwarded-For` answers 403. An invalid token answers 401 even with `http_tokens=optional`; AWS documents 401 only for `required` |
| Token response | It repeats the TTL in `X-aws-ec2-metadata-token-ttl-seconds`, which AWS SDKs read |
| `security-groups` metadata | Absent (404) until security groups exist in M4, instead of a made-up `default` |
| `pendingTime` in the identity document | The instance's creation time. EC2 uses the latest launch, which Nephos does not record; this goes in the fidelity table |
| Instances launched before this slice | They get the defaults and no user data. cloud-init sees a new instance ID at their next boot, so it runs as a first boot once and replaces the SSH host keys |

**Tests:** handler tests for every path, a dated version, both token modes and
each error. Integration tests in the fixture appliance cover isolation between
two VPCs with the same CIDR, the hop limit from a nested namespace (blocked at
1, allowed at 2), listener replacement (P8), and a clean leak check after VPC
deletion. A smoke test launches an instance right after its VPC and checks
the user data marker, the SSH key, SSH between two instances, and the median
boot-to-sshd time of five launches.
