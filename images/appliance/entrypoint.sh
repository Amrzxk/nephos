#!/bin/sh
# Appliance-only preflight. A failed check must prevent nephosd from starting.
set -eu

fail() { echo "nephos appliance: $*" >&2; exit 1; }

[ -f /sys/fs/cgroup/cgroup.controllers ] || fail "cgroup v2 is required"
[ -w /sys/fs/cgroup/cgroup.subtree_control ] || fail "private cgroup root is not writable"

# cgroup v2 cannot delegate controllers from a cgroup holding processes.
# Move the appliance's own processes into a leaf first, inside its private
# cgroup namespace. The M0 SP1 report validated this on both target hosts.
mkdir -p /sys/fs/cgroup/init
while read -r pid; do
    [ -n "$pid" ] && echo "$pid" > /sys/fs/cgroup/init/cgroup.procs 2>/dev/null || true
done < /sys/fs/cgroup/cgroup.procs
for controller in $(cat /sys/fs/cgroup/cgroup.controllers); do
    echo "+$controller" > /sys/fs/cgroup/cgroup.subtree_control 2>/dev/null || true
done
for controller in memory pids cpu; do
    grep -qw "$controller" /sys/fs/cgroup/cgroup.subtree_control || fail "$controller controller could not be delegated"
done
memory_max=$(cat /sys/fs/cgroup/memory.max)
case "$memory_max" in
    ''|max|*[!0-9]*) fail "the appliance requires a finite memory limit" ;;
esac
[ "$memory_max" -ge 3221225472 ] || fail "at least 3 GiB of appliance memory is required"

mkdir -p /var/lib/nephos/containers /var/lib/nephos/runroot /run/libpod /run/crun /run/nephos /run/netns
available_kb=$(df -Pk /var/lib/nephos | awk 'NR == 2 {print $4}')
[ -n "$available_kb" ] && [ "$available_kb" -ge 2097152 ] || fail "at least 2 GiB free in nephos-data is required"

# Docker restarts the same container with its writable layer but a new mount
# namespace. Old /run/netns mountpoint files survive in that layer after their
# namespace bind mounts disappear. Give each start a fresh, private runtime
# directory so the SQLite startup sweep can rebuild namespaces by short index.
# The mount is inside the appliance, never a host mount or persistent volume.
mount -t tmpfs -o mode=0755,nosuid,nodev,noexec tmpfs /run/netns \
    || fail "could not initialize ephemeral network namespace directory"
mount --make-private /run/netns \
    || fail "could not make network namespace directory private"
mount -t tmpfs -o mode=0700,nosuid,nodev,noexec tmpfs /run/nephos \
    || fail "could not initialize private ephemeral hook directory"
mount --make-private /run/nephos \
    || fail "could not make hook directory private"

# Podman's persistent database/roots stay at the same graphroot. Only its
# ephemeral runroot, libpod tmpdir, and crun state are fresh on whole-appliance
# startup. Stale crun status files otherwise reject starting retained IDs.
# Never run this entrypoint as a daemon-only restart with live instances.
mount -t tmpfs -o mode=0700,nosuid,nodev,noexec tmpfs /var/lib/nephos/runroot \
    || fail "could not initialize ephemeral Podman runroot"
mount --make-private /var/lib/nephos/runroot \
    || fail "could not make Podman runroot private"
mount -t tmpfs -o mode=0700,nosuid,nodev,noexec tmpfs /run/libpod \
    || fail "could not initialize ephemeral libpod temporary directory"
mount --make-private /run/libpod \
    || fail "could not make libpod temporary directory private"
mount -t tmpfs -o mode=0700,nosuid,nodev,noexec tmpfs /run/crun \
    || fail "could not initialize ephemeral crun state directory"
mount --make-private /run/crun \
    || fail "could not make crun state directory private"

# The configured temp directory is explicitly pinned to Podman's validated
# rootful default in containers.conf; refuse changed persisted storage paths.
runtime_paths=$(podman info --format '{{.Store.RunRoot}} {{.Store.GraphRoot}}') \
    || fail "could not validate Podman storage configuration"
[ "$runtime_paths" = '/var/lib/nephos/runroot /var/lib/nephos/containers' ] \
    || fail "Podman storage paths differ from the retained-root configuration"

# Functional probes run only inside the appliance's own namespace. No module
# is explicitly loaded and no host network or firewall object is changed.
nft list ruleset >/dev/null 2>&1 || fail "nftables is unavailable"
ip link add nx-pf-dummy type dummy || fail "dummy interfaces are unavailable"
ip link delete nx-pf-dummy || fail "could not remove dummy preflight link"
ip link add nx-pf-v0 type veth peer name nx-pf-v1 || fail "veth interfaces are unavailable"
ip link delete nx-pf-v0 || fail "could not remove veth preflight link"
ip netns add nx-preflight || fail "network namespaces are unavailable"
ip netns delete nx-preflight || fail "could not remove preflight namespace"

# The built-in AMI is identified by its image ID (dist/amis.json), never by a
# tag: a kept volume may hold an older build under the same tag, and a rebuilt
# AMI must still be imported. nephosd registers it in SQLite at startup.
ami_id="$(grep -o '"image_id":"[0-9a-f]\{64\}"' /usr/local/share/nephos/amis.json | head -1 | cut -d'"' -f4)"
[ -n "$ami_id" ] || fail "built-in AMI manifest is missing its image ID"
if ! podman image exists "$ami_id"; then
    podman load -i /usr/local/share/nephos/ubuntu-24.04.oci.tar || fail "built-in AMI import failed"
fi
podman image exists "$ami_id" || fail "built-in AMI archive does not contain image $ami_id"

# This socket is appliance-private: no TCP listener, host mount, or instance
# mount. Supervise both children so runtime loss fails the appliance closed.
umask 077
mkdir -p /run/podman
chmod 0700 /run/podman
podman system service --time 0 unix:///run/podman/podman.sock &
podman_pid=$!
daemon_pid=""
guard_pid=""
cleanup() {
    trap - 0 INT TERM
    [ -z "$guard_pid" ] || kill "$guard_pid" 2>/dev/null || true
    [ -z "$daemon_pid" ] || kill "$daemon_pid" 2>/dev/null || true
    [ -z "$guard_pid" ] || wait "$guard_pid" 2>/dev/null || true
    # nephosd cancels/joins execs and stops retained instances while the
    # private Podman API is still alive. Never terminate both concurrently.
    [ -z "$daemon_pid" ] || wait "$daemon_pid" 2>/dev/null || true
    kill "$podman_pid" 2>/dev/null || true
    wait "$podman_pid" 2>/dev/null || true
}
trap cleanup 0
trap 'exit 143' TERM
trap 'exit 130' INT
runtime_ready=false
for attempt in $(seq 1 20); do
    if curl --max-time 1 --unix-socket /run/podman/podman.sock -fsS http://localhost/_ping >/dev/null 2>&1; then
        runtime_ready=true
        break
    fi
    sleep 0.5
done
[ "$runtime_ready" = true ] || fail "private Podman service did not become ready"
chmod 0600 /run/podman/podman.sock
"$@" &
daemon_pid=$!
(
    while curl --max-time 5 --unix-socket /run/podman/podman.sock -fsS http://localhost/_ping >/dev/null 2>&1; do
        sleep 1
    done
    echo "nephos appliance: private Podman service stopped responding" >&2
    kill "$daemon_pid" 2>/dev/null || true
) &
guard_pid=$!
set +e
wait "$daemon_pid"
daemon_status=$?
set -e
exit "$daemon_status"
