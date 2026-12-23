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
// menu needs it.
//
// A label that carries links is the exception (keyboardLinks): Enter
// and the Menu key act on its links while it has the focus (richtext.go
// linkKeys), so it stays one Tab stop. The select-all GTK does when the
// keyboard brings the focus there is undone. Main thread only.

// pointerSelect is the state of one such label.
type pointerSelect struct {
	label    *gtk.Label
	focus    *gtk.EventControllerFocus
	armed    bool // can take the focus: a press is being handled or it holds the focus
	pressing bool // a pointer press is being handled
	queued   bool // the end of that press is queued
	keyboard bool // it carries links: it stays in the Tab ring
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
	p.focus.ConnectEnter(p.entered)
	p.focus.ConnectLeave(p.disarm)
	l.AddController(p.focus)
	return p
}

// keyboardLinks keeps the label in the Tab ring while on: it carries
// links, which the keyboard opens from the focused label.
func (p *pointerSelect) keyboardLinks(on bool) {
	if p.keyboard == on {
		return
	}
	p.keyboard = on
	p.label.SetCanFocus(on || p.armed)
}

// pressed lets the label take the focus for the press being handled.
func (p *pointerSelect) pressed() {
	p.label.SetCanFocus(true)
	p.armed, p.pressing = true, true
	if p.queued {
		return
	}
	p.queued = true
	// A press that moved the focus neither to the label nor into its
	// context menu is followed by no leave.
	glib.IdleAdd(func() {
		p.queued, p.pressing = false, false
		if p.armed && !p.focus.ContainsFocus() {
			p.disarm()
		}
	})
}

// entered runs as the focus comes to the label. From the keyboard (a
// label with links) GTK then selects the whole text, which is undone
// once the focus change is over; a press selects nothing, and a
// selection the user made before (the focus coming back from the
// label's context menu) stays.
func (p *pointerSelect) entered() {
	if p.pressing {
		return
	}
	if s, e, had := p.label.SelectionBounds(); had && s != e {
		return
	}
	glib.IdleAddPriority(glib.PriorityHigh, func() {
		if p.focus.IsFocus() {
			p.label.SelectRegion(0, 0)
		}
	})
}

// disarm takes the label out of the focus chain again (a label with
// links stays in it).
func (p *pointerSelect) disarm() {
	p.armed = false
	p.label.SetCanFocus(p.keyboard)
}
