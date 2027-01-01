%global debug_package %{nil}

Name:           whats4linux
Version:        %{?w4l_version}%{!?w4l_version:0.0.0}
Release:        %{?w4l_release}%{!?w4l_release:1}%{?dist}
Summary:        Desktop messaging and calling client built with GTK 4
License:        AGPL-3.0-or-later
URL:            https://github.com/lugvitc/whats4linux
Source0:        whats4linux.tar.gz
Source1:        app-vendor.tar.gz
Source2:        tray-vendor.tar.gz
ExclusiveArch:  x86_64

BuildRequires:  gcc
BuildRequires:  golang >= 1.26.5
BuildRequires:  go-vendor-tools
BuildRequires:  pkgconfig(gtk4) >= 4.22
BuildRequires:  pkgconfig(gtk+-3.0)
BuildRequires:  pkgconfig(gobject-introspection-1.0)
BuildRequires:  pkgconfig(libjpeg)
BuildRequires:  pkgconfig(ayatana-appindicator3-0.1)

# The RPM Fusion build supplies the app's H.264 encoder and decoder.
Requires:       ffmpeg
Requires:       ffmpeg-libs
Requires:       ca-certificates
Requires:       shared-mime-info
Requires:       glib-networking
Requires:       adwaita-icon-theme
Requires:       hicolor-icon-theme
Requires:       gstreamer1-plugins-base
Requires:       gstreamer1-plugins-good
Requires:       gstreamer1-plugins-bad-free
Requires:       gstreamer1-plugin-libav
Requires:       gstreamer1-plugin-gtk4
# Both for sharing the screen in calls.
Recommends:     gstreamer1
Recommends:     pipewire-gstreamer

%description
Whats4Linux links to your phone for chats, media sharing and calls.

%prep
%autosetup -n whats4linux
tar -xf %{SOURCE1} vendor
tar -xf %{SOURCE2} systray/vendor

%build
%{?w4l_build_version:export BUILD_VERSION=%{w4l_build_version}}
%{?w4l_build_type:export BUILD_TYPE=%{w4l_build_type}}
%{?w4l_commit:export GITHUB_SHA=%{w4l_commit}}
bash scripts/build-linux-native.sh fedora

%install
install -Dm755 -t %{buildroot}%{_bindir} build/bin/whats4linux build/bin/whats4linux_tray
install -Dm644 -t %{buildroot}%{_datadir}/applications packaging/AppImage/AppDir/usr/share/applications/net.lugvitc.whats4linux.desktop
install -Dm644 -t %{buildroot}%{_datadir}/icons/hicolor/512x512/apps packaging/AppImage/AppDir/usr/share/hicolor/512x512/apps/net.lugvitc.whats4linux.png

%files
%license LICENSE
%{_bindir}/whats4linux
%{_bindir}/whats4linux_tray
%{_datadir}/applications/net.lugvitc.whats4linux.desktop
%{_datadir}/icons/hicolor/512x512/apps/net.lugvitc.whats4linux.png
