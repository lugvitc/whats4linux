#!/bin/bash
# Build an application bundle linked to the local Homebrew GTK installation.
set -euo pipefail
cd "$(dirname "$0")/.."
prefix=$(brew --prefix)
export PKG_CONFIG_PATH="$(brew --prefix jpeg-turbo)/lib/pkgconfig:${PKG_CONFIG_PATH:-}"
pkg-config --atleast-version=4.22 gtk4
pkg-config --modversion gtk4 gobject-introspection-1.0 libjpeg
mkdir -p build/bin
stage=$(mktemp -d build/bin/mac.XXXXXXXX)
trap 'rm -rf "$stage"' EXIT
app="$stage/Whats4Linux.app"
mkdir -p "$app/Contents/"{MacOS,Resources}
cp packaging/macos/Info.plist "$app/Contents/"
cp LICENSE "$app/Contents/Resources/"
icons="$stage/Whats4Linux.iconset"
mkdir "$icons"
for size in 16 32 128 256 512; do
    sips -z "$size" "$size" build/appicon.png --out "$icons/icon_${size}x${size}.png" >/dev/null
    double=$((size * 2))
    sips -z "$double" "$double" build/appicon.png --out "$icons/icon_${size}x${size}@2x.png" >/dev/null
done
iconutil -c icns "$icons" -o "$app/Contents/Resources/Whats4Linux.icns"
source scripts/build-flags.sh macos
if [[ ${BUILD_VERSION:-} =~ ^([0-9]+\.[0-9]+\.[0-9]+) ]]; then
    plutil -replace CFBundleShortVersionString -string "${BASH_REMATCH[1]}" "$app/Contents/Info.plist"
fi
if [[ -n ${GITHUB_RUN_NUMBER:-} ]]; then
    plutil -replace CFBundleVersion -string "$GITHUB_RUN_NUMBER" "$app/Contents/Info.plist"
fi
CGO_ENABLED=1 go build -o "$app/Contents/MacOS/Whats4Linux" \
    -ldflags "-X main.brewPrefix=$prefix $build_flags" "$@" .
plutil -lint "$app/Contents/Info.plist"
codesign --force --sign - "$app"
codesign --verify --strict "$app"
ditto -c -k --keepParent "$app" "$stage/Whats4Linux-macOS-$(uname -m).zip"
mv "$stage"/*.zip build/bin/
rm -rf build/bin/Whats4Linux.app
mv "$app" build/bin/
