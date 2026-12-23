package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// A popover that opens takes the keyboard focus: GTK focuses its first
// focusable child, in a menu the first row. Once a key was pressed in
// the window GTK shows the keyboard focus for good (its
// gtk-keyboard-focus-visible-timeout is off), so a menu opened with the
// mouse after any typing showed its first row highlighted, as if the
// pointer were on it. A popover opened with the pointer therefore turns
// the focus display off; the next key press (an arrow key in the menu)
// turns it on again, as GTK does for every key.

// pointerInput reports whether the last press in the app's window came
// from the pointer or a touch (false: from the keyboard). Main thread.
var pointerInput bool

func init() {
	registerStartup("popover.pointer-focus", func(h *Host) { quietPointerPopovers(h.Window()) })
}

// quietPointerPopovers hides the keyboard focus display of win when a
// popover opens after a pointer press.
func quietPointerPopovers(win *gtk.Window) {
	if win == nil {
		return
	}
	// Capture phase: the press is noted before it opens anything. The
	// controllers only watch; they claim nothing.
	click := gtk.NewGestureClick()
	click.SetButton(0)
	click.SetPropagationPhase(gtk.PhaseCapture)
	click.ConnectPressed(func(int, float64, float64) { pointerInput = true })
	win.AddController(click)
	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(uint, uint, gdk.ModifierType) bool {
		pointerInput = false
		return false
	})
	win.AddController(keys)
	// The handler takes the instance: a closure over win would keep it alive.
	win.Connect("notify::focus-widget", focusMovedIntoPopover)
}

// focusMovedIntoPopover handles a focus change of the window w.
func focusMovedIntoPopover(w gtk.Widgetter) {
	win := windowOf(w)
	if win == nil || !pointerInput || !win.FocusVisible() {
		return
	}
	if f := win.Focus(); f != nil && gtk.BaseWidget(f).Ancestor(gtk.GTypePopover) != nil {
		win.SetFocusVisible(false)
	}
}
