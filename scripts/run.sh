#!/bin/sh
# Builds and runs the app. Arguments are passed to the app
# (e.g. ./scripts/run.sh --fake default).
set -eu
cd "$(dirname "$0")/.."
./scripts/build.sh
case "$(go env GOOS)" in
    darwin) exec ./build/bin/Whats4Linux.app/Contents/MacOS/Whats4Linux "$@" ;;
    windows) exec ./build/bin/Whats4Linux/bin/Whats4Linux.exe "$@" ;;
esac
exec ./build/bin/whats4linux "$@"
