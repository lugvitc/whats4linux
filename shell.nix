{ pkgs }:

let
  app = pkgs.callPackage ./package.nix { };
in
pkgs.mkShell {
  inputsFrom = [
    app
    app.tray
  ];
  packages = with pkgs; [
    go_latest
    ffmpeg
    dbus
  ];
}
