#!/usr/bin/env bash
# Exercise the COPR script offline with the source RPM built by this CI job.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
script=/work/whats4linux/packaging/fedora/copr-source.sh
asset=Whats4Linux-Fedora.src.rpm
digest=$(sha256sum "/work/$asset" | cut -d ' ' -f1)

curl() {
  printf '%s\n' "${!#}" > requested-url
  cp /work/Whats4Linux-Fedora.src.rpm .
}
export -f curl

for tag in nightly master "v$BUILD_VERSION-rc.1"; do
  printf '%s' "$tag $digest" > hook_payload
  if bash "$script" 2>/dev/null || [[ -e requested-url ]]; then
    echo "COPR accepted $tag" >&2
    exit 1
  fi
done
printf 'v%s %064d' "$BUILD_VERSION" 0 > hook_payload
if bash "$script" >/dev/null 2>&1 || [[ -d sources ]]; then
  echo 'COPR accepted the wrong checksum' >&2
  exit 1
fi
printf '%s' "v$BUILD_VERSION $digest" > hook_payload
bash "$script"
grep -Fx "https://github.com/lugvitc/whats4linux/releases/download/v$BUILD_VERSION/$asset" requested-url
rpmspec --parse sources/whats4linux.spec > expanded.spec
grep -Fx "export BUILD_VERSION=$BUILD_VERSION" expanded.spec
grep -Fx "export BUILD_TYPE=$BUILD_TYPE" expanded.spec
grep -Fx "export GITHUB_SHA=$GITHUB_SHA" expanded.spec
