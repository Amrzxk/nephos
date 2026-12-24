# Nephos Architecture

**Status:** proposed design (planning, September 2026). Decisions are referenced as ADR-NNNN; the [ADRs](adr/README.md) record the reasoning and the alternatives that were rejected.

## Contents

1. [Goals and non-goals](#1-goals-and-non-goals)
2. [System overview](#2-system-overview)
3. [Components](#3-components)
4. [Runtime layout inside the appliance](#4-runtime-layout-inside-the-appliance)
5. [Network data plane](#5-network-data-plane)
6. [API, CLI, and naming conventions](#6-api-cli-and-naming-conventions)
7. [State, reconciliation, and reset](#7-state-reconciliation-and-reset)
8. [Probe and explain](#8-probe-and-explain)
9. [Security model](#9-security-model)
10. [Observability and debugging](#10-observability-and-debugging)
11. [Testing strategy](#11-testing-strategy)
12. [Platform support](#12-platform-support)
13. [Repository structure](#13-repository-structure)
14. [Post-MVP architecture notes](#14-post-mvp-architecture-notes)

---

## 1. Goals and non-goals

| ID | Goal | What it means for the architecture |
|---|---|---|
| G1 | **Real behavior** | Network rules are enforced on real packets; instances are real Linux systems. |
| G2 | **Fail closed** | If enforcement can't be guaranteed, the appliance or resource fails loudly. Nothing is ever "stored but not enforced". |
| G3 | **Rebuildable** | The database is the source of truth. Every kernel and runtime object can be recreated from it. |
| G4 | **Host-safe** | All state lives in one container and one volume. Nothing runs in, or modifies, the host network namespace. |
| G5 | **Explainable** | Every enforcement decision traces back to a Nephos rule ID. The static analyzer and the data plane share one semantics catalog. |
| G6 | **Portable** | Linux first; Docker Desktop on macOS and Windows through the same appliance image. |
| G7 | **Small and inspectable** | One control-plane binary; readable rulesets; debug commands that show exactly what the kernel is doing. |

**Non-goals:** AWS wire compatibility, multiple hosts, a highly available control plane, multi-tenant security isolation, IAM.

## 2. System overview

```mermaid
flowchart LR
  subgraph HOST["Your machine (Linux, or the Docker Desktop VM)"]
    CLI["nephos CLI"]
    BROWSER["Browser: console"]
    DOCKER[("Docker Engine")]
    VOL[("nephos-data volume")]
    subgraph APPLIANCE["nephos appliance container (privileged, own network namespace)"]
      subgraph NEPHOSD["nephosd"]
        API["API server<br/>REST, SSE, WebSocket"]
        SVC["Resource services<br/>validation, IPAM, quotas"]
        STORE[("SQLite<br/>desired state")]
        REC["Reconcilers"]
        NET["Network engine"]
        COMP["Compute engine"]
        VPCSVC["VPC services<br/>DNS and IMDS"]
        PX["Probe and explain"]
        LAB["Lab engine"]
        TUN["Access tunnels"]
      end
      PODMAN["Podman service"]
      HOOK["nephos-hook"]
      KERNEL["Kernel objects<br/>namespaces, veth, routes, nftables"]
      INST["Instances<br/>system containers"]
    end
  end
  CLI -->|"HTTP 127.0.0.1:7788"| API
  BROWSER -->|"HTTP and WebSocket 127.0.0.1:7788"| API
  CLI -->|"up, down, doctor"| DOCKER
  DOCKER --> APPLIANCE
  API --> SVC
  SVC --> STORE
  REC --> STORE
  REC --> NET
  REC --> COMP
  NET --> KERNEL
  COMP --> PODMAN
  PODMAN --> INST
  PODMAN -->|"OCI hook"| HOOK
  HOOK -->|"unix socket"| NET
  LAB --> SVC
  LAB --> PX
  PX --> KERNEL
  TUN --> KERNEL
  VPCSVC --> KERNEL
  APPLIANCE -.->|"state stored on"| VOL
```

**How a change flows through the system:**

1. The CLI or console calls the REST API.
2. Resource services validate the request and write the **desired state** to SQLite.
3. Reconcilers converge the **actual state**: kernel networking objects through the network engine, and instances through Podman.
4. When an instance starts, Podman runs `nephos-hook`, which asks the network engine to wire the instance's interface before its first process runs.
5. Everything the learner does over the network enters through the simulated internet ([§5](#5-network-data-plane), [ADR-0006](adr/0006-learner-access-through-simulated-internet.md)).

## 3. Components

### 3.1 `nephos` CLI (runs on the host)

- **Appliance lifecycle:** `up`, `down`, `doctor`, and `reset --hard`, through the Docker Engine API ([ADR-0003](adr/0003-appliance-container-packaging.md)).
- **Resources:** all resource commands go through the REST API using the generated client `pkg/client` ([ADR-0008](adr/0008-rest-openapi-api-not-aws-compatible.md)).
- **Access:** `ssh`, `proxy`, `forward`, and `console` open WebSocket tunnels through `nephosd`.
- **Labs and diagnostics:** `lab`, `probe`, `explain`, `debug`, `events`, `logs`.
- **Local files:** configuration in `~/.nephos/config.yaml`; the API token in `~/.nephos/credentials` (mode 0600).
- Runs natively on Linux, macOS, and Windows.

### 3.2 `nephosd` (runs inside the appliance)

A single Go binary ([ADR-0002](adr/0002-go-for-control-plane-and-cli.md)) with these modules:

| Module | Responsibility | Depends on |
|---|---|---|
| **API server** | Generated OpenAPI handlers; auth middleware; SSE event stream; WebSocket endpoints for terminals and tunnels; serves the embedded console | Resource services |
| **Resource services** | Validation (CIDR rules, overlaps, reserved addresses); IPAM; ID and name allocation; quotas and capacity; dependency checks; AWS-style errors; writes desired state plus events in one transaction and enqueues reconcile keys | Store |
| **Store** | SQLite access, migrations, generated queries ([ADR-0007](adr/0007-sqlite-state-and-reconciliation.md)) | none |
| **Reconcile framework** | Work queue, per-key serialization, backoff, periodic resync, status write-back | Store |
| **Network engine** | Namespaces, links, addresses, routes, policy rules, per-namespace sysctls, nftables rendering and atomic apply ([ADR-0005](adr/0005-nephos-owned-routed-network-plane.md)) | Kernel via netlink and `nft` |
| **Compute engine** | `compute.Runtime` and its Podman implementation; instance-type limits; image cache; the hook endpoint ([ADR-0004](adr/0004-instances-as-system-containers.md)) | Podman API |
| **VPC services** | Per-VPC DNS resolver and instance metadata service (IMDS) listeners, opened inside VPC namespaces | Network engine (netns helper) |
| **Probe engine** | Opens real connections from vantage points and classifies the results | Network engine (netns helper) |
| **Explain engine** | Pure static analysis of reachability over a desired-state snapshot | none (pure) |
| **Lab engine** | Lab loading, schema validation, CEL environment, checks, runner, progress ([ADR-0010](adr/0010-lab-format-yaml-cel-probes.md), [LABS.md](LABS.md)) | Resource services, probe, explain |
| **Access tunnels** | WebSocket-to-TCP connections dialed from `nx-edge`; serial-console exec sessions | Network engine, compute engine |

Idempotent network engine operations, used by reconcilers (sketch):

```go
type NetworkEngine interface {
    EnsureEdge(ctx context.Context, cfg EdgeConfig) error
    EnsureVPC(ctx context.Context, desired VPCDesiredState) (VPCObserved, error) // links, routes, rules, ruleset
    DeleteVPC(ctx context.Context, vpcID string) error
    EnsureNATGateway(ctx context.Context, desired NATGatewayDesiredState) error
    DeleteNATGateway(ctx context.Context, natID string) error
    PlumbInstance(ctx context.Context, pid int, enis []ENIDesiredState) error    // called via nephos-hook
    Observe(ctx context.Context) (ObservedNetwork, error)                        // drift detection and leak checks
}
```

### 3.3 `nephos-hook`

A tiny binary registered as a Podman OCI hook at the `createRuntime` stage, applied only to containers labeled `io.nephos.instance-id`.

- It reads the container state (including its PID) from stdin and calls `nephosd` over `/run/nephos/hook.sock`.
- If the network wiring fails, it exits non-zero, so the instance fails to start instead of booting without its network.
- It contains no logic of its own.

### 3.4 Podman service

- Rootful Podman API service inside the appliance.
- Storage in `/var/lib/nephos/containers` on the volume.
- The Nephos hook is configured in its hooks directory.
- Podman-managed networks are never used.

### 3.5 Web console

A React single-page app ([ADR-0009](adr/0009-web-console-react-typescript.md)) embedded in `nephosd`. Views:

- dashboard;
- resource pages for VPCs, subnets, route tables, gateways, Elastic IPs, security groups, network ACLs, instances, and key pairs;
- live topology with an explain overlay;
- terminals (serial console and Instance Connect);
- labs.

### 3.6 AMIs and lab content

- **AMIs:** OCI images built from `images/amis/`, shipped inside the appliance image and imported by image ID, so they work offline; instances run them by image ID, never by tag. Publishing to GHCR and pulling once is M8.
- **Labs:** built-in labs in `labs/` are embedded into `nephosd` at build time.

## 4. Runtime layout inside the appliance

| Object | Location | Notes |
|---|---|---|
| `nephosd` | Appliance root network namespace | Listens on port 7788 inside the container; published on the host as **127.0.0.1:7788** only |
| Podman API service and `conmon` processes | Appliance root namespace | Unix socket, never exposed |
| `nx-edge` | Named network namespace | The simulated internet ([§5](#5-network-data-plane)) |
| `nx-vpc-<short>` | Named network namespace, one per VPC | The VPC router: routing tables, rules, nftables, DNS/IMDS sockets |
| `nx-nat-<short>` | Named network namespace, one per NAT gateway | Forwarding and masquerade |
| Instance namespaces | One set per running instance | Created with the instance's user namespace; wired by `nephos-hook` |

`<short>` is a base-36 index allocated in the database (for example `nx-vpc-3f`). Combined with interface prefixes such as `ve`, `ig`, and `sn`, it keeps every Linux interface name within the kernel's 15-character limit. The mapping between short indexes and resource IDs lives only in the database.

Filesystem layout on the `nephos-data` volume:

```text
/var/lib/nephos/
├── nephos.db          # SQLite database (WAL mode)
├── containers/        # Podman storage: AMI layers and instance root volumes
├── labs/              # lab attempt artifacts (check logs, script output)
└── secrets/           # API token and console session signing key
```

Runtime-only paths (tmpfs, rebuilt at every start):

- `/run/nephos/hook.sock`: hook socket.
- `/run/netns/nx-*`: named network namespaces.

## 5. Network data plane

The network plane is Nephos's core ([ADR-0005](adr/0005-nephos-owned-routed-network-plane.md)). The picture below shows one VPC with a public subnet (a web instance and a NAT gateway) and a private subnet (an app instance). Subnet boxes are **logical groupings**: there is no per-subnet bridge. Every interface connects directly to its VPC router.

```mermaid
flowchart LR
  subgraph EDGE["nx-edge: simulated internet"]
    MYIP["My IP<br/>198.51.100.10"]
    ECHO["echo.nephos.test<br/>198.51.100.80"]
    UPLINK["Uplink<br/>MASQUERADE to the real internet"]
  end
  subgraph VPC["nx-vpc-1: VPC router for 10.0.0.0/16"]
    RT["Policy routing<br/>local route + per-subnet tables"]
    FW["nftables table inet nephos<br/>anti-spoof, NACL, SG"]
    IGWNAT["IGW 1:1 NAT<br/>10.0.1.10 to 203.0.113.10"]
    SVCS["DNS 10.0.0.2 and 169.254.169.253<br/>IMDS 169.254.169.254"]
  end
  subgraph PUB["Public subnet 10.0.1.0/24"]
    WEB["i-web<br/>eth0 10.0.1.10"]
    NATGW["nx-nat-1: NAT gateway<br/>10.0.1.20, EIP 203.0.113.20"]
  end
  subgraph PRIV["Private subnet 10.0.2.0/24"]
    APP["i-app<br/>eth0 10.0.2.10"]
  end
  WEB <-->|"veth ve1"| VPC
  NATGW <-->|"veth ve2"| VPC
  APP <-->|"veth ve3"| VPC
  VPC <-->|"IGW link ig1"| EDGE
```

**Traffic paths in this example:**

- **`i-app` updates packages.** Private route table: 0.0.0.0/0 → NAT gateway, via `ve2`. The NAT gateway masquerades to 10.0.1.20 and sends the packet back to the router. Public route table: 0.0.0.0/0 → IGW. At the IGW link, the source becomes 203.0.113.20. `nx-edge` then masquerades out to the real internet.
- **The learner SSHes to `i-web`.** A tunnel dials 203.0.113.10:22 from 198.51.100.10 inside `nx-edge`. The VPC router DNATs to 10.0.1.10, checks the public subnet's NACL and `i-web`'s security groups, and forwards through `ve1`.

### 5.1 How each cloud concept is implemented on the host

| Cloud concept | Host implementation | Names | Behavior and enforcement |
|---|---|---|---|
| **Region / availability zone** | Logical labels in the database | `local-1`, `local-1a`, `local-1b`, `local-1c` | Subnets are placed in an AZ. No failure domains in the MVP (fault injection later). |
| **Workspace** (≈ AWS account) | Database scope with its own default VPC and quotas | `default`, `lab-<lab-id>-<n>` | Workspaces never share namespaces, rules, or names. |
| **VPC** | A network namespace acting as the implicit router; IPv4 forwarding on; a dummy interface holds router addresses | `nx-vpc-<short>`, `vpc-…` | CIDR between /16 and /28. Different VPCs may overlap. |
| **Default VPC** | Created with each workspace: 172.31.0.0/16, one /20 subnet per AZ, an attached IGW, main route table with 0.0.0.0/0 → IGW, public IPs on launch | `vpc-…` (tagged default) | Mirrors a fresh AWS account. |
| **Subnet** | Logical: gateway `.1` on the router's dummy interface; an nftables interface-name set of member ENIs; route table and NACL associations | set `sn_<short>`, `subnet-…` | 5 reserved addresses (network, `.1`, `.2`, `.3`, broadcast). Must lie inside the VPC CIDR and not overlap another subnet. |
| **Elastic network interface (ENI)** | A veth pair. Router end `ve<short>` with proxy ARP and a /32 route; instance end `eth0` with the subnet prefix and default gateway `.1`, moved into the instance by `nephos-hook` | `ve<short>`, `eni-…` | Security groups attach here. The source/dest check drops spoofed source addresses. |
| **Instance** | A Podman system container: systemd, sshd, cloud-init, `userns=auto`, cgroup limits | Container name = `i-…` | See [ADR-0004](adr/0004-instances-as-system-containers.md) for deviations from EC2. |
| **Instance type** | CPU quota, memory limit, pids limit | `t3.nano` (2 vCPU, 0.5 GiB), `t3.micro` (2 vCPU, 1 GiB), `t3.small` (2 vCPU, 2 GiB), `t3.medium` (2 vCPU, 4 GiB) | vCPU and memory match AWS. CPU is capped by the appliance's CPUs. No CPU credits or bandwidth limits. |
| **AMI** | An OCI image with systemd, sshd, and cloud-init; the ID maps to an image digest | `ubuntu-24.04`, `ami-…` | Pulled once and cached on the volume. |
| **Key pair** | Public key stored in the database; the private key is returned once at creation and never stored (or you import your own public key) | `key-…` | An instance copies the public key at launch, so deleting the key pair never affects it. Served at IMDS `public-keys`; cloud-init installs it for the default user on first boot. Create makes ed25519 keys only (EC2 defaults to RSA) and takes no `Idempotency-Key` ([ADR-0012](adr/0012-key-pair-creation-is-not-idempotent.md)). Import takes OpenSSH-format ed25519 or RSA keys. Fingerprints match EC2's. Deleting a missing key pair answers 404. |
| **Route table** | A Linux routing table (ID 1000 + index) in the VPC namespace, plus `ip rule iif ve<short> lookup <table>` for each ENI in associated subnets | `rtb-…` | The local-route rule always comes first. Unmatched traffic hits a silent blackhole. Routes whose target was deleted become blackhole routes, with status `blackhole` in the API. |
| **Main route table** | The table used by subnets with no explicit association | `rtb-…` (main) | Adding 0.0.0.0/0 → IGW here makes every unassociated subnet public, a classic mistake reproduced faithfully. |
| **Internet gateway** | A veth pair between the VPC namespace and `nx-edge`; 1:1 NAT rules on that link inside the VPC namespace; routes in `nx-edge` for the VPC's public /32s | `ig<short>`, `igw-…` | Must be attached. Only ENIs with a public or Elastic IP can reach the internet; inbound works only to mapped public IPs. |
| **Public IPv4 / Elastic IP** | An address from 203.0.113.0/24 with an SNAT/DNAT pair and an edge route | `eipalloc-…` | An auto-assigned public IP changes across stop/start; an EIP persists. Quota: 5 EIPs per workspace. |
| **NAT gateway** | A network namespace with an ENI in its subnet (no SGs), a required EIP, forwarding, masquerade, `send_redirects=0` | `nx-nat-<short>`, `nat-…` | Works only if *its* subnet routes 0.0.0.0/0 → IGW. States: `pending` → `available`. |
| **Security group** | Per-ENI chains `sg_in_<eni>` and `sg_out_<eni>` built from every attached SG; IP sets for SG references; conntrack for statefulness | `sg-…`, rules `sgr-…` | New SG: all egress allowed, no ingress. Default SG: ingress from its own members. Up to 5 SGs per ENI. Blocked packets are dropped, so connections time out. |
| **Network ACL** | Per-subnet chains `nacl_in_<subnet>` and `nacl_out_<subnet>`; rules in rule-number order; allow = `return`, deny = `drop`, final `drop` | `acl-…` | Stateless. Applies only when crossing a subnet boundary. Default NACL allows everything; a custom NACL denies everything until you add rules. |
| **VPC DNS** | A Go resolver listening inside the VPC namespace on base+2 and 169.254.169.253; answers private hostnames and forwards other queries upstream from the appliance | `ip-10-0-1-10.local-1.compute.internal` | Works without an internet gateway, as in AWS. Honors `enable_dns_support` (default true) and `enable_dns_hostnames` (default false); private names need both, and a change applies to the next query. The AMI's `/etc/resolv.conf` names 169.254.169.253, the same in every VPC. Names under `.internal`, single-label host names and reverse lookups of private addresses are never forwarded. |
| **Instance metadata (IMDS)** | A Go HTTP server on 169.254.169.254:80 inside the VPC namespace; identifies the caller by its VPC and source address, which an instance cannot forge (the fixed source check); IMDSv1 and IMDSv2 tokens | `/latest/meta-data/…` | `metadata_options` per instance, set at launch: `http_endpoint`, `http_tokens` (`optional` or `required`, teaches IMDSv2) and `http_put_response_hop_limit`, enforced as the IP TTL of the token response. The listener is part of the VPC: a VPC is `available`, and its instances start, only while it serves. A VPC may not overlap 169.254.0.0/16. No IAM credential paths. |
| **User data** | At most 16 KiB, stored apart from the instance row, served at `/latest/user-data`, run by cloud-init at first boot, deleted when the instance terminates | — | Set at launch only. No API response or log contains it. Output appears in `/var/log/cloud-init-output.log` inside the instance. |
| **Simulated internet** | `nx-edge`: My IP 198.51.100.10; `echo.nephos.test` at 198.51.100.80; an uplink with MASQUERADE (disabled by `--sealed`) | `nx-edge` | See [ADR-0006](adr/0006-learner-access-through-simulated-internet.md). |
| **Serial console** | A Podman exec session, clearly labeled as out-of-band | — | Bypasses networking by design; used to recover from lockouts. |

### 5.2 Rule evaluation order

Each VPC namespace holds one nftables table. The whole table is rendered from desired state and replaced atomically with `nft -f` (a simplified excerpt):

```text
table inet nephos {
  map sg_egress_by_eni  { type ifname : verdict; elements = { "ve1" : jump sg_out_ve1, "ve3" : jump sg_out_ve3 } }
  map sg_ingress_by_eni { type ifname : verdict; elements = { "ve1" : jump sg_in_ve1,  "ve3" : jump sg_in_ve3 } }

  chain prerouting  { type nat hook prerouting priority dstnat; policy accept;
    iifname "ig1" ip daddr 203.0.113.10 dnat ip to 10.0.1.10 comment "nephos:eipassoc:auto-i-web" }
  chain postrouting { type nat hook postrouting priority srcnat; policy accept;
    oifname "ig1" ip saddr 10.0.1.10 snat ip to 203.0.113.10 comment "nephos:eipassoc:auto-i-web" }

  chain forward {
    type filter hook forward priority filter; policy drop;
    jump antispoof
    iifname @sn_pub  oifname != @sn_pub  jump nacl_out_pub     # NACLs: stateless, subnet boundary only
    oifname @sn_pub  iifname != @sn_pub  jump nacl_in_pub
    iifname @sn_priv oifname != @sn_priv jump nacl_out_priv
    oifname @sn_priv iifname != @sn_priv jump nacl_in_priv
    ct state established,related accept                        # SGs are stateful
    ct state invalid drop
    iifname vmap @sg_egress_by_eni                             # source ENI's SG egress rules
    oifname vmap @sg_ingress_by_eni                            # destination ENI's SG ingress rules
    accept
  }

  chain sg_in_ve1 {
    tcp dport 22 ip saddr 198.51.100.10 counter return comment "nephos:sgr-0c1d2e3f4a5b6c7d8"
    counter drop
  }

  chain input {
    type filter hook input priority filter; policy drop;
    ip daddr { 10.0.0.2, 169.254.169.253 } udp dport 53 accept   # SGs and NACLs don't filter VPC DNS or IMDS, as in AWS
    ip daddr { 10.0.0.2, 169.254.169.253 } tcp dport 53 accept
    ip daddr 169.254.169.254 tcp dport 80 accept
  }
}
```

Every rendered rule carries a `counter` and a `comment` holding its Nephos rule ID. `explain` (M5) and flow logs (M11) use these to point at the exact rule responsible.

### 5.3 Packet walk: SSH from the learner to a public instance

```mermaid
sequenceDiagram
  autonumber
  participant You as Your terminal
  participant D as nephosd tunnel
  participant E as nx-edge
  participant R as nx-vpc router
  participant I as i-web 10.0.1.10
  You->>D: WebSocket: connect 203.0.113.10:22
  D->>E: TCP SYN from 198.51.100.10 (socket opened inside nx-edge)
  E->>R: route 203.0.113.10/32 via IGW link ig1
  R->>R: DNAT 203.0.113.10 to 10.0.1.10
  R->>R: NACL inbound (public subnet), then SG inbound: tcp/22 from 198.51.100.10?
  R->>I: forward via ve1
  I-->>R: SYN-ACK
  R->>R: NACL outbound: ephemeral port allowed? conntrack: established
  R->>R: route lookup: public subnet table, 0.0.0.0/0 via IGW
  R->>R: SNAT 10.0.1.10 to 203.0.113.10
  R-->>E: via ig1
  E-->>D: SYN-ACK
  D-->>You: SSH session established
```

**Where each misconfiguration breaks this flow, and what the learner sees:**

| Misconfiguration | Where it fails | Learner sees |
|---|---|---|
| SG has no tcp/22 rule from My IP | Step 5 | `Connection timed out` |
| Public subnet's route table lacks 0.0.0.0/0 → IGW | Step 9 (reply blackholed) | `Connection timed out` |
| Instance has no public IP | Step 3 (unassigned pool addresses are blackholed in `nx-edge`, as they silently go nowhere in AWS) | `Connection timed out`. `nephos ssh` checks first and suggests a bastion or an Elastic IP. |
| NACL outbound lacks ephemeral ports | Step 8 | `Connection timed out` |
| `sshd` stopped inside the instance | Step 7 (the instance answers with a reset) | `Connection refused` |

### 5.4 Instance launch sequence

```mermaid
sequenceDiagram
  autonumber
  participant C as CLI or console
  participant A as API and services
  participant S as SQLite
  participant Q as Reconcilers
  participant P as Podman
  participant H as nephos-hook
  participant N as Network engine
  participant M as IMDS
  participant I as Instance
  C->>A: POST /v1/workspaces/default/instances
  A->>A: validate subnet, SGs, key pair, capacity; allocate private IP and ENI
  A->>S: insert instance (pending), ENI, event in one transaction
  A-->>C: 201 Created, state pending
  Q->>S: read desired state
  Q->>N: ensure router end of ENI, routes, rules, nftables ruleset
  Q->>P: create container (systemd, userns auto, limits, labels)
  Q->>P: start container
  P->>H: createRuntime hook with container PID
  H->>N: plumb eth0 into instance namespace (address, gateway, MTU)
  N-->>H: ok
  P->>I: start systemd as PID 1
  Q->>S: state running
  A-->>C: SSE event: instance running (CLI --wait returns)
  I->>M: cloud-init fetches meta-data, public-keys, user-data
  M-->>I: identity, SSH public key, user data
```

As in AWS, `running` means the machine has started, not that SSH is ready. Instance status checks (for example "sshd reachable") are a post-MVP addition.

### 5.5 AWS fidelity and known deviations

| Area | Matches AWS | Documented deviations |
|---|---|---|
| **Addressing** | 5 reserved IPs per subnet; VPC /16–/28; default VPC layout; private DNS names | MTU 1500 or lower (AWS: 9001); IPv4 only in the MVP |
| **Routing** | Local route; main route table; per-subnet association; blackhole status; longest-prefix match | No gateway route tables (edge associations), peering, or transit gateways in the MVP; the local route can't be overridden with more-specific routes |
| **IGW and public IPs** | 1:1 NAT; the instance doesn't see its public IP; auto-assigned public IPs change across stop/start; Elastic IPs | Public addresses come from 203.0.113.0/24 and are reachable only through Nephos access paths |
| **NAT gateway** | Needs an EIP; lives in a subnet; no SGs; depends on its subnet's route table | Private NAT gateways, bandwidth limits, and idle timeouts not modeled |
| **Security groups** | Stateful; allow rules only; SG references; default SG behavior; applies within a subnet; blocked traffic times out | All flows are tracked (AWS's untracked-connection nuance isn't modeled); quotas simplified |
| **Network ACLs** | Stateless; ordered rule numbers; default allow-all; custom deny-all; subnet boundary only; don't filter VPC DNS or IMDS | None known |
| **DNS and IMDS** | Resolver at base+2 and 169.254.169.253; IMDSv1 and v2; user data; public keys | No Route 53 hosted zones in the MVP; `enable_dns_support=false` answers REFUSED (AWS says only that queries do not succeed); concurrent queries are bounded (64 per instance, 256 per VPC over UDP) instead of 1024 packets per second; both DNS attributes can change in one request, which AWS refuses; no IAM credential paths; metadata options cannot change after launch; `pendingTime` in the identity document is the creation time, not the latest start, and the document is not signed; no `security-groups` path until M4; an invalid token gets 401 also with `http_tokens=optional`; the AMI tells cloud-init that it runs on EC2 (`cloud-id` prints `aws`), because cloud-init uses tokens only there |
| **Instances** | Lifecycle states; vCPU and memory per instance type; user data; key pairs; serial console | Shared kernel; no raw block devices; `free` and `nproc` show appliance totals; reboot is a container stop and start, so per-boot `/run` is fresh but the kernel is shared; the console is a container TTY whose log `console-output` reads (systemd boot messages; no kernel messages, since the kernel is shared); a stopped instance keeps its private IP (AWS also keeps it); no CPU credits |
| **M1 ENIs and source check** | Primary private IP, routed local-VPC packets, rejection of forged IPv4 sources | One primary ENI per instance; fixed source check with no disable toggle. Additional ENIs, public/internet routing and SG/NACL policies belong to later milestones. |
| **M1 restart and ENI recovery (4A)** | Retained private addressing, MAC/ENI identity and instance data; repaired local routing after appliance restart | Local appliance down/up is not an AWS stop/start API. Missing provisioned roots fail rather than reset silently. Existing veth repair requires reciprocal ownership and attachment to the verified pinned namespace; ambiguous attachment is refused. Local WSL2 proof exists; native CI is pending. |
| **Regions and AZs** | AZ names and subnet placement | Logical only; one region |
| **Names** | `Name` tag | Unique per resource type within a workspace |

Behavior changes to the network plane must update this table in the same pull request.

**Current M1 fidelity status:** slices 2 and 3 implement VPC namespace
isolation, the subnet base+1 `/32` gateway, local-VPC policy routing, and real
ENIs with instance `eth0`, router proxy ARP and destination `/32` routes.
The [connectivity matrix](tests/M1-connectivity-matrix.md) records real
bidirectional cross-subnet ICMP; independent overlapping IP spaces with a
remote-only destination witness; and forged-source rejection with an nftables
drop counter and no request at the destination. These pass locally on
WSL2/Docker Desktop and on native Ubuntu 24.04 in
[CI run 36973066755](https://github.com/Amrzxk/nephos/actions/runs/36973066755),
including native host nftables hygiene.
The source check permits only each ENI's assigned IPv4 source. M2 adds the
DNS and IMDS row. The fixed policy has no public disable toggle, SG/NACL enforcement, default
VPC or internet edge. Those rows in the table remain the target architecture
for their owning milestones. Ping uses unprivileged ICMP with the instance
`ping_group_range` set to `0 65535` and no `CAP_NET_RAW` file capability;
the approved runtime capability policy stays unchanged.
The local [4A checkpoint](tests/M1-slice4a-local-verification.md) adds retained
root/ENI/IP/MAC/runtime identity and bidirectional-ping evidence through a
whole-appliance restart, plus already-running ENI drift repair. It does not
extend the historical native CI result above to new recovery code.
The local [4B ownership/lifetime checkpoint](tests/M1-slice4b-ownership-leak-local-verification.md)
reruns real packet/spoof/isolation regressions around stricter orphan GC and
pinned teardown. It adds no AWS traffic feature and does not change the
network fidelity rows above. Namespace unlink does not prove destruction;
independent FD and socket-only witnesses pin that Linux lifetime distinction.
Native verification and reset integration remain open.

## 6. API, CLI, and naming conventions

The full API rules are in [ADR-0008](adr/0008-rest-openapi-api-not-aws-compatible.md). In short:

- `api/openapi.yaml` is the source of truth; paths look like `/v1/workspaces/{workspace}/<resources>/{id}`.
- IDs look like AWS IDs (`vpc-0a1b2c3d4e5f67890`).
- Fields are snake_case, named like the Terraform AWS provider's attributes.
- Error codes follow EC2 (`DependencyViolation`, `InvalidSubnet.Conflict`, …).
- Creates accept an `Idempotency-Key` header.
- `/v1/events` streams server-sent events.

M1 implements these core rules for VPCs, subnets, and instances in one implicit
`default` workspace. It retains the workspace path so later workspace support
does not change resource URLs. Arbitrary tags and broader list filters arrive
in M3; the M1 list endpoints are still paginated. The M1 API token and
localhost binding protect its resource, event, and console endpoints.

**M1 slice-3 console contract:** interactive console uses a PTY;
one-shot commands use non-PTY stdin/stdout/stderr, preserving output bytes
and the command's exit status. Both use authenticated WebSocket exec, with
an explicit final exit message; loss of that message is failure. The CLI's
out-of-band label goes to stderr, not command stdout. The client requires
both a valid exit and normal WebSocket closure; the server drains output and
reaps exec before reporting exit. Controls are bounded to 4 KiB and data to
64 KiB per assembled message. See the [wire protocol](../api/console-v1.md),
[M1 design](superpowers/specs/2026-09-23-m1-two-instances-ping-design.md), and
[slice-3 plan](superpowers/plans/2026-09-27-m1-slice-3-instances-ping.md).

**CLI grammar:** `nephos <resource> <verb> [name-or-id] [flags]`. Flags are kebab-case versions of the API field names. Anywhere a resource is referenced, either its name or its ID works.

```bash
nephos up --memory 6g --cpus 4
nephos vpc create main --cidr-block 10.0.0.0/16
nephos subnet create public-a --vpc main --cidr-block 10.0.1.0/24 \
    --availability-zone local-1a --map-public-ip-on-launch
nephos igw create main-igw
nephos igw attach main-igw --vpc main
nephos route-table create public-rt --vpc main
nephos route create --route-table public-rt --destination-cidr-block 0.0.0.0/0 --gateway main-igw
nephos route-table associate public-rt --subnet public-a
nephos sg create web --vpc main --description "web servers"
nephos sg authorize-ingress web --protocol tcp --port 22 --cidr my-ip
nephos key-pair create me --output-file ~/.ssh/nephos-me.pem
nephos instance run web-1 --ami ubuntu-24.04 --instance-type t3.micro --subnet public-a \
    --security-groups web --key-name me --user-data file://init.sh --wait
nephos ssh web-1
nephos probe --from internet --to web-1 --port tcp/80
nephos explain --from internet --to web-1 --port tcp/80
nephos lab start nat-troubleshooting
```

**Conventions:**

- **Output:** human-readable tables by default; `-o json` or `-o yaml` prints the exact API objects.
- **Waiting:** `--wait` blocks until an asynchronous operation reaches a stable state.
- **`my-ip`:** accepted wherever a CIDR is expected; it means 198.51.100.10/32.
- **Workspaces:** M1 uses one implicit `default` workspace. When workspace
  selection arrives, it uses `--workspace` or `nephos workspace use <name>`;
  `nephos lab start` switches to the lab's workspace and `nephos lab finish`
  switches back.
- **Exit codes:**

  | Code | Meaning |
  |---|---|
  | 0 | Success |
  | 1 | Error |
  | 2 | Usage error |
  | 3 | A check did not match its expectation (`probe --expect`, `lab check`) |

## 7. State, reconciliation, and reset

The full design is in [ADR-0007](adr/0007-sqlite-state-and-reconciliation.md). Operational details:

- **Generations:** every resource row has `generation` (incremented on each spec change), plus `observed_generation`, `state`, and `state_reason` written by reconcilers. `failed` states carry an actionable reason and are retried with backoff.
- **Deletion:** dependency checks run at the API (for example, deleting a subnet that still has ENIs returns `DependencyViolation`). Reconcilers tear resources down in reverse dependency order. Terminated instances stay visible for one hour, then are purged.
- **Startup order for the full MVP:**
  1. Run database migrations.
  2. Garbage-collect orphaned `nx-*` objects.
  3. Ensure `nx-edge`.
  4. Reconcile every VPC, including its DNS and IMDS listeners.
  5. Reconcile NAT gateways.
  6. Start instances whose desired state is `running`.
  7. Report ready: `/v1/health` returns `ready` only after the first full reconcile.
- **M1 startup subset:** run migrations and orphan cleanup, then complete an
  initial reconcile sweep of explicitly created VPCs and instances before
  reporting ready. Individual failures are recorded on those resources. M1
  has no default VPC. M2 adds the IMDS listener (2B) and the DNS listener (2C) to each VPC; `nx-edge` and
  the default VPC arrive in M3; NAT gateways arrive in M5.
- **Resync:** every 60 seconds, reconcilers compare observed kernel and runtime state with desired state and repair drift. For example, a namespace deleted by hand gets recreated.

**M1 slice-4 refinement (4A and 4B implemented locally; 4C–4E planned):**
the [design](superpowers/specs/2026-10-02-m1-slice-4-recovery-reset-design.md)
and [plan](superpowers/plans/2026-10-02-m1-slice-4-recovery-reset.md) define
retained-root recovery, owned-lifetime cleanup and reset closure. Runtime
IDs remain observation caches: inspect/start/delete/exec bind the
expected workspace and instance identity. Rediscovery has separate creation
provenance; stale-ID repair uses generation/old-ID compare-and-swap and never
deletes an existing retained root merely because recording failed. A missing
previously provisioned root is visible failure, not silent AMI replacement.
Schema 5 backfills provisioning history for running or previously observed
rows; first observed running status, that monotonic fact, and its event commit
atomically. Stop uses the same expected-identity contract. Since M2 slice
2A-2 it serves learner stop and reboot as well as daemon shutdown: the
reconciler stops under an effect lease, and a reboot is a stop followed by
the reconciler's own admitted Start, so the createRuntime hook plumbs the new
namespace exactly as on first boot and refuses any instance whose desired
state is stopped.
Whole-appliance startup refreshes private ephemeral runtime directories at
`/var/lib/nephos/runroot`, `/run/libpod`, and `/run/crun` before the first
Podman call, retaining graphroot `/var/lib/nephos/containers` and its container
database/roots. A controlled restart proved stale crun status otherwise
rejects a retained full ID; refreshing only `/run/crun` retained its marker.
Daemon-only restarts must not refresh live runtime directories. An
already-running instance still needs verified ENI observation and repair.
Healthy resync verifies links, MAC/IP/routes/sysctls and the complete owned
source-check policy without taking links down or replacing its counters.
Detected drift is quiesced and repaired; unverifiable policy fails closed.
See the [4A checkpoint](tests/M1-slice4a-local-verification.md) for proof and
limits. Task 3 adds daemon-owned HTTP/console lifetime and parent/verified
hook-child effect leases. Independent admission closes before drain; admitted
children retain their family through actual handle close and worker join.
Uncertain submitted runtime effects remain counted and fail the daemon closed;
required runtime inspection failures cannot publish ready. Console cleanup
removes only its exact exec session, then joins identity-pinned conmon children
and their naturally reaping parents inside the appliance. Empty exec API
inventory or a readable exited pidfd alone does not prove reaping. One daemon
budget is 25 seconds, with nested stop at most 15 within it; Docker allows 35.
The entrypoint waits for daemon cleanup before terminating Podman. See the
[lifecycle checkpoint](tests/M1-slice4b-lifecycle-local-verification.md).
Tasks 4–5 add consistent SQL desired snapshots, broad runtime/network inventory,
and exclusive startup/periodic collection. Ambiguity blocks deletion; desired
pending/stale-cache identities and generic foreign neighbors survive. ENI GC
requires actual pinned peer/alias/MAC/IP/route proof; parent cleanup rejects
foreign kernel residue, including IPv6 rules and route attributes. Both normal
and orphan VPC deletion clean owned kernel children before identity-checked
mount detach. Exact owned nft structure permits historical canonical source
tuples after veth loss; those values grant no link deletion authority.
Namespace/network handles, duplicates, sockets and workers now register their
actual lifetimes, with close/restore uncertainty retained. The non-destructive
checker combines required inventories, resource/lease counts, known-identity
task/FD/cgroup evidence and the caller's live exclusive token. It does not claim
proc can enumerate external socket-only holds. See the
[ownership/lifetime checkpoint](tests/M1-slice4b-ownership-leak-local-verification.md).
These changes are local, not merged; reset integration and native QA remain planned.

Soft reset (slice 4C, simplified on 2026-11-13; see the
[plan](superpowers/plans/2026-11-13-m1-slice-4cd-simplified-reset.md)) is a
synchronous `POST /v1/workspaces/default/reset`. An in-memory guard refuses
creates for the duration of the request and is never persisted. The
coordinator in `internal/service` marks instances, then subnets, then VPCs
for deletion through the ordinary delete paths, so the reconcilers remain the
only code that touches the kernel and Podman. Once a snapshot shows the
workspace empty, it runs exclusive orphan collection and the leak checker,
and succeeds only when the check is complete and clean. A timeout leaves
resources marked for deletion; rerunning continues. A daemon crash
mid-reset loses only the guard, and rerunning recovers. A crash-safe resumable
reset with durable phases is deferred to M8. Soft reset preserves durable
events, create replay snapshots and index allocation history as well as the
AMI/token/default workspace.

Graceful appliance shutdown drains upgraded consoles, workers and hooks,
then stops nested containers while Podman remains alive, retaining their
roots. Every unexpected server/controller failure uses that same lifetime
cleanup path. Effect draining accounts for verified child work: an admitted
Podman Start must still complete its private OCI hook while independent
effects are blocked. Parent completion cannot hide outstanding hook children.
Hard purge (`nephos down --purge`, and `nephos reset --hard`, which purges
then runs `up`) prevalidates both Docker objects' ownership labels before
deleting anything, removes the container by its inspected ID, and removes
the volume only if its creation time is unchanged. It bypasses the API and
SQLite, removes the host credential file, and preserves the old container's
observed limits unless the caller overrides them. A refused or failed purge
never starts a fresh appliance.

**Reset levels:**

| Command | Effect | Keeps |
|---|---|---|
| `nephos reset --workspace <name>` (after workspace selection exists) | Deletes every resource in one workspace; from M3 onward recreates its default VPC | Other workspaces, AMI cache, lab progress |
| `nephos reset` | Deletes resources in the implicit M1 `default` workspace, including key pairs, and leaves it empty; from M3 onward recreates default VPCs | AMI cache, lab progress |
| `nephos reset --hard` | Removes the old appliance container and `nephos-data` volume, then runs `nephos up` with fresh initial state | Only the CLI configuration |

After every non-hard reset, the **leak checker** verifies:

- no `nx-vpc-*` or `nx-nat-*` namespaces;
- no containers labeled `io.nephos.instance-id`;
- no `inet nephos` tables outside live namespaces;
- no orphan veth interfaces.

A failed check is reported as a bug, and `nephos reset --hard` is suggested.
For M1 slice 4, zero pathnames/rows alone is insufficient: broaden inventory
to malformed marked objects and rowless runtime/ENI orphans, but delete only
strictly proven owned objects. Drain external effects and account for
product-owned namespace handles/duplicates, sockets, exec, cgroups and
workers before recording success and releasing the SQLite fence. Check
owned kernel residue while namespaces are pinned, then corroborate known
identities through appliance process/namespace-FD observations. `/proc` is
not universal enumeration of socket-held namespaces. Required inspection
failure or unresolved timed-out effects must produce an incomplete/error
result, never clean success. The
[slice-4 verification plan](tests/M1-slice4-verification-plan.md) requires
independent leak assertions in the still-running appliance before Docker
teardown, foreign-object negative fixtures and native/WSL platform evidence.

## 8. Probe and explain

### 8.1 Probe (live)

A probe sends real traffic and reports what happened.

- **Vantage points:**
  - `internet` (alias `my-ip`): a socket in `nx-edge` with source 198.51.100.10.
  - `instance:<name>`: a socket opened inside the instance's network namespace. It is created by `nephosd`, not by a process in the instance, so the instance's own firewall applies but the learner can't tamper with the probe.
- **Targets:**
  - an instance (private or public address);
  - an IP address;
  - a DNS name (resolved through the VPC resolver when probing from an instance);
  - `internet`, meaning `echo.nephos.test`.
- **Protocols:** `tcp/<port>`, `udp/<port>`, `icmp`, `http://…`.
- **Results:**

  | Result | Cause |
  |---|---|
  | `reachable` | Connection or reply succeeded |
  | `refused` | TCP reset or ICMP port unreachable |
  | `timeout` | Silently dropped |
  | `unreachable` | ICMP unreachable received |
  | `error` | The probe itself failed |

  The default timeout is 3 seconds.

### 8.2 Explain (static)

`explain` is a pure function:

```go
func Explain(snapshot WorkspaceSnapshot, flow Flow) Report // Report{Verdict, Hops []Hop}
```

It walks the AWS evaluation order in both directions:

1. **Forward path:** source instance state → source ENI and source/dest check → SG egress → the source subnet's route table (longest prefix) → NACL outbound (if the flow crosses a subnet boundary) → gateway hop (IGW attachment and public IP mapping, or NAT gateway state plus *its* subnet's route table and NACLs) → NACL inbound → SG inbound → destination instance state.
2. **Return path:** NACLs, which are stateless, are evaluated for Linux's ephemeral ports (32768–60999); route tables are evaluated for the reply.

Each hop records the component and its ID, the decision, the exact rule (ID and rule number), a plain-language reason, and a suggested fix.

```text
$ nephos explain --from internet --to web-1 --port tcp/22
BLOCKED at security group web (sg-0a1b2c3d4e5f67890), inbound

  1  ok       internet 198.51.100.10 -> 203.0.113.10 (auto-assigned public IP of web-1)
  2  ok       internet gateway main-igw attached to vpc main; DNAT to 10.0.1.10
  3  ok       network ACL acl-0f1e2d3c4b5a69788 (subnet public-a) inbound rule 100 allows all from 0.0.0.0/0
  4  BLOCKED  security group web: no inbound rule allows tcp/22 from 198.51.100.10

Fix: nephos sg authorize-ingress web --protocol tcp --port 22 --cidr my-ip
```

**Limits:** `explain` can't see inside instances (is the service listening? is `ufw` blocking?). When `explain` says "allowed" but a probe returns `refused` or `timeout`, the report says the network path is open and points at the instance itself.

**Differential testing:** for every case in the connectivity matrix, the `explain` verdict must equal the probe verdict. The renderer and the analyzer are independent implementations of one semantics catalog, and this test keeps them honest.

## 9. Security model

| Boundary | Threat | Controls |
|---|---|---|
| **Host ↔ appliance** | The privileged appliance is root-equivalent on a Linux host ([RISKS](RISKS.md) S1) | Own network and PID namespaces (never `host`); no host bind mounts; per-namespace sysctls only; CPU, memory, and pids limits; clear documentation; VM delivery for stronger isolation (M16) |
| **Appliance ↔ instances** | The learner is root inside an instance and may run pasted or buggy commands | `userns=auto` (instance root is unprivileged in the appliance); default capabilities plus `CAP_NET_ADMIN` inside the instance network namespace, and default seccomp; no devices; no access to the Podman socket or appliance paths; cgroup limits; IMDS exposes no secrets |
| **Local processes and browsers ↔ API** | Other local software or malicious web pages calling the API (CSRF, DNS rebinding) | Bound to 127.0.0.1; bearer token (`~/.nephos/credentials`, mode 0600); Host header allowlist; Origin checks on WebSockets and state-changing requests; HttpOnly `SameSite=Strict` session cookie from a one-time login link; no CORS |
| **Instances ↔ networks** | Instances exposed to the LAN or used for abuse | Public IPs reachable only through Nephos access paths; key-only SSH; AMIs ship without passwords; real egress can be disabled (`--sealed`) |
| **Content supply chain** | Malicious AMIs, appliance images, or lab packs | Images pinned by digest and signed (M8); only built-in labs in the MVP; `script` checks run in a sandbox with a read-only, workspace-scoped token |

**Fail-closed rules:**

- `nephos doctor` must pass before the appliance starts.
- Any resource whose enforcement can't be applied enters `failed` state and appears in the console and CLI.
- Nephos never reports a rule as active when it isn't.

## 10. Observability and debugging

Nephos should be as inspectable as it is breakable. Learners and contributors get the same tools.

| Command | Shows |
|---|---|
| `nephos doctor` | Host and appliance checks, each failure with a remedy |
| `nephos logs [--follow]` | Structured `nephosd` logs (`log/slog` JSON, pretty-printed by the CLI), with resource IDs and generations |
| `nephos events [--follow]` | The resource event stream (the same one the console uses) |
| `nephos debug network <vpc>` | Namespace, links, addresses, routes, policy rules, and the live nftables ruleset with counters |
| `nephos debug instance <instance>` | Runtime state, hook result, cloud-init status, recent IMDS requests |

After the MVP (M11): VPC flow logs (nftables log group → NFLOG → `nephosd`, in AWS flow log format) and per-rule hit counters in the API and console.

## 11. Testing strategy

| Tier | What it covers | Where it runs |
|---|---|---|
| **Unit** | Validators, IPAM, ID and name allocation, CEL helpers, lab schema, reconcilers against fake engines | Any OS: `go test ./...` |
| **Golden** | nftables renderer and routing-table renderer: desired state in, exact text out (`testdata/*.golden`, updated with `-update`) | Any OS |
| **Explain tables** | Table-driven cases for the static analyzer (every row of [§5.5](#55-aws-fidelity-and-known-deviations)) | Any OS |
| **Integration** (`//go:build integration`) | `internal/network` against a real kernel (namespaces, veth, nft); Podman client against real Podman | Inside a throwaway privileged appliance, never on the host: `make test-integration` (every PR in the native-Docker CI job, and WSL2) |
| **End-to-end** (`//go:build e2e`) | Full appliance: connectivity matrices for SGs, NACLs, routes, IGW, and NAT; lifecycle; restart persistence; reset leak checks | Linux with Docker (CI and WSL2) |
| **Differential** | For every matrix case, `explain` verdict equals probe verdict | Part of e2e |
| **Lab tests** | `nephos lab test` on every built-in lab ([LABS.md](LABS.md)) | Part of e2e |
| **Console** | Vitest component tests; Playwright smoke tests against a running appliance | CI |
| **Chaos and soak** (M8) | Random create/delete sequences with `SIGKILL` of `nephosd`; 100-cycle reset leak test | Nightly CI |

**CI plan (GitHub Actions, `ubuntu-24.04` runners):**

- **Every pull request:** lint (`golangci-lint` with depguard enforcing §13 layering, ESLint), unit and golden tests, generated-code freshness, `go.mod` tidiness, a pinned `govulncheck`, CGO-disabled cross-builds, CLI unit tests on Windows and macOS runners, DCO sign-off check, and the native-Docker job (appliance smokes plus `make test-integration`).
- **Pull requests touching `internal/network`, `internal/compute`, `images/`, or `labs/`:** also integration, e2e, and lab tests.
- **Nightly:** the full e2e and lab suites; chaos tests from M8.
- **Release checklist** (manual until automated): quickstart on Windows with WSL2 + Docker Desktop, and on macOS with Docker Desktop and OrbStack.

**M1 slice-4 subset:** 4A identity/retained-root and running ENI fixtures are
implemented, and the native-Docker smoke passed in CI on the slice-4 branch.
4B adds shutdown, session/supervisor, verified hook-child drain,
namespace-reference and foreign-ownership fixtures; `make test-integration`
now runs all of them in CI. `tests/reset-smoke.sh` covers soft reset, hard
reset and purge (4C/4D), and `tests/m1-e2e.sh` replays the M1 demo (4E). The full local-build demo/e2e must pass
on native Ubuntu 24.04 and manually on Windows 10/WSL2/Docker Desktop; no
SG/NACL, lab, explain, or M8 random-chaos coverage is implied. Verify leaks
inside the live appliance before outer teardown, save redacted artifacts
before cleanup, and distinguish post-start inner-operation host snapshots
from whole-lifecycle snapshots. The slice-4 verification plan maps these
requirements; `make e2e` runs every real-appliance suite in CI order.

## 12. Platform support

| Platform | MVP status | Notes |
|---|---|---|
| Linux (amd64, arm64) with Docker Engine, cgroup v2, kernel 5.15+ | **Supported** (primary, tested in CI) | A 6.x kernel is recommended: ID-mapped overlay mounts make instance creation faster |
| Windows 10/11 with WSL2 and Docker Desktop | **Supported** | The maintainer's development platform (Windows 10); manual milestone QA. The CLI is supported both natively (`nephos.exe` in PowerShell, talking to Docker Desktop's named pipe) and inside a WSL2 distribution. CI runs the CLI's unit tests on Windows. WSL cannot inspect host nftables, so that hygiene check is reported as not applicable there. |
| macOS (Apple silicon, Intel) with Docker Desktop, OrbStack or Colima | **Best effort, unvalidated** until a Mac is available for QA | Same multi-arch appliance image. The CLI follows the active Docker context, and CI runs its unit tests on macOS, but no appliance spike has run on a Mac yet. |
| Rootless Docker; cgroup v1 hosts; Podman or containerd as the *host* engine; policies that block privileged containers | **Not supported** in the MVP | `nephos doctor` says why |

**Resources and quotas (defaults):**

| Setting | Default | Notes |
|---|---|---|
| Appliance limits | `--memory 4g --cpus 2 --pids-limit 4096` | Host with 8 GB RAM and 10 GB free disk recommended |
| Instance limits | `t3.nano` 0.5 GiB / 256 tasks, `t3.micro` 1 GiB / 512, `t3.small` 2 GiB / 1024, `t3.medium` 4 GiB / 2048; all 2 vCPU, no swap | M2 slice 2A. Tasks include threads and scale with memory; they are a Nephos safety ceiling, not an AWS attribute. A limit is a ceiling, not a reservation. The appliance aggregate ceiling also applies. |
| Running instances | 20 per appliance | |
| Terminated instance visibility | 1 hour | M2 slice 2A-3, as in AWS. The record keeps name, type, AMI, key name and state only; the container, ENI, private IP, name and indexes are released at termination. `nephos reset` clears records at once. |
| Console log | 1 MiB per instance (Podman `k8s-file` log size) | `console-output` returns the most recent 64 KiB, as EC2 does. |
| Memory overcommit | 4× the appliance memory | The sum of the memory limits of pending, running, stopping and shutting-down instances. Beyond it, launches fail with `InsufficientInstanceCapacity` (503), as a real region can. nephosd runs with `oom_score_adj` −900, so if instances exhaust the appliance together the kernel kills an instance process, not the control plane. |
| VPCs | 5 per workspace | AWS default |
| Elastic IPs | 5 per workspace | AWS default |
| Security groups per ENI | 5 | AWS default |
| Rules per security group | 60 inbound, 60 outbound | AWS default |

## 13. Repository structure

```text
nephos/
├── AGENTS.md                    # repository guidance for AI agents and contributors
├── CLAUDE.md                    # imports AGENTS.md for Claude Code
├── README.md
├── LICENSE, NOTICE              # Apache-2.0 (added in M0)
├── CONTRIBUTING.md, SECURITY.md, CODE_OF_CONDUCT.md   # added in M0
├── go.mod, go.sum
├── Makefile                     # build, test, lint, generate, e2e, appliance, web
├── .github/workflows/           # lint, unit, integration, e2e, labs, release
├── api/
│   └── openapi.yaml             # API source of truth (ADR-0008)
├── cmd/
│   ├── nephos/                  # CLI entry point
│   ├── nephosd/                 # control-plane entry point (runs in the appliance)
│   └── nephos-hook/             # OCI hook entry point
├── internal/
│   ├── apiserver/               # HTTP server, auth, SSE, WebSocket, generated handler glue
│   ├── service/                 # resource services: validation, IPAM, quotas, errors
│   ├── model/                   # domain types shared by services, reconcilers, explain
│   ├── store/                   # SQLite: migrations, sqlc queries, generated code
│   ├── reconcile/               # controller framework and reconcilers
│   ├── lifecycle/               # ephemeral leases, admission and actual lifetime accounting
│   ├── leakcheck/               # owned inventories, complete/clean results and reference corroboration
│   ├── semantics/               # AWS behavior catalog: defaults, ordering, reserved ranges
│   ├── network/
│   │   ├── netns/               # the ONLY package allowed to switch network namespaces
│   │   ├── topology/            # namespaces, veth, addresses, routes, rules, sysctls
│   │   ├── firewall/            # pure nftables renderer (golden tests) and applier
│   │   ├── edge/                # nx-edge: vantage point, test endpoints, uplink
│   │   ├── dns/                 # per-VPC resolver
│   │   ├── imds/                # instance metadata service: paths, tokens, status codes
│   │   └── vpcsvc/              # listener lifetime inside VPC namespaces, tied to the VPC
│   ├── compute/
│   │   ├── runtime.go           # Runtime interface (ADR-0004)
│   │   └── podman/              # libpod REST client and Runtime implementation
│   ├── explain/                 # pure static reachability analyzer
│   ├── probe/                   # live probes from vantage points
│   ├── tunnel/                  # ssh, proxy, forward tunnels; serial console sessions
│   ├── labs/                    # schema, loader, CEL environment, checks, runner, progress
│   ├── appliance/               # host side: up, down, doctor through the Docker Engine API
│   └── cli/                     # cobra commands and output formatting
├── pkg/
│   └── client/                  # generated public Go client (CLI, Terraform provider)
├── web/                         # React console (ADR-0009); build output embedded in nephosd
├── labs/                        # built-in labs (ADR-0010)
│   ├── 001-first-instance/
│   ├── 002-custom-vpc/
│   ├── 003-nat-troubleshooting/
│   ├── 004-stateless-trap/
│   └── 005-capstone-two-tier/
├── images/
│   ├── appliance/               # Dockerfile, entrypoint, Podman and hook configuration
│   └── amis/
│       └── ubuntu-24.04/        # systemd, sshd, cloud-init configured for Nephos IMDS
├── tests/                       # existing appliance/network/instance smoke and contract tests
│   ├── m1-e2e.sh                # the M1 demo, replayed with assertions (make e2e runs it last)
│   └── fixtures/                # test-only helpers; never shipped in product images
├── scripts/                     # install.sh and development helpers
└── docs/
    ├── VISION.md, ARCHITECTURE.md, ROADMAP.md, LABS.md, RISKS.md
    ├── adr/
    ├── superpowers/             # reviewed designs and ordered implementation plans
    ├── tests/                   # verification plans and actual evidence checkpoints
    ├── demos/                   # milestone replay instructions (M1 added in slice 4)
    └── spikes/                  # M0 spike reports
```

**Dependency rules** (enforced in review, later by a lint rule):

- `cmd/*` only wires things together; logic lives in `internal/`.
- `apiserver` → `service` → `store` and `model`. Reconcilers → `store`, `network`, `compute`, `labs`.
- `explain` and the `firewall` renderer are **pure**: they import only `model` and `semantics`. No I/O, no clock, no randomness.
- Only `internal/network/netns` calls `setns`.
- Engines (`network`, `compute`) never import `service` or `apiserver`.
- `lifecycle` is ephemeral admission/reference accounting, not a
  durable desired-state store; `leakcheck` consumes narrow observation
  interfaces and engine-independent model DTOs, not API/service decisions.
- The CLI talks to `nephosd` only through `pkg/client`.

## 14. Post-MVP architecture notes

These are directions, not decisions. Each gets an ADR when its milestone starts ([ROADMAP](ROADMAP.md)).

- **Terraform provider (M9):** a separate repository, `terraform-provider-nephos` (the registry naming convention), built on `pkg/client` and `terraform-plugin-framework`, with acceptance tests against a real appliance.
- **Load balancers (M10):** one namespace per selected subnet, each holding an ENI with security groups and running HAProxy. Internet-facing load balancers get public IPs. The DNS name resolves to the node addresses, and target health comes from HAProxy statistics.
- **Flow logs and counters (M11):** nftables `log group` → NFLOG → `nephosd`; records in AWS flow log format; capped retention in SQLite.
- **Volumes (M12):** Nephos-managed directories attached to running instances through mount propagation; snapshots by copy or reflink. Raw block devices arrive with the microVM backend.
- **Object storage (M13):** an S3-compatible server (SeaweedFS or Garage; MinIO is excluded because its community edition is in maintenance mode) behind Nephos's own bucket API. VPC gateway endpoints become route-table entries plus a policy.
- **Peering, private DNS, IPv6 (M14):** veth links between VPC namespaces with explicit non-transitive enforcement; resolver zones; a dual-stack renderer.
- **VM appliance and microVMs (M16):** the same appliance contents booted as a VM (Lima, WSL2, QEMU/KVM). A `compute.Runtime` implementation for Firecracker or Cloud Hypervisor on KVM hosts, with tap devices attached to the VPC router namespace instead of veth pairs.
