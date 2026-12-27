#!/usr/bin/env bash
# Run inside a fresh distro container with only the package and this script mounted.
set -euo pipefail
format=$1
package=$2
case "$format" in
  deb)
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y --no-install-recommends "$package" xvfb xauth dbus \
      dbus-x11 fonts-dejavu-core gstreamer1.0-tools
    ;;
  rpm)
    dnf -y install "https://download1.rpmfusion.org/free/fedora/rpmfusion-free-release-$(rpm -E %fedora).noarch.rpm"
    dnf -y --setopt=install_weak_deps=False install "$package" xorg-x11-server-Xvfb xorg-x11-xauth dbus-daemon dejavu-sans-fonts
    ;;
  arch)
    pacman -Syu --noconfirm --needed xorg-server-xvfb xorg-xauth dbus ttf-dejavu
    pacman -U --noconfirm "$package"
    ;;
  *) exit 2 ;;
esac

test -x /usr/bin/whats4linux
test -x /usr/bin/whats4linux_tray
test -s /usr/share/applications/net.lugvitc.whats4linux.desktop
test -s /usr/share/icons/hicolor/512x512/apps/net.lugvitc.whats4linux.png
tray_libraries=$(ldd /usr/bin/whats4linux_tray)
grep -F 'libayatana-appindicator3.so' <<< "$tray_libraries"
if grep -Fq 'not found' <<< "$tray_libraries"; then
  printf '%s\n' "$tray_libraries" >&2
  exit 1
fi
grep -aqF "whats4linux_tray/$BUILD_VERSION/$GITHUB_SHA" /usr/bin/whats4linux_tray
version=$(whats4linux version)
printf '%s\n' "$version"
grep -Fx "whats4linux ${BUILD_VERSION}-${BUILD_TYPE} (linux_amd64)" <<< "$version"
grep -Ex "Build: [^=]+=$GITHUB_SHA" <<< "$version"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
ffmpeg -v error -f lavfi -i sine=duration=0.1 -c:a libopus test.ogg
ffmpeg -v error -f lavfi -i color=size=64x64:duration=0.1 -c:v libx264 test.mp4
test "$(ffprobe -v error -select_streams v:0 -show_entries stream=codec_name -of csv=p=0 test.mp4)" = h264
ffmpeg -v error -devices | grep '^ *D.*v4l2'
ffmpeg -v error -i test.mp4 -pix_fmt rgba -f rawvideo test.rgba
test -s test.rgba
for plugin in avdec_h264 h264parse opusdec pulsesink gtk4paintablesink; do
  gst-inspect-1.0 "$plugin" >/dev/null
done
timeout 20 gst-launch-1.0 -q filesrc location=test.mp4 ! qtdemux ! h264parse ! avdec_h264 ! fakesink
timeout 20 gst-launch-1.0 -q filesrc location=test.ogg ! oggdemux ! opusdec ! fakesink

useradd --create-home smoke
chown smoke "$work"
runuser -u smoke -- env GSK_RENDERER=cairo timeout 90 xvfb-run -a dbus-run-session -- \
  whats4linux --fake default --screenshot "$work/smoke.png" --select alice@s.whatsapp.net
test -s smoke.png
