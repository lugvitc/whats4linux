//go:build !linux

package gtkui

// watchScreenLock is a no-op on platforms without freedesktop ScreenSaver D-Bus.
func watchScreenLock(func()) func() { return nil }
