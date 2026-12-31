#!/usr/bin/env bash
# Run inside the selected distro container with the release source archive mounted at /work.
set -euo pipefail
source "$(dirname "$0")/linux-package-version.sh"
cd /work
format=$1
artifact=$2
: "${BUILD_VERSION:?}" "${GITHUB_SHA:?}" "${BUILD_TYPE:?}" "${SOURCE_DATE_EPOCH:?}"
pkg_version=$(linux_package_version "$format" "$BUILD_VERSION" "$BUILD_TYPE")
export GOTOOLCHAIN=local
tar -xf whats4linux.tar.gz

# Use Debian's primary contact for makepkg, which expects one mailbox.
maintainer=$(sed -n 's/^Maintainer: //p' whats4linux/debian/control)
: "${maintainer:?Missing Maintainer in debian/control}"

case "$format" in
  deb)
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y --no-install-recommends build-essential ca-certificates
    apt-get build-dep -y --no-install-recommends ./whats4linux/
    export PATH="/usr/lib/go-1.26/bin:$PATH"
    cd whats4linux
    go mod vendor
    (cd systray && go mod vendor)
    cat > debian/changelog <<CHANGELOG
whats4linux ($pkg_version) unstable; urgency=medium

  * Build Whats4Linux from $GITHUB_SHA.

 -- Whats4Linux release automation <41898282+github-actions[bot]@users.noreply.github.com>  $(date -u -R -d "@$SOURCE_DATE_EPOCH")
CHANGELOG
    dpkg-buildpackage --build=binary --no-sign
    install -m644 "../whats4linux_${pkg_version}_amd64.deb" "/work/$artifact"
    ;;
  rpm)
    dnf -y --setopt=install_weak_deps=False install rpm-build redhat-rpm-config dnf5-plugins tar gzip cpio
    spec=/work/whats4linux/packaging/fedora/whats4linux.spec
    dnf -y --setopt=install_weak_deps=False builddep "$spec"
    mkdir -p rpm/SOURCES
    cp whats4linux.tar.gz rpm/SOURCES/
    for module in app tray; do
      config=go-vendor-tools.toml
      if [[ "$module" == tray ]]; then config=go-vendor-tray.toml; fi
      go_vendor_archive create --config "whats4linux/packaging/fedora/$config" \
        -O "/work/rpm/SOURCES/$module-vendor.tar.gz" /work/whats4linux.tar.gz
    done
    # Command-line macros and CI environment variables don't survive an
    # SRPM rebuild. Pin the version and commit inside the packaged spec.
    {
      printf '%%global w4l_version %s\n' "${pkg_version%-*}"
      printf '%%global w4l_release %s\n' "${pkg_version##*-}"
      printf '%%global w4l_build_version %s\n' "$BUILD_VERSION"
      printf '%%global w4l_build_type %s\n' "$BUILD_TYPE"
      printf '%%global w4l_commit %s\n' "$GITHUB_SHA"
      cat "$spec"
    } > rpm/whats4linux.spec
    uploaders=$(sed -n 's/^Uploaders: //p' whats4linux/debian/control)
    rpmbuild -ba --define "_topdir /work/rpm" --define "packager $maintainer${uploaders:+, $uploaders}" rpm/whats4linux.spec
    install -m644 rpm/RPMS/x86_64/whats4linux-"$pkg_version"*.x86_64.rpm "/work/$artifact"
    install -m644 rpm/SRPMS/whats4linux-"$pkg_version"*.src.rpm /work/Whats4Linux-Fedora.src.rpm
    if [[ $BUILD_TYPE != nightly && $BUILD_VERSION != *-* ]]; then
      bash "$(dirname "$0")/test-copr-source.sh"
    fi
    ;;
  arch)
    pacman -Syu --noconfirm --needed base-devel ca-certificates git go pkgconf gtk4 \
      gobject-introspection libjpeg-turbo libayatana-appindicator
    useradd --create-home builder
    install -d -o builder -g builder /work/arch
    install -m644 whats4linux/PKGBUILD whats4linux.tar.gz /work/arch/
    export W4L_RELEASE_PKGVER=${pkg_version%-*}
    W4L_RELEASE_SOURCE_SHA256=$(sha256sum whats4linux.tar.gz)
    export W4L_RELEASE_SOURCE_SHA256=${W4L_RELEASE_SOURCE_SHA256%% *}
    cd /work/arch
    # Runtime dependencies are resolved separately when installing the package.
    runuser -u builder -- env PACKAGER="$maintainer" makepkg --nodeps --noconfirm
    install -m644 "whats4linux-$pkg_version-x86_64.pkg.tar.zst" "/work/$artifact"
    ;;
  *) exit 2 ;;
esac
