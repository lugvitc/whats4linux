package gtkui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// The XDG desktop settings portal: GTK < 4.20 does not follow the desktop's
// dark-style preference by itself, so the theme reads it here.
const (
	portalBus       = "org.freedesktop.portal.Desktop"
	portalPath      = "/org/freedesktop/portal/desktop"
	portalSettings  = "org.freedesktop.portal.Settings"
	portalNamespace = "org.freedesktop.appearance"
	portalKey       = "color-scheme"
	portalTimeout   = 2 * time.Second
)

// Values of org.freedesktop.appearance color-scheme.
const (
	portalNoPreference = 0
	portalPreferDark   = 1
	portalPreferLight  = 2
)

// portalScheme maps the portal's color-scheme to a GtkInterfaceColorScheme
// value; unknown values mean "no preference".
func portalScheme(v uint32) int {
	switch v {
	case portalPreferDark:
		return schemeDark
	case portalPreferLight:
		return schemeLight
	}
	return schemeDefault
}

// portalValue extracts the color-scheme number from a portal reply, which
// Settings.Read wraps in one variant more than ReadOne and SettingChanged.
func portalValue(v any) (uint32, error) {
	for depth := 0; depth < 4; depth++ {
		x, ok := v.(dbus.Variant)
		if !ok {
			break
		}
		v = x.Value()
	}
	switch x := v.(type) {
	case uint32:
		return x, nil
	case int32:
		if x >= 0 {
			return uint32(x), nil
		}
	}
	return 0, fmt.Errorf("portal: unexpected %s value %v", portalKey, v)
}

// colorSchemeSource is the desktop's color-scheme preference.
type colorSchemeSource interface {
	// read returns the current value (blocking I/O).
	read() (uint32, error)
	// watch calls fn, off the main thread, with every new value until close.
	watch(fn func(uint32)) error
	close() error
}

// openColorSchemeSource connects to the settings portal; tests replace it.
var openColorSchemeSource = dialPortal

// followPortal reads the portal's color scheme and follows its changes off
// the main thread; set receives each scheme on the main thread through post.
// An unavailable portal is only logged: the caller keeps its fallback. The
// returned stop closes the connection (safe to call more than once, from the
// main thread, before or after the connection is up).
func followPortal(open func() (colorSchemeSource, error), post func(func()), set func(scheme int)) (stop func()) {
	var mu sync.Mutex
	var src colorSchemeSource
	stopped := false
	push := func(v uint32) {
		scheme := portalScheme(v)
		post(func() { set(scheme) })
	}
	go func() {
		s, err := open()
		if err != nil {
			log.Printf("theme: settings portal unavailable (%v); using %s", err, propPreferDark)
			return
		}
		mu.Lock()
		if stopped {
			mu.Unlock()
			_ = s.close()
			return
		}
		src = s
		mu.Unlock()
		// Subscribe first so a change between the two is not lost.
		if err := s.watch(push); err != nil {
			log.Printf("theme: settings portal: watch: %v", err)
		}
		v, err := s.read()
		if err != nil {
			log.Printf("theme: settings portal unavailable (%v); using %s", err, propPreferDark)
			mu.Lock()
			if src == s {
				src = nil
			}
			mu.Unlock()
			_ = s.close()
			return
		}
		push(v)
	}()
	return func() {
		mu.Lock()
		stopped = true
		s := src
		src = nil
		mu.Unlock()
		if s != nil {
			_ = s.close()
		}
	}
}

// dbusPortal is the colorSchemeSource on a private session-bus connection.
type dbusPortal struct {
	conn *dbus.Conn
	once sync.Once
}

// errNoSessionBus: no session bus is running (and none is started).
var errNoSessionBus = errors.New("portal: no session bus")

// sessionBusAddress finds the running session bus: $DBUS_SESSION_BUS_ADDRESS,
// else $XDG_RUNTIME_DIR/bus. Unlike godbus's discovery it never falls back
// to autolaunching one (dbus-launch would leave a stray bus daemon behind
// on a system without a session bus), and refuses "autolaunch:" addresses.
func sessionBusAddress(getenv func(string) string, exists func(string) bool) (string, error) {
	if a := getenv("DBUS_SESSION_BUS_ADDRESS"); a != "" {
		if strings.HasPrefix(a, "autolaunch:") {
			return "", errNoSessionBus
		}
		return a, nil
	}
	if d := getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(d) {
		if bus := filepath.Join(d, "bus"); exists(bus) {
			return "unix:path=" + dbus.EscapeBusAddressValue(bus), nil
		}
	}
	return "", errNoSessionBus
}

// dialSessionBus opens a private, authenticated connection to the running
// session bus; it never starts one.
func dialSessionBus() (*dbus.Conn, error) {
	addr, err := sessionBusAddress(os.Getenv, fileExists)
	if err != nil {
		return nil, err
	}
	conn, err := dbus.Dial(addr)
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func dialPortal() (colorSchemeSource, error) {
	conn, err := dialSessionBus()
	if err != nil {
		return nil, err
	}
	return &dbusPortal{conn: conn}, nil
}

func (p *dbusPortal) read() (uint32, error) {
	ctx, cancel := context.WithTimeout(context.Background(), portalTimeout)
	defer cancel()
	obj := p.conn.Object(portalBus, portalPath)
	var v dbus.Variant
	err := obj.CallWithContext(ctx, portalSettings+".ReadOne", 0, portalNamespace, portalKey).Store(&v)
	if err != nil {
		// Portal versions before 2 only have the deprecated Read.
		var rerr error
		if rerr = obj.CallWithContext(ctx, portalSettings+".Read", 0, portalNamespace, portalKey).Store(&v); rerr != nil {
			return 0, errors.Join(err, rerr)
		}
	}
	return portalValue(v)
}

// nameOwner returns the unique bus name owning portalBus ("" if none).
func (p *dbusPortal) nameOwner() string {
	ctx, cancel := context.WithTimeout(context.Background(), portalTimeout)
	defer cancel()
	var owner string
	if err := p.conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, portalBus).Store(&owner); err != nil {
		return ""
	}
	return owner
}

func (p *dbusPortal) watch(fn func(uint32)) error {
	if err := p.conn.AddMatchSignal(dbus.WithMatchSender(portalBus), dbus.WithMatchObjectPath(portalPath),
		dbus.WithMatchInterface(portalSettings), dbus.WithMatchMember("SettingChanged")); err != nil {
		return err
	}
	if err := p.conn.AddMatchSignal(dbus.WithMatchSender(dbusDaemon), dbus.WithMatchInterface(dbusDaemon),
		dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, portalBus)); err != nil {
		return err
	}
	ch := make(chan *dbus.Signal, 8)
	p.conn.Signal(ch)
	f := &portalFilter{owner: p.nameOwner()}
	go func() {
		// The channel is closed when the connection closes.
		for sig := range ch {
			if v, ok := f.accept(sig); ok {
				fn(v)
			}
		}
	}()
	return nil
}

// dbusDaemon is the bus daemon's name and interface.
const dbusDaemon = "org.freedesktop.DBus"

// portalFilter accepts SettingChanged only from the process that owns
// portalBus, tracking the owner across portal restarts: any other client
// on the bus can emit a signal with the same path and interface.
type portalFilter struct{ owner string }

func (f *portalFilter) accept(sig *dbus.Signal) (uint32, bool) {
	if sig == nil {
		return 0, false
	}
	if sig.Name == dbusDaemon+".NameOwnerChanged" {
		if sig.Sender == dbusDaemon && len(sig.Body) == 3 {
			if name, _ := sig.Body[0].(string); name == portalBus {
				f.owner, _ = sig.Body[2].(string)
			}
		}
		return 0, false
	}
	if f.owner == "" || sig.Sender != f.owner {
		return 0, false
	}
	return settingChanged(sig)
}

// settingChanged extracts a color-scheme change from a SettingChanged
// signal (namespace, key, value).
func settingChanged(sig *dbus.Signal) (uint32, bool) {
	if sig == nil || sig.Name != portalSettings+".SettingChanged" || len(sig.Body) != 3 {
		return 0, false
	}
	ns, _ := sig.Body[0].(string)
	key, _ := sig.Body[1].(string)
	if ns != portalNamespace || key != portalKey {
		return 0, false
	}
	v, err := portalValue(sig.Body[2])
	return v, err == nil
}

func (p *dbusPortal) close() error {
	var err error
	p.once.Do(func() { err = p.conn.Close() })
	return err
}
