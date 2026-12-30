#!/usr/bin/env bash
# Run in a clean, older Ubuntu userspace with only Xvfb and D-Bus installed.
set -euo pipefail
image=$(realpath "$1")
chmod +x "$image"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
"$image" --appimage-extract >/dev/null
export APPDIR="$work/squashfs-root"
export FONTCONFIG_FILE="$APPDIR/usr/share/fonts.conf"
cd "$APPDIR"
appid=net.lugvitc.whats4linux
test -s .DirIcon
grep -Fxq "Icon=$appid" "$appid.desktop"
grep -Fxq 'StartupWMClass=whats4linux' "$appid.desktop"
grep -Fxq 'X-Whats4Linux-Desktop=2' "$appid.desktop"
test -s usr/share/icons/hicolor/index.theme
test ! -e usr/share/icons/hicolor/hicolor
cmp .DirIcon "usr/share/icons/hicolor/512x512/apps/$appid.png"
# Plasma looks up the taskbar icon in the host desktop database, so AppRun
# installs the desktop entry and icon under the user's data directory.
integration_home="$work/integration-home"
integration_data="$work/integration-data"
integration_cache="$work/integration-cache"
mkdir -p "$integration_home" "$integration_data" "$integration_cache/kiconcache"
touch "$integration_cache/icon-cache.kcache" "$integration_cache/ksycoca6_test"
HOME="$integration_home" XDG_DATA_HOME="$integration_data" \
    XDG_CACHE_HOME="$integration_cache" APPIMAGE="$image" \
    "$APPDIR/AppRun" version >/dev/null
grep -Fxq "Exec=\"$image\"" "$integration_data/applications/$appid.desktop"
grep -Fxq "Icon=$appid" "$integration_data/applications/$appid.desktop"
grep -Fxq 'StartupWMClass=whats4linux' "$integration_data/applications/$appid.desktop"
grep -Fxq 'X-Whats4Linux-Desktop=2' "$integration_data/applications/$appid.desktop"
cmp "$appid.png" "$integration_data/icons/hicolor/512x512/apps/$appid.png"
test ! -e "$integration_cache/icon-cache.kcache"
test ! -e "$integration_cache/kiconcache"
test ! -e "$integration_cache/ksycoca6_test"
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
