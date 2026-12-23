package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// A popover that opens takes the keyboard focus: GTK focuses its first
// focusable child, in a menu the first row. Once a key was pressed in
// the window GTK shows the keyboard focus for good (its
// gtk-keyboard-focus-visible-timeout is off), so a menu opened with the
// mouse after any typing, Tab or Escape showed its first row
// highlighted, as if the pointer were on it. A popover opened with the
// pointer therefore turns the focus display off. GTK turns it on again
// at the next key press, wherever the key goes (an arrow key in the
// menu), so keyboard navigation keeps its highlight.
//
// Whether the pointer or the keyboard opened the popover is the kind of
// the last press. Presses are noted by a pair of capture-phase
// controllers on the window and on every popover the focus has entered:
// an open popover holds GTK's grab, and events inside it are propagated
// from the popover down, never through the window.

// pointerInput reports whether the last press in the app's window or
// one of its popovers came from the pointer or a touch (false: from the
// keyboard). Main thread.
var pointerInput bool

// pressWatchName names the controllers that note presses (watchPresses).
const pressWatchName = "w4l-press-watch"

func init() {
	registerStartup("popover.pointer-focus", func(h *Host) { quietPointerPopovers(h.Window()) })
}

// quietPointerPopovers hides the keyboard focus display of win when a
// popover opens after a pointer press.
func quietPointerPopovers(win *gtk.Window) {
	if win == nil {
		return
	}
	watchPresses(win)
	// The handler takes the instance: a closure over win would keep it alive.
	win.Connect("notify::focus-widget", focusMovedIntoPopover)
}

// watchPresses notes the kind of every press that reaches w (the window
// or a popover) in pointerInput. Capture phase: a press is noted before
// it opens anything. The controllers only watch; they claim nothing.
// Watching twice adds nothing.
func watchPresses(w gtk.Widgetter) {
	bw := gtk.BaseWidget(w)
	if pressWatched(bw) {
		return
	}
	click := gtk.NewGestureClick()
	click.SetName(pressWatchName)
	click.SetButton(0)
	click.SetPropagationPhase(gtk.PhaseCapture)
	click.ConnectPressed(func(int, float64, float64) { pointerInput = true })
	bw.AddController(click)
	keys := gtk.NewEventControllerKey()
	keys.SetName(pressWatchName)
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(uint, uint, gdk.ModifierType) bool {
		pointerInput = false
		return false
	})
	bw.AddController(keys)
}

// pressWatched reports whether w has the press watchers.
func pressWatched(w *gtk.Widget) bool {
	list := w.ObserveControllers()
	for i := uint(0); i < list.NItems(); i++ {
		if c, ok := list.Item(i).Cast().(gtk.EventControllerer); ok && gtk.BaseEventController(c).Name() == pressWatchName {
			return true
		}
	}
	return false
}

// focusMovedIntoPopover handles a focus change of the window w.
func focusMovedIntoPopover(w gtk.Widgetter) {
	win := windowOf(w)
	if win == nil {
		return
	}
	focus := win.Focus()
	if focus == nil {
		return
	}
	inPopover := false
	for a := gtk.Widgetter(focus); a != nil; a = gtk.BaseWidget(a).Parent() {
		if popoverOf(a) != nil {
			inPopover = true
			watchPresses(a)
		}
	}
	if !inPopover || !pointerInput {
		return
	}
	if win.FocusVisible() {
		win.SetFocusVisible(false)
	}
	// A popover menu without an active row moves the focus a second
	// time from inside the first move (the row's focus-in handler makes
	// it the active row and grabs the focus). That inner move ends, and
	// is announced, first; the outer move then gives the row the state
	// it worked out when it began, with the focus still shown, and is
	// announced after that. The row would keep that state although the
	// window no longer shows the focus: take it back.
	for a := gtk.Widgetter(focus); a != nil; a = gtk.BaseWidget(a).Parent() {
		gtk.BaseWidget(a).UnsetStateFlags(gtk.StateFlagFocusVisible)
	}
}
