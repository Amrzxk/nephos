#!/usr/bin/env bash
# M2 slice 2B-3: the metadata service and cloud-init, on real instances. An
# instance launched right after its VPC runs its user data once, authorizes its
# key pair for ubuntu, and accepts SSH from another instance. IMDSv2 can be
# required or the service disabled per instance. The median boot-to-sshd time
# of five launches stays under 5 s, measured from the runtime's start to a TCP
# connection on port 22 from another instance.
#
# Requires: make ami appliance build, Docker, jq. Refuses to touch an existing
# `nephos` container or `nephos-data` volume.
set -Eeuo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib/unexpected-error.sh"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"
fail() { echo "cloud-init-smoke: FAIL $*" >&2; exit 1; }
passed() { echo "cloud-init-smoke: PASS $*"; }
for tool in docker jq; do
    command -v "$tool" >/dev/null || fail "required tool $tool is missing"
done
if docker container inspect nephos >/dev/null 2>&1; then fail "container nephos already exists; refusing to replace it"; fi
if docker volume inspect nephos-data >/dev/null 2>&1; then fail "volume nephos-data already exists; refusing to replace it"; fi
docker image inspect nephos-appliance:dev >/dev/null || fail "run make ami appliance first"
test -x bin/nephos || fail "run make build first"

test_home="$(mktemp -d /tmp/nephos-cloud-init-smoke.XXXXXX)"
[[ "$test_home" == /tmp/nephos-cloud-init-smoke.* ]] || fail "unexpected temporary home"
container_id=""
volume_created=""
cleanup() {
    local result=$?
    trap - EXIT
    if [ -n "$container_id" ]; then
        if [ "$(docker inspect -f '{{.Id}}' nephos 2>/dev/null || true)" = "$container_id" ] &&
           [ "$(docker inspect -f '{{index .Config.Labels "io.nephos.appliance"}}' nephos 2>/dev/null || true)" = true ]; then
            [ "$result" -eq 0 ] || docker logs nephos 2>&1 | tail -100 >&2 || true
            docker rm -f "$container_id" >/dev/null || result=1
        else
            echo "cloud-init-smoke: test container identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ -n "$volume_created" ]; then
        if [ "$(docker volume inspect -f '{{.CreatedAt}}' nephos-data 2>/dev/null || true)" = "$volume_created" ] &&
           [ "$(docker volume inspect -f '{{index .Labels "io.nephos.appliance"}}' nephos-data 2>/dev/null || true)" = true ]; then
            docker volume rm nephos-data >/dev/null || result=1
        else
            echo "cloud-init-smoke: test volume identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ "$result" -eq 0 ]; then
        rm -r -- "$test_home"
    else
        rm -f -- "$test_home"/*.pem
        echo "cloud-init-smoke: evidence retained at $test_home (private keys removed)" >&2
    fi
    exit "$result"
}
trap cleanup EXIT

cli() { HOME="$test_home" bin/nephos "$@" </dev/null; }

cli up --memory 3g >/dev/null
container_id="$(docker inspect -f '{{.Id}}' nephos)"
volume_created="$(docker volume inspect -f '{{.CreatedAt}}' nephos-data)"

# Runs a command on an instance. Its stdin is the caller's, so a private key
# reaches the instance without touching the appliance's disk.
on() { local name="$1"; shift; HOME="$test_home" bin/nephos console "$name" -- "$@" 2>>"$test_home/console.stderr"; }
field() { jq -r ".$2" <<<"$1"; }

pem="$test_home/me.pem"
cli key-pair create me --output-file "$pem" >/dev/null 2>&1 || fail "key-pair create"
cat >"$test_home/user-data.sh" <<'SCRIPT'
#!/bin/bash
echo "ran as $(id -un)" >>/var/lib/user-data-marker
SCRIPT

# No --wait before the launches: an instance must not start until its VPC's
# metadata service answers, or cloud-init would quietly do nothing.
cli vpc create lab --cidr-block 10.0.0.0/16 >/dev/null
cli subnet create a --vpc lab --cidr-block 10.0.1.0/24 --availability-zone local-1a >/dev/null
cli subnet create b --vpc lab --cidr-block 10.0.2.0/24 --availability-zone local-1b >/dev/null
web="$(cli instance run web --subnet a --key-name me --user-data "file://$test_home/user-data.sh" --http-tokens required --wait -o json)"
client="$(cli instance run client --subnet b --wait -o json)"
web_ip="$(field "$web" private_ip)"
[ "$(jq -c .metadata_options <<<"$web")" = '{"http_endpoint":"enabled","http_put_response_hop_limit":1,"http_tokens":"required"}' ] || fail "web's metadata options: $web"
[ "$(field "$client" metadata_options.http_tokens)" = optional ] || fail "client's metadata options: $client"
if grep -q user_data <<<"$web$(cli instance describe web -o json)"; then fail "the API returned user data"; fi

for name in web client; do
    on "$name" cloud-init status --wait </dev/null >/dev/null || fail "cloud-init on $name: $(on "$name" cloud-init status --long </dev/null)"
    status="$(on "$name" cloud-init status --long </dev/null)"
    grep -q '^status: done' <<<"$status" && grep -q '^errors: \[\]' <<<"$status" && grep -q '^recoverable_errors: {}' <<<"$status" ||
        fail "cloud-init on $name: $status"
    grep -q 'DataSourceNephos' <<<"$status" || fail "cloud-init on $name did not use the metadata service: $status"
done
[ "$(on web cat /var/lib/user-data-marker </dev/null)" = "ran as root" ] || fail "user data did not run once as root on web"
passed "cloud-init reads the metadata service without errors and runs user data, also with IMDSv2 required"

on client sh -c 'umask 077; cat >/root/me.pem' <"$pem"
ssh_web() { on client ssh -i /root/me.pem -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o ConnectTimeout=5 "$@" </dev/null; }
[ "$(ssh_web "ubuntu@$web_ip" 'echo "$(whoami)@$(hostname) $(sudo cat /var/lib/user-data-marker)"')" = "ubuntu@ip-${web_ip//./-} ran as root" ] ||
    fail "ssh from client to web: $(tail -5 "$test_home/console.stderr")"
if ssh_web "root@$web_ip" true; then fail "the key logs in as root"; fi
if on client ssh -o BatchMode=yes -o StrictHostKeyChecking=accept-new "ubuntu@$web_ip" true </dev/null; then fail "ssh works without the key"; fi
passed "ubuntu accepts SSH with the key pair from an instance in another subnet, and only with it"

metadata=http://169.254.169.254/latest
code() { local name="$1"; shift; on "$name" curl -sS -m 5 -o /dev/null -w '%{http_code}' "$@" </dev/null; }
[ "$(code web "$metadata/meta-data/instance-id")" = 401 ] || fail "IMDSv1 with http_tokens=required did not get 401"
# shellcheck disable=SC2016 # expands inside the instance
v2='token="$(curl -sS -m 5 -X PUT -H "X-aws-ec2-metadata-token-ttl-seconds: 60" '"$metadata"'/api/token)" && curl -sS -m 5 -H "X-aws-ec2-metadata-token: $token" '"$metadata"'/meta-data/instance-id'
for name in web client; do
    [ "$(on "$name" sh -c "$v2" </dev/null)" = "$(jq -r .id <<<"${!name}")" ] || fail "the IMDSv2 flow on $name"
done
[ "$(on client curl -sS -m 5 "$metadata/meta-data/instance-id" </dev/null)" = "$(field "$client" id)" ] || fail "IMDSv1 on client"
[ "$(code client "$metadata/user-data")" = 404 ] || fail "client has no user data but did not get 404"
cli instance run dark --subnet a --http-endpoint disabled --wait >/dev/null
[ "$(code dark "$metadata/meta-data/")" = 403 ] || fail "a disabled metadata service did not answer 403"
cli instance terminate dark --wait >/dev/null
passed "tokens work, IMDSv1 gets 401 when they are required, and a disabled service answers 403"

# A later boot while the metadata service is unreachable, as when the
# appliance stops at that moment. web must remain the same instance: were it
# new to cloud-init, SSH clients would see another host key.
on web sh -c 'cat >/etc/systemd/system/no-metadata.service && systemctl enable no-metadata' >/dev/null <<'UNIT'
[Unit]
DefaultDependencies=no
Before=cloud-init-local.service
[Service]
Type=oneshot
ExecStart=/usr/sbin/ip route add unreachable 169.254.169.254
[Install]
WantedBy=cloud-init-local.service
UNIT
cli instance stop web --wait >/dev/null
cli instance start web --wait >/dev/null
on web cloud-init status --wait >/dev/null </dev/null || fail "cloud-init without metadata on a later boot"
if on web curl -sS -m 5 "$metadata/" >/dev/null </dev/null; then fail "web still reaches the metadata service"; fi
[ "$(on web cat /var/lib/cloud/data/instance-id </dev/null)" = "$(field "$web" id)" ] || fail "cloud-init took web for another instance"
ssh_web "ubuntu@$web_ip" true || fail "ssh after a boot without metadata: $(tail -5 "$test_home/console.stderr")"
on web systemctl disable no-metadata >/dev/null </dev/null
passed "an instance keeps its identity and SSH host keys when a later boot finds no metadata service"

cli instance stop web --wait >/dev/null
cli instance start web --wait >/dev/null
cli down >/dev/null
cli up --memory 3g >/dev/null
container_id="$(docker inspect -f '{{.Id}}' nephos)"
on web cloud-init status --wait >/dev/null </dev/null || fail "cloud-init after a restart"
[ "$(on web cat /var/lib/user-data-marker </dev/null)" = "ran as root" ] || fail "user data ran again on a later boot"
[ "$(on web sh -c "$v2" </dev/null)" = "$(field "$web" id)" ] || fail "no metadata after an appliance restart"
ssh_web "ubuntu@$web_ip" true || fail "ssh after a restart: $(tail -5 "$test_home/console.stderr")"
passed "user data runs only on the first boot; metadata and SSH work after stop, start and an appliance restart"

# Both ends are hundredths of a second since the kernel booted: containers
# share that clock, and unlike the time of day it cannot jump, as it does in
# WSL2. It starts with the instance's PID 1, so the ENI setup counts too.
times=()
for n in 1 2 3 4 5; do
    boot="$(cli instance run "boot-$n" --subnet a --key-name me -o json)"
    # The probe starts before the instance does. Each attempt is short,
    # because a packet sent before the ENI exists is dropped without an answer.
    connected="$(on client timeout 30 bash -c "until timeout 0.2 bash -c ': </dev/tcp/$(field "$boot" private_ip)/22' 2>/dev/null; do sleep 0.02; done; cut -d' ' -f1 /proc/uptime" </dev/null)" ||
        fail "sshd on boot-$n was unreachable for 30 s"
    pid="$(docker exec nephos podman inspect --format '{{.State.Pid}}' "$(field "$boot" id)")"
    started="$(docker exec nephos cut -d' ' -f22 "/proc/$pid/stat")"
    times+=("$(((${connected/./} - started) * 10))")
    cli instance terminate "boot-$n" --wait >/dev/null
done
median="$(printf '%s\n' "${times[@]}" | sort -n | sed -n 3p)"
[ "$median" -gt 0 ] && [ "$median" -lt 5000 ] || fail "median boot-to-sshd time is $median ms (${times[*]})"
passed "median boot-to-sshd time is $median ms (${times[*]})"

cli reset >/dev/null || fail "reset was not clean"
passed "reset leaves no listener, namespace or instance behind"
