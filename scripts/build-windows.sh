#!/usr/bin/env bash
# Run from an MSYS2 UCRT64 shell with the Windows Go toolchain on PATH.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ ${MSYSTEM:-} != UCRT64 || $(go env GOOS) != windows ]]; then
    echo 'Use the MSYS2 UCRT64 shell and Windows Go.' >&2
    exit 1
fi
export CGO_ENABLED=1 CC=gcc
pkg-config --atleast-version=4.22 gtk4
pkg-config --modversion gtk4 gobject-introspection-1.0 libjpeg
mkdir -p build/bin
stage=$(mktemp -d build/bin/win.XXXXXXXX)
# Go links the resource into the executable. GTK uses its first icon as
# the Win32 window icon, and Explorer uses it for files and shortcuts.
resource="appicon_${BASHPID}_windows_amd64.syso"
trap 'rm -f "$resource"; rm -rf "$stage"' EXIT
go run scripts/windows-icon.go "$stage/app.ico"
printf '1 ICON "%s/app.ico"\n' "$stage" > "$stage/app.rc"
windres -i "$stage/app.rc" -O coff -o "$resource"
root="$stage/Whats4Linux"
mkdir -p "$root/bin"
source scripts/build-flags.sh windows
go build -ldflags "-H windowsgui $build_flags" -o "$root/bin/Whats4Linux.exe" "$@" .
cp LICENSE "$root/"
if [[ -f "$MINGW_PREFIX/bin/ffmpeg.exe" ]]; then
    cp "$MINGW_PREFIX/bin/ffmpeg.exe" "$root/bin/"
fi

# Keep the normal GTK prefix layout relative to bin/. These modules are
# discovered at runtime and do not appear in the executable's import table.
for item in share/glib-2.0/schemas share/icons/{Adwaita,hicolor} share/licenses \
            lib/{girepository-1.0,gtk-4.0,gdk-pixbuf-2.0,gio/modules,gstreamer-1.0} \
            libexec/gstreamer-1.0/gst-plugin-scanner.exe; do
    if [[ -e "$MINGW_PREFIX/$item" ]]; then
        mkdir -p "$root/$(dirname "$item")"
        cp -RL "$MINGW_PREFIX/$item" "$root/$item"
    fi
done
glib-compile-schemas "$root/share/glib-2.0/schemas"

# Walk the PE import tables without executing any of the plugins. Only
# redistribute libraries from this toolchain, never Windows system DLLs.
mapfile -d '' -t todo < <(find "$root" \( -iname '*.dll' -o -iname '*.exe' \) -print0)
while (( ${#todo[@]} )); do
    printf '%s\0' "${todo[@]}" | xargs -0 -n 40 objdump -p | awk '/DLL Name:/ { sub(/\r$/, "", $3); print $3 }' | sort -fu >"$stage/deps"
    todo=()
    while read -r dll; do
        if [[ -f "$MINGW_PREFIX/bin/$dll" && ! -f "$root/bin/$dll" ]]; then
            cp "$MINGW_PREFIX/bin/$dll" "$root/bin/"
            todo+=("$root/bin/$dll")
        fi
    done <"$stage/deps"
done
rm -rf build/bin/Whats4Linux
mv "$root" build/bin/
