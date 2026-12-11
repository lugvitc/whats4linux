#!/bin/sh
# Builds and runs the app. Arguments are passed to the app
# (e.g. ./scripts/run.sh --fake default).
set -eu
cd "$(dirname "$0")/.."
./scripts/build.sh
exec ./build/bin/whats4linux "$@"
