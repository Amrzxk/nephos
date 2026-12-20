#!/usr/bin/env bash
# M2 slice 2A-1: instance types are real cgroup limits. A t3.nano gets 512 MiB
# with no swap, a 2-vCPU quota and 256 tasks; a process that exceeds the
# memory limit is OOM-killed inside the instance while the instance and the
# appliance keep running. Instance memory limits may total 4x the appliance's
# memory; launches beyond that fail with InsufficientInstanceCapacity, and
# unknown types are rejected. nephosd runs with a lowered OOM score.
#
# Requires: make dev-ami appliance build, Docker, jq. Refuses to touch an
# existing `nephos` container or `nephos-data` volume.
set -Eeuo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib/unexpected-error.sh"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"
fail() { echo "instance-types-smoke: FAIL $*" >&2; exit 1; }
passed() { echo "instance-types-smoke: PASS $*"; }
for tool in docker jq; do
    command -v "$tool" >/dev/null || fail "required tool $tool is missing"
done
if docker container inspect nephos >/dev/null 2>&1; then fail "container nephos already exists; refusing to replace it"; fi
if docker volume inspect nephos-data >/dev/null 2>&1; then fail "volume nephos-data already exists; refusing to replace it"; fi
docker image inspect nephos-appliance:dev >/dev/null || fail "run make dev-ami appliance first"
test -x bin/nephos || fail "run make build first"

test_home="$(mktemp -d /tmp/nephos-types-smoke.XXXXXX)"
[[ "$test_home" == /tmp/nephos-types-smoke.* ]] || fail "unexpected temporary home"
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
            echo "instance-types-smoke: test container identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ -n "$volume_created" ]; then
        if [ "$(docker volume inspect -f '{{.CreatedAt}}' nephos-data 2>/dev/null || true)" = "$volume_created" ] &&
           [ "$(docker volume inspect -f '{{index .Labels "io.nephos.appliance"}}' nephos-data 2>/dev/null || true)" = true ]; then
            docker volume rm nephos-data >/dev/null || result=1
        else
            echo "instance-types-smoke: test volume identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ "$result" -eq 0 ]; then
        rm -r -- "$test_home"
    else
        echo "instance-types-smoke: evidence retained at $test_home" >&2
        if [ -s "$test_home/console.stderr" ]; then
            echo "instance-types-smoke: last console stderr lines:" >&2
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
in_nano() { console_log nano "$@"; cli console nano -- "$@" 2>>"$test_home/console.stderr"; }

# 3 GiB is the smallest appliance; 4x overcommit gives 12 GiB of instance memory.
cli up --memory 3g >/dev/null
container_id="$(docker inspect -f '{{.Id}}' nephos)"
volume_created="$(docker volume inspect -f '{{.CreatedAt}}' nephos-data)"
cli vpc create lab --cidr-block 10.0.0.0/16 --wait >/dev/null
cli subnet create a --vpc lab --cidr-block 10.0.1.0/24 --availability-zone local-1a --wait >/dev/null

cli instance run nano --subnet a --instance-type t3.nano --wait -o json >"$test_home/nano.json" || fail "t3.nano did not start"
jq -e '.instance_type == "t3.nano" and .state == "running"' "$test_home/nano.json" >/dev/null || fail "unexpected instance: $(cat "$test_home/nano.json")"
for check in "memory.max 536870912" "memory.swap.max 0" "cpu.max 200000 100000" "pids.max 256"; do
    file="${check%% *}"
    want="${check#* }"
    got="$(in_nano cat "/sys/fs/cgroup/$file" | tr -d '\r')"
    [ "$got" = "$want" ] || fail "$file inside t3.nano is '$got', want '$want'"
done
passed "t3.nano has 512 MiB, no swap, 2 vCPUs and 256 tasks"

appliance_before="$(docker inspect -f '{{.State.StartedAt}} {{.RestartCount}}' nephos) $(docker exec nephos pidof nephosd)"
oom_before="$(in_nano sh -c "awk '/^oom_kill /{print \$2}' /sys/fs/cgroup/memory.events" | tr -d '\r')"
# GNU tail buffers a line until it sees a newline; /dev/zero never sends one,
# so tail grows until the instance's memory limit kills it.
if in_nano sh -c 'head -c 1500M /dev/zero | tail >/dev/null'; then fail "a 1.5 GiB allocation fit in a 512 MiB instance"; fi
oom_after="$(in_nano sh -c "awk '/^oom_kill /{print \$2}' /sys/fs/cgroup/memory.events" | tr -d '\r')"
[ "${oom_after:-0}" -gt "${oom_before:-0}" ] || fail "no OOM kill recorded inside the instance (before=$oom_before after=$oom_after)"
cli instance describe nano -o json | jq -e '.state == "running"' >/dev/null || fail "instance did not survive its own OOM kill"
[ "$(in_nano echo alive | tr -d '\r')" = alive ] || fail "instance console stopped working after the OOM kill"
# Docker's OOMKilled flag reports any OOM kill in the appliance's cgroup tree,
# instances included, so prove survival directly: same start, no restart and
# the same nephosd process.
[ "$(docker inspect -f '{{.State.Running}}' nephos)" = true ] || fail "the appliance stopped after the instance OOM kill"
appliance_after="$(docker inspect -f '{{.State.StartedAt}} {{.RestartCount}}' nephos) $(docker exec nephos pidof nephosd)"
[ "$appliance_after" = "$appliance_before" ] || fail "the appliance or nephosd restarted after the instance OOM kill ($appliance_before -> $appliance_after)"
cli status >/dev/null || fail "the appliance API stopped answering after the instance OOM kill"
passed "a process over the t3.nano limit is OOM-killed inside the instance; instance and appliance stay up"

[ "$(docker exec nephos sh -c 'cat /proc/$(pidof nephosd)/oom_score_adj')" = -900 ] || fail "nephosd does not have the lowered OOM score"
instance_pid="$(docker exec nephos podman inspect --format '{{.State.Pid}}' "$(jq -r .id "$test_home/nano.json")")"
[ "$(docker exec nephos cat "/proc/$instance_pid/oom_score_adj")" = 0 ] || fail "instance PID 1 inherited a lowered OOM score"
passed "nephosd, not the instances, is protected from the appliance OOM killer"

# 12 GiB budget: the t3.nano (0.5) and two t3.medium (4 each) hold 8.5 GiB,
# so a third t3.medium does not fit. Pending launches already hold capacity.
cli instance run medium-1 --subnet a --instance-type t3.medium >/dev/null || fail "first t3.medium refused within capacity"
cli instance run medium-2 --subnet a --instance-type t3.medium >/dev/null || fail "second t3.medium refused within capacity"
if cli instance run too-big --subnet a --instance-type t3.medium >"$test_home/big.out" 2>"$test_home/big.err"; then fail "t3.medium launched past appliance capacity"; fi
grep -q InsufficientInstanceCapacity "$test_home/big.err" || fail "capacity refusal lacks InsufficientInstanceCapacity: $(cat "$test_home/big.err")"
if cli instance describe too-big >/dev/null 2>&1; then fail "a refused launch left an instance behind"; fi
passed "launches beyond 4x the appliance memory fail with InsufficientInstanceCapacity"

if cli instance run odd --subnet a --instance-type m5.large >/dev/null 2>"$test_home/odd.err"; then fail "unknown instance type accepted"; fi
grep -q InvalidParameterValue "$test_home/odd.err" || fail "unknown type lacks InvalidParameterValue: $(cat "$test_home/odd.err")"
passed "unknown instance types are rejected"

cli reset >/dev/null || fail "reset after the instance-type checks was not clean"
passed "reset leaves no residue"
