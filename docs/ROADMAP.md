# Nephos Roadmap

**Status:** M0 and M1 complete; M2 active (December 2026). The MVP is **v0.1.0 = milestones M0–M8**. This file is the single place that records milestone progress.

## How this roadmap works

- **Vertical slices.** Every milestone runs end to end and ends with a demo script anyone can replay. No "backend now, UI later" milestones for core features.
- **Acceptance criteria are checkboxes.** A milestone is done when every box passes in CI, or in the manual QA the box names.
- **Behavior is pinned by tests.** Network features add connectivity-matrix cases. From M7 on, learning features also ship with a lab that uses them.
- **Spikes before commitments.** M0 validates the riskiest assumptions. If a spike fails, a superseding ADR records the fallback before M1 starts.
- **Effort is in focused hours** for one experienced developer working 20+ hours a week. Ranges, not promises. MVP total ≈ **445–545 hours**, about 4.5–6 months at 25 hours a week.
- **Scope guard.** Anything not listed goes to the [backlog](#backlog). [Non-goals](VISION.md#5-non-goals) stay non-goals.

## Overview

```mermaid
flowchart LR
  M0["M0 Foundations and spikes"] --> M1["M1 Two instances ping"]
  M1 --> M2["M2 Real machines"]
  M2 --> M3["M3 Internet edge"]
  M3 --> M4["M4 Firewalls"]
  M4 --> M5["M5 NAT, probe, explain"]
  M5 --> M6["M6 Web console v1"]
  M6 --> M7["M7 Labs"]
  M7 --> M8["M8 v0.1.0 release"]
  M8 --> M9["M9 Terraform provider"]
  M8 --> M10["M10 Load balancers"]
  M8 --> M11["M11 Flow logs and counters"]
  M8 --> M12["M12 Volumes and images"]
  M8 --> M13["M13 Object storage"]
  M8 --> M14["M14 Connectivity II"]
  M8 --> M15["M15 Classrooms"]
  M8 --> M16["M16 VM appliance and microVMs"]
```

| Milestone | Theme | One-line demo | Effort (h) |
|---|---|---|---|
| **M0** | Foundations and spikes | Spike reports prove nested system containers and the routed VPC design work | 30–40 |
| **M1** | Thinnest end-to-end slice | Two instances in different subnets ping each other; reset leaves nothing behind | 45–55 |
| **M2** | Real machines | Launch with user data that installs nginx; curl it by private DNS name | 45–55 |
| **M3** | Internet edge | `ssh ubuntu@203.0.113.10` works; delete the IGW route and it stops working | 50–60 |
| **M4** | Firewalls | Security groups and NACLs block real traffic; the stateless trap reproduces | 50–60 |
| **M5** | NAT, probe, explain | `nephos explain` names the route table that breaks NAT egress | 50–60 |
| **M6** | Web console v1 | Launch a web server and see it on the live topology map, all in the browser | 70–85 |
| **M7** | Labs | Five labs pass automated tests; testers complete them unaided | 60–75 |
| **M8** | v0.1.0 release | Install to first SSH session in under 10 minutes on Linux, Windows, and macOS | 45–55 |

## Definition of done (every milestone)

- [ ] Code and tests merged; CI green.
- [ ] Docs updated. For network behavior changes, that includes the fidelity table in [ARCHITECTURE §5.5](ARCHITECTURE.md#55-aws-fidelity-and-known-deviations).
- [ ] A superseding ADR for any changed decision.
- [ ] The demo script committed as `docs/demos/M<n>.md` and replayable.
- [ ] A CHANGELOG entry.

---

## M0: Foundations and spikes

**Goal:** a repository others can contribute to, plus evidence that the riskiest assumptions hold ([RISKS](RISKS.md) T1, T2, T8, T10).

**Scope:**

- **Repository scaffold:**
  - Go module, `Makefile`, `golangci-lint`, `.editorconfig`, `.gitattributes` (LF line endings).
  - `CONTRIBUTING.md` (with DCO sign-off), `SECURITY.md`, `CODE_OF_CONDUCT.md`, issue templates. (`LICENSE` and `NOTICE` are already in place.)
- **CI skeleton:** lint, unit tests, CGO-disabled cross-builds (linux, darwin, and windows on amd64 and arm64), DCO check.
- **Development guide:** WSL2 + Docker Desktop, with the repository on the WSL ext4 filesystem; also native Linux.
- **Spikes.** Throwaway code on `spike/*` branches; reports in `docs/spikes/`:
  - **SP1, appliance + nested system container:** a privileged appliance running Podman boots an Ubuntu 24.04 system container (systemd, sshd, `userns=auto`). Measure boot-to-sshd time and idle memory for 20 instances. Validates [ADR-0003](adr/0003-appliance-container-packaging.md) and [ADR-0004](adr/0004-instances-as-system-containers.md).
  - **SP2, ENI plumbing:** an OCI `createRuntime` hook moves a veth into the instance's network namespace before PID 1 starts. The namespace is owned by the instance's user namespace, so instance root can add a firewall rule. Stop/start re-plumbs correctly. Validates [ADR-0004](adr/0004-instances-as-system-containers.md).
  - **SP3, routed VPC:** two VPC namespaces with overlapping CIDRs; proxy ARP and policy routing; an SG/NACL ruleset applied atomically; IGW 1:1 NAT to an edge namespace; Go opens a listener inside a namespace. Validates [ADR-0005](adr/0005-nephos-owned-routed-network-plane.md) and [ADR-0002](adr/0002-go-for-control-plane-and-cli.md).
  - **SP4, cloud-init:** the Ec2 datasource reads user data and an SSH key from a fake metadata service inside a namespace.

**Out of scope:** API, CLI, database.

**Demo:** the spike reports with their measurements, plus a terminal recording of SP3 showing an SG rule change blocking and then allowing traffic.

**Acceptance criteria:**

- [x] CI is green on a real (small) Go module: lint, unit tests, cross-builds for all six targets. *Verified locally and on GitHub: [CI run 35696916102](https://github.com/Amrzxk/nephos/actions/runs/35696916102) passed lint, unit and race tests, generated-code freshness, vulnerability scanning, and all six `CGO_ENABLED=0` cross-build targets.*
- [x] Reports for SP1–SP4 in `docs/spikes/`, each marking pass or fail against the validation criteria in ADR-0003, ADR-0004, and ADR-0005. *All four pass: [SP1](spikes/SP1-appliance-nested-containers.md) 19/19, [SP2](spikes/SP2-eni-plumbing-hook.md) 18/18, [SP3](spikes/SP3-routed-vpc-plane.md) 21/21, [SP4](spikes/SP4-cloud-init-imds.md) 16/16.*
- [x] All spikes pass on Ubuntu 24.04 (native Docker) **and** on Windows 10 with WSL2 and Docker Desktop, or superseding ADRs record the fallbacks. *All four pass on both platforms. Native Ubuntu validation is recorded in [Spikes run 35698867324](https://github.com/Amrzxk/nephos/actions/runs/35698867324): SP1 19/19, SP2 18/18, SP3 21/21, and SP4 16/16. No fallback or superseding ADR was needed; ADR-0004's capability wording was amended in place.*
- [x] SP1 records median boot-to-sshd time and idle memory per instance. *WSL2: median 3 977 ms (target 5 s), first boot 3 743 ms (target 10 s), ~21 MiB per instance and 450 MB for 20 on a 1.9 GiB host. Native Ubuntu: median 4 278 ms, first boot 5 614 ms, ~21 MiB per instance and 443,744,256 bytes for 20. SP1 instances have no network, so cloud-init waits out its metadata timeout; with a reachable IMDS, SP4 measures 2 735 ms on WSL2 and 3 100 ms on native Ubuntu.*

**Effort:** 30–40 h

## M1: Thinnest end-to-end slice: two instances ping

**Goal:** the whole architecture exists end to end, in its smallest form.

**M1 boundary:** one implicit `default` workspace, with the future-proof
`/v1/workspaces/default/...` API path. Users create VPCs explicitly; M1 does
not create a default VPC. Contributors build the appliance and the
`ubuntu-24.04` development AMI locally before running `nephos up`. Published
AMI images and the first-boot cloud-init path arrive in M2.

**Scope:**

- `nephos up`, `down`, `status` (fixed resource flags); appliance image v0 (`nephosd`, Podman, `nephos-hook`); local image-build instructions, startup preflight, and API token bootstrap. The full `nephos doctor` arrives in M8.
- **`nephosd`:**
  - SQLite store with migrations, and the reconcile framework.
  - OpenAPI v1 skeleton: create, list, describe, and delete for `vpcs` and `subnets`; run, list, describe, and terminate for `instances`; `/v1/health`, `/v1/version`, and `/v1/events`.
  - For these resources, implement the core ADR-0008 contract: bearer authentication (health excepted), AWS-style IDs and errors, unique names, `Idempotency-Key` on creates, paginated lists, persistent state events, and defined `--wait` success, failure, and timeout behavior.
- **Resource services:** CIDR validation, reserved addresses, IPAM, AWS-style IDs, unique names.
- **Network engine:** VPC namespaces, subnet gateway addresses, ENI veth pairs with proxy ARP and /32 routes, the local route. No security groups exist yet, so none are exposed or implied.
- **Compute engine:** Podman client; a locally built `ubuntu-24.04` development AMI; a single fixed instance type, `t3.micro`.
- `nephos console <instance> [-- command]` as the labeled, out-of-band Podman exec path. The command's network traffic still follows the VPC route.
- `nephos reset` with the leak checker, and `nephos reset --hard` as an old-container-and-volume purge followed by a fresh `nephos up`.
- An e2e test harness running in CI.

**Out of scope:** workspace creation and selection; default VPCs, `nx-edge`,
internet access, user-managed route tables, security groups, NACLs, arbitrary
tags, and broader list filters (M3); SSH, key pairs, DNS, IMDS, user data,
and the published AMI pipeline (M2); console UI (M6). The M1 `default`
workspace has no default VPC, and a soft reset leaves it empty. No absent
network rule is exposed or implied as enforced.

**Delivery slices:** keep one M1 milestone, but make each increment reviewable:

| Slice | Scope | Current status |
|---|---|---|
| 1 | Locally built appliance, startup preflight, token bootstrap, public health, and authenticated API access | Implemented and merged in [PR #3](https://github.com/Amrzxk/nephos/pull/3); native-Docker bootstrap passed in [CI run 35920433115](https://github.com/Amrzxk/nephos/actions/runs/35920433115). |
| 2 | VPC/subnet CLI and API through SQLite, reconciliation, and real namespaces | Implemented and merged in [PR #4](https://github.com/Amrzxk/nephos/pull/4); native-Docker VPC/subnet smoke passed in [CI run 36327904611](https://github.com/Amrzxk/nephos/actions/runs/36327904611). |
| 3 | Instance run, OCI hook, console, and cross-subnet ping | Implemented and merged in [PR #6](https://github.com/Amrzxk/nephos/pull/6), with fixed 512-task limits and both console modes. WSL2/Docker Desktop and native Ubuntu packet/failure evidence is recorded in the [matrix](tests/M1-connectivity-matrix.md); all native checks passed in [CI run 36973066755](https://github.com/Amrzxk/nephos/actions/runs/36973066755). [Execution plan](superpowers/plans/2026-09-27-m1-slice-3-instances-ping.md). |
| 4 | Restart recovery, reset and leak checks, native-Docker e2e CI, and Windows manual QA | Merged: 4A/4B ([PR #7](https://github.com/Amrzxk/nephos/pull/7)), hardening ([PR #8](https://github.com/Amrzxk/nephos/pull/8)), 4C soft reset ([PR #9](https://github.com/Amrzxk/nephos/pull/9)), 4D hard reset and purge ([PR #10](https://github.com/Amrzxk/nephos/pull/10)), 4E demo and `make e2e` ([PR #11](https://github.com/Amrzxk/nephos/pull/11)). Every suite and the demo pass in [main CI run 43489497067](https://github.com/Amrzxk/nephos/actions/runs/43489497067). Remaining: Windows 10 manual QA. |

Slices 1–3 provide appliance bootstrap, resource state, and real instance
connectivity. Slice 3 adds packet-level evidence beyond namespace/gateway
checks. Local 4A proves retained roots and identities across appliance restart;
native verification, reset/leak closure, and the full native/WSL2 demo still
require the rest of slice 4. The milestone acceptance
criteria below remain unchecked until that evidence exists.

**Slice-4 delivery order:** the [design](superpowers/specs/2026-10-02-m1-slice-4-recovery-reset-design.md)
and [plan](superpowers/plans/2026-10-02-m1-slice-4-recovery-reset.md) define five
increments:

1. **4A:** runtime identity/provenance and retained-root restart recovery,
   including repair of ENIs on already-running instances. In review in
   [PR #7](https://github.com/Amrzxk/nephos/pull/7).
2. **4B:** console/session and graceful shutdown lifecycle, ownership
   inventory, orphan collection, and leak-check foundations. In review in
   [PR #7](https://github.com/Amrzxk/nephos/pull/7).
3. **4C:** soft reset (`POST /v1/workspaces/default/reset`, `nephos reset`)
   through the normal delete paths, verified by the leak checker. Implemented,
   with the real-appliance smoke passing locally; in review.
4. **4D:** `nephos down --purge` and `nephos reset --hard` through validated
   Docker container/volume purge and fresh startup. Implemented, with the
   real-appliance smoke passing locally; in review.
5. **4E:** replayable demo ([docs/demos/M1.md](demos/M1.md), automated as
   `tests/m1-e2e.sh` and run by `make e2e` and CI), native Linux and WSL2/Docker Desktop QA,
   and evidence-based milestone closure.

**Reset contract (simplified on 2026-11-13,
[plan](superpowers/plans/2026-11-13-m1-slice-4cd-simplified-reset.md)).** Soft
reset refuses creates while it runs, removes instances before subnets and
VPCs through the normal delete paths, then performs exclusive orphan
collection and succeeds only when the leak check is complete and clean. It is
synchronous and idempotent: after a timeout, resources stay marked for
deletion and rerunning the reset continues. A crash-safe, resumable reset
(durable phases and fences) is deferred to M8. Events, the 24-hour
create-idempotency replay window, and kernel-index history survive soft
reset. Runtime identity checks protect retained roots; a missing root
for a previously provisioned instance is a visible failure, not a fresh AMI.
Hard reset bypasses the API and SQLite so damaged state can be purged, but
validates both Docker objects and their identity before deletion and preserves
actual CPU, memory, and task limits unless explicitly overridden. These are
planned M1 recovery and cleanup contracts; they add no M2 or M8 features.

**Demo:**

```bash
nephos up
nephos vpc create lab --cidr-block 10.0.0.0/16
nephos subnet create a --vpc lab --cidr-block 10.0.1.0/24 --availability-zone local-1a
nephos subnet create b --vpc lab --cidr-block 10.0.2.0/24 --availability-zone local-1b
nephos instance run one --subnet a --wait
nephos instance run two --subnet b --wait
nephos console one -- ping -c 3 10.0.2.4     # .4 is the first assignable address (.0-.3 are reserved)
nephos down && nephos up
nephos console one -- ping -c 3 10.0.2.4     # state and addresses survived the restart
nephos reset
```

**Acceptance criteria:**

- [x] The demo runs from locally built appliance and development AMI images as an automated e2e test on GitHub Actions `ubuntu-24.04`. Evidence: `tests/m1-e2e.sh` in [main CI run 43489497067](https://github.com/Amrzxk/nephos/actions/runs/43489497067).
- [x] The demo passes manually on Windows 10 with WSL2 and Docker Desktop. Evidence: the PowerShell (`nephos.exe`) and WSL (`bin/nephos`) passes of 2026-12-19 on commit 22e128d, recorded with full logs in [docs/demos/M1.md](demos/M1.md#windows-10-manual-qa-record).
- [x] Instances in different subnets of one VPC can reach each other. Instances in different VPCs, even with overlapping CIDRs, cannot. Evidence: `tests/instance-ping-smoke.sh` (bidirectional cross-subnet ICMP; overlapping-VPC isolation with a remote-only witness) in [main CI run 43489497067](https://github.com/Amrzxk/nephos/actions/runs/43489497067).
- [x] `nephos down && nephos up` restores VPCs, subnets, running instances, their private IPs, and a file written to an instance's root filesystem. Evidence: `tests/instance-ping-smoke.sh` and `tests/m1-e2e.sh` in [main CI run 43489497067](https://github.com/Amrzxk/nephos/actions/runs/43489497067).
- [x] `nephos reset` leaves the default workspace empty and zero Nephos kernel or Podman leaks. `nephos reset --hard` removes the old container and volume, then starts a fresh appliance with empty state. Evidence: `tests/reset-smoke.sh` in [main CI run 43489497067](https://github.com/Amrzxk/nephos/actions/runs/43489497067).
- [x] VPC or subnet CIDRs outside /16–/28, subnets outside the VPC CIDR or overlapping, and duplicate names are rejected with AWS-style error codes; reserved IPs are never allocated, and concurrent allocation never assigns the same IP twice. Evidence: `internal/service` validation, IPAM and concurrent-allocation tests and `tests/vpc-subnet-smoke.sh` in [main CI run 43489497067](https://github.com/Amrzxk/nephos/actions/runs/43489497067).
- [x] Authentication rejects absent or invalid tokens; create retries with one idempotency key return one resource; list pagination and `/v1/events` work for M1 resources; `--wait` reports terminal errors and timeouts clearly. Evidence: apiserver, service and CLI tests (bearer, idempotency, pagination, events, `--wait`) and `tests/appliance-smoke.sh` in [main CI run 43489497067](https://github.com/Amrzxk/nephos/actions/runs/43489497067).
- [x] A failed OCI hook leaves the instance `failed`, not `running`; the e2e suite verifies overlapping-VPC isolation, appliance host hygiene, and leak-free cleanup. Evidence: `tests/instance-ping-smoke.sh` (failed hook, host snapshots) and `tests/reset-smoke.sh` in [main CI run 43489497067](https://github.com/Amrzxk/nephos/actions/runs/43489497067).

**Effort:** 45–55 h is provisional; re-estimate after the M1 design is split into implementation plans.

## M2: Real machines

**Goal:** instances behave like EC2 instances you can log into and bootstrap.

**Scope:**

- Key pairs: create (the private key is returned once) and import.
- Instance lifecycle: stop, start, reboot, terminate. Terminated instances stay visible for one hour.
- Instance types `t3.nano` through `t3.medium` with enforced limits; capacity checks (`InsufficientInstanceCapacity`); running-instance quota.
- AMI pipeline: `images/amis/ubuntu-24.04` built reproducibly by CI and imported by the appliance; `ami-` IDs pinned to digests. Publishing to a registry moves to M8. Design and slices: [M2 plan](superpowers/plans/2026-11-13-m2-real-machines.md).
- Instance metadata service (IMDSv1 and IMDSv2) serving `meta-data`, `public-keys`, and `user-data`; cloud-init integration.
- VPC DNS resolver: private hostnames and upstream forwarding.
- `nephos instance console-output`.

**Demo:**

```bash
nephos key-pair create me --output-file me.pem
nephos instance run web --subnet a --key-name me --instance-type t3.small \
    --user-data file://install-nginx.sh --wait
nephos instance run client --subnet b --key-name me --wait
nephos console client -- curl -s http://ip-10-0-1-4.local-1.compute.internal
nephos instance stop web --wait && nephos instance start web --wait   # same private IP, files kept
```

**Acceptance criteria:**

- [x] cloud-init runs user data and installs the key for the default user on first boot. Median boot-to-sshd time is under 5 s from a cached image. Evidence: `tests/cloud-init-smoke.sh` (user data runs once, as root, on the first boot only; `ubuntu` accepts the key pair and nothing else; the median of five launches is 1.61 s from PID 1 to an open port 22) in [main CI run 51604727657](https://github.com/Amrzxk/nephos/actions/runs/51604727657).
- [x] SSH from one instance to another inside the VPC works with the key pair. Evidence: `tests/cloud-init-smoke.sh` (SSH as `ubuntu` from an instance in another subnet, also after stop, start and an appliance restart) in [main CI run 51604727657](https://github.com/Amrzxk/nephos/actions/runs/51604727657).
- [x] The IMDSv2 token flow works; with `http_tokens=required`, IMDSv1 requests receive 401. Evidence: `tests/cloud-init-smoke.sh` (requests with a token succeed, requests without one get 401 when tokens are required, and a disabled service answers 403) in [main CI run 51604727657](https://github.com/Amrzxk/nephos/actions/runs/51604727657).
- [x] Private DNS names resolve inside the VPC, without an internet gateway. Evidence: `tests/dns-smoke.sh` (`curl` reaches a web server in another subnet by its private DNS name, and a VPC with the same addresses resolves only its own instances). As in AWS, the VPC needs `enable_dns_hostnames`, which is off by default in [main CI run 51604727657](https://github.com/Amrzxk/nephos/actions/runs/51604727657).
- [x] Stop/start keeps the root filesystem and private IP; terminate deletes the container and releases the IP. Evidence: `tests/instance-lifecycle-smoke.sh` (a root-filesystem file, the ENI and the private IP survive stop/start and reboot, with real ICMP from another subnet before and after; terminating a stopped instance deletes its container and the next launch gets its IP) in [main CI run 50606177979](https://github.com/Amrzxk/nephos/actions/runs/50606177979).
- [x] Memory limits hold: a process exceeding the `t3.nano` limit is killed inside the instance, and the appliance is unaffected. Evidence: `tests/instance-types-smoke.sh` (a 1.5 GiB allocation in a `t3.nano` raises `oom_kill` in the instance's cgroup; the instance, its console, nephosd and the appliance keep running with the same start time, restart count and PID) in [main CI run 50497537415](https://github.com/Amrzxk/nephos/actions/runs/50497537415).
- [x] The AMI builds reproducibly in CI and is referenced by digest. Evidence: the job "The AMI builds reproducibly" (`make ami-check`: two builds without a cache give the same image ID) and `tests/ami-smoke.sh` (the `ami-` ID derives from the image digest, and instances run that image) in [main CI run 51604727657](https://github.com/Amrzxk/nephos/actions/runs/51604727657).

**Effort:** 45–55 h

## M3: Internet edge

**Goal:** the (simulated) internet exists, and every learner connection obeys its rules.

**Scope:**

- `nx-edge`: My IP (198.51.100.10), `echo.nephos.test` (198.51.100.80), real egress with MASQUERADE, and `nephos up --sealed`.
- Route tables (create, routes, associations, main route table, `blackhole` status); internet gateways (create, attach, detach); public IPs on launch; Elastic IPs (allocate, associate, release).
- A default VPC for every workspace (172.31.0.0/16 with one /20 per AZ).
- Arbitrary resource tags and broader list filters deferred from M1; keep the M1 ID, name, error, idempotency, and pagination contracts compatible with them.
- Access paths: `nephos ssh`, `nephos proxy`, `nephos ssh-config`, `nephos forward`.
- Probe engine (internal; e2e tests use it).
- Uplink MTU detection and TCP MSS clamping.

**Demo:**

```bash
nephos ssh-config --write
nephos instance run pub --subnet public-a --key-name me --associate-public-ip-address --wait
ssh -i me.pem ubuntu@203.0.113.10                     # works through ProxyCommand
nephos route delete --route-table public-rt --destination-cidr-block 0.0.0.0/0
ssh -i me.pem ubuntu@203.0.113.10                     # times out
```

**Acceptance criteria:**

- [ ] `ssh -i key.pem ubuntu@203.0.113.x` works through `nephos ssh-config` on Ubuntu, WSL2, and macOS (manual check on macOS).
- [ ] Deleting a subnet's route to the internet gateway makes new SSH attempts time out; restoring the route restores access.
- [ ] An instance in a public subnet without a public IP can't reach `echo.nephos.test`; after associating an Elastic IP, it can.
- [ ] Auto-assigned public IPs change across stop/start; Elastic IPs don't.
- [ ] Unassociated subnets follow the main route table.
- [ ] `apt update` succeeds from a public instance when the host is online, and fails in `--sealed` mode.
- [ ] Two VPCs with overlapping CIDRs both reach the internet with correct 1:1 NAT.

**Effort:** 50–60 h

## M4: Firewalls: security groups and network ACLs

**Goal:** firewall rules block and allow real traffic, exactly as AWS evaluates them.

**Scope:**

- **Security groups:** create and delete; rules for tcp, udp, icmp, and all traffic; port ranges; CIDR sources including `my-ip`; SG references; default-SG behavior; changing an instance's SGs; up to 5 per ENI.
- **Source/dest check** (anti-spoof), on by default.
- **Network ACLs:** create and delete; numbered allow/deny rules in both directions; default NACL; subnet associations.
- **`internal/semantics` catalog and the nftables renderer:** golden tests, atomic apply, rule IDs, counters.
- **Connectivity matrix e2e suite (40+ cases):** same subnet, cross subnet, cross VPC, internet in and out, stateful returns, stateless NACL returns, SG references, NACL rule order.
- `nephos debug network <vpc>`.

**Demo:**

```bash
nephos sg create web --vpc main
nephos instance modify pub --security-groups web
ssh -i me.pem ubuntu@203.0.113.10        # times out: no inbound rule
nephos sg authorize-ingress web --protocol tcp --port 22 --cidr my-ip
ssh -i me.pem ubuntu@203.0.113.10        # works
nephos nacl create strict --vpc main
nephos nacl add-rule strict --ingress --rule-number 100 --protocol tcp --port 22 --cidr my-ip --action allow
nephos nacl associate strict --subnet public-a
ssh -i me.pem ubuntu@203.0.113.10        # hangs: replies to ephemeral ports are denied
nephos nacl add-rule strict --egress --rule-number 100 --protocol tcp --port-range 1024-65535 --cidr my-ip --action allow
ssh -i me.pem ubuntu@203.0.113.10        # works
```

**Acceptance criteria:**

- [ ] The connectivity matrix (40+ cases) passes in CI; each case cites the AWS behavior it reproduces.
- [ ] 100 consecutive rule updates during a continuous probe never briefly allow a denied flow.
- [ ] Same-subnet traffic is subject to security groups (verified with counters).
- [ ] NACLs don't filter VPC DNS or instance metadata traffic.
- [ ] A simulated nftables failure puts the VPC in `failed` with a clear reason. Nothing claims to be enforced.
- [ ] Golden tests cover every rule type the renderer emits.

**Effort:** 50–60 h

## M5: NAT gateways, probe, and explain

**Goal:** private subnets get internet egress, and learners can ask Nephos *why* traffic fails.

**Scope:**

- **NAT gateways:** create (an Elastic IP is required), `pending` → `available` states, delete. Routes that pointed at a deleted gateway become `blackhole`.
- **Routes to network interfaces** and a source/dest check toggle (stretch goal; enables the future `nat-instance` lab).
- **`nephos probe`:** CLI and API.
- **`nephos explain`:** static analysis of forward and return paths, with fix suggestions ([ARCHITECTURE §8](ARCHITECTURE.md#8-probe-and-explain)).
- **Differential test:** `explain` must agree with `probe` across the whole connectivity matrix plus the NAT cases.

**Demo:**

```bash
nephos natgw create main-nat --subnet public-a --elastic-ip nat-eip --wait
nephos route create --route-table private-rt --destination-cidr-block 0.0.0.0/0 --nat-gateway main-nat
nephos probe --from app-1 --to internet --port tcp/443        # reachable
nephos route delete --route-table public-rt --destination-cidr-block 0.0.0.0/0
nephos probe --from app-1 --to internet --port tcp/443        # timeout
nephos explain --from app-1 --to internet --port tcp/443
# BLOCKED at route table public-rt: subnet public-a (where NAT gateway main-nat lives)
# has no route to an internet gateway.
```

**Acceptance criteria:**

- [ ] Private instances reach `echo.nephos.test` through a NAT gateway, and the edge sees the NAT gateway's Elastic IP as the source.
- [ ] A NAT gateway in a private subnet provides no egress, and `explain` names that subnet's route table as the cause.
- [ ] Deleting a NAT gateway turns dependent routes into `blackhole`.
- [ ] `explain` and `probe` agree on 100% of matrix cases (differential test in CI).
- [ ] For SG, NACL, route, internet gateway, public IP, and NAT failures, `explain` names the component, its ID, the rule number where relevant, and a runnable fix.

**Effort:** 50–60 h

## M6: Web console v1

**Goal:** a beginner can do everything the MVP offers from the browser, and see it on the live map.

**Scope:**

- **Shell and login:** console shell; `nephos open` launches the browser with a one-time login link.
- **Resources:** list and detail pages for every MVP resource, and create wizards for VPCs, subnets, internet gateways, route tables and routes, security groups and rules, NACLs and rules, Elastic IPs, NAT gateways, key pairs, and instances.
- **Live topology:** VPC ⊃ AZ ⊃ subnet ⊃ instances, plus gateways, with status icons and server-sent-event updates.
- **Explain overlay:** pick a source, destination, and port on the map to see the path, each hop, and the blocking rule.
- **Browser access:** serial console and Instance Connect terminals; HTTP preview through the edge.
- **Hardening:** Host allowlist, Origin checks, CSRF protection.
- **Tests:** Playwright smoke tests in CI.

**Demo:** from a fresh workspace, launch a web server with the launch wizard, add an HTTP rule, open the preview, and watch the topology update. Then remove the internet gateway route and use the explain overlay to find the break.

**Acceptance criteria:**

- [ ] At least one person who isn't the maintainer launches a web server and views its page using only the browser (recorded usability session).
- [ ] The topology reflects CLI changes within 1 second, and renders 5 VPCs and 50 instances without jank.
- [ ] The explain overlay and `nephos explain` report the same result for the same flow.
- [ ] Tests cover the Host allowlist, Origin checks, and CSRF protection.
- [ ] The Playwright suite is green; keyboard navigation works; status is never shown by color alone.

**Effort:** 70–85 h

## M7: Lab engine and the first five labs

**Goal:** guided scenarios with automatic, behavior-based verification ([LABS.md](LABS.md)).

**Scope:**

- **Engine:**
  - Schema `v1alpha1` (JSON Schema), loader, and `nephos lab validate`.
  - CEL environment and helpers; check types `probe`, `assert`, `exec`, `script`, `all`, `any`, `not`.
  - Faults with seeded variants; action executor.
  - Runner with automatic checks; progress store.
- **Interfaces:** `nephos lab …` commands and the console lab panel.
- **Testing:** the `nephos lab test` harness, wired into CI.
- **Content:** labs `first-instance`, `custom-vpc`, `nat-troubleshooting`, `stateless-trap`, and `capstone-two-tier`.

**Demo:** `nephos lab start nat-troubleshooting`, diagnose with `nephos explain`, fix, and watch the lab complete automatically and show its debrief.

**Acceptance criteria:**

- [ ] All five labs pass `nephos lab validate` and `nephos lab test` (every fault variant) in CI.
- [ ] Two testers who didn't write the labs complete labs 1–3 using only the lab text and the console. Median times are recorded against the estimates.
- [ ] For each lab, a scripted "cheat" solution (for example, giving `app-1` a public IP) fails the lab.
- [ ] Automatic checking completes a lab within 10 seconds of the fixing change.

**Effort:** 60–75 h

## M8: v0.1.0, the MVP release

**Goal:** anyone can install Nephos in minutes, use it safely, and reset it reliably.

**Scope:**

- **Install:** an install script published with each GitHub release (Linux, macOS, WSL); Windows CLI binaries; a Homebrew tap (stretch goal).
- **Release engineering:**
  - CLI binaries built with GoReleaser.
  - Multi-arch appliance and AMI images on GHCR, signed with cosign; Nephos pulls and caches the published AMI by digest (deferred from M2).
  - SBOMs and a third-party license report.
- **Operations:** a complete `nephos doctor`; default quotas and capacity; resource flags on `nephos up`.
- **Reliability:**
  - Crash-safe soft reset that resumes from durable phases after a daemon restart (deferred from M1 slice 4C).
  - Chaos test: 50 runs of `SIGKILL` during operations.
  - Leak test: 100 randomized create/delete cycles followed by reset.
  - 24-hour soak test.
- **Documentation:**
  - Quickstart and troubleshooting guide.
  - Concepts guide mapping each AWS concept to Nephos, and a published fidelity and deviations table.
  - Generated CLI reference.
  - Threat model.
- **Fidelity replay:** run the key connectivity scenarios once on real AWS with Terraform (a few dollars, destroyed immediately), then fix or document every difference ([RISKS](RISKS.md) T3).

**Demo:** the quickstart video: install, `nephos up`, launch an instance, SSH in, start lab 1.

**Acceptance criteria:**

- [ ] On a fresh Ubuntu 24.04 VM, going from install to the first SSH session takes under 10 minutes, excluding downloads.
- [ ] The same quickstart passes on Windows (WSL2 + Docker Desktop) and on macOS (Docker Desktop or OrbStack).
- [ ] Chaos and leak tests pass nightly for 7 consecutive days.
- [ ] Release images are signed; the SBOM and license report are attached to the release.
- [ ] The real-AWS fidelity replay has run against the current connectivity matrix, and every difference is either fixed or recorded in the deviations table.
- [ ] Every [RISKS](RISKS.md) item marked for v0.1 has its mitigation in place.
- [ ] The documentation site is live with quickstart, concepts, labs, and CLI reference.

**Effort:** 45–55 h

---

## After the MVP

Order after v0.1 depends on user feedback. M9 comes first by decision. Each milestone starts with an ADR for its open design questions ([ARCHITECTURE §14](ARCHITECTURE.md#14-post-mvp-architecture-notes)).

| Milestone | Scope | Headline acceptance criterion | Effort (h) |
|---|---|---|---|
| **M9: Terraform provider** | `terraform-provider-nephos` with resources for every MVP type and data sources for AMIs and AZs; acceptance tests against an appliance; published to the Terraform and OpenTofu registries; labs accept Terraform solutions; `terraform-rebuild` lab | Lab 5's reference design written in HCL applies and destroys cleanly 10 times in a row, and differs from the AWS-provider version mainly in resource prefixes | 40–60 |
| **M10: Load balancers** | Application-style load balancers (HTTP listeners, path and host rules, target groups, health checks) and network-style ones (TCP) using HAProxy; internet-facing and internal; DNS names; security groups on load balancers; `load-balanced-web` lab | A failing health check removes a target within its configured thresholds, and the lab passes `lab test` | 60–80 |
| **M11: Flow logs and counters** | VPC flow logs, rule hit counters, console flow viewer, live traces in `explain`; `flow-logs-detective` lab | Every dropped probe in the matrix appears in flow logs with the responsible rule ID | 40–50 |
| **M12: Volumes and images** | Volumes (create, attach, detach), snapshots, create AMI from instance; `attach-a-volume` lab | Data on an attached volume survives stop/start and detaching to another instance | 50–70 |
| **M13: Object storage** | ADR choosing SeaweedFS or Garage; buckets, simplified policies, S3-compatible data endpoint, VPC gateway endpoints; `private-bucket-access` lab | A private instance reads from a bucket through a gateway endpoint without NAT | 50–70 |
| **M14: Connectivity II** | VPC peering (non-transitive), private DNS zones, DHCP option sets, IPv6 dual stack; `peering-is-not-transitive` lab | Transitive traffic across two peerings is blocked, and `explain` says why | 50–70 |
| **M15: Classrooms** | Lab catalogs from Git (signed), instructor mode, multi-user authentication, per-student workspaces and quotas, progress export; a new security ADR first | An instructor runs a 20-student session on one server without cross-student access | 80+ |
| **M16: VM appliance and microVMs** | VM delivery (Lima, WSL2, QEMU/KVM) with `nephos up --driver vm`; a microVM `compute.Runtime` (Firecracker or Cloud Hypervisor) on KVM hosts | The MVP labs pass unchanged on the microVM backend | 80+ |

## Backlog

Unscheduled ideas, each needing a learning scenario before it's scheduled:

- Auto Scaling groups and launch templates
- CloudWatch-style metrics and alarms
- Fault injection ("AZ outage", "instance retirement")
- Site-to-site VPN simulated with WireGuard
- Transit gateways
- Instance status checks
- Session Manager-style agent access
- Gateway route tables (ingress routing through middleboxes)
- Additional AMIs beyond Ubuntu 24.04 (Amazon Linux 2023, Debian)
