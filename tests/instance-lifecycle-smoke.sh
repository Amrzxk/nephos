#!/usr/bin/env bash
# M2 slice 2A-2: learner stop, start and reboot. Stop keeps the root
# filesystem, ENI and private IP and takes the instance off the network;
# start brings it back on the same address with its files; reboot restarts it
# (per-boot /run is fresh) while its state stays running. A stopped instance
# stays stopped across an appliance restart, and can be terminated. Slice 2A-3:
# console-output returns the boot console (at most 64 KiB) across stop/start,
# and a terminated instance stays visible without its subnet, ENI or IP while
# its name and address are reused.
# Connectivity is proved with real ICMP from another subnet.
#
# Requires: make dev-ami appliance build, Docker, jq. Refuses to touch an
# existing `nephos` container or `nephos-data` volume.
set -Eeuo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib/unexpected-error.sh"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"
fail() { echo "instance-lifecycle-smoke: FAIL $*" >&2; exit 1; }
passed() { echo "instance-lifecycle-smoke: PASS $*"; }
for tool in docker jq; do
    command -v "$tool" >/dev/null || fail "required tool $tool is missing"
done
if docker container inspect nephos >/dev/null 2>&1; then fail "container nephos already exists; refusing to replace it"; fi
if docker volume inspect nephos-data >/dev/null 2>&1; then fail "volume nephos-data already exists; refusing to replace it"; fi
docker image inspect nephos-appliance:dev >/dev/null || fail "run make dev-ami appliance first"
test -x bin/nephos || fail "run make build first"

test_home="$(mktemp -d /tmp/nephos-lifecycle-smoke.XXXXXX)"
[[ "$test_home" == /tmp/nephos-lifecycle-smoke.* ]] || fail "unexpected temporary home"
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
            echo "instance-lifecycle-smoke: test container identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ -n "$volume_created" ]; then
        if [ "$(docker volume inspect -f '{{.CreatedAt}}' nephos-data 2>/dev/null || true)" = "$volume_created" ] &&
           [ "$(docker volume inspect -f '{{index .Labels "io.nephos.appliance"}}' nephos-data 2>/dev/null || true)" = true ]; then
            docker volume rm nephos-data >/dev/null || result=1
        else
            echo "instance-lifecycle-smoke: test volume identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ "$result" -eq 0 ]; then
        rm -r -- "$test_home"
    else
        echo "instance-lifecycle-smoke: evidence retained at $test_home" >&2
        if [ -s "$test_home/console.stderr" ]; then
            echo "instance-lifecycle-smoke: last console stderr lines:" >&2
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
podman_field() { docker exec nephos podman inspect --format "$2" "$1"; }
reaches_web() { console_log client ping -c 2 -W 2 "$web_ip"; cli console client -- ping -c 2 -W 2 "$web_ip" >/dev/null 2>>"$test_home/console.stderr"; }

cli up --memory 3g >/dev/null
container_id="$(docker inspect -f '{{.Id}}' nephos)"
volume_created="$(docker volume inspect -f '{{.CreatedAt}}' nephos-data)"
cli vpc create lab --cidr-block 10.0.0.0/16 --wait >/dev/null
cli subnet create a --vpc lab --cidr-block 10.0.1.0/24 --availability-zone local-1a --wait >/dev/null
cli subnet create b --vpc lab --cidr-block 10.0.2.0/24 --availability-zone local-1a --wait >/dev/null
web="$(cli instance run web --subnet a --instance-type t3.nano --wait -o json)"
cli instance run client --subnet b --instance-type t3.nano --wait >/dev/null
web_id="$(jq -r .id <<<"$web")"
web_ip="$(jq -r .private_ip <<<"$web")"
identity() { jq -cS '{id,eni_id,private_ip,instance_type}' <<<"$1"; }
web_identity="$(identity "$web")"
runtime_id="$(podman_field "$web_id" '{{.Id}}')"
on web sh -c 'echo kept > /root/marker && echo boot > /run/marker' >/dev/null
[ "$(on web cat /root/marker)" = kept ] || fail "could not write the root marker"
reaches_web || fail "client cannot ping web before any lifecycle change"
passed "web ($web_ip) and client are running and client reaches web"

boots() { cli instance console-output web | grep -c "Welcome to" || true; }
cli instance console-output web >"$test_home/console-1.txt" || fail "console-output failed"
# systemd colors the OS name ("Welcome to \e[1mUbuntu ..."), so match around it.
grep -q "running in system mode" "$test_home/console-1.txt" && grep -q "Welcome to .*Ubuntu" "$test_home/console-1.txt" ||
    fail "console-output lacks the boot banner: $(head -c 400 "$test_home/console-1.txt")"
cli instance console-output web -o json | jq -e --arg id "$web_id" '.instance_id == $id and (.output | length) > 0 and (.output | utf8bytelength) <= 65536 and (.timestamp | length) > 0' >/dev/null ||
    fail "console-output JSON envelope is wrong"
[ "$(podman_field "$web_id" '{{.HostConfig.LogConfig.Size}}')" != 0B ] || fail "the console log has no size cap"
[ "$(boots)" -eq 1 ] || fail "expected one boot in the console, saw $(boots)"
passed "console-output returns the boot console from a capped log"

stopped="$(cli instance stop web --wait -o json)" || fail "stop --wait failed"
jq -e '.state == "stopped" and .observed_generation == .generation' <<<"$stopped" >/dev/null || fail "stop did not converge: $stopped"
[ "$(identity "$stopped")" = "$web_identity" ] || fail "stop changed the instance identity: $(identity "$stopped")"
[ "$(podman_field "$web_id" '{{.State.Running}}')" = false ] || fail "the web container still runs after stop"
[ "$(podman_field "$web_id" '{{.Id}}')" = "$runtime_id" ] || fail "stop replaced the root"
if cli console web -- true >/dev/null 2>"$test_home/console.err"; then fail "console opened on a stopped instance"; fi
grep -q "not running" "$test_home/console.err" || fail "stopped console refusal is unclear: $(cat "$test_home/console.err")"
if reaches_web; then fail "client still reaches web after it stopped"; fi
cli instance stop web -o json | jq -e '.state == "stopped"' >/dev/null || fail "repeated stop is not a no-op"
if cli instance reboot web 2>"$test_home/reboot.err"; then fail "a stopped instance accepted reboot"; fi
grep -q IncorrectInstanceState "$test_home/reboot.err" || fail "reboot refusal lacks IncorrectInstanceState: $(cat "$test_home/reboot.err")"
cli instance console-output web | grep -q "Welcome to" || fail "console-output of a stopped instance lost its output"
passed "stop keeps the root and ENI, takes web off the network and refuses console and reboot"

started="$(cli instance start web --wait -o json)" || fail "start --wait failed"
jq -e '.state == "running" and .observed_generation == .generation' <<<"$started" >/dev/null || fail "start did not converge: $started"
[ "$(identity "$started")" = "$web_identity" ] || fail "start changed the instance identity: $(identity "$started")"
[ "$(podman_field "$web_id" '{{.Id}}')" = "$runtime_id" ] || fail "start created a new root"
[ "$(on web cat /root/marker)" = kept ] || fail "start lost the root marker"
reaches_web || fail "client cannot ping web after start"
passed "start keeps the private IP, ENI and files, and web is reachable again"

on web sh -c 'echo boot > /run/marker' >/dev/null
started_at="$(podman_field "$web_id" '{{.State.StartedAt}}')"
rebooted="$(cli instance reboot web --wait -o json)" || fail "reboot --wait failed"
jq -e '.state == "running" and .observed_generation == .generation' <<<"$rebooted" >/dev/null || fail "reboot did not converge: $rebooted"
[ "$(identity "$rebooted")" = "$web_identity" ] || fail "reboot changed the instance identity"
[ "$(podman_field "$web_id" '{{.State.StartedAt}}')" != "$started_at" ] || fail "reboot did not restart the instance"
[ "$(on web cat /root/marker)" = kept ] || fail "reboot lost the root marker"
[ -z "$(on web sh -c 'cat /run/marker 2>/dev/null || true')" ] || fail "per-boot /run survived the reboot"
reaches_web || fail "client cannot ping web after reboot"
[ "$(boots)" -eq 3 ] || fail "console-output should show three boots (launch, start, reboot), saw $(boots)"
passed "reboot restarts web with fresh /run, keeps its files and address, and web is reachable"

cli instance stop web --wait >/dev/null || fail "second stop failed"
cli down >/dev/null
cli up >/dev/null
[ "$(docker inspect -f '{{.Id}}' nephos)" = "$container_id" ] || fail "ordinary restart replaced the appliance"
cli instance describe web -o json | jq -e '.state == "stopped" and .observed_generation == .generation' >/dev/null || fail "appliance restart changed the stopped instance: $(cli instance describe web -o json)"
[ "$(podman_field "$web_id" '{{.State.Running}}')" = false ] || fail "appliance restart started a stopped instance"
cli instance describe client -o json | jq -e '.state == "running"' >/dev/null || fail "client did not recover after the appliance restart"
if reaches_web; then fail "client reaches a stopped web after the appliance restart"; fi
cli instance start web --wait >/dev/null || fail "start after the appliance restart failed"
[ "$(on web cat /root/marker)" = kept ] || fail "the root marker was lost across stop, restart and start"
reaches_web || fail "client cannot ping web after start following the appliance restart"
passed "a stopped instance stays stopped across an appliance restart and starts afterwards"

cli instance stop web --wait >/dev/null || fail "third stop failed"
# --wait -o json prints the accepted request; the record is checked below.
cli instance terminate web --wait >/dev/null || fail "terminating a stopped instance failed"
if docker exec nephos podman container exists "$web_id"; then fail "terminate left the stopped root behind"; fi
# Addresses are leased lowest-first, so the next launch in subnet a gets the
# released address back. The name is free again too.
reused="$(cli instance run web --subnet a --instance-type t3.nano -o json)" || fail "the terminated name web could not be reused"
[ "$(jq -r .private_ip <<<"$reused")" = "$web_ip" ] || fail "terminate did not release $web_ip (the next launch got $(jq -r .private_ip <<<"$reused"))"
passed "a stopped instance can be terminated; its container is deleted and its private IP and name released"

gone="$(cli instance describe "$web_id" -o json)" || fail "a terminated instance is not visible"
jq -e '.state == "terminated" and .private_ip == null and .subnet_id == null and .eni_id == null and .name == "web"' <<<"$gone" >/dev/null ||
    fail "terminated record is wrong: $gone"
[ "$(cli instance describe web -o json | jq -r .id)" = "$(jq -r .id <<<"$reused")" ] || fail "the name web did not resolve to the live instance"
cli instance list -o json | jq -e --arg id "$web_id" '[.items[] | select(.id == $id and .state == "terminated")] | length == 1' >/dev/null ||
    fail "the terminated instance is not listed"
if cli instance console-output "$web_id" 2>"$test_home/gone.err"; then fail "console-output answered for a terminated instance"; fi
grep -q IncorrectInstanceState "$test_home/gone.err" || fail "terminated console-output refusal: $(cat "$test_home/gone.err")"
cli instance terminate "$web_id" -o json | jq -e '.state == "terminated"' >/dev/null || fail "terminating a terminated instance is not a no-op"
if cli instance start "$web_id" 2>/dev/null; then fail "a terminated instance accepted start"; fi
passed "a terminated instance stays visible without network fields while its name and address are reused"

cli reset >/dev/null || fail "reset after the lifecycle checks was not clean"
[ "$(cli instance list -o json | jq '.items | length')" -eq 0 ] || fail "reset left terminated instances listed"
passed "reset leaves no residue, including terminated records"
