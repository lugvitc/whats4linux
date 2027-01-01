#!/usr/bin/env bash
# COPR custom source method. The release job posts "vX.Y.Z SHA256".
set -euo pipefail

payload=$(cat hook_payload)
if [[ ! $payload =~ ^v([0-9]+\.[0-9]+\.[0-9]+)[[:space:]]([0-9a-f]{64})$ ]]; then
  echo 'Expected a stable version tag and the source RPM checksum' >&2
  exit 1
fi
version=${BASH_REMATCH[1]}
digest=${BASH_REMATCH[2]}
asset=Whats4Linux-Fedora.src.rpm
url="https://github.com/lugvitc/whats4linux/releases/download/v$version/$asset"
curl --fail --silent --show-error --location --proto '=https' --retry 3 --retry-all-errors \
  --max-time 120 --output "$asset" "$url"
echo "$digest  $asset" | sha256sum --check
test "$(rpm -qp --qf '%{NAME} %{VERSION}' "$asset")" = "whats4linux $version"

# COPR expects a spec and its input files in the configured result directory.
mkdir sources
cd sources
rpm2cpio "../$asset" | cpio --quiet --extract --no-absolute-filenames
for file in whats4linux.spec whats4linux.tar.gz app-vendor.tar.gz tray-vendor.tar.gz; do
  test -s "$file"
done
