#!/usr/bin/env bash
# M2 slice 2C: VPC DNS on real instances. Private names resolve only after
# enable_dns_hostnames is turned on, and only inside their VPC. Turning
# enable_dns_support off silences the resolver. Other names are forwarded, so
# an instance without internet access can still look them up, as in AWS.
#
# Requires: make ami appliance build, Docker, jq. Refuses to touch an existing
# `nephos` container or `nephos-data` volume.
set -Eeuo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib/unexpected-error.sh"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"
fail() { echo "dns-smoke: FAIL $*" >&2; exit 1; }
passed() { echo "dns-smoke: PASS $*"; }
for tool in docker jq; do
    command -v "$tool" >/dev/null || fail "required tool $tool is missing"
done
if docker container inspect nephos >/dev/null 2>&1; then fail "container nephos already exists; refusing to replace it"; fi
if docker volume inspect nephos-data >/dev/null 2>&1; then fail "volume nephos-data already exists; refusing to replace it"; fi
docker image inspect nephos-appliance:dev >/dev/null || fail "run make ami appliance first"
test -x bin/nephos || fail "run make build first"

test_home="$(mktemp -d /tmp/nephos-dns-smoke.XXXXXX)"
[[ "$test_home" == /tmp/nephos-dns-smoke.* ]] || fail "unexpected temporary home"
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
            echo "dns-smoke: test container identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ -n "$volume_created" ]; then
        if [ "$(docker volume inspect -f '{{.CreatedAt}}' nephos-data 2>/dev/null || true)" = "$volume_created" ] &&
           [ "$(docker volume inspect -f '{{index .Labels "io.nephos.appliance"}}' nephos-data 2>/dev/null || true)" = true ]; then
            docker volume rm nephos-data >/dev/null || result=1
        else
            echo "dns-smoke: test volume identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ "$result" -eq 0 ]; then
        rm -r -- "$test_home"
    else
        echo "dns-smoke: evidence retained at $test_home" >&2
        if [ -s "$test_home/console.stderr" ]; then
            echo "dns-smoke: last console stderr lines:" >&2
            tail -n 20 "$test_home/console.stderr" >&2 || true
        fi
    fi
    exit "$result"
}
trap cleanup EXIT

cli() { HOME="$test_home" bin/nephos "$@" </dev/null; }

cli up --memory 3g >/dev/null
container_id="$(docker inspect -f '{{.Id}}' nephos)"
volume_created="$(docker volume inspect -f '{{.CreatedAt}}' nephos-data)"

on() { local name="$1"; shift; HOME="$test_home" bin/nephos console "$name" -- "$@" </dev/null 2>>"$test_home/console.stderr"; }
# The first address that a name has on an instance, or "none".
address() { on "$1" sh -c "getent ahostsv4 $2 | awk 'NR == 1 { print \$1 } END { if (!NR) print \"none\" }'"; }
expect() {
    local name="$1" query="$2" want="$3" got
    got="$(address "$name" "$query")"
    [ "$got" = "$want" ] || fail "$query on $name is $got, want $want ($4)"
}

cat >"$test_home/user-data.sh" <<'SCRIPT'
#!/bin/bash
mkdir -p /srv/www
echo "hello from web" >/srv/www/index.html
systemd-run --unit=web python3 -m http.server 80 --directory /srv/www
SCRIPT
vpc="$(cli vpc create lab --cidr-block 10.0.0.0/16 -o json)"
[ "$(jq -c '[.enable_dns_support, .enable_dns_hostnames]' <<<"$vpc")" = '[true,false]' ] || fail "defaults of a new VPC: $vpc"
cli vpc create twin --cidr-block 10.0.0.0/16 --enable-dns-hostnames >/dev/null
cli subnet create a --vpc lab --cidr-block 10.0.1.0/24 --availability-zone local-1a >/dev/null
cli subnet create b --vpc lab --cidr-block 10.0.2.0/24 --availability-zone local-1b >/dev/null
cli subnet create t --vpc twin --cidr-block 10.0.1.0/24 --availability-zone local-1a >/dev/null
[ "$(cli instance run web --subnet a --user-data "file://$test_home/user-data.sh" --wait -o json | jq -r .private_ip)" = 10.0.1.4 ] || fail "web's address"
[ "$(cli instance run client --subnet b --wait -o json | jq -r .private_ip)" = 10.0.2.4 ] || fail "client's address"
cli instance run twin --subnet t --wait >/dev/null
web=ip-10-0-1-4.local-1.compute.internal
for name in web client twin; do
    on "$name" cloud-init status --wait >/dev/null || fail "cloud-init on $name: $(on "$name" cloud-init status --long)"
done

[ "$(on client cat /etc/resolv.conf)" = "$(cat images/amis/ubuntu-24.04/resolv.conf)" ] || fail "client's resolver: $(on client cat /etc/resolv.conf)"
hosts="$(on client cat /etc/hosts)"
if grep -Eq 'docker|containers' <<<"$hosts"; then fail "client's hosts file names the container host: $hosts"; fi
expect client localhost 127.0.0.1 "the hosts file"
expect client host.docker.internal none "Docker's names are not the learner's"
expect client "$web" none "enable_dns_hostnames is off"
cli vpc modify lab --enable-dns-hostnames >/dev/null
expect client "$web" 10.0.1.4 "enable_dns_hostnames is on"
expect client ip-10-0-1-4 10.0.1.4 "the search domain"
[ "$(on client getent hosts 10.0.1.4 | awk '{ print $2 }')" = "$web" ] || fail "reverse lookup of web"
passed "private names resolve once enable_dns_hostnames is turned on"

for _ in $(seq 50); do
    if page="$(on client curl -sS -m 5 "http://$web")"; then break; fi
    sleep 0.1
done
[ "$page" = "hello from web" ] || fail "curl http://$web from client: $page"
passed "curl reaches a web server in another subnet by its private DNS name"

expect twin ip-10-0-2-4.local-1.compute.internal none "client is in the other VPC"
expect twin "$web" 10.0.1.4 "twin's own address"
if on twin curl -sS -m 3 "http://$web" >/dev/null; then fail "twin reached the other VPC's web server"; fi
passed "a VPC with the same addresses resolves only its own instances"

public=none
if docker exec nephos getent ahostsv4 example.com >/dev/null 2>&1; then
    public="$(address client example.com)"
    [ "$public" != none ] || fail "example.com resolves in the appliance but not on client"
    passed "a public name resolves without an internet gateway"
else
    echo "dns-smoke: SKIP public names: the appliance itself cannot resolve example.com"
fi

cli vpc modify lab --enable-dns-support=false >/dev/null
expect client "$web" none "enable_dns_support is off"
[ "$public" = none ] || expect client example.com none "enable_dns_support is off"
expect twin "$web" 10.0.1.4 "the attribute belongs to one VPC"
cli vpc modify lab --enable-dns-support >/dev/null
cli instance stop web --wait >/dev/null
expect client "$web" 10.0.1.4 "a stopped instance keeps its address"

# 192.0.2.1 (TEST-NET) never answers, like a resolver of a network that the
# learner's computer has left. The restart below brings the real one back.
docker exec nephos sh -c 'echo "nameserver 192.0.2.1" >/etc/resolv.conf'
expect client "$web" 10.0.1.4 "private names need no upstream resolver"
expect client example.com none "the upstream resolver is unreachable"
cli instance run offline --subnet b --wait >/dev/null
on offline cloud-init status --wait >/dev/null || fail "cloud-init on offline: $(on offline cloud-init status --long)"
if on offline grep "Resolving URL" /var/log/cloud-init.log; then fail "cloud-init waits for DNS names during boot"; fi
[ "$(on offline grep -c "^URIs: http://[a-z]*.ubuntu.com/" /etc/apt/sources.list.d/ubuntu.sources)" = 2 ] || fail "apt sources on offline: $(on offline cat /etc/apt/sources.list.d/ubuntu.sources)"
cli instance terminate offline --wait >/dev/null
passed "private names and booting do not depend on the upstream resolver"

cli down >/dev/null
cli up --memory 3g >/dev/null
container_id="$(docker inspect -f '{{.Id}}' nephos)"
expect client "$web" 10.0.1.4 "after an appliance restart"
cli instance terminate web --wait >/dev/null
expect client "$web" none "web is terminated"
passed "attributes apply to the next query and survive an appliance restart"

cli reset >/dev/null || fail "reset was not clean"
passed "reset leaves no listener, namespace or instance behind"
