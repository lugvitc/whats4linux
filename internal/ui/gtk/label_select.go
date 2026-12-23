package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Text the user may want to copy (a name, a phone number, the version)
// is a selectable GtkLabel. GTK makes every selectable label a Tab stop
// and selects its whole text when Tab reaches it: seven stops on plain
// text in the contact info, each flashing a selection. mouseSelectable
// keeps such a label out of keyboard navigation and leaves selecting
// and copying to the pointer (drag, double click, the context menu,
// Ctrl+C while the selection has the focus).
//
// The label cannot take the focus (can-focus, which Tab and the arrow
// keys respect; an unfocusable label would still swallow the Tab, GTK
// 4.24 gtk_label_focus) except from a pointer press until the focus has
// left it again: GtkLabel grabs the focus on a press, and its context
// menu needs it. Main thread only.

// pointerSelect is the state of one such label.
type pointerSelect struct {
	label *gtk.Label
	focus *gtk.EventControllerFocus
	armed bool // can take the focus: a press is being handled or it holds the focus
}

// mouseSelectable makes l's text selectable with the pointer only.
func mouseSelectable(l *gtk.Label) *pointerSelect {
	p := &pointerSelect{label: l, focus: gtk.NewEventControllerFocus()}
	l.SetSelectable(true)
	l.SetCanFocus(false)
	press := gtk.NewGestureClick()
	press.SetButton(0)
	// Before the label's own gestures, which grab the focus.
	press.SetPropagationPhase(gtk.PhaseCapture)
	press.ConnectPressed(func(int, float64, float64) { p.pressed() })
	l.AddController(press)
	p.focus.ConnectLeave(p.disarm)
	l.AddController(p.focus)
	return p
}

// pressed lets the label take the focus for the press being handled.
func (p *pointerSelect) pressed() {
	p.label.SetCanFocus(true)
	if p.armed {
		return
	}
	p.armed = true
	// A press that moved the focus neither to the label nor into its
	// context menu is followed by no leave.
	glib.IdleAdd(func() {
		if p.armed && !p.focus.ContainsFocus() {
			p.disarm()
		}
	})
}

// disarm takes the label out of the focus chain again.
func (p *pointerSelect) disarm() {
	p.armed = false
	p.label.SetCanFocus(false)
}
