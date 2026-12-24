#!/usr/bin/env bash
# M2 slice 2B-2: key pairs. Create returns the private key once and Nephos
# keeps no copy, checked by searching the whole data volume for it. The key
# file is owner-only and never overwrites another file; ssh-keygen agrees with
# the public key and fingerprint. Instances copy the public key at launch, so
# deleting the key pair leaves them unchanged, also across an appliance
# restart. Reset removes key pairs.
#
# cloud-init installs the key for the default user from slice 2B-3 onward,
# when the metadata service serves it; this suite does not claim SSH access.
#
# Requires: make ami appliance build, Docker, jq, ssh-keygen. Refuses to touch
# an existing `nephos` container or `nephos-data` volume.
set -Eeuo pipefail
source "$(dirname "${BASH_SOURCE[0]}")/lib/unexpected-error.sh"
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"
fail() { echo "key-pair-smoke: FAIL $*" >&2; exit 1; }
passed() { echo "key-pair-smoke: PASS $*"; }
for tool in docker jq ssh-keygen; do
    command -v "$tool" >/dev/null || fail "required tool $tool is missing"
done
if docker container inspect nephos >/dev/null 2>&1; then fail "container nephos already exists; refusing to replace it"; fi
if docker volume inspect nephos-data >/dev/null 2>&1; then fail "volume nephos-data already exists; refusing to replace it"; fi
docker image inspect nephos-appliance:dev >/dev/null || fail "run make ami appliance first"
test -x bin/nephos || fail "run make build first"

test_home="$(mktemp -d /tmp/nephos-key-pair-smoke.XXXXXX)"
[[ "$test_home" == /tmp/nephos-key-pair-smoke.* ]] || fail "unexpected temporary home"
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
            echo "key-pair-smoke: test container identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ -n "$volume_created" ]; then
        if [ "$(docker volume inspect -f '{{.CreatedAt}}' nephos-data 2>/dev/null || true)" = "$volume_created" ] &&
           [ "$(docker volume inspect -f '{{index .Labels "io.nephos.appliance"}}' nephos-data 2>/dev/null || true)" = true ]; then
            docker volume rm nephos-data >/dev/null || result=1
        else
            echo "key-pair-smoke: test volume identity changed; preserving current object" >&2
            result=1
        fi
    fi
    if [ "$result" -eq 0 ]; then
        rm -r -- "$test_home"
    else
        rm -f -- "$test_home"/*.pem
        echo "key-pair-smoke: evidence retained at $test_home (private keys removed)" >&2
    fi
    exit "$result"
}
trap cleanup EXIT

cli() { HOME="$test_home" bin/nephos "$@" </dev/null; }

cli up --memory 3g >/dev/null
container_id="$(docker inspect -f '{{.Id}}' nephos)"
volume_created="$(docker volume inspect -f '{{.CreatedAt}}' nephos-data)"

pem="$test_home/me.pem"
me="$(cli key-pair create me --output-file "$pem" -o json 2>"$test_home/create.err")" || fail "create: $(cat "$test_home/create.err")"
[ "$(stat -c %a "$pem")" = 600 ] || fail "the private key file has mode $(stat -c %a "$pem")"
# ssh-keygen refuses a private key other users can read, so this also proves
# that ssh would accept the file.
derived="$(ssh-keygen -y -P '' -f "$pem" | cut -d' ' -f1,2)"
[ "$(jq -r .public_key <<<"$me")" = "$derived me" ] || fail "the saved private key does not match $(jq -r .public_key <<<"$me")"
[ "SHA256:$(jq -r '.fingerprint | rtrimstr("=")' <<<"$me")" = "$(ssh-keygen -lf "$pem" | cut -d' ' -f2)" ] ||
    fail "ssh-keygen computes another fingerprint than $(jq -r .fingerprint <<<"$me")"
if grep -q 'PRIVATE KEY' <<<"$me" "$test_home/create.err"; then fail "create printed the private key it saved"; fi
passed "create saved an owner-only key that ssh-keygen matches to its public key and fingerprint"

if cli key-pair create other --output-file "$pem" >/dev/null 2>"$test_home/overwrite.err"; then fail "create overwrote $pem"; fi
grep -q 'already exists' "$test_home/overwrite.err" || fail "overwrite refusal: $(cat "$test_home/overwrite.err")"
[ "$(cli key-pair list -o json | jq '.items | length')" = 1 ] || fail "a refused create left a key pair behind"
if cli key-pair create me --output-file "$test_home/again.pem" >/dev/null 2>"$test_home/dup.err"; then fail "a duplicate name was accepted"; fi
grep -q InvalidKeyPair.Duplicate "$test_home/dup.err" || fail "duplicate refusal: $(cat "$test_home/dup.err")"
[ ! -e "$test_home/again.pem" ] || fail "a refused create left a file behind"
passed "create never overwrites a file, and a refused create leaves neither a file nor a key pair"

ssh-keygen -q -t rsa -b 2048 -N '' -C learner@laptop -f "$test_home/laptop"
laptop="$(cli key-pair import laptop --public-key "file://$test_home/laptop.pub" -o json)"
[ "$(jq -r .public_key <<<"$laptop")" = "$(cut -d' ' -f1,2 "$test_home/laptop.pub") laptop" ] || fail "import recorded $laptop"
if cli key-pair import secret --public-key "file://$test_home/laptop" >/dev/null 2>"$test_home/private.err"; then fail "a private key was imported"; fi
grep -q 'was not sent' "$test_home/private.err" || fail "private key refusal: $(cat "$test_home/private.err")"
passed "import records an RSA public key and never sends a private one"

cli vpc create lab --cidr-block 10.0.0.0/16 --wait >/dev/null
cli subnet create a --vpc lab --cidr-block 10.0.1.0/24 --availability-zone local-1a --wait >/dev/null
web="$(cli instance run web --subnet a --instance-type t3.nano --key-name me --wait -o json)"
[ "$(jq -r .key_name <<<"$web")" = me ] || fail "web does not report its key: $web"
if cli instance run nope --subnet a --key-name nobody >/dev/null 2>"$test_home/nope.err"; then fail "an unknown key pair launched"; fi
grep -q InvalidKeyPair.NotFound "$test_home/nope.err" || fail "unknown key refusal: $(cat "$test_home/nope.err")"
cli key-pair delete me >/dev/null
[ "$(cli instance describe web -o json | jq -r .key_name)" = me ] || fail "deleting the key pair changed web"
passed "instances record their key pair at launch and keep it after the key pair is deleted"

cli down >/dev/null
cli up >/dev/null
# Bytes 161-192 of an unencrypted ed25519 key file are the secret seed; line 5
# of the PEM encodes bytes 144-191. Every file on the volume is searched:
# database, WAL, logs and Podman storage.
secret="$(sed -n 5p "$pem")"
[ "${#secret}" -eq 64 ] || fail "could not take a search string from the private key"
hits="$(docker exec nephos grep -rlaF -e "$secret" /var/lib/nephos || true)"
[ -z "$hits" ] || fail "the private key is stored in: $hits"
# The same search must find the public key in the database, or it proves
# nothing. Instances are booting meanwhile, and grep exits 2 when a file
# vanishes under it even though it found matches, so only its output counts.
hits="$(docker exec nephos grep -rlaF -e "${derived#* }" /var/lib/nephos || true)"
grep -q '^/var/lib/nephos/state/nephos\.db' <<<"$hits" || fail "the volume search did not find the public key in the database, only in: $hits"
if docker logs nephos 2>&1 | grep -qF -e "$secret" -e 'PRIVATE KEY'; then fail "the appliance logged the private key"; fi
[ "$(cli key-pair list -o json | jq -r '[.items[].name] | join(" ")')" = laptop ] || fail "key pairs after a restart: $(cli key-pair list)"
passed "the private key is nowhere on the data volume or in the logs; key pairs survive a restart"

cli reset >/dev/null || fail "reset was not clean"
[ "$(cli key-pair list -o json | jq '.items | length')" = 0 ] || fail "reset kept key pairs"
passed "reset removes key pairs"
