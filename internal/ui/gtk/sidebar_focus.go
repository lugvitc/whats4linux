package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// revealFocusOnEntry keeps the keyboard focus of the chat list on a row
// the user can see. When Tab enters a list view, GTK gives the focus back
// to the row that had it last, and only scrolls for a row that is not
// that one: after the list was scrolled away from the row (by the wheel,
// or by opening a chat further down) the focus rested on a row out of
// view, a Tab stop with nothing to show for it. The row is scrolled into
// view instead. Main thread only.
func (p *sidebarPage) revealFocusOnEntry() {
	focus := gtk.NewEventControllerFocus()
	focus.ConnectEnter(func() {
		// Once the focus change is done: the row is not the focus yet.
		glib.IdleAddPriority(glib.PriorityHigh, p.revealFocused)
	})
	p.view.AddController(focus)
}

// revealFocused scrolls to the row with the focus if it is out of view.
func (p *sidebarPage) revealFocused() {
	for _, r := range p.rows {
		if r.id == "" {
			continue
		}
		// Asked in C: the row (the parent of r.root) is GTK's own widget
		// and must not get a Go wrapper (list_headings.go).
		switch rowFocusState(r.root) {
		case 0:
			continue
		case 2:
			if pos := p.list.position(r.id); pos >= 0 {
				p.view.ScrollTo(uint(pos), gtk.ListScrollNone, nil)
			}
		}
		return
	}
}
