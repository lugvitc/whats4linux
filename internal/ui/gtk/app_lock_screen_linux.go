//go:build linux

package gtkui

import (
	"log"

	"github.com/godbus/dbus/v5"
)

// watchScreenLock subscribes to both:
//   - Session bus: org.freedesktop.ScreenSaver / org.gnome.ScreenSaver ActiveChanged(true)
//   - System bus:  org.freedesktop.login1.Session Lock
//
// Using dialSessionBus avoids ever autolaunching dbus-launch. Returns a cleanup function.
func watchScreenLock(onLock func()) func() {
	var cleanups []func()

	if conn, err := dialSessionBus(); err == nil {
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
							log.Printf("app lock: session screensaver locked (%s)", sig.Name)
							onLock()
						}
					}
				}
			}
		}()
		cleanups = append(cleanups, func() {
			close(done)
			conn.RemoveSignal(ch)
			_ = conn.Close()
		})
	} else {
		log.Printf("app lock: session bus unavailable: %v", err)
	}

	if sysConn, err := dbus.ConnectSystemBus(); err == nil {
		_ = sysConn.AddMatchSignal(
			dbus.WithMatchInterface("org.freedesktop.login1.Session"),
			dbus.WithMatchMember("Lock"),
		)
		ch := make(chan *dbus.Signal, 8)
		sysConn.Signal(ch)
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
					log.Printf("app lock: login1 session lock signal (%s)", sig.Path)
					onLock()
				}
			}
		}()
		cleanups = append(cleanups, func() {
			close(done)
			sysConn.RemoveSignal(ch)
			_ = sysConn.Close()
		})
	} else {
		log.Printf("app lock: system bus unavailable: %v", err)
	}

	if len(cleanups) == 0 {
		return nil
	}
	return func() {
		for _, fn := range cleanups {
			fn()
		}
	}
}
