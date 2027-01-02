# Maintainer: Veer Pratap Singh <veerpratapsinghkkr@outlook.com>
# Maintainer: Archit Arora <arora.archit19@gmail.com>

pkgname=whats4linux-git
pkgver=r1805.7b87b6f
pkgrel=1
pkgdesc='Desktop messaging and calling client built with GTK 4'
arch=('x86_64')
url='https://github.com/lugvitc/whats4linux'
license=('AGPL-3.0-or-later')
depends=('gtk4>=1:4.22' 'libjpeg-turbo' 'libayatana-appindicator' 'ffmpeg'
         'hicolor-icon-theme' 'gst-plugin-gtk4' 'gst-plugins-base' 'gst-plugins-good'
         'gst-plugins-bad' 'gst-libav')
optdepends=('gst-plugin-pipewire: share the screen in calls')
makedepends=('git' 'go>=2:1.26.5' 'pkgconf' 'gobject-introspection')
provides=('whats4linux')
conflicts=('whats4linux')
source=("whats4linux::git+${url}.git#branch=master")
sha256sums=('SKIP')
options=('!lto')

if [[ -n ${W4L_RELEASE_PKGVER:-} ]]; then
  pkgname=whats4linux
  pkgver=$W4L_RELEASE_PKGVER
  provides=()
  conflicts=('whats4linux-git')
  source=('whats4linux.tar.gz')
  sha256sums=("${W4L_RELEASE_SOURCE_SHA256:?}")
  options+=('!debug')
fi

pkgver() (
  if [[ -n ${W4L_RELEASE_PKGVER:-} ]]; then
    printf '%s' "$W4L_RELEASE_PKGVER"
    return
  fi
  cd "$srcdir/whats4linux"
  local revision
  # Keep the version stable when the updater commits only generated packaging metadata.
  revision=$(git log -1 --first-parent --format=%H "${1:-HEAD}" -- . \
    ':(exclude)flake.lock' ':(exclude)package.nix' ':(exclude)PKGBUILD') || return
  printf 'r%s.%s' "$(git rev-list --count "$revision")" "$(git rev-parse --short=7 "$revision")"
)

prepare() {
  if [[ -n ${W4L_RELEASE_PKGVER:-} ]]; then
    cd "$srcdir/whats4linux"
    export GOTOOLCHAIN=local
    go mod vendor
    (cd systray && go mod vendor)
  fi
}

build() {
  cd "$srcdir/whats4linux"
  export GOTOOLCHAIN=local CGO_ENABLED=1
  # The generated GTK bindings can exhaust a small /tmp.
  export TMPDIR="$srcdir" GOTMPDIR="$srcdir"
  export CGO_CPPFLAGS="$CPPFLAGS" CGO_CFLAGS="$CFLAGS" CGO_LDFLAGS="$LDFLAGS"
  if [[ -n ${W4L_RELEASE_PKGVER:-} ]]; then
    bash scripts/build-linux-native.sh arch
  else
    export GOFLAGS='-buildmode=pie -trimpath -mod=readonly'
    ./scripts/build.sh -ldflags "-X main.version=$pkgver -X main.buildType=arch"
  fi
}

package() {
  cd "$srcdir/whats4linux"
  local share=packaging/AppImage/AppDir/usr/share
  local appid=net.lugvitc.whats4linux

  install -Dm755 -t "$pkgdir/usr/bin" build/bin/whats4linux build/bin/whats4linux_tray
  install -Dm644 "$share/applications/$appid.desktop" "$pkgdir/usr/share/applications/$appid.desktop"
  install -Dm644 "$share/hicolor/512x512/apps/$appid.png" "$pkgdir/usr/share/icons/hicolor/512x512/apps/$appid.png"
}
