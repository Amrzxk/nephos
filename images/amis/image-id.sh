#!/usr/bin/env bash
# Print the image ID (config digest, 64 hex) of the single linux image in an
# OCI archive written by `docker buildx build --output type=oci`. Podman loads
# the archive under this ID, so it identifies an AMI independently of tags.
set -euo pipefail
archive="${1:?usage: image-id.sh <oci-archive>}"
blob() { tar -xOf "$archive" "blobs/${1/://}"; }
descriptor="$(tar -xOf "$archive" index.json | jq -c '.manifests[0]')"
# A nested image index (attestations or multi-platform) selects the one image
# whose platform is linux, skipping attestation manifests.
if [ "$(jq -r .mediaType <<<"$descriptor")" = application/vnd.oci.image.index.v1+json ]; then
    descriptor="$(blob "$(jq -r .digest <<<"$descriptor")" |
        jq -c '[.manifests[] | select(.platform.os == "linux")] | if length == 1 then .[0] else error("expected one linux image") end')"
fi
config="$(blob "$(jq -r .digest <<<"$descriptor")" | jq -r .config.digest)"
[[ "$config" =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "image-id.sh: unexpected config digest '$config'" >&2; exit 1; }
echo "${config#sha256:}"
