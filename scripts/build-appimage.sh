#!/usr/bin/env bash
# Build in a clean Debian amd64 container with scripts/install-linux-deps.sh.
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/build-flags.sh appimage
export CGO_ENABLED=1 GOAMD64=v1
mkdir -p build/bin
stage=$(mktemp -d build/bin/linux.XXXXXXXX)
trap 'rm -rf "$stage"' EXIT
app="$stage/AppDir"
usr="$app/usr"
lib="$usr/lib"
arch=/usr/lib/x86_64-linux-gnu
cp -a packaging/AppImage/AppDir "$app"
mkdir -p "$lib" "$usr/libexec" "$usr/share/doc/whats4linux"
cp LICENSE "$usr/share/doc/whats4linux/"
go build -trimpath -ldflags "$build_flags" -o "$usr/libexec/whats4linux" .
(cd systray && go build -trimpath -ldflags '-s -w' -o "../$usr/libexec/whats4linux_tray" .)
cp /usr/bin/{ffmpeg,gst-inspect-1.0} "$usr/libexec/"
cp "$(find /usr/lib -name gst-plugin-scanner -print -quit)" "$usr/libexec/"
cp -a "$arch/gstreamer-1.0" "$arch/girepository-1.0" "$lib/"
mkdir -p "$lib/gio"
cp -a "$arch/gio/modules" "$lib/gio/"
for gtk in gtk-3.0 gtk-4.0; do
    if [[ -d "$arch/$gtk" ]]; then
        cp -a "$arch/$gtk" "$lib/"
    fi
done
pixbuf=$(find "$arch" -name gdk-pixbuf-query-loaders -print -quit)
if [[ -n "$pixbuf" && -d "$(dirname "$pixbuf")/loaders" ]]; then
    cp "$pixbuf" "$usr/libexec/"
    cp -a "$(dirname "$pixbuf")/loaders" "$lib/pixbuf-loaders"
fi
for exe in "$usr/libexec/"*; do
    ln -s ../../AppRun "$usr/bin/${exe##*/}"
done

# Include the dynamic loader and the transitive libraries of every program
# and loadable module. Resolve sonames to files before flattening the tree.
# Older hosts still have a separate libpthread. Some dependencies load it
# with dlopen, so ldd misses it on newer glibc. Keep the whole libc runtime
# (including the loader and compatibility libraries) at the same version.
dpkg-query -L libc6:amd64 | while read -r path; do
    case "$path" in
        "$arch"/*.so.*) cp -L "$path" "$lib/" ;;
    esac
done
test -f "$lib/ld-linux-x86-64.so.2"
test -f "$lib/libpthread.so.0"
find "$usr/libexec" "$lib" -type f \( -executable -o -name '*.so*' \) ! -name ld-linux-x86-64.so.2 -print0 |
    xargs -0 ldd > "$stage/dependencies"
if grep '=> not found' "$stage/dependencies"; then
    exit 1
fi
awk '$2 == "=>" && $3 ~ /^\// {print $1, $3}' "$stage/dependencies" | sort -u |
    while read -r name path; do
        cp -L "$path" "$lib/$name"
    done

# GTK, GIO and media plugins also load non-ELF data at runtime.
for data in glib-2.0/schemas icons/Adwaita icons/hicolor mime X11/xkb \
            fonts/truetype/dejavu fonts/truetype/noto; do
    mkdir -p "$usr/share/$data"
    cp -aL "/usr/share/$data/." "$usr/share/$data/"
done
# The AppDir's top-level icon links to share/hicolor, outside GTK's theme path.
# A cache copied from the build host won't include the bundled icon.
install -Dm644 -t "$usr/share/icons/hicolor/512x512/apps" "$app/net.lugvitc.whats4linux.png"
rm -f "$usr/share/icons/hicolor/icon-theme.cache"
glib-compile-schemas "$usr/share/glib-2.0/schemas"
cp /etc/ssl/certs/ca-certificates.crt "$usr/share/"
# Preserve distribution license notices for bundled dependencies.
(cd /usr/share && find doc -name copyright -type f -print0 |
    xargs -0 -r cp --parents -t "$OLDPWD/$usr/share")

# Type 2 AppImages are a static runtime followed by a SquashFS filesystem.
# Pin the runtime and verify the actual bytes before assembling the image.
out=build/bin/Whats4Linux-Linux-x86_64.AppImage
curl --retry 4 -fsSL https://github.com/AppImage/type2-runtime/releases/download/20251108/runtime-x86_64 -o "$stage/runtime"
echo "2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d  $stage/runtime" | sha256sum --check

# Only modify the staged desktop entry. Other packages share the source file.
repo=${GITHUB_REPOSITORY:-lugvitc/whats4linux}
homepage="https://github.com/$repo"
filename=${out##*/}
cat >> "$app/net.lugvitc.whats4linux.desktop" <<EOF
X-AppImage-Homepage=$homepage
X-AppImage-Name=Whats4Linux
X-AppImage-Version=${BUILD_VERSION:-0.0.0}
X-AppImage-Arch=x86_64
X-AppImage-UpdateURL=$homepage
EOF

# Keep nightly users on the rolling tag. GitHub's latest release excludes it.
if [[ ${BUILD_TYPE:-} == nightly ]]; then
    download="$homepage/releases/download/nightly/$filename"
    update="zsync|$download.zsync"
else
    # A downloaded sidecar must still identify its own image after a new release.
    if [[ ${BUILD_TYPE:-} == release ]]; then
        download="$homepage/releases/download/v${BUILD_VERSION:?}/$filename"
    else
        download="$homepage/releases/latest/download/$filename"
    fi
    update="gh-releases-zsync|${repo%/*}|${repo#*/}|latest|$filename.zsync"
fi

# Write into the reserved ELF section without moving the SquashFS offset.
read -r size offset < <(objdump -h "$stage/runtime" | awk '$2 == ".upd_info" {print $3, $6}')
(( ${#update} < 16#$size ))
printf '%s\0' "$update" | dd of="$stage/runtime" bs=1 seek="$((16#$offset))" conv=notrunc status=none

mksquashfs "$app" "$stage/root.squashfs" -noappend -no-progress -all-root -comp zstd -b 1M
cat "$stage/runtime" "$stage/root.squashfs" > "$stage/image"
chmod +x "$stage/image"
mv "$stage/image" "$out"
(cd build/bin && zsyncmake -u "$download" -o "$filename.zsync" "$filename")
