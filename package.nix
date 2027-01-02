{
  lib,
  buildGoLatestModule,
  pkg-config,
  wrapGAppsHook4,
  gtk4,
  gtk3,
  gobject-introspection,
  libjpeg,
  libayatana-appindicator,
  gsettings-desktop-schemas,
  adwaita-icon-theme,
  hicolor-icon-theme,
  shared-mime-info,
  gst_all_1,
  ffmpeg,
  pipewire,
  dbus,
  writableTmpDirAsHomeHook,
  version ? "0.0.1",
  doCheck ? false,
}:

let
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      # The tray's local Go module replacement vendors the root license.
      ./LICENSE
      ./go.mod
      ./go.sum
      ./main.go
      ./main_darwin.go
      ./main_windows.go
      ./build/appicon.png
      ./cmd
      ./internal
      ./shared
      ./systray
      ./packaging/packaging.go
      ./packaging/AppImage/AppDir
    ];
  };
  appVendorHash = "sha256-NLuEH4pdPiqqlKr6eIVDdkKxVEi0VFy8kY6AI/Hn/Ko=";
  trayVendorHash = "sha256-N0mETAu/14D4yV6U1KsWYNoMA+Ky2CRQvEUIdUMdEYQ=";

  tray = buildGoLatestModule {
    pname = "whats4linux-tray";
    inherit src version;
    modRoot = "systray";
    vendorHash = trayVendorHash;
    subPackages = [ "." ];
    nativeBuildInputs = [ pkg-config ];
    buildInputs = [
      gtk3
      libayatana-appindicator
    ];
  };
in
buildGoLatestModule {
  pname = "whats4linux";
  inherit src version doCheck;
  vendorHash = appVendorHash;
  subPackages = [ "." ];
  ldflags = [
    "-X=main.version=${version}"
    "-X=main.buildType=nix"
  ];

  nativeBuildInputs = [
    pkg-config
    wrapGAppsHook4
  ];
  buildInputs = [
    gtk4
    gobject-introspection
    libjpeg
    gsettings-desktop-schemas
    adwaita-icon-theme
    hicolor-icon-theme
    shared-mime-info
    gst_all_1.gst-plugins-base
    gst_all_1.gst-plugins-good
    gst_all_1.gst-plugins-bad
    gst_all_1.gst-libav
    pipewire # its GStreamer plugin films the screen for calls
  ];
  nativeCheckInputs = [
    writableTmpDirAsHomeHook
    dbus
    ffmpeg
  ];

  checkPhase = ''
    runHook preCheck
    export XDG_DATA_DIRS="${shared-mime-info}/share"
    # Keep socket paths short in the tests, even with a long Nix build path.
    # Set both variables for t.TempDir and os.MkdirTemp only at test runtime.
    go test -p "$NIX_BUILD_CORES" -exec 'env GOTMPDIR=/tmp TMPDIR=/tmp' ./...
    runHook postCheck
  '';

  postInstall = ''
    ln -s ${tray}/bin/whats4linux_tray "$out/bin/whats4linux_tray"
    install -Dm644 packaging/AppImage/AppDir/usr/share/applications/net.lugvitc.whats4linux.desktop \
      "$out/share/applications/net.lugvitc.whats4linux.desktop"
    install -Dm644 packaging/AppImage/AppDir/usr/share/hicolor/512x512/apps/net.lugvitc.whats4linux.png \
      "$out/share/icons/hicolor/512x512/apps/net.lugvitc.whats4linux.png"
  '';

  preFixup = ''
    gappsWrapperArgs+=(
      --prefix PATH : "${lib.makeBinPath [ ffmpeg gst_all_1.gstreamer ]}"
      --prefix XDG_DATA_DIRS : "${shared-mime-info}/share"
    )
  '';

  doInstallCheck = doCheck;
  installCheckPhase = ''
    runHook preInstallCheck
    test -x "$out/bin/whats4linux_tray"
    "$out/bin/whats4linux" version | grep -F "whats4linux ${version}-nix (linux_"
    runHook postInstallCheck
  '';

  passthru = { inherit tray; };

  meta = {
    homepage = "https://github.com/lugvitc/whats4linux";
    description = "Desktop messaging and calling client built with GTK 4";
    license = lib.licenses.agpl3Plus;
    maintainers = [
      {
        name = "Veer Pratap Singh";
        email = "veerpratapsinghkkr@outlook.com";
      }
      {
        name = "Archit Arora";
        email = "arora.archit19@gmail.com";
      }
      lib.maintainers.zstg
    ];
    platforms = lib.platforms.linux;
    mainProgram = "whats4linux";
  };
}
