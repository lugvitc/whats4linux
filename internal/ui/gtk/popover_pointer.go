package gtkui

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// /* Whether win's focus widget is in a popover (or is one). Asked in C: the
//    focus is mostly on a list's row, and a Go wrapper of a row delays its
//    dispose until the Go GC runs (cursor.go, list_headings.go). */
// static gboolean w4l_focus_in_popover(uintptr_t win) {
// 	GtkWidget *f = gtk_window_get_focus(GTK_WINDOW((gpointer)win));
// 	return f != NULL && gtk_widget_get_ancestor(f, GTK_TYPE_POPOVER) != NULL;
// }
import "C"

import (
	"runtime"
	"weak"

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

// GTK can reveal the focus rectangle of the last clicked control after
// a shortcut (including Ctrl+A). Keep the focus and the key bindings.
// Only show the rings again when the user navigates with the keyboard.
func quietPointerPopovers(win *gtk.Window) {
	if win == nil {
		return
	}
	note := focusInputFor(win)
	watchPresses(win, note)
	win.Connect("notify::focus-widget", func(w gtk.Widgetter) {
		focusMovedIntoPopover(w, note)
	})
}

// Share the last input mode with popovers without retaining the window
// or restyling it on every keystroke. A pointer press has no key (0).
func focusInputFor(win *gtk.Window) func(uint) {
	ref := weak.Make(win)
	quiet := false
	return func(key uint) {
		if next := !focusNavigationKey(key); quiet != next {
			quiet = next
			if w := ref.Value(); w != nil {
				setClass(&w.Widget, "quiet-focus", quiet)
			}
		}
	}
}

// Tab traversal is disabled in this app. Arrow and paging keys still
// navigate lists and menus, including those opened via Menu or Shift+F10.
func focusNavigationKey(key uint) bool {
	switch key {
	case gdk.KEY_Left, gdk.KEY_Right, gdk.KEY_Up, gdk.KEY_Down,
		gdk.KEY_Home, gdk.KEY_End, gdk.KEY_Page_Up, gdk.KEY_Page_Down,
		gdk.KEY_KP_Left, gdk.KEY_KP_Right, gdk.KEY_KP_Up, gdk.KEY_KP_Down,
		gdk.KEY_KP_Home, gdk.KEY_KP_End, gdk.KEY_KP_Page_Up, gdk.KEY_KP_Page_Down,
		gdk.KEY_Menu, gdk.KEY_F10:
		return true
	}
	return false
}

// watchPresses notes the kind of every press that reaches w (the window
// or a popover) in pointerInput. Capture phase: a press is noted before
// it opens anything. The controllers only watch; they claim nothing.
// Watching twice adds nothing.
func watchPresses(w gtk.Widgetter, note func(uint)) {
	bw := gtk.BaseWidget(w)
	if pressWatched(bw) {
		return
	}
	click := gtk.NewGestureClick()
	click.SetName(pressWatchName)
	click.SetButton(0)
	click.SetPropagationPhase(gtk.PhaseCapture)
	click.ConnectPressed(func(int, float64, float64) {
		pointerInput = true
		note(0)
	})
	bw.AddController(click)
	keys := gtk.NewEventControllerKey()
	keys.SetName(pressWatchName)
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(key, _ uint, _ gdk.ModifierType) bool {
		pointerInput = false
		note(key)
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
func focusMovedIntoPopover(w gtk.Widgetter, note func(uint)) {
	win := windowOf(w)
	if win == nil {
		return
	}
	inPopover := C.w4l_focus_in_popover(C.uintptr_t(nativeOf(win))) != 0
	runtime.KeepAlive(win)
	if !inPopover {
		return
	}
	focus := win.Focus()
	for a := gtk.Widgetter(focus); a != nil; a = gtk.BaseWidget(a).Parent() {
		if p := popoverOf(a); p != nil {
			watchPresses(a, note)
			holdPointerUntilLaidOut(p)
		}
	}
	if !pointerInput {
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

// holdPointerUntilLaidOut keeps the pointer from targeting anything in p
// until p has had its first layout.
//
// When a popover takes the grab, GDK tells the popover's surface that
// the pointer entered it, and GTK looks for the widget under the pointer
// at once: before the popover's first layout, with every row of a menu
// still on one spot at the origin, no bigger than its padding. The
// search goes through the children last to first, so the last row of a
// menu opened with a click on a button was found and stayed hovered
// until the pointer moved: "Delete" looked armed with the pointer still
// on the chevron. (A menu opened by a press, as a context menu is, has
// the press's own target instead.) While the popover's content cannot be
// targeted the search finds nothing in it; the first real motion finds
// the right row.
//
// The hold is on the popover's contents node, which only GTK and this
// function touch: whether the popover itself can be targeted stays with
// the code that built it.
func holdPointerUntilLaidOut(p *gtk.Popover) {
	c := popoverContents(p)
	if c == nil {
		return
	}
	if popoverLaidOut(p) {
		c.SetCanTarget(true)
		return
	}
	if !c.CanTarget() {
		return // held already
	}
	c.SetCanTarget(false)
	// The callback takes the instance: a closure over p would keep it alive.
	c.AddTickCallback(func(w gtk.Widgetter, _ gdk.FrameClocker) bool {
		c := gtk.BaseWidget(w)
		if p := popoverOf(c.Parent()); p != nil && p.Mapped() && !popoverLaidOut(p) {
			return true
		}
		c.SetCanTarget(true)
		return false
	})
}
