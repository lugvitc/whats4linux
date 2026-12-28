#!/usr/bin/env sh
# Build a local Debian package from the binaries produced by Wails and Go.
# This intentionally does not publish anything or depend on a Git tag.
set -eu

root_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
binary=${BINARY:-"$root_dir/build/bin/whats4linux"}
tray_binary=${TRAY_BINARY:-"$root_dir/build/bin/whats4linux_tray"}
output_dir=${OUTPUT_DIR:-"$root_dir/build/bin"}
architecture=${ARCHITECTURE:-"$(dpkg --print-architecture)"}

if [ -n "${VERSION:-}" ]; then
    version=$VERSION
else
    commit_date=$(git -C "$root_dir" show -s --format=%cd --date=format:%Y%m%d HEAD)
    commit=$(git -C "$root_dir" rev-parse --short HEAD)
    version="0.0.0+git${commit_date}.${commit}"
fi

for required in "$binary" "$tray_binary"; do
    if [ ! -f "$required" ]; then
        echo "Missing build output: $required" >&2
        echo "Build Whats4Linux and the tray helper before packaging." >&2
        exit 1
    fi
done

stage_dir=$(mktemp -d)
trap 'rm -rf "$stage_dir"' EXIT HUP INT TERM
package_dir="$stage_dir/whats4linux_${version}_${architecture}"

install -D -m 0755 "$binary" "$package_dir/usr/bin/whats4linux"
install -D -m 0755 "$tray_binary" "$package_dir/usr/bin/whats4linux_tray"
install -D -m 0644 \
    "$root_dir/packaging/AppImage/AppDir/usr/share/applications/net.lugvitc.whats4linux.desktop" \
    "$package_dir/usr/share/applications/net.lugvitc.whats4linux.desktop"
install -D -m 0644 \
    "$root_dir/packaging/AppImage/AppDir/usr/share/hicolor/512x512/net.lugvitc.whats4linux.png" \
    "$package_dir/usr/share/icons/hicolor/512x512/apps/net.lugvitc.whats4linux.png"
install -d "$package_dir/DEBIAN"

cat > "$package_dir/DEBIAN/control" <<EOF
Package: whats4linux
Version: $version
Architecture: $architecture
Maintainer: celestix <i@anodite.me>
Depends: libgtk-4-1 (>= 4.22), libjpeg-turbo8 | libjpeg62-turbo, libgtk-3-0, libayatana-appindicator3-1
Homepage: https://github.com/lugvitc/whats4linux
Section: net
Priority: optional
Description: Unofficial WhatsApp client for Linux
 Whats4Linux is a native Linux desktop client built with Go and GTK 4.
EOF

mkdir -p "$output_dir"
package_path="$output_dir/whats4linux_${version}_${architecture}.deb"
dpkg-deb --root-owner-group --build "$package_dir" "$package_path"
printf '%s\n' "$package_path"
