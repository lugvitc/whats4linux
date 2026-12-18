package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// Motion durations in milliseconds. Every GTK stack, revealer and custom
// animation uses one of these so the app moves at a consistent pace; CSS
// uses the same values (120ms, 160ms, 220ms) written out, since GTK CSS
// has no variables for times.
const (
	motionFast = 120 // hover and press feedback
	motionBase = 160 // popovers and small elements appearing
	motionPage = 220 // pages, drawers and panels
)

// motionExit is the duration of the reverse of an ms-long entrance:
// things leave faster than they arrive.
func motionExit(ms uint) uint { return ms * 3 / 4 }

// animationsEnabled reports the gtk-enable-animations setting. GTK's own
// stack, revealer and CSS animations follow it; custom tick animations must
// check it themselves and jump straight to their end state when it is off.
func animationsEnabled() bool {
	settings := gtk.SettingsGetDefault()
	if settings == nil {
		return true
	}
	enabled, ok := settings.ObjectProperty("gtk-enable-animations").(bool)
	return !ok || enabled
}

// entranceReplay alternates animation names so a second show restarts even in the same frame.
func entranceReplay(w gtk.Widgetter) func() {
	widget := gtk.BaseWidget(w)
	again := false
	return func() {
		again = !again
		setClass(widget, "motion-in", again)
		setClass(widget, "motion-again", !again)
	}
}

func repeatEntrance(w gtk.Widgetter) func() {
	replay := entranceReplay(w)
	gtk.BaseWidget(w).ConnectMap(replay)
	return replay
}
