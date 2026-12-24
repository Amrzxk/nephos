# Changelog

All notable changes to Nephos are recorded here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
Nephos aims to follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html)
from v0.1.0 onward. Until then, `/v1` of the API may change incompatibly
([ADR-0008](docs/adr/0008-rest-openapi-api-not-aws-compatible.md)).

Each entry names the milestone it belongs to; see [docs/ROADMAP.md](docs/ROADMAP.md).

## [Unreleased]

### Added

- **M2 — the AMI builds reproducibly (slice 2D).** Its base image is pinned by
  digest and its packages to a dated snapshot of the Ubuntu archive. CI builds
  it twice without a cache and fails if the images differ (`make ami-check`).
- **M2 — VPC DNS (slice 2C).** Every VPC has a DNS resolver at 169.254.169.253
  and at its range plus two. Instances use it by default, and it needs no
  internet gateway. `ip-10-0-1-4.local-1.compute.internal` and its reverse
  resolve inside the VPC once `enable_dns_hostnames` is on; it is off by
  default, as in AWS. `vpc create --enable-dns-hostnames` and the new
  `vpc modify` (API `PATCH /vpcs/{id}`) set it and `enable_dns_support`, and a
  change applies to the next query. Other names go to the appliance's own
  resolvers, except names of private machines, which never leave it. An
  instance's `/etc/hosts` no longer lists the container host. Instances
  launched before this slice keep an empty `/etc/resolv.conf`.
  `tests/dns-smoke.sh` proves this end to end.
- **M2 — instance metadata, user data and SSH (slice 2B-3).** Every VPC serves
  EC2's metadata service at 169.254.169.254, with IMDSv1 and IMDSv2.
  `instance run --user-data` (text or `file://`, at most 16 KiB; API
  `user_data` or `user_data_base64`) runs a script or cloud-config on first
  boot, and `--key-name` now authorizes the key for `ubuntu`, so SSH works
  between instances. `--http-tokens required`, `--http-endpoint disabled` and
  `--http-put-response-hop-limit` (API `metadata_options`, Terraform's names)
  behave as in EC2: 401 without a token, 403 when disabled, and a token
  response that cannot travel further than its hop limit. An instance starts
  only once its VPC's metadata service answers. User data is never returned by
  the API and is deleted with the instance. A VPC may no longer overlap
  169.254.0.0/16 (`InvalidVpc.Range`). `tests/cloud-init-smoke.sh` proves this
  end to end; the median boot-to-sshd time of five launches was 1.2 s locally
  against a 5 s limit.
- **M2 — key pairs (slice 2B-2).** `nephos key-pair create|import|list|
  describe|delete` and `/key-pairs`. Create makes an ed25519 key and returns
  the private key once; Nephos never stores it, so this call alone takes no
  `Idempotency-Key` ([ADR-0012](docs/adr/0012-key-pair-creation-is-not-idempotent.md)).
  The CLI saves it to a new owner-only file (`--output-file`) and never
  overwrites one. Import takes an OpenSSH ed25519 or RSA public key
  (`--public-key file://…`). Fingerprints match EC2's; duplicates answer
  `InvalidKeyPair.Duplicate`. `instance run --key-name` (API `key_name`)
  copies the public key onto the instance, so deleting the key pair never
  affects it. `nephos reset` also deletes key pairs.
  `tests/key-pair-smoke.sh` proves this, including that the private key is
  nowhere on the data volume.
- **M2 — the built-in AMI (slice 2B-1).** `images/amis/ubuntu-24.04` replaces
  the M1 development AMI. It adds sshd (key-only, per-instance host keys
  generated at first boot, no socket activation) and cloud-init configured for
  the Nephos metadata service, with SP4's container fixes. `make ami` (alias
  `dev-ami`) writes the archive and `dist/amis.json`; the appliance imports
  it by image ID, which also fixes a kept volume never loading a rebuilt AMI,
  and registers it as `ami-` plus 17 hex characters of the ID. `nephos ami
  list|describe` and `GET /amis` show AMIs; `instance run --ami` (API `ami`,
  Terraform's name) takes a name or ID and defaults to `ubuntu-24.04`, and
  unknown AMIs answer `InvalidAMIID.NotFound`. Instances run their AMI by
  image ID and get an EC2-style hostname (`ip-10-0-1-4`). M1 instances with a
  root keep it and show no AMI. `tests/ami-smoke.sh` proves all of this.
- **M2 — two acceptance criteria met.** "Stop/start keeps the root
  filesystem and private IP" and "Memory limits hold" are ticked in the
  roadmap against main CI runs of the lifecycle and instance-type smokes.
- **M2 — terminated instances stay visible, and console output (slice 2A-3).**
  A terminated instance is listed and described for one hour, as in AWS,
  with its name, type and `terminated` state but no subnet, private IP or
  ENI; its name and address are free at once, and `nephos reset` clears the
  records. Terminating it again succeeds unchanged; stop, start and reboot
  answer `IncorrectInstanceState`. Name lookups prefer a live instance.
  `nephos instance console-output` (and `GET …/console-output`) returns the
  most recent 64 KiB of the instance console: instances now get a console TTY,
  so systemd's boot messages are captured, in a log capped at 1 MiB.
  Instances created before this release have no console output. With a
  console TTY, Podman reports a repeated hook failure only as "no logs from
  conmon"; the instance keeps the hook's own reason from the first attempt
  (the hook still runs and refuses every attempt).
- **M2 — stop, start and reboot (slice 2A-2).** `nephos instance stop|start|
  reboot` (and `POST …/instances/{id}/stop|start|reboot`) follow EC2's
  states. Stop shuts systemd down cleanly and keeps the root filesystem, ENI
  and private IP; a stopped instance holds no capacity and stays stopped
  across an appliance restart. Start reuses the same root and address and is
  capacity-checked. Reboot keeps the state `running` and is a clean stop plus
  an admitted start, so per-boot `/run` is fresh. Actions in the wrong state
  fail with `IncorrectInstanceState` (409). `nephos console` now prints the
  API's reason when the console is refused. `tests/instance-lifecycle-smoke.sh`
  proves all of this with real ICMP from another subnet.
- **M2 — instance types, capacity and quota (slice 2A-1).** `nephos instance
  run --instance-type` (and `instance_type` in the API) chooses `t3.nano`,
  `t3.micro` (the default), `t3.small` or `t3.medium`. Each is a real cgroup
  limit: the type's memory with no swap, a 2-vCPU CPU quota and a task limit
  scaled to memory. Instance memory limits may total 4× the appliance's
  memory; beyond that a launch fails with `InsufficientInstanceCapacity`
  (503, not retried by the CLI), and more than 20 instances fail with
  `InstanceLimitExceeded`. nephosd runs with a lowered OOM score.
  `tests/instance-types-smoke.sh` proves a process over the `t3.nano` limit
  is OOM-killed inside the instance while the instance and appliance stay up.
- **M1 complete.** The demo in `docs/demos/M1.md` passed on Windows 10 with
  WSL2 and Docker Desktop from both PowerShell (`nephos.exe`) and WSL
  (`bin/nephos`); the logs are kept in `docs/demos/M1-windows-qa/`. All eight
  M1 acceptance criteria are now ticked.
- **M1 — replayable demo and `make e2e` (slice 4E).** `docs/demos/M1.md` is
  the manual demo and the Windows 10 QA record; `tests/m1-e2e.sh` replays it
  with assertions (cross-subnet ping, restart keeping IPs and a root-filesystem
  file, clean reset). `make e2e` runs every real-appliance suite in the same
  order as the native-Docker CI job, which now ends with the demo; a contract
  test keeps the two lists identical.
- **M1 — hard reset and purge (slice 4D).** `nephos down --purge` removes
  the appliance container and its `nephos-data` volume; `nephos reset --hard`
  does the same and starts a fresh appliance with the old limits unless new
  ones are passed. Both refuse objects without the Nephos ownership label,
  remove the container by its inspected ID, recheck the volume's creation
  time, delete the host credential file, and ask for confirmation (or
  `--yes`).
- **M1 — soft reset (slice 4C).** `nephos reset [--timeout]` and
  `POST /v1/workspaces/default/reset` terminate every instance, then delete
  every subnet and VPC, then run exclusive orphan collection and the leak
  checker. The call succeeds only when the check is complete and clean
  (`409 LeakDetected` otherwise, `504 ResetTimeout` when time runs out;
  rerunning continues). Creates return `409 ResetInProgress` during a reset.
  `tests/reset-smoke.sh` runs in native CI.
- **M1 — hardening before reset.** `make test-integration` runs every
  `integration`-tagged package inside a throwaway privileged appliance, and the
  native-Docker CI job now runs it on every pull request. `make dev-up`
  rebuilds and restarts a Nephos-owned appliance on the new image. `make ci`
  now matches CI (generated-code, tidiness and a pinned `govulncheck`). A
  portability job runs the CLI's unit tests on Windows and macOS runners.
  Dependabot watches Go modules, actions and base images. `CLAUDE.md`
  imports `AGENTS.md`, and AGENTS.md no longer carries a progress log.
- **M1 — `degraded` health and session limits.** `/v1/health` reports
  `degraded` (HTTP 200) while reconciliation retries transient failures, and
  `nephos status` shows it. Console sessions (16) and event streams (32) are
  capped, with `429 RequestLimitExceeded` beyond the limit.
- **M1 — runtime inventory and namespace ownership foundations (slice 4B
  Tasks 4–5; local branch implementation).** Broad all-container list/inspect retains malformed
  Nephos candidates and rejects incomplete inspection. The runtime-only
  collector preserves desired owners with empty or stale cached IDs and
  prevalidates all candidates before removing owned rowless roots. Namespace
  operations reject root/cross-VPC aliases, symlinks and non-network NSFS
  mounts. Unit and isolated-appliance evidence is recorded in the
  [ownership/lifetime checkpoint](docs/tests/M1-slice4b-ownership-leak-local-verification.md).
  Consistent SQLite snapshots and exclusive startup/resync GC remove strictly
  proven runtime/ENI orphans children-first, preserving desired/foreign objects.
  Non-destructive complete/clean results require actual exclusive authority,
  empty desired resources and joined FD/socket/worker/effect lifetimes. Real
  external FD/socket-only witnesses pin the observation limits; owned kernel
  children are cleaned before namespace unlink. Reset and native platform QA
  remain pending. Published for review in
  [PR #7](https://github.com/Amrzxk/nephos/pull/7).
- **M1 — lifecycle foundations (slice 4B Task 3; branch implementation).**
  Daemon-owned effect/verified-hook-child leases and console references drain
  before nested stop. Real PTY/non-PTY cleanup includes session-scoped exec
  supervisors with pinned identity and reaping proof, preserving remote exit
  codes and trailing output. Shared shutdown budgets are 25 seconds for the
  daemon, 15 within that for nested stop, and 35 for Docker. Systemic runtime
  inspection and uncertain submitted mutation/cleanup fail closed. Local
  unit/race/cross-build, privileged lifecycle/adapter/hook tests and independent
  review are recorded in the [checkpoint](docs/tests/M1-slice4b-lifecycle-local-verification.md).
  Tasks 4–5 add ownership/GC/leak foundations below this published checkpoint;
  reset and full M1 closure remain pending. This implementation (`1e8abe3`) is published on
  `codex/m1-slice4-native`, not merged; native Ubuntu CI remains pending.
- **M1 — retained-root recovery (slice 4A; local implementation).**
  Runtime operations bind the expected workspace/instance and full container
  ID; discovery carries creation provenance. Generation/old-ID/deletion CAS
  repairs runtime caches without deleting rediscovered roots. Schema 5 adds
  monotonic provisioning history, committed with the first running event;
  missing provisioned roots fail visibly instead of booting a fresh AMI.
  Private runroot, libpod and crun state are refreshed only on whole-appliance
  startup, preserving graphroot. Running reconciliation verifies/repairs ENIs
  in pinned instance namespaces; healthy observation preserves carrier state
  and source-check counters. Local WSL2/Docker smoke proves four retained
  markers/identities and real ping after restart and ENI drift repair. See the
  [4A checkpoint](docs/tests/M1-slice4a-local-verification.md); native CI,
  merge, reset and M1 closure remain pending. 4A is published through
  `6c696ce` on `codex/m1-slice4-native`.
- **M1 — recovery and reset planning (fourth delivery slice).**
  A [design](docs/superpowers/specs/2026-10-02-m1-slice-4-recovery-reset-design.md)
  and [implementation plan](docs/superpowers/plans/2026-10-02-m1-slice-4-recovery-reset.md)
  approved for native execution cover retained-root restart recovery, runtime ownership,
  lifecycle and leak checks, durable SQLite soft-reset continuation, validated
  hard purge, and replayable demo/e2e and platform closure. The roadmap orders
  delivery as 4A through 4E, with independent boundary reviews. Written-plan
  approval is recorded on 2026-10-02; no slice-4 behavior or acceptance completion is
  claimed by this documentation change.
- **M1 — appliance bootstrap (first delivery slice).** Local Ubuntu 24.04
  development AMI and Debian/Podman appliance image builds, fail-closed
  cgroup/network preflight, public health and authenticated version endpoints,
  Docker Engine-backed `nephos up`/`down`/`status`, persistent token
  bootstrap, and native-Docker and CLI smoke tests.
- **M1 — VPC/subnet resource path (second delivery slice).** A pure-Go SQLite
  store with migrations, transactional idempotent create/delete and durable
  events; generated OpenAPI server/client contracts; authenticated,
  paginated VPC/subnet API and CLI commands; level-triggered reconciliation;
  isolated VPC namespaces and subnet base+1 gateways. Native-Docker CI now
  exercises overlapping VPC topology, VPC/subnet restart persistence, and
  host-network hygiene. Its topology smoke does not prove instance packets
  or retained root files; slice 3 adds packet evidence below.
- **M1 — instances and real packets (third delivery slice).**
  Transactional ENI/IP allocation, generation-aware instance reconciliation,
  private fail-closed createRuntime plumbing before PID 1, routed veth ENIs
  and anti-spoof rules; fixed `t3.micro` limits of 2 vCPU, 1 GiB and 512 tasks.
  Authenticated instance CRUD and CLI commands, interactive PTY and exact-argv
  command consoles with separate byte streams, stdin EOF, resize, cleanup and
  real exit status. Local Docker smoke proves cross-subnet ICMP,
  overlapping-VPC isolation, spoof drops, hook failure and task refusal;
  the native Ubuntu job also passes, including host nftables hygiene, in
  [CI run 36973066755](https://github.com/Amrzxk/nephos/actions/runs/36973066755).
- **M0 — repository scaffold.** Go module pinned to go1.27.1, the `nephos`,
  `nephosd`, and `nephos-hook` binaries, `internal/version` with linker-injected
  build identity, and a `Makefile` covering build, test, lint, and the
  cross-build matrix.
- **M0 — linting that enforces the conventions.** `.golangci.yml` mechanises the
  rules in `AGENTS.md`: `fmt.Print*` and `context.Background()` are banned
  outside `cmd/` and tests, and `depguard` encodes the
  [ARCHITECTURE §13](docs/ARCHITECTURE.md#13-repository-structure) layering and
  the purity of `explain`, `semantics`, and the firewall renderer.
- **M0 — CI skeleton.** Lint, unit and race-detector tests, generated-code
  freshness, a `govulncheck` scan, cross-builds for linux, darwin, and windows
  on amd64 and arm64, and a DCO sign-off check.
- **M0 — contributor documentation.** `CONTRIBUTING.md`, `SECURITY.md`,
  `CODE_OF_CONDUCT.md`, issue and pull request templates including a fidelity-bug
  form, and `docs/DEVELOPMENT.md`.

- **M0 — spikes SP1–SP4, all passing.** Throwaway harnesses under `spikes/`,
  with their reports in [docs/spikes/](docs/spikes/) and a replayable demo in
  [docs/demos/M0.md](docs/demos/M0.md).
  - [SP1](docs/spikes/SP1-appliance-nested-containers.md) (19/19): a privileged
    appliance runs nested Podman system containers. Median boot-to-sshd 3 977 ms
    against a 5 s target (2 735 ms in SP4, where the IMDS is reachable), and 20
    idle instances in 450 MB on a 1.9 GiB host.
  - [SP2](docs/spikes/SP2-eni-plumbing-hook.md) (18/18): an OCI `createRuntime`
    hook wires `eth0` before PID 1, and an instance that cannot be plumbed
    refuses to start.
  - [SP3](docs/spikes/SP3-routed-vpc-plane.md) (21/21): the routed VPC plane
    reproduces same-subnet security groups, the stateless network ACL trap, and
    overlapping CIDRs; 100 atomic ruleset replacements leaked zero packets.
  - [SP4](docs/spikes/SP4-cloud-init-imds.md) (16/16): stock cloud-init accepts a
    Nephos metadata service, including the IMDSv2 token flow.


### Changed

- **Tests — smoke suites explain unexpected exits.** Every `tests/*.sh`
  suite sources `tests/lib/unexpected-error.sh`, whose ERR trap prints
  `<suite>: FAIL unexpected error (exit N) at line L: <command>`, with the
  function call chain and pipeline statuses, when `set -e` stops it outside
  `fail`; the EXIT cleanup and evidence retention are unchanged. The
  instance-types and lifecycle smokes keep console stderr in
  `console.stderr` in their evidence directory and print its tail on
  failure, instead of discarding it.
- **API — `subnet_id`, `private_ip` and `eni_id` are optional on
  instances** (M2 slice 2A-3). They are absent once an instance is
  terminated, because its ENI and address are released. Generated Go clients
  now use `*string` for them. `/v1` may change incompatibly before 1.0
  (ADR-0008).
- **Build — Go dependency refresh.** `modernc.org/sqlite` 1.64,
  `golang.org/x/sys` 0.51, `golang.org/x/term` 0.49, `kin-openapi` 0.154,
  the Moby API 1.57.1 and client 0.6.4, `coder/websocket` 1.8.16, and
  `oapi-codegen` 2.9.0 with its runtime 1.10.0. The generated API code
  changes only in style.
- **M1 — planning clarified.** The first runnable slice uses one implicit
  workspace, explicit VPCs, locally built images, and the core API contract.
  Its roadmap now names reviewable delivery slices and tests for persistence,
  failure handling, authentication, host hygiene, and reset. Default VPCs,
  arbitrary tags, and broader list filters are assigned to M3.
- **M0 — native-Docker validation complete.** All four spikes pass on the
  Ubuntu 24.04 native-Docker runner as well as on WSL2 with Docker Desktop
  ([run 35698867324](https://github.com/Amrzxk/nephos/actions/runs/35698867324)).
  SP3's atomic-replacement check now runs until it has both 100 replacements
  and 50 completed probe attempts (bounded at 1,000 replacements), so fast
  hosts cannot fail solely because they undersample the replacement window.
  The threshold behavior has a deterministic unit test.
- **ADR-0004** now reads "default capabilities **plus `CAP_NET_ADMIN`**". The
  original wording contradicted the same ADR's R3 and validation 4, which
  require instance root to be able to run `ufw` in its own network namespace.
  Amended in place rather than superseded, because no decision changed — only
  the text. ADR-0003 and ADR-0005 record their validation results.

### Fixed

- **M2 — every instance has its own machine ID.** All instances shared the
  `/etc/machine-id` baked into the AMI, so software that identifies a machine
  by it could not tell them apart. systemd now creates it on first boot, and it
  survives stop and start. Instances launched from an older AMI keep the shared
  one.
- **M2 — an instance keeps its SSH host keys.** An instance that was booting
  while the appliance stopped could lose the metadata service, take itself for
  a new instance and replace its host keys. cloud-init now trusts the identity
  on the instance's own disk after the first boot. Instances launched from an
  older AMI keep the old behavior.
- **M2 — blocking the metadata address no longer isolates an instance.** The
  VPC router sent ARP requests from whichever of its addresses came first,
  often 169.254.169.254. An instance with an `unreachable` or `blackhole` route
  for that address ignored them and lost all inbound traffic. The router now
  asks as a subnet gateway.
- **M2 — terminating an instance on a busy machine no longer shows a passing
  failure.** The kernel removes a deleted container's network interface in the
  background; when it won that race, the instance was marked `failed` with "no
  such device" until the retry.
- **M1 — closing a console session no longer reports a changed supervisor.**
  Under load, 1–2% of closes looked at the session's helper process just as it
  exited or became the OCI runtime, and failed with "supervisor changed
  identity while pinning", sometimes before the session was removed. An unclear
  look is now repeated within the same 2-second limit; a process that stays
  unclear is still an error.
- **M1 — reconcilers no longer stop the daemon on transient errors.** A
  SQLite busy timeout or failed query is retried with backoff for that one
  resource, and the rest of the sweep continues. Only broken invariants stop
  the daemon.
- **M1 — readiness means the startup sweeps actually ran.** A sweep refused by
  the effect gate is retried before `ready` is reported.
- **M1 — instances launch as soon as their VPC converges.** They no longer
  wait up to 60 seconds for the next resync.
- **M1 — periodic orphan collection never blocks consoles.** It runs only
  when the workspace is idle. Before, while it waited, new consoles and
  reconciles were refused for up to 5 seconds every minute.
- **M1 — native Windows CLI.** Credentials are protected with an owner-only
  ACL on Windows instead of Unix mode bits, which Windows does not have, so
  `nephos.exe up` and API commands no longer reject their own credential
  file. The CLI also follows the active Docker context (Colima, OrbStack,
  Docker Desktop for Linux), and Ctrl-C cancels `nephos up`, `down` and
  `status`.
- **Security — Go 1.27.5 and OpenTelemetry 1.47.** The toolchain moves
  from 1.27.4 to 1.27.5 for standard-library fixes in `net/http`, HTTP/2
  and `encoding/json` (GO-2026-7052, -7051, -7049, -7038). The indirect
  `go.opentelemetry.io/otel` modules move from 1.41.0 to 1.47.0
  (GO-2026-6974).
- **Security — Go 1.27.4.** The toolchain moves from 1.27.1 to 1.27.4 for
  standard-library fixes in `net/http`, HTTP/2 and `crypto/x509`.
- **Build — the appliance binaries report their version and build date**, and
  the Docker build context no longer uploads `dist/` cross-build output.

- **M1 — interrupted console backpressure.** Local stdout/stderr pipe and
  terminal writes now observe cancellation and a bounded write deadline, so
  a stalled consumer cannot strand session workers or leave the terminal raw.
  Linux regressions use actual pipes and terminal settings; regular-file
  output keeps its original offset/append semantics. Slice-3 plan/spec status
  and the WebSocket dependency reference now match the implemented branch.

- **M1 — daemon test connection cleanup.** Readiness/shutdown tests now own
  their HTTP transports, consume responses, and close unused connections
  before canceling the daemon. This removes an intermittent CI shutdown
  timeout caused by a speculative connection with no request, without
  relaxing readiness assertions or changing product shutdown behavior.

### Notes

- M1 slices 1 and 2 are implemented and merged in PRs #3 and #4, establishing
  appliance bootstrap and VPC/subnet state and topology. Slice 3 is implemented
  and merged in [PR #6](https://github.com/Amrzxk/nephos/pull/6), with local and
  native Docker CI evidence. Full instance restart recovery, reset and leak
  closure remain in slice 4, whose
  [design](docs/superpowers/specs/2026-10-02-m1-slice-4-recovery-reset-design.md)
  and [plan](docs/superpowers/plans/2026-10-02-m1-slice-4-recovery-reset.md)
  are approved for native execution. 4A is implemented and independently
  reviewed locally and published on the dedicated branch. Task 3 lifecycle
  is implemented/reviewed locally and published on the same branch; Tasks
  4–5 ownership/GC/lifetime proof are implemented locally, not published.
  4C–4E, merge and native CI remain outstanding. See the
  [4A checkpoint](docs/tests/M1-slice4a-local-verification.md) and
  [lifecycle checkpoint](docs/tests/M1-slice4b-lifecycle-local-verification.md).
  The milestone is not complete
  ([roadmap](docs/ROADMAP.md#m1-thinnest-end-to-end-slice-two-instances-ping)).
- The spikes carry six findings into M1 and M2: nested cgroup v2 controllers must
  be delegated (and the appliance must fail closed if they cannot be),
  `CAP_NET_ADMIN` must be added explicitly, AMIs need `APT::Sandbox::User "root"`
  under `userns=auto`, sshd host keys must be generated by an `ExecStartPre` that
  resets the list first, the IMDS must serve dated API versions rather than only
  `/latest`, and `ds-identify` must be forced on or cloud-init disables itself
  inside a container.

[Unreleased]: https://github.com/Amrzxk/nephos/commits/main
