#!/bin/sh
# Build the analysis image, record its package versions, and print the digest-pinned reference.
# Usage: BASE_IMAGE=<gateway agent image> docker/analysis/build.sh <image-name> [packages-out.json]
set -eu
cd "$(dirname "$0")"
name="${1:?image name}"; out="${2:-analysis-packages.json}"
: "${BASE_IMAGE:?set BASE_IMAGE to the gateway agent image}"
grep -q -- '--hash=sha256:' requirements.lock || { echo "requirements.lock has no hashed requirements; generate it with pip-compile --generate-hashes first" >&2; exit 1; }
docker build --build-arg BASE_IMAGE="$BASE_IMAGE" -t "$name" .
id=$(docker image inspect --format '{{.Id}}' "$name")
arch=$(docker image inspect --format '{{.Architecture}}' "$name")
py=$(docker run --rm --entrypoint python "$name" -c 'import sys;print(sys.version.split()[0])')
pkgs=$(docker run --rm --entrypoint pip "$name" list --format=json)
printf '{"architecture":"%s","tools":{"python":"%s","packages":%s}}\n' "$arch" "$py" "$pkgs" > "$out"
echo "local image id: $id"
echo "Push the image, then set GW_ANALYSIS_IMAGE to <registry>/$name@<digest reported by the registry> and GW_ANALYSIS_PACKAGES_FILE=$out"
