#!/usr/bin/env bash
# Run inside the selected distro container with the release source archive mounted at /work.
set -euo pipefail
cd /work
format=$1
artifact=$2
: "${BUILD_VERSION:?}" "${GITHUB_SHA:?}" "${BUILD_TYPE:?}" "${SOURCE_DATE_EPOCH:?}"
export GOTOOLCHAIN=local
tar -xf whats4linux.tar.gz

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
    version=${BUILD_VERSION%%-*}
    if [[ "$BUILD_VERSION" == *-* ]]; then version+="~${BUILD_VERSION#*-}"; fi
    cat > debian/changelog <<CHANGELOG
whats4linux ($version-1) unstable; urgency=medium

  * Build Whats4Linux from $GITHUB_SHA.

 -- Whats4Linux release automation <41898282+github-actions[bot]@users.noreply.github.com>  $(date -u -R -d "@$SOURCE_DATE_EPOCH")
CHANGELOG
    dpkg-buildpackage --build=binary --no-sign
    install -m644 "../whats4linux_${version}-1_amd64.deb" "/work/$artifact"
    ;;
  rpm)
    dnf -y --setopt=install_weak_deps=False install rpm-build redhat-rpm-config dnf5-plugins tar gzip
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
    version=${BUILD_VERSION%%-*}
    release=1
    if [[ "$BUILD_VERSION" == *-* ]]; then
      prerelease=${BUILD_VERSION#*-}
      release="0.${prerelease//-/.}"
    fi
    rpmbuild -bb --define "_topdir /work/rpm" --define "w4l_version $version" \
      --define "w4l_release $release" "$spec"
    install -m644 rpm/RPMS/x86_64/whats4linux-"$version"-*.x86_64.rpm "/work/$artifact"
    ;;
  arch)
    pacman -Syu --noconfirm --needed base-devel ca-certificates git go pkgconf gtk4 \
      gobject-introspection libjpeg-turbo libayatana-appindicator
    useradd --create-home builder
    install -d -o builder -g builder /work/arch
    install -m644 whats4linux/PKGBUILD whats4linux.tar.gz /work/arch/
    export W4L_RELEASE_PKGVER=${BUILD_VERSION%%-*}
    if [[ "$BUILD_VERSION" == *-* ]]; then
      prerelease=${BUILD_VERSION#*-}
      W4L_RELEASE_PKGVER+="pre.${prerelease//-/.}"
    fi
    W4L_RELEASE_SOURCE_SHA256=$(sha256sum whats4linux.tar.gz)
    export W4L_RELEASE_SOURCE_SHA256=${W4L_RELEASE_SOURCE_SHA256%% *}
    cd /work/arch
    # Runtime dependencies are resolved separately when installing the package.
    runuser -u builder -- makepkg --nodeps --noconfirm
    install -m644 "whats4linux-$W4L_RELEASE_PKGVER-1-x86_64.pkg.tar.zst" "/work/$artifact"
    ;;
  *) exit 2 ;;
esac
