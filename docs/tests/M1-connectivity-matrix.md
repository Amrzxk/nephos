# M1 connectivity and isolation matrix

This matrix separates slice-2 VPC/subnet topology from slice-3 packet evidence.
The source behavior is
[ADR-0005](../adr/0005-nephos-owned-routed-network-plane.md); the M1 scope is
[ROADMAP](../ROADMAP.md#m1-thinnest-end-to-end-slice-two-instances-ping).
The executable rows are in `tests/vpc-subnet-smoke.sh`,
`tests/instance-ping-smoke.sh`, and privileged runtime/hook/network integration
tests. Slice 2 passed native Docker CI and WSL2. Slice-3 local privileged
WSL2/Docker Desktop results are from 2026-10-01. Native Ubuntu 24.04 also passes
all slice-3 cases, including the mandatory host nftables snapshot, in
[CI run 36973066755](https://github.com/Amrzxk/nephos/actions/runs/36973066755)
on 2026-10-02. Namespace and gateway
existence alone is not proof that packets traverse them. The
[local execution checkpoint](M1-slice3-local-verification.md) also records
the independent review, console-cancellation regression, and remaining gates.

The 2026-10-07 local [4B ownership/lifetime checkpoint](M1-slice4b-ownership-leak-local-verification.md)
reruns the complete privileged topology suite, including cross-subnet packets,
spoof counters and overlapping-VPC isolation, around exclusive orphan GC and
kernel-before-unlink cleanup. Owned rowless ENIs are removed while desired and
unmarked foreign neighbors survive; foreign address/route/rule/policy and alias
cases fail closed. This is new WSL2/Docker Desktop regression evidence, not an
extension of the historical native CI result or M1 reset closure.

| Case | AWS-style behavior / Nephos constraint | Slice and assertion |
|---|---|---|
| Two VPCs both `10.0.0.0/16` | VPC address spaces are independent; overlapping ranges are legal | Slice 2: both become `available`, have different `nx-vpc-*` namespace names/short indexes, and keep separate gateways. |
| Subnet `10.0.1.0/24` in VPC A and `10.0.2.0/24` in VPC B | Each subnet has a base+1 gateway in its own VPC router | Slice 2: `nxr0` has the expected `/32` only in its owning namespace; deletion removes it. |
| Appliance `down` then `up` | SQLite desired state reconstructs kernel state | Slice 2: IDs, namespaces/short indexes, and `/32` gateways survive a restart. |
| Host boundary | VPC topology stays inside the appliance, not the host namespace | Slice 2: host namespace inode, links, routes, policy rules, and (when readable) nftables are snapshotted before startup and compared after test-owned object cleanup. Native CI requires nftables inspection. |
| Cross-subnet ICMP in one VPC | The local route permits private connectivity between subnets | Slice 3: A/one `10.0.1.4` → A/two `10.0.2.4` receives all 3 replies and destination echo-request counters advance; reverse ping succeeds. Hook observer proves configured `eth0` before PID 1; integration tests inspect veth/MAC and `/32` routes. |
| Same-address VPC packet isolation | No crosstalk between VPCs with overlapping CIDRs | Slice 3: A and B both use `10.0.0.0/16`; A/one and B/overlap-source independently receive `.1.4`. B/source → B/remote-only `.1.5` succeeds and advances its counter. A/one → `.1.5` fails and B's request counter stays unchanged. A has no `.1.5` instance, so a failed return path cannot hide delivery. |
| Instance source spoof | Only the assigned private IP may source packets | Slice 3: after the correct-source positive control, A/one adds forged `.1.5` and sends 2 requests to A/two. Ping fails, the VPC anti-spoof counter advances by at least 2, and two's request count is unchanged. Removing the forged address restores successful ping. |
| Failed hook | Missing plumbing must fail closed | Slice 3: an instance-scoped test fault is recorded before the production hook executes; API reports `failed`, an unobserved generation and a hook-specific reason; Podman confirms PID 1 is not running. |
| Exec streams and safety ceiling | Console is labeled out-of-band; resource limits protect the appliance | Slice 3: non-TTY console preserves NUL bytes on separate stdout/stderr, stdin EOF/trailing output and exit 7. Bounded task creation reaches `pids.max=512`, is refused while existing tasks survive, releases its workers, and subsequent exec remains responsive. |
| Instance/ENI teardown | Termination frees resources only after runtime/network removal | Slice 3: terminate all instances through CLI, confirm no rows or managed Podman containers, then delete subnets/VPCs and confirm no namespaces. Test-owned Docker objects are removed and host namespace/links/routes/rules snapshots match. The additional mandatory host nftables snapshot passes on native Ubuntu; it was unavailable in the local WSL2 run. |
| Retained-root instance restart | SQLite and retained roots restore instance identity and data across appliance restart | 4A local WSL2/Docker smoke passes: four roots retain markers, instance/ENI IDs, private IPs, MACs and full Podman IDs across `down`/`up`; bidirectional cross-subnet ping returns. Missing provisioned-root/no-replacement is pinned by controller tests. Native Ubuntu: the instance smoke passed in CI on [PR #7](https://github.com/Amrzxk/nephos/pull/7); see [checkpoint](M1-slice4a-local-verification.md). |
| Runtime identity repair | Discovery cannot authorize deletion of a pre-existing retained root | 4A unit tests pass: stale nonempty/empty caches discover only the expected identity and CAS-rebind it; stale writes never delete rediscovered roots, terminate races remove only the intended instance, and another managed instance is preserved. Adapter method matrix rejects wrong/missing/contradictory markers with zero mutations. Real retained files are independently witnessed by the restart smoke. |
| Runtime-directory restart boundary | Volatile runtime state must not be mistaken for retained storage | 4A startup freshens private runroot `/var/lib/nephos/runroot`, libpod `/run/libpod`, and crun `/run/crun` before Podman use, retaining graphroot. Contract tests and local retained-ID restart pass. Controlled stale-crun reproduction and single-directory refresh preserve the exact root/marker. Daemon-only replacement is prohibited; active-session drain remains 4B. |
| Running-instance resync | Running state requires verified live networking | 4A local smoke deletes only a marked router ENI; the 60-second durable resync recreates it with unchanged identity/root and restores real ping. Privileged tests preserve healthy carrier state and source-check counters, repair missing policy, repair obsolete inode markers only on reciprocal pairs in pinned target namespaces, and refuse foreign/elsewhere-attached peers intact. Foreign policy fails closed without adoption. The privileged tests run in CI through `make test-integration`. |
| Whole-appliance console shutdown | Console cleanup and nested stops finish while Podman is available | 4B local WSL2 evidence ([checkpoint](M1-slice4b-lifecycle-local-verification.md)): active PTY/non-PTY sessions, blocked output and hook work are canceled and joined; nested instances stop gracefully and are joined before Podman exits. Recovered roots still contain their markers. The privileged tests run in CI through `make test-integration`. |
| Soft reset | `nephos reset` empties the workspace and proves no Nephos residue | 4C (simplified, [plan](../superpowers/plans/2026-11-13-m1-slice-4cd-simplified-reset.md)): creates refused during reset; instances → subnets → VPCs through the normal delete paths; exclusive orphan collection then the leak checker; success only when the check is complete and clean; timeout leaves resources marked so a rerun continues. `tests/reset-smoke.sh` passed locally on WSL2/Docker Desktop (2026-11-13): populated, repeated and empty resets all clean, and appliance netns, links, root nftables tables and Podman containers equal the post-`up` baseline. Native CI runs the same smoke. Crash-safe resumable reset is M8. |
| Owned orphan collection | Nephos markers discover candidates but deletion requires full ownership | 4B local WSL2 evidence ([checkpoint](M1-slice4b-ownership-leak-local-verification.md)), privileged tests in CI through `make test-integration`: collect rowless fully owned Podman/ENI/kernel orphans; reject foreign, incomplete, ambiguous or conflicting identities and root-netns aliases; record actionable failure instead of broad prefix deletion. |
| In-appliance leak closure | Unnamed namespaces and surviving references count as leaks | 4B checker implemented with local WSL2 evidence ([checkpoint](M1-slice4b-ownership-leak-local-verification.md)); 4C wires it into `nephos reset`. Before Docker teardown, join controllers/GC/hooks/consoles and inspect Podman objects, processes/cgroups, namespace handles/duplicates, sockets, links/routes/rules/rulesets and hook artifacts. Named namespace absence alone cannot pass. `/proc` corroborates process/FD ownership; it does not globally enumerate socket-only namespace references. |
| Hard reset and purge | Purge the verified old appliance independently of API/database health, then start fresh | 4D: ownership labels on both objects checked before any deletion; container removed by inspected ID; volume removed only if its creation time is unchanged; credential file removed; observed limits kept unless overridden; confirmation or `--yes` required. `tests/reset-smoke.sh` passed locally on WSL2/Docker Desktop (2026-11-13): new container ID, volume and token, preserved `--pids-limit 5000`, empty API and post-`up` baseline state; `down --purge` leaves no container, volume or token, and a second purge is a no-op. Native CI runs the same smoke. |
| Instance stop, start and reboot (M2 2A-2) | A stopped EC2 instance keeps its private IP and EBS root but sends and receives nothing; start and reboot keep both | `tests/instance-lifecycle-smoke.sh`: client in subnet b pings web in subnet a; after `stop` the ping fails while web's ENI and IP stay recorded and its root and marker are retained; after `start`, `reboot`, and an appliance `down`/`up` with web stopped then started, the same IP answers again. Native CI runs it in `make e2e`. |
| Terminated address release (M2 2A-2/2A-3) | Termination releases the private IP; the record stays visible without network fields | Same smoke: after terminating a stopped web, its container is gone, the next launch in subnet a gets web's IP, and the terminated record shows no subnet, IP or ENI. |
| Full M1 demo and host/platform boundaries | Recovery/reset and real packets must pass on supported platforms | Slice 4 planned, not run: freshly built full demo/e2e on native Ubuntu 24.04 (CI) and manually on Windows 10 with Docker Desktop, from both PowerShell (`nephos.exe`) and WSL2. Compare host snapshots around inner operations from a stable post-`up` baseline and separately before/after the whole lifecycle; native nftables required, WSL unavailability explicit. Publish evidence before teardown. |

4A and 4B rows have local evidence in their checkpoints, and the native
Ubuntu smoke passed on [PR #7](https://github.com/Amrzxk/nephos/pull/7).
The reset, hard-reset and full-demo rows are **planned and not run**. Their deterministic fixtures,
negative controls, leak-observation boundary and evidence requirements are in
the [slice-4 verification plan](M1-slice4-verification-plan.md). They do not
supersede the historical slice-3 checkpoint or mark M1 acceptance complete.

Security groups and NACLs are M4, not M1; their packet matrix will be added
with their implementation. DNS/IMDS is M2, and internet edge routing is M3.
