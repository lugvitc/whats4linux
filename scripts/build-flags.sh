# Sourced by the platform builders. CI supplies the same version to all three.
build_flags="-X main.buildType=${BUILD_TYPE:-$1}"
if [[ -n ${BUILD_VERSION:-} ]]; then
    build_flags+=" -s -w -X main.version=$BUILD_VERSION"
    build_flags+=" -X main.commit=${GITHUB_SHA:-$(git rev-parse HEAD)}"
    build_flags+=" -X main.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
fi
