//go:build linux

package gtkui

import "github.com/godbus/dbus/v5"

// watchScreenLock subscribes to org.freedesktop.ScreenSaver and
// org.gnome.ScreenSaver ActiveChanged signals on the session bus (reusing
// dialSessionBus so it never spawns dbus-launch) and calls onLock when the
// session locks. Returns a cleanup function.
func watchScreenLock(onLock func()) func() {
	conn, err := dialSessionBus()
	if err != nil {
		return nil
	}
	_ = conn.AddMatchSignal(
		dbus.WithMatchInterface("org.freedesktop.ScreenSaver"),
		dbus.WithMatchMember("ActiveChanged"),
	)
	_ = conn.AddMatchSignal(
		dbus.WithMatchInterface("org.gnome.ScreenSaver"),
		dbus.WithMatchMember("ActiveChanged"),
	)
	ch := make(chan *dbus.Signal, 8)
	conn.Signal(ch)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case sig, ok := <-ch:
				if !ok {
					return
				}
				if len(sig.Body) == 1 {
					if active, ok := sig.Body[0].(bool); ok && active {
						onLock()
					}
				}
			}
		}
	}()
	return func() {
		close(done)
		conn.RemoveSignal(ch)
		_ = conn.Close()
	}
}
