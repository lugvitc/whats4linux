#!/usr/bin/env bash
# Run in a clean, older Ubuntu userspace with only Xvfb and D-Bus installed.
set -euo pipefail
image=$(realpath "$1")
chmod +x "$image"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export HOME="$work/home" XDG_DATA_HOME="$work/data" XDG_CONFIG_HOME="$work/config" XDG_CACHE_HOME="$work/cache"
mkdir -p "$HOME" "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_CACHE_HOME/kiconcache"
touch "$XDG_CACHE_HOME/icon-cache.kcache" "$XDG_CACHE_HOME/kiconcache/icon" "$XDG_CACHE_HOME/ksycoca6_test"
cd "$work"
update=$("$image" --appimage-updateinformation)
[[ "$update" == *"/${image##*/}.zsync" || "$update" == *"|${image##*/}.zsync" ]]
"$image" --appimage-extract >/dev/null
export APPDIR="$work/squashfs-root"
export FONTCONFIG_FILE="$APPDIR/usr/share/fonts.conf"
cd "$APPDIR"
appid=net.lugvitc.whats4linux
test -s .DirIcon
grep -Fxq "X-AppImage-Version=${BUILD_VERSION:-0.0.0}" "$appid.desktop"
grep -Fxq 'X-AppImage-Arch=x86_64' "$appid.desktop"
grep -Fxq "Icon=$appid" "$appid.desktop"
grep -Fxq 'StartupWMClass=whats4linux' "$appid.desktop"
test -s usr/share/icons/hicolor/index.theme
test ! -e usr/share/icons/hicolor/hicolor
cmp .DirIcon "usr/share/icons/hicolor/512x512/apps/$appid.png"
entry="$XDG_DATA_HOME/applications/$appid.desktop"
icon="$XDG_DATA_HOME/icons/hicolor/512x512/apps/$appid.png"
usr/bin/ffmpeg -v error -f lavfi -i sine=duration=0.1 -c:a libopus test.ogg
test -s test.ogg
usr/bin/ffmpeg -v error -f lavfi -i color=size=64x64:duration=0.1 -c:v libx264 test.mp4
test -s test.mp4
# Video calls: camera input and H.264 decoder (listing them opens no device).
usr/bin/ffmpeg -v error -devices | grep '^ *D.*v4l2'
usr/bin/ffmpeg -v error -i test.mp4 -f rawvideo -pix_fmt rgba -y test.rgba
test -s test.rgba
export GST_PLUGIN_SCANNER="$APPDIR/usr/bin/gst-plugin-scanner"
export GST_PLUGIN_SYSTEM_PATH_1_0="$APPDIR/usr/lib/gstreamer-1.0"
for plugin in avdec_h264 opusdec; do
    usr/bin/gst-inspect-1.0 "$plugin" >/dev/null
done
usr/lib/ld-linux-x86-64.so.2 --inhibit-cache --library-path "$APPDIR/usr/lib" --list usr/libexec/whats4linux_tray
unset APPDIR FONTCONFIG_FILE GST_PLUGIN_SCANNER GST_PLUGIN_SYSTEM_PATH_1_0
cd "$work"
# The static runtime's extract-and-run path works without a FUSE device.
export APPIMAGE_EXTRACT_AND_RUN=1
"$image" version | tee version.txt
grep -F "$GITHUB_SHA" version.txt
timeout 90 xvfb-run -a dbus-run-session -- "$image" \
    --fake default --screenshot "$work/smoke.png" --select alice@s.whatsapp.net
test -s smoke.png
test ! -e "$entry"
test ! -e "$icon"

# Exercise an interactive launch with a fresh profile. Stop as soon as the
# launcher is installed, without waiting for a network connection or login.
export TMPDIR="$work/tmp" APPIMAGE="$work/Whats 4 Linux.AppImage"
mkdir -p "$TMPDIR"
ln -s "$image" "$APPIMAGE"
timeout 30 xvfb-run -a dbus-run-session -- bash -eu -c '
    setsid "$1" &
    pid=$!
    trap "kill -- -$pid 2>/dev/null || true" EXIT
    for i in {1..150}; do
        kill -0 "$pid"
        test ! -s "$2" || exit 0
        sleep 0.1
    done
    exit 1
' _ "$work/squashfs-root/AppRun" "$entry"
grep -Fxq "Exec=\"$APPIMAGE\"" "$entry"
grep -Fxq "Icon=$icon" "$entry"
grep -Fxq 'StartupWMClass=whats4linux' "$entry"
cmp "$work/squashfs-root/$appid.png" "$icon"
test -f "$XDG_CACHE_HOME/icon-cache.kcache"
test -f "$XDG_CACHE_HOME/kiconcache/icon"
test -f "$XDG_CACHE_HOME/ksycoca6_test"
