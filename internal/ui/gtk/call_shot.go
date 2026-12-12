package gtkui

// Screenshot actions of the call overlay (--fake m6-call): "call-devices"
// opens the device lists, "call-active" answers the ringing call.

import (
	"errors"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// callShotWait polls cond every 50 ms (up to 5 s), then calls done.
func callShotWait(what string, cond func() bool, done func(error)) {
	if cond() {
		done(nil)
		return
	}
	deadline := time.Now().Add(5 * time.Second)
	coreglib.TimeoutAdd(50, func() bool {
		switch {
		case cond():
			done(nil)
		case time.Now().After(deadline):
			done(errors.New("call: timed out waiting for " + what))
		default:
			return true
		}
		return false
	})
}

// callShotOverlay waits for the overlay to show a call.
func callShotOverlay(h *Host, then func(*callOverlay), done func(error)) {
	ctl := callCtlOf(h)
	callShotWait("a call", func() bool { return ctl.overlay != nil && callVisible(ctl.shown) }, func(err error) {
		if err != nil {
			done(err)
			return
		}
		then(ctl.overlay)
	})
}

// callShotDevices opens the device lists and waits until they are listed
// and fully revealed. The slide is skipped: a compositor may not send
// frame callbacks to an unfocused window, which would stall it.
func callShotDevices(h *Host, done func(error)) {
	callShotOverlay(h, func(o *callOverlay) {
		o.revealer.SetTransitionType(gtk.RevealerTransitionTypeNone)
		o.setDevicesOpen(true)
		callShotWait("audio devices", func() bool {
			return o.devices.loaded && o.revealer.ChildRevealed()
		}, done)
	}, done)
}

// callShotActive answers the ringing call and waits until it is active.
func callShotActive(h *Host, done func(error)) {
	ctl := callCtlOf(h)
	callShotOverlay(h, func(*callOverlay) {
		if callRinging(ctl.call) {
			ctl.act(callAnswer)
		}
		callShotWait("an active call", func() bool { return ctl.shown.State == model.CallStateActive }, done)
	}, done)
}
