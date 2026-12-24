#!/usr/bin/env bash
# M2 slice 2B-1: the built-in AMI. The appliance imports dist/amis.json's image
# by ID and registers it; instances launch from it by image ID, never by tag,
# with an EC2-style hostname. The AMI carries sshd with per-instance host keys
# and no password logins, the ubuntu user with a locked password, and
# cloud-init enabled despite running in a container (SP4).
#
# Requires: make ami appliance build, Docker, jq. Refuses to touch an existing
# `nephos` container or `nephos-data` volume.
set -Eeuo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib/unexpected-error.sh"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"
fail() { echo "ami-smoke: FAIL $*" >&2; exit 1; }
passed() { echo "ami-smoke: PASS $*"; }
for tool in docker jq; do
    command -v "$tool" >/dev/null || fail "required tool $tool is missing"
done
if docker container inspect nephos >/dev/null 2>&1; then fail "container nephos already exists; refusing to replace it"; fi
if docker volume inspect nephos-data >/dev/null 2>&1; then fail "volume nephos-data already exists; refusing to replace it"; fi
docker image inspect nephos-appliance:dev >/dev/null || fail "run make ami appliance first"
test -x bin/nephos || fail "run make build first"
test -f dist/amis.json || fail "run make ami first"

test_home="$(mktemp -d /tmp/nephos-ami-smoke.XXXXXX)"
[[ "$test_home" == /tmp/nephos-ami-smoke.* ]] || fail "unexpected temporary home"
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
            echo "ami-smoke: test container identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ -n "$volume_created" ]; then
        if [ "$(docker volume inspect -f '{{.CreatedAt}}' nephos-data 2>/dev/null || true)" = "$volume_created" ] &&
           [ "$(docker volume inspect -f '{{index .Labels "io.nephos.appliance"}}' nephos-data 2>/dev/null || true)" = true ]; then
            docker volume rm nephos-data >/dev/null || result=1
        else
            echo "ami-smoke: test volume identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ "$result" -eq 0 ]; then
        rm -r -- "$test_home"
    else
        echo "ami-smoke: evidence retained at $test_home" >&2
        if [ -s "$test_home/console.stderr" ]; then
            echo "ami-smoke: last console stderr lines:" >&2
            tail -n 20 "$test_home/console.stderr" >&2 || true
        fi
    fi
    exit "$result"
}
trap cleanup EXIT

cli() { HOME="$test_home" bin/nephos "$@" </dev/null; }
# Console stderr is noise on success but evidence on failure: keep it, with
# the command that wrote it, instead of discarding it.
console_log() { printf '== console %s\n' "$*" >>"$test_home/console.stderr"; }
on() { local name="$1"; shift; console_log "$name" "$@"; cli console "$name" -- "$@" 2>>"$test_home/console.stderr" | tr -d '\r'; }
image_id="$(jq -r '.[0].image_id' dist/amis.json)"
ami_id="ami-${image_id:0:17}"

cli up --memory 3g >/dev/null
container_id="$(docker inspect -f '{{.Id}}' nephos)"
volume_created="$(docker volume inspect -f '{{.CreatedAt}}' nephos-data)"
cli ami list -o json | jq -e --arg id "$ami_id" --arg digest "sha256:$image_id" \
    '[.items[] | select(.id == $id and .name == "ubuntu-24.04" and .state == "available" and .image_digest == $digest)] | length == 1' >/dev/null ||
    fail "ami list lacks ubuntu-24.04 as $ami_id: $(cli ami list -o json)"
[ "$(cli ami describe ubuntu-24.04 -o json | jq -r .id)" = "$ami_id" ] || fail "the name ubuntu-24.04 does not resolve to $ami_id"
passed "the appliance registered ubuntu-24.04 as $ami_id from its shipped image"

cli vpc create lab --cidr-block 10.0.0.0/16 --wait >/dev/null
cli subnet create a --vpc lab --cidr-block 10.0.1.0/24 --availability-zone local-1a --wait >/dev/null
web="$(cli instance run web --subnet a --instance-type t3.nano --wait -o json)"
cli instance run db --subnet a --instance-type t3.nano --ami "$ami_id" --wait >/dev/null || fail "run --ami $ami_id failed"
[ "$(jq -r .ami <<<"$web")" = "$ami_id" ] || fail "the default AMI was not recorded: $web"
web_id="$(jq -r .id <<<"$web")"
# Podman displays the image's tag in ImageName; the image it runs is .Image.
[ "$(docker exec nephos podman inspect --format '{{.Image}}' "$web_id")" = "$image_id" ] || fail "web does not run image $image_id"
if cli instance run nope --subnet a --ami windows-2022 >/dev/null 2>"$test_home/nope.err"; then fail "an unknown AMI launched"; fi
grep -q InvalidAMIID.NotFound "$test_home/nope.err" || fail "unknown AMI refusal: $(cat "$test_home/nope.err")"
passed "instances launch from the AMI by image ID, by default and by ID; unknown AMIs are refused"

[ "$(on web hostname)" = "ip-$(jq -r .private_ip <<<"$web" | tr . -)" ] || fail "web hostname is $(on web hostname)"
# cloud-init must be enabled despite the container (ds-identify) and finish
# without errors or warnings; exit code 2 would mean "done with warnings".
# tests/cloud-init-smoke.sh checks what it does with the metadata.
on web cloud-init status --wait >/dev/null || fail "cloud-init on web: $(on web cloud-init status --long || true)"
status="$(on web cloud-init status --long)"
grep -q '^status: done' <<<"$status" || fail "cloud-init did not finish: $status"
grep -q '^boot_status_code: enabled' <<<"$status" || fail "cloud-init is not enabled in the container: $status"
grep -q '^errors: \[\]' <<<"$status" && grep -q '^recoverable_errors: {}' <<<"$status" || fail "cloud-init reported errors: $status"
passed "web is named for its IP and cloud-init runs enabled and error-free"

wait_ssh() { for _ in $(seq 1 30); do [ "$(on "$1" systemctl is-active ssh)" = active ] && return 0; sleep 1; done; return 1; }
wait_ssh web || fail "sshd is not active on web"
wait_ssh db || fail "sshd is not active on db"
on web ss -ltn | grep -q ':22 ' || fail "nothing listens on port 22"
[ "$(on web sshd -T | awk '$1 == "passwordauthentication" {print $2}')" = no ] || fail "sshd allows password logins"
[ "$(on web sshd -T | awk '$1 == "permitrootlogin" {print $2}')" = no ] || fail "sshd allows root logins"
[ "$(on web passwd -S ubuntu | awk '{print $2}')" = L ] || fail "the ubuntu user has a usable password"
key() { on "$1" cat /etc/ssh/ssh_host_ed25519_key.pub | awk '{print $2}'; }
[ -n "$(key web)" ] && [ "$(key web)" != "$(key db)" ] || fail "instances share or lack sshd host keys"
on web sh -c 'command -v ssh' >/dev/null || fail "the ssh client is missing"
passed "sshd runs key-only with per-instance host keys; ubuntu has no password"

# EC2 instances each have their own machine ID, and it survives a restart.
machine_id() { on "$1" cat /etc/machine-id; }
web_machine="$(machine_id web)"
[[ "$web_machine" =~ ^[0-9a-f]{32}$ ]] || fail "web has no machine ID: '$web_machine'"
[ "$web_machine" != "$(machine_id db)" ] || fail "web and db share the machine ID $web_machine"
cli instance stop web --wait >/dev/null && cli instance start web --wait >/dev/null || fail "web did not stop and start"
[ "$(machine_id web)" = "$web_machine" ] || fail "the machine ID of web changed from $web_machine to $(machine_id web)"
passed "every instance has its own machine ID and keeps it across stop and start"

cli reset >/dev/null || fail "reset after the AMI checks was not clean"
cli ami list -o json | jq -e --arg id "$ami_id" '[.items[] | select(.id == $id)] | length == 1' >/dev/null || fail "reset removed the AMI"
passed "reset leaves no residue and keeps the AMI"
