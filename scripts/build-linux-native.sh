#!/usr/bin/env bash
# Build the native release payload using the two prepared vendor trees.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${BUILD_VERSION:?}" "${GITHUB_SHA:?}"
source scripts/build-flags.sh "$1"
export CGO_ENABLED=1 GOTOOLCHAIN=local GOAMD64=v1 GOPROXY=off GOFLAGS='-buildmode=pie -mod=vendor -trimpath -buildvcs=false'
pkg-config --atleast-version=4.22 gtk4
pkg-config --modversion gobject-introspection-1.0 libjpeg ayatana-appindicator3-0.1
mkdir -p build/bin
go build -ldflags "$build_flags" -o build/bin/whats4linux .
# The tray helper has no version command. Keep its release identity in the Go build note.
tray_id="whats4linux_tray/$BUILD_VERSION/$GITHUB_SHA"
(cd systray && go build -ldflags "-s -w -buildid=$tray_id" -o ../build/bin/whats4linux_tray .)
grep -aqF "$tray_id" build/bin/whats4linux_tray
