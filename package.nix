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
  dbus,
  writableTmpDirAsHomeHook,
  version ? "0.0.1",
  doCheck ? false,
}:

let
  src = lib.fileset.toSource {
    root = ./.;
    fileset = lib.fileset.unions [
      ./go.mod
      ./go.sum
      ./main.go
      ./main_darwin.go
      ./main_windows.go
      ./cmd
      ./internal
      ./shared
      ./systray
      ./packaging/AppImage/AppDir
    ];
  };
  appVendorHash = "sha256-glrx6p5Qsgqa2dQiszfwBTSVoZhnEH5JDu1tQcCgJJE=";
  trayVendorHash = "sha256-dA3fMYr9ydlcXDbqhOZE87NwBa6Kmw/ybVy2hYeQl2M=";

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
  ];
  nativeCheckInputs = [
    writableTmpDirAsHomeHook
    dbus
    ffmpeg
  ];

  checkPhase = ''
    runHook preCheck
    export XDG_DATA_DIRS="${shared-mime-info}/share"
    go test -p "$NIX_BUILD_CORES" ./...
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
      --prefix PATH : "${lib.makeBinPath [ ffmpeg ]}"
      --prefix XDG_DATA_DIRS : "${shared-mime-info}/share"
    )
  '';

  passthru = { inherit tray; };

  meta = {
    homepage = "https://github.com/lugvitc/whats4linux";
    description = "An unofficial WhatsApp client for Linux";
    license = lib.licenses.agpl3Plus;
    maintainers = with lib.maintainers; [ zstg ];
    platforms = lib.platforms.linux;
    mainProgram = "whats4linux";
  };
}
