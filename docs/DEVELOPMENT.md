# Developing Nephos

This is the setup guide. For *what to build and why*, read
[AGENTS.md](../AGENTS.md), [ARCHITECTURE.md](ARCHITECTURE.md), and
[ROADMAP.md](ROADMAP.md). For how to submit, read
[CONTRIBUTING.md](../CONTRIBUTING.md).

## What you need

| | |
|---|---|
| **Go** | The version pinned in `go.mod` (currently 1.27.5) |
| **Docker** | Docker Engine on Linux, or Docker Desktop on Windows/macOS. Must be **rootful** and on a **cgroup v2** host |
| **golangci-lint** | v2.15.0, for `make lint` |
| **Node 22** | Only from M6 onward, for the web console |

Integration and end-to-end tests additionally need Docker and the ability to run
a **privileged** container.

## Linux

```bash
sudo apt-get install -y build-essential git jq
# Go: use the official tarball, not the distribution package, which lags.
curl -fsSLO https://go.dev/dl/go1.27.5.linux-amd64.tar.gz
sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf go1.27.5.linux-amd64.tar.gz
echo 'export PATH="/usr/local/go/bin:$HOME/go/bin:$PATH"' >> ~/.bashrc && . ~/.bashrc

go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0

git clone https://github.com/Amrzxk/nephos.git ~/src/nephos
cd ~/src/nephos && make ci
```

This is the primary CI target.

## Windows with WSL2 and Docker Desktop

This is the maintainer's platform, and it has three traps worth stating plainly.

**1. Keep the working copy on the WSL ext4 filesystem.** Use `~/src/nephos`, not
`/mnt/c/...` or `/mnt/f/...`. The Windows mount is slow, does not preserve Unix
permissions, and will mangle line endings. `.gitattributes` enforces LF, but the
filesystem is still the wrong place for the repository.

**2. There are usually several WSL distributions, and the default is often
`docker-desktop`.** Always name the one you mean:

```powershell
wsl -l -v                    # find yours
wsl -d Ubuntu-24.04          # not just `wsl`
```

**3. Do not pass inline scripts from PowerShell into `bash -lc`.** PowerShell
mangles the quoting and silently corrupts the command. Write the script to a file
and run that:

```powershell
wsl -d Ubuntu-24.04 -- bash /mnt/c/path/to/script.sh
```

Setup inside WSL is then identical to the Linux instructions above. Enable
Docker Desktop's WSL integration for your distribution so that `docker` works
from inside WSL.

If you lose the password for your WSL user, `wsl -d Ubuntu-24.04 -u root` gets
you a root shell without one.

**Using the CLI from PowerShell.** Building and testing happen inside WSL, but
learners can also run the native Windows CLI. `make cross` produces
`dist/nephos_windows_amd64.exe`; it talks to Docker Desktop through its
named pipe and keeps its credential in `%USERPROFILE%\.nephos\credentials`,
restricted to your user with an owner-only ACL. The WSL CLI and the Windows
CLI keep separate credential files; each one refreshes its copy on
`nephos up`. You can sanity-check Windows behavior from WSL, because WSL can run
Windows executables:

```bash
GOOS=windows go test -c -o /mnt/c/Users/Public/nephos-cli.test.exe ./cmd/nephos
/mnt/c/Users/Public/nephos-cli.test.exe -test.count=1
```

## macOS

Docker Desktop, OrbStack or Colima, then the Linux instructions with Homebrew in
place of apt. The CLI follows the active Docker context (`docker context show`),
so it reaches the same daemon as `docker` without setting `DOCKER_HOST`.
macOS is **best effort and not yet validated**: no appliance spike has run on a
Mac ([ARCHITECTURE §12](ARCHITECTURE.md#12-platform-support)). Reports from
Mac users are very welcome.

## The build targets

```bash
make build        # the three binaries into bin/
make test         # unit and golden tests
make test-race    # the same under the race detector (needs cgo; Linux)
make test-update  # regenerate golden files
make lint         # golangci-lint
make fmt-check    # fail if anything is unformatted
make cross        # all six release targets, CGO_ENABLED=0
make ami          # the built-in Ubuntu 24.04 AMI: OCI archive plus dist/amis.json (dev-ami is an alias)
make ami-check    # build the AMI twice without a cache and fail if the images differ
make appliance    # local appliance image, after make ami
make dev-up       # ami + appliance + build, then (re)start the appliance on the new image
make test-integration  # privileged kernel/Podman tests in a throwaway appliance (after make appliance)
make generate     # generated API server, Go client and sqlc store code
make generate-check    # fail if generated code is stale
make tidy-check   # fail if go.mod/go.sum are not tidy
make vuln         # govulncheck at the version pinned in the Makefile
make ci           # every Go check a pull request runs (the Docker jobs are separate)
make clean
```

`make web` remains a placeholder until M6. `make ci` matches the Go jobs in
CI. The native-Docker job runs `make test-integration`, then the same
real-appliance suites as `make e2e`, in the same order, ending with the M1
demo (`tests/m1-e2e.sh`); a contract test keeps the two lists identical.
Each suite starts its own throwaway appliance and refuses to touch an
existing `nephos` container or `nephos-data` volume.

**Integration tests never run on your host.** Files tagged
`//go:build linux && integration` create real namespaces, veths, nftables state
and Podman containers. `make test-integration` compiles them on the host, copies
them into a fresh privileged fixture appliance (production entrypoint,
`sleep infinity` instead of `nephosd`, labelled `io.nephos.test=true`), runs
them there with `NEPHOS_IN_APPLIANCE=1`, and removes the fixture afterwards.
The leak-checker package runs last because its final test proves that the
appliance holds no Nephos-owned state. Pass package paths to the script to run
a subset: `bash tests/integration-in-appliance.sh ./internal/network/netns`.

## M1 local appliance workflow

Slices 1 and 2 are implemented and merged. Slice 3 is implemented in
[PR #6](https://github.com/Amrzxk/nephos/pull/6): instance/ENI state, fail-closed boot plumbing, real
cross-subnet ping, a 512-task instance ceiling, and interactive PTY/non-PTY
command consoles. WSL2/Docker Desktop tests and native Ubuntu
[CI run 36973066755](https://github.com/Amrzxk/nephos/actions/runs/36973066755)
pass, including the native host nftables check. The
[roadmap](ROADMAP.md#m1-thinnest-end-to-end-slice-two-instances-ping) tracks
completion. Retained instance-root restart recovery, reset, leak closure and
the replayable demo ([docs/demos/M1.md](demos/M1.md), automated as
`tests/m1-e2e.sh`) arrived in slice 4.

Run these commands inside native Linux or WSL2, not PowerShell. Docker must be
rootful, support cgroup v2 and privileged containers, expose a Linux 5.15+
kernel, and have **at least 6 GiB** available so the default 4 GiB appliance
fits alongside Docker and BuildKit. The `nephos-data` volume needs at least
2 GiB free. On WSL2, change the WSL/Docker Desktop memory allocation and
restart WSL before relying on the new limit. Check what Docker actually sees:

```bash
docker info --format 'Memory bytes={{.MemTotal}} Cgroups={{.CgroupVersion}} CPUs={{.NCPU}}'
```

Build the two images locally, then start the appliance:

```bash
make ami             # dist/ubuntu-24.04.oci.tar and dist/amis.json; creates/reuses the nephos-oci Buildx builder
make appliance       # nephos-appliance:dev, containing the AMI archive
make build           # bin/nephos and appliance binaries
bin/nephos up        # 4 GiB, 2 CPUs, 4096 PIDs by default
bin/nephos status
awk '{printf "header = \"Authorization: Bearer %s\"\n", $0}' ~/.nephos/credentials \
  | curl -fsS --config - http://127.0.0.1:7788/v1/version
bin/nephos down      # stop only; preserve the data volume and token
bin/nephos up        # reuses the same container, volume, and token
```

`make ami` uses a dedicated `docker-container` Buildx builder, not the
user's default builder. Docker Desktop sometimes hangs while it creates that
builder's BuildKit container. If the builder does not start within 90
seconds (`DEV_AMI_BOOTSTRAP_TIMEOUT`), the target falls back to the built-in
`default` builder. That builder writes the same OCI archive, but only when
Docker's containerd image store is enabled (the Docker Desktop default since
4.34). Run `make ami DEV_AMI_BUILDER=default` to skip the wait.

Two clean builds of the AMI give the same image, and CI checks it with
`make ami-check` (about 3 minutes). Its Dockerfile pins the base image by
digest and the packages to a dated snapshot of the Ubuntu archive, so security
updates arrive only when someone moves the pins. Move all three together:

```bash
docker buildx imagetools inspect ubuntu:24.04 --format '{{.Manifest.Digest}}'   # the FROM line
date -u -d '2027-01-15 00:00:00' +%s   # SOURCE_DATE_EPOCH for APT_SNAPSHOT=20270115T000000Z
```

The same image on every machine is not promised: another BuildKit version may
write the archive differently.

`make appliance` deliberately refuses to build if
the AMI archive is absent; rebuild both after changing the AMI definition.
The CLI does not download or build either image; publishing them belongs to
M8. The appliance imports the AMI whenever its image ID (from
`dist/amis.json`) is missing, so `make dev-up` also loads a rebuilt AMI onto a
kept volume, and `nephosd` registers it as `ami-` plus the first 17 hex
characters of that ID. Earlier builds stay listed, and instances keep the AMI
they launched from. The sole workspace is implicit and named `default`.

Create a VPC explicitly, then create a subnet inside it. Names are
case-sensitive and may contain spaces or UTF-8 characters:

```bash
bin/nephos vpc create 'Lab East' --cidr-block 10.0.0.0/16 --wait
bin/nephos subnet create 'App α' --vpc 'Lab East' \
  --cidr-block 10.0.1.0/24 --availability-zone local-1a --wait
bin/nephos vpc describe 'Lab East' -o json
bin/nephos subnet list --limit 50 -o json
```

`vpc` and `subnet` support `create`, `list`, `describe`, and `delete`.
Describe/delete references accept an ID or exact name. Lists return one
stable ID-ordered page; `--limit` and `--page-token` select later pages.
`-o json` prints the API object or page. `--wait` polls until availability,
failure, or timeout (two minutes by default, overridden with `--timeout`).
Delete with `--wait` succeeds only after the resource disappears. Resource
commands use the locally stored token and never contact the Docker Engine.
For `delete --wait -o json`, the output is the original API-accepted deletion
object; the successful exit code confirms that the later GET returned 404.

Instances resolve names through their VPC's DNS server. Private names such as
`ip-10-0-1-4.local-1.compute.internal` need `enable_dns_hostnames`, which is
off in a new VPC, as in AWS. Turn it on at creation or later; it applies to
the next query:

```bash
bin/nephos vpc modify 'Lab East' --enable-dns-hostnames
bin/nephos vpc modify 'Lab East' --enable-dns-hostnames=false
```

Key pairs hold the public half of an SSH key. `create` saves the private key
to a new file only you can read; Nephos keeps no copy, so a lost file means
deleting the key pair and creating it again. It refuses to overwrite a file,
and refuses a filesystem that can't keep the file private (in WSL, a Windows
drive such as `/mnt/c`). `import` registers a key you already have:

```bash
bin/nephos key-pair create me --output-file ~/.ssh/nephos-me.pem
bin/nephos key-pair import laptop --public-key file://~/.ssh/id_ed25519.pub
bin/nephos key-pair list
bin/nephos key-pair delete laptop      # instances launched with it are unaffected
```

Run two instances in different subnets, then send real packets through their
VPC. Instances default to `t3.micro` (2 vCPU, 1 GiB, 512 tasks); pass
`--instance-type t3.nano|t3.micro|t3.small|t3.medium` to choose another.
They launch from the newest `ubuntu-24.04` AMI unless `--ami` names another
AMI or an `ami-` ID, and are named for their address (`ip-10-0-1-4`). On
first boot cloud-init installs the key chosen with `--key-name` for the
`ubuntu` user and runs `--user-data` (text, or `file://` and a path; at most
16 KiB, saved with LF line endings). Its output is in
`/var/log/cloud-init-output.log`. Until M3, SSH works from one instance to
another, not from your machine.
The memory limits of all instances may total 4× the appliance memory
(16 GiB with the default `--memory 4g`); beyond that, `instance run` fails
with `InsufficientInstanceCapacity`:

```bash
bin/nephos subnet create 'App β' --vpc 'Lab East' \
  --cidr-block 10.0.2.0/24 --availability-zone local-1b --wait
bin/nephos ami list                    # the built-in ubuntu-24.04 AMI and its image digest
bin/nephos instance run one --subnet 'App α' --wait -o json
bin/nephos instance run two --subnet 'App β' --instance-type t3.nano --wait -o json
bin/nephos instance list --limit 50 -o json
bin/nephos console one -- ping -c 3 10.0.2.4
bin/nephos console one                 # local terminal required; interactive Bash
bin/nephos instance stop one --wait    # same root and private IP; no capacity held
bin/nephos instance start one --wait
bin/nephos instance reboot one --wait  # state stays running; /run is fresh
bin/nephos instance console-output one # last 64 KiB of the boot console
bin/nephos instance terminate one --wait
bin/nephos instance terminate two --wait
```

`instance run|list|describe|stop|start|reboot|terminate|console-output`
resolves exact case-sensitive names or IDs; name resolution reads all pages
and prefers a live instance over a terminated one of the same name. A
terminated instance stays listed for an hour with no subnet, private IP or
ENI; its name and address can be reused at once. `--wait` reports
running (stopped for `stop`), failed reason, removal or a timeout; `reboot
--wait` returns once `observed_generation` catches up, because the state stays
`running`. Starting needs capacity like a launch, and `stop`, `start` or
`reboot` in the wrong state fails with `IncorrectInstanceState`; `--timeout` overrides the two-minute default. Run retries
retain one idempotency key. `terminate --wait -o json` returns the original
accepted deletion object once removal has been confirmed.

Console command mode uses exact argv, no implicit shell and no PTY. Redirect
stdin/stdout normally; stdout/stderr bytes remain distinct and remote exit
codes propagate to the CLI. The serial/exec label goes to stderr. Interactive
mode runs `/bin/bash`, transfers resize changes and restores terminal settings
on exit/error/interruption. Both use the same authenticated, instance-scoped
[WebSocket protocol](../api/console-v1.md); packets sent inside the instance
still traverse the VPC. A connection without a valid final exit and normal
closure fails. Native Windows/macOS console runtime QA is not yet established;
project commands remain supported inside Linux or WSL2. Pending pipe/terminal
output writes are bounded to ten seconds and observe cancellation, including
when stderr cannot accept diagnostics. Linux uses private nonblocking stream
handles without changing caller flags; Darwin's best-effort implementation
temporarily sets shared output nonblocking flags and restores them on normal
session cleanup. Redirected regular files keep their offset/append behavior;
blocking filesystem I/O is not a poller-cancellable stream.

### Activating rebuilt development images

An existing Docker container keeps the image it was created from. Ordinary
`nephos down && nephos up` deliberately restarts that same container, so
rebuilding `nephos-appliance:dev` alone does not activate new daemon code.
For an **appliance-only** change, `make dev-up` rebuilds everything and replaces
only a Nephos-owned container, keeping the data volume and API token. By hand,
that is:

```bash
make appliance
bin/nephos down
test "$(docker inspect -f '{{index .Config.Labels "io.nephos.appliance"}}' nephos)" = true
docker rm nephos
bin/nephos up
```

`make dev-up` also activates an **AMI change**: the new image is imported next
to the old one, new instances use it, and existing instances keep the AMI they
launched from. To start over with a fresh volume instead, use the commands
below. They **permanently delete all Nephos state in that volume**, including
nested instances and the previous API token. Back up anything you need first,
and do not use them on a volume you want to keep:

```bash
make ami
make appliance
bin/nephos reset --hard   # asks for confirmation; --yes in scripts
```

`reset --hard` refuses unless both the `nephos` container and the
`nephos-data` volume carry the `io.nephos.appliance` label, removes the
container by its inspected ID, removes the volume only if its creation time is
unchanged, deletes `~/.nephos/credentials`, and then starts a fresh appliance
with the old CPU, memory and PID limits unless you pass new ones.
`bin/nephos down --purge` does the same removal without starting again. If no
`nephos` container exists yet, just build and run `bin/nephos up`.

The API token lives in the `nephos-data` volume. On first startup, the
CLI copies it through Docker's archive API to
`~/.nephos/credentials` with mode `0600` (an owner-only ACL on Windows). Keep that file private; do
not paste its contents into an issue or put the token in an environment
variable or command argument. The API binds only to
`127.0.0.1:7788`; only `/v1/health` is public.

The appliance is privileged and should be treated as root-equivalent on a
native Linux host. The test scripts refuse to touch a pre-existing
`nephos` container or `nephos-data` volume; the CLI smoke uses a
temporary HOME so it cannot replace your normal credential:

```bash
bash tests/appliance-smoke.sh
bash tests/appliance-cli-smoke.sh
bash tests/vpc-subnet-smoke.sh
bash tests/instance-ping-smoke.sh
```

The VPC/subnet script requires locally built images and `bin/nephos`, `jq`, Docker,
and permission to run a privileged appliance. It creates overlapping-CIDR
VPCs in separate namespaces, checks subnet gateways, authentication, durable
events, pagination, restart persistence, and deletion. It snapshots host
network objects before the appliance starts and after its test-owned
container/volume are removed. Native CI installs `nftables` and requires
readable host rules; a WSL2 host without `nft` reports that part as unavailable.
The instance script adds real bidirectional pings, an overlapping-VPC fixture
with a remote-only destination counter, source spoof/drop witnesses, a
pre-PID-1 hook observer and forced failure, console NUL bytes/EOF/exit 7, the
bounded 512-task probe, and instance/network teardown. Its helpers are built
locally and copied only into the test-owned appliance; they are never shipped.
Failure evidence stays in the printed `/tmp/nephos-instance-smoke.*` directory;
cleanup verifies container identity and volume creation time/ownership labels.
Every suite sources `tests/lib/unexpected-error.sh` after
`set -Eeuo pipefail`: when a command fails outside an explicit `fail`, its
ERR trap names the command, line and calling functions before the EXIT
cleanup runs. Capture an expected failure with `|| status=$?` rather than
`set +e`, which the trap would still report.
The [M1 connectivity matrix](tests/M1-connectivity-matrix.md) records the
exact packet paths and distinguishes local 4A restart proof from pending reset.

### Slice-4 recovery and reset workflow

4A (retained-root recovery) and 4B (lifecycle, ownership inventory, orphan
collection, leak checker) are in [PR #7](https://github.com/Amrzxk/nephos/pull/7).
4C adds the soft reset; 4D adds `nephos down --purge` and `nephos reset --hard`;
4E adds the replayable `docs/demos/M1.md` and a real `make e2e`. The
[simplified reset plan](superpowers/plans/2026-11-13-m1-slice-4cd-simplified-reset.md)
is current; the older slice-4 design and plan remain as history. The
[ROADMAP](ROADMAP.md) records what has landed.

```text
nephos down
nephos up             # same instance IDs, ENIs, MACs, private IPs, roots and files
nephos reset          # remove every instance, subnet and VPC, then run the leak check
nephos reset --timeout 10m -o json   # longer budget, machine-readable result
bash tests/reset-smoke.sh            # throwaway appliance; refuses an existing nephos container
```

`nephos reset` exits 0 only when the workspace is empty and the in-appliance
leak check is complete and clean. `LeakDetected` lists each finding;
`ResetTimeout` means resources are still being removed, and rerunning the
reset continues. Creates fail with `ResetInProgress` while a reset runs.

4A recovery keeps the original Podman container and writable root;
it fails the instance visibly if a provisioned root is missing, rather than
booting an empty replacement. Fresh private runtime directories at
`/var/lib/nephos/runroot`, `/run/libpod`, and `/run/crun` are prepared before
the first Podman call on each whole-appliance start. The configured durable
and runroot paths are validated before serving the daemon; graphroot is
retained. A daemon-only restart must
preserve the live runtime directories.
An already-running instance needs verified ENI plumbing before it is reported
running; healthy observation must not flap links or reset source-check counters.
Task 3 joins console cleanup and gracefully stops nested instances before
stopping Podman. Daemon cleanup has a shared 25-second budget, with at most
15 seconds within it for all nested stops; Docker allows 35 seconds. The
Task 3 fixture proves supervisor/init disappearance and empty instance
cgroups before outer teardown; the historical 4A restart smoke alone does
not prove this. No new learner stop/start command or console protocol exists.

Soft reset is synchronous; see the workflow above for its exit codes. Hard
reset and `down --purge` bypass the API and SQLite, so they work when the
appliance is unhealthy. They check ownership of both Docker objects before
deleting anything, skip objects that are already gone, and never call `up`
after a refused or failed purge.

Future e2e runs must build the development AMI, appliance, CLI and test-only
helpers from the candidate source, and record exact source/image/package
versions. They use a private credential directory and refuse pre-existing
objects. The leak assertion runs inside the still-live appliance after joined
controller/GC/hook/console barriers, before test-owned Docker teardown.
Snapshots around inner recovery/reset operations use a stable post-`up`
host baseline; a separate comparison covers the whole appliance lifecycle.
Native Ubuntu 24.04 CI must read host nftables. Windows 10 with WSL2 and
Docker Desktop requires a fresh manual full-demo run; an unavailable WSL
nftables check must be recorded explicitly. Cross-builds do not establish
native Windows/macOS console behavior. Slice-3 smoke results remain their
historical evidence and do not close these slice-4 gates.

### Why `make test-race` sets `CGO_ENABLED=1`

Everything Nephos *ships* is built with `CGO_ENABLED=0`, so release tooling can
cross-compile all six targets with a pure-Go SQLite driver
([ADR-0002](adr/0002-go-for-control-plane-and-cli.md)). The race detector needs
cgo, but a race-detector test run is not a shipped artifact — and it is how
[RISKS T8](RISKS.md#t8-go-and-network-namespace-pitfalls) (goroutines migrating
between network namespaces) gets caught. Do not "fix" this by dropping `-race`.

## Running the spikes

M0's spikes are throwaway experiments that validate the riskiest assumptions
before M1 starts. Their code lives under `spikes/` as separate Go modules
(root `go test ./...` does not cover them); their **reports** are the
deliverable and live in [docs/spikes/](spikes/).

```bash
./spikes/run.sh all     # or sp1, sp2, sp3, sp4
```

They need Docker and will start a privileged container. They clean up after
themselves; if one is interrupted, `./spikes/run.sh clean` removes what it left.

The same spikes run on a native-Linux GitHub runner through the **Spikes**
workflow (`workflow_dispatch`), which is how the "passes on Ubuntu 24.04 *and*
WSL2" acceptance criterion gets both of its legs.

## Layout

The repository structure and the dependency rules between packages are specified
in [ARCHITECTURE §13](ARCHITECTURE.md#13-repository-structure). The ones the
linter enforces for you:

- `internal/network` and `internal/compute` never import `internal/service` or
  `internal/apiserver`;
- `internal/explain`, `internal/semantics`, and the firewall renderer do no I/O
  and use no clock or randomness;
- library code logs with `log/slog`, never `fmt.Print*`;
- `context.Context` is the first parameter, and `context.Background()` appears
  only in `main` and tests.

A rule that still needs explicit review beyond the linter: **only
`internal/network/netns` may switch network namespaces**, and a thread that
switched namespace is never returned to the scheduler. The package now exists;
its unit and privileged integration tests cover the namespace boundary.

## Troubleshooting

**`-race requires cgo`** — you ran `go test -race` with `CGO_ENABLED=0`. Use
`make test-race`, which sets it correctly.

**`golangci-lint not found`** — `make lint` prints the exact `go install` line.

**Docker works in PowerShell but not in WSL** — enable Docker Desktop's WSL
integration for your distribution (Settings → Resources → WSL integration).

**Integration tests fail with permission errors** — they need a privileged
container. Rootless Docker is not supported
([ARCHITECTURE §12](ARCHITECTURE.md#12-platform-support)).
