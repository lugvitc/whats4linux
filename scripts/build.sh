#!/bin/sh
# Builds the app and the systray helper into build/bin.
# Extra arguments are passed to `go build` for the app (e.g. -race).
set -eu
cd "$(dirname "$0")/.."
case "$(go env GOOS)" in
    darwin) exec ./scripts/build-macos.sh "$@" ;;
    windows) exec ./scripts/build-windows.sh "$@" ;;
esac
mkdir -p build/bin
(cd systray && go build -o ../build/bin/whats4linux_tray .)
go build -o build/bin/whats4linux "$@" .
