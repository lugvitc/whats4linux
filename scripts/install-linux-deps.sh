#!/usr/bin/env bash
# Build environment: Debian forky, amd64. Run in a clean container as root.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends \
    ca-certificates curl git build-essential pkg-config squashfs-tools zsync \
    libgtk-4-dev libgtk-3-dev libgirepository1.0-dev libjpeg-dev \
    libayatana-appindicator3-dev libgstreamer1.0-dev \
    glib-networking gsettings-desktop-schemas shared-mime-info xkb-data \
    adwaita-icon-theme fonts-dejavu-core fonts-noto-color-emoji \
    ffmpeg gstreamer1.0-tools gstreamer1.0-plugins-base \
    gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-libav gstreamer1.0-pulseaudio
# GTK 4.24 can also build GStreamer into libgtk itself.
if apt-cache show libgtk-4-media-gstreamer >/dev/null 2>&1; then
    apt-get install -y --no-install-recommends libgtk-4-media-gstreamer
fi
pkg-config --atleast-version=4.22 gtk4
pkg-config --modversion gtk4 gobject-introspection-1.0 libjpeg
