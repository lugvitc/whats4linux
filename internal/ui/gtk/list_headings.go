package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Section headings of the sidebar lists ("Favourites", "Recent",
// "Viewed") are rows of their list: a GtkListView item or a
// GtkListBoxRow. GTK's lists send the keyboard focus to any row, so Tab
// into the list landed on the first heading and the arrow keys stopped
// on every one. A heading cannot simply be made unfocusable: a list view
// whose focus item cannot take the focus is skipped by Tab altogether,
// and its arrow keys do not get past such an item (GTK 4.24).
//
// skipHeadings therefore lets GTK put the focus on a heading and moves
// it on at once, before a frame is painted, to the next row in the
// direction of travel: down when the focus came from outside the list
// or from a row above, up when it came from a row below. At the end of
// the list it turns round, so a heading at the top or bottom sends the
// focus back to the row it came from. Main thread only.

type headingSkipper struct {
	list    *gtk.Widget
	box     *gtk.ListBox               // list, when it is a GtkListBox
	heading func(row *gtk.Widget) bool // whether a child of list is a heading

	win     *gtk.Window
	handler coreglib.SignalHandle
	lastY   float32           // top of the last focused row that is no heading
	inside  bool              // that row had the focus last (the focus has not left the list since)
	dir     gtk.DirectionType // direction of the skip under way (valid while skipping)
	skipped bool              // a skip is under way: dir is set
	turned  bool              // it turned round at an end of the list
	pending bool              // skip is queued
}

// skipHeadings keeps the keyboard focus off the rows of list (a
// GtkListView or GtkListBox) that heading reports as headings. heading
// gets a direct child of list.
func skipHeadings(list gtk.Widgetter, heading func(row *gtk.Widget) bool) {
	s := &headingSkipper{list: gtk.BaseWidget(list), heading: heading}
	s.box, _ = list.(*gtk.ListBox)
	s.list.ConnectMap(s.attach)
	s.list.ConnectUnmap(s.detach)
	if s.list.Mapped() {
		s.attach()
	}
}

// attach follows the focus of the list's window while the list is shown.
func (s *headingSkipper) attach() {
	s.detach()
	if s.win = windowOf(s.list); s.win != nil {
		s.handler = s.win.NotifyProperty("focus-widget", s.focusChanged)
	}
}

func (s *headingSkipper) detach() {
	if s.win != nil {
		s.win.HandlerDisconnect(s.handler)
	}
	s.win, s.inside, s.skipped, s.turned = nil, false, false, false
}

// focusedRow is the child of the list holding the window's focus (nil =
// the focus is elsewhere).
func (s *headingSkipper) focusedRow() *gtk.Widget {
	if s.win == nil {
		return nil
	}
	f := s.win.Focus()
	if f == nil {
		return nil
	}
	for w := gtk.BaseWidget(f); w != nil; {
		p := w.Parent()
		if p == nil {
			return nil
		}
		if sameObject(p, s.list) {
			return w
		}
		w = gtk.BaseWidget(p)
	}
	return nil
}

func rowTop(list, row *gtk.Widget) float32 {
	if b, ok := row.ComputeBounds(list); ok {
		return b.Y()
	}
	return 0
}

func (s *headingSkipper) focusChanged() {
	row := s.focusedRow()
	switch {
	case row == nil:
		s.inside, s.skipped, s.turned = false, false, false
	case !s.heading(row):
		s.lastY, s.inside = rowTop(s.list, row), true
		s.skipped, s.turned = false, false
	case !s.pending:
		// Not from within the focus change: once it is done.
		s.pending = true
		glib.IdleAddPriority(glib.PriorityHigh, s.skip)
	}
}

// skip moves the focus off the heading it is on.
func (s *headingSkipper) skip() {
	s.pending = false
	row := s.focusedRow()
	if row == nil || !s.heading(row) {
		return
	}
	if !s.skipped {
		s.skipped, s.dir = true, gtk.DirDown
		if s.inside && rowTop(s.list, row) < s.lastY {
			s.dir = gtk.DirUp
		}
	}
	if s.move(row) {
		return
	}
	if !s.turned {
		// The end of the list: the row to rest on is the other way.
		s.turned = true
		if s.dir == gtk.DirDown {
			s.dir = gtk.DirUp
		} else {
			s.dir = gtk.DirDown
		}
		if s.move(row) {
			return
		}
	}
	// Nothing but headings: the list is no place for the focus.
	s.skipped, s.turned = false, false
	s.list.SetCanFocus(false)
	s.win.ChildFocus(gtk.DirTabForward)
	s.list.SetCanFocus(true)
}

// move asks the list for its focus move in s.dir; it reports whether the
// focus left row. A list box selects the row its focus lands on; this
// move is not the user choosing a row (a selection opens the row for
// assistive technologies, a11y_nav.go), so selection is off for it.
func (s *headingSkipper) move(row *gtk.Widget) bool {
	if s.box != nil {
		if mode := s.box.SelectionMode(); mode != gtk.SelectionNone {
			s.box.SetSelectionMode(gtk.SelectionNone)
			defer s.box.SetSelectionMode(mode)
		}
	}
	s.list.ChildFocus(s.dir)
	now := s.focusedRow()
	return now == nil || !sameObject(now, row)
}
