// Package wake tells when the computer wakes from sleep.
package wake

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/godbus/dbus/v5"
)

// systemd-logind (elogind too) announces sleep on the system bus:
// PrepareForSleep(true) before it, PrepareForSleep(false) after waking.
const (
	logindName      = "org.freedesktop.login1"
	logindPath      = "/org/freedesktop/login1"
	logindManager   = "org.freedesktop.login1.Manager"
	prepareForSleep = "PrepareForSleep"
)

// Without logind (Windows, macOS, a sandbox) a timer looks at the clock:
// when far more time went by than the timer waited, the computer slept.
// Setting the clock forward looks the same, which costs one reconnect.
const (
	clockStep = 5 * time.Second
	clockGap  = 15 * time.Second
)

var (
	errNoLogind = errors.New("logind is not running")
	errBusGone  = errors.New("the system bus went away")
)

// systemBus connects to the system bus; tests replace it.
var systemBus = dbus.ConnectSystemBus

// Watch calls woke each time the computer wakes from sleep, one call at a
// time, until ctx ends.
func Watch(ctx context.Context, woke func()) {
	if err := followLogind(ctx, systemBus, woke); ctx.Err() == nil {
		log.Printf("wake: %v; watching the clock instead", err)
		followClock(ctx, time.Now, woke)
	}
}

// followLogind reports logind's wake signals until ctx ends, logind cannot
// be asked or the bus goes away.
func followLogind(ctx context.Context, connect func(...dbus.ConnOption) (*dbus.Conn, error), woke func()) error {
	conn, err := connect(dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer conn.Close()
	var running bool
	if err := conn.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, logindName).Store(&running); err != nil {
		return err
	}
	if !running {
		return errNoLogind
	}
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	// The bus checks the sender: nobody else can send us this signal.
	if err := conn.AddMatchSignalContext(ctx,
		dbus.WithMatchSender(logindName),
		dbus.WithMatchObjectPath(logindPath),
		dbus.WithMatchInterface(logindManager),
		dbus.WithMatchMember(prepareForSleep),
	); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case sig, ok := <-signals:
			if !ok {
				return errBusGone
			}
			if resumed(sig) {
				woke()
			}
		}
	}
}

// resumed reports whether sig says that the computer just woke.
func resumed(sig *dbus.Signal) bool {
	if sig == nil || sig.Name != logindManager+"."+prepareForSleep || len(sig.Body) == 0 {
		return false
	}
	sleeping, ok := sig.Body[0].(bool)
	return ok && !sleeping
}

// followClock reports gaps in the time now tells until ctx ends.
func followClock(ctx context.Context, now func() time.Time, woke func()) {
	tick := time.NewTicker(clockStep)
	defer tick.Stop()
	// Round(0) drops the monotonic reading, which may stop during sleep.
	last := now().Round(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if at := now().Round(0); at.Sub(last) > clockStep+clockGap {
			woke()
		}
		last = now().Round(0)
	}
}
