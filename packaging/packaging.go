// Package packaging holds the Linux launcher and its icon. Every package
// installs these files; a build without a package installs them itself
// (internal/desktop).
package packaging

import _ "embed"

// DesktopEntry is the launcher, with the Exec and Icon of an installed package.
//
//go:embed AppImage/AppDir/usr/share/applications/net.lugvitc.whats4linux.desktop
var DesktopEntry string

// Icon is the 512 px app icon (PNG).
//
//go:embed AppImage/AppDir/usr/share/hicolor/512x512/apps/net.lugvitc.whats4linux.png
var Icon []byte
