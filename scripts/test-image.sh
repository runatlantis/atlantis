#!/usr/bin/env bash
# Validate a platform from the same multi-platform OCI index that will be pushed.
set -euo pipefail
image=$1
platform=$2
case "$platform" in
    linux/amd64) arch=amd64; machine='Advanced Micro Devices X86-64'; sha=1206cc17af6d529baefae79c0cad6383c75f3cc68dc152632d393be827b13d5f ;;
    linux/arm64/v8) arch=arm64; machine=AArch64; sha=b10311c95b4049b3d745315cf80e04ffa534aafb57077bbb2e9cd589a31f81cf ;;
    linux/arm/v7) arch=arm; machine=ARM; sha=75b7438a078b21a555b9d9713158b275b25c2767aa524748f91b99379d031966 ;;
    *) echo "Unsupported platform: $platform" >&2; exit 1 ;;
esac

docker load -i image.tar
test "$(docker image inspect "$image" | jq -r '.[0].Descriptor.digest')" = "$(cat digest)"
test "$(docker image inspect --platform "$platform" --format '{{.Architecture}}' "$image")" = "$arch"

# binfmt can transparently execute the wrong binary, so check the ELF headers too.
tmp=$(mktemp -d)
container=$(docker create --platform "$platform" "$image")
trap 'docker rm "$container" >/dev/null; rm -rf "$tmp"' EXIT
for path in /usr/local/bin/atlantis /usr/local/bin/conftest /usr/bin/git-lfs; do
    docker cp -L "$container:$path" "$tmp/bin"
    actual=$(LC_ALL=C readelf -h "$tmp/bin" | awk -F ':[[:space:]]+' '/Machine:/ {print $2}')
    echo "$platform $path: $actual"
    test "$actual" = "$machine"
done

curl -fsSL --retry 3 -o "$tmp/goss" "https://github.com/goss-org/goss/releases/download/v0.4.7/goss-linux-$arch"
echo "$sha  $tmp/goss" | sha256sum --check
chmod 755 "$tmp/goss"
docker run --rm --platform "$platform" -v "$tmp/goss:/tmp/goss:ro" -v "$PWD/goss.yaml:/tmp/goss.yaml:ro" \
    "$image" /tmp/goss --gossfile /tmp/goss.yaml validate

# Exercise both the CLI and the version-qualified name Atlantis looks up.
docker run --rm -i --platform "$platform" "$image" bash -eu <<'POLICY'
cd "$(mktemp -d)"
mkdir policy
printf '%s\n' 'package main' 'deny contains "rejected" if { input.reject }' > policy/test.rego
printf '{"reject":false}\n' > input.json
conftest test input.json
printf '{"reject":true}\n' > input.json
status=0
"conftest${DEFAULT_CONFTEST_VERSION}" test input.json >result || status=$?
test "$status" = 1
grep -F rejected result
POLICY
