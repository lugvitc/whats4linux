package gtkui

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <stdlib.h>
// #include <gtk/gtk.h>
//
// /* The rows of a list view are GTK's own widgets (GtkListItemWidget). A
//    Go wrapper of one holds a reference that delays the row's dispose,
//    and with it the factory's unbind and teardown, until the Go GC runs
//    (cursor.go). What the focus code needs to know about a row is asked
//    here, in C: rows are only ever named by their address, compared and
//    passed back, never wrapped. */
//
// static gpointer w4l_address(uintptr_t p) { return (gpointer)p; }
//
// /* The widget with the keyboard focus in win (0 = none). */
// static uintptr_t w4l_focus_widget(uintptr_t win) {
// 	return (uintptr_t)gtk_window_get_focus(GTK_WINDOW((gpointer)win));
// }
//
// /* The child of list that holds win's focus widget (0 = the focus is
//    not inside list). */
// static uintptr_t w4l_focus_row(uintptr_t list_p, uintptr_t win) {
// 	GtkWidget *list = GTK_WIDGET((gpointer)list_p);
// 	GtkWidget *f = gtk_window_get_focus(GTK_WINDOW((gpointer)win));
// 	if (f == NULL || !gtk_widget_is_ancestor(f, list)) return 0;
// 	while (gtk_widget_get_parent(f) != list) f = gtk_widget_get_parent(f);
// 	return (uintptr_t)f;
// }
//
// /* Whether row (a child of a list) has CSS class cls, or, with inner,
//    its first child has (the content of a list view's row). */
// static gboolean w4l_row_has_class(uintptr_t row, const char *cls, gboolean inner) {
// 	GtkWidget *w = GTK_WIDGET((gpointer)row);
// 	if (inner) w = gtk_widget_get_first_child(w);
// 	return w != NULL && gtk_widget_has_css_class(w, cls);
// }
//
// /* The top of row in list's coordinates. */
// static float w4l_row_top(uintptr_t row, uintptr_t list) {
// 	graphene_rect_t r;
// 	if (!gtk_widget_compute_bounds(GTK_WIDGET((gpointer)row), GTK_WIDGET((gpointer)list), &r)) return 0;
// 	return r.origin.y;
// }
//
// /* For the content widget of a list view's row: 0 = its row does not
//    have the focus, 1 = it has and is on screen, 2 = it has and is out of
//    view (not mapped, or not shown by the list). */
// static int w4l_row_focus_state(uintptr_t content) {
// 	GtkWidget *row = gtk_widget_get_parent(GTK_WIDGET((gpointer)content));
// 	if (row == NULL || !gtk_widget_is_focus(row)) return 0;
// 	return gtk_widget_get_mapped(row) && gtk_widget_get_child_visible(row) ? 1 : 2;
// }
import "C"

import (
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/core/intern"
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
	list  *gtk.Widget
	box   *gtk.ListBox // list, when it is a GtkListBox
	class *C.char      // the CSS class of a heading (C memory, freed by a cleanup)
	inner C.gboolean   // the class is on the row's content, not on the row (a list view)
	win   *gtk.Window
	watch coreglib.SignalHandle

	lastY   float32           // top of the last focused row that is no heading
	inside  bool              // that row had the focus last (the focus has not left the list since)
	dir     gtk.DirectionType // direction of the skip under way (valid while skipping)
	skipped bool              // a skip is under way: dir is set
	turned  bool              // it turned round at an end of the list
	pending bool              // skip is queued
}

// skipHeadings keeps the keyboard focus off the heading rows of list (a
// GtkListView or GtkListBox). A heading is a row with CSS class class;
// with inner the class is on the row's content (the child a list view's
// factory set), not on the row itself.
func skipHeadings(list gtk.Widgetter, class string, inner bool) {
	s := &headingSkipper{list: gtk.BaseWidget(list), class: C.CString(class)}
	runtime.AddCleanup(s, func(p *C.char) { C.free(unsafe.Pointer(p)) }, s.class)
	if inner {
		s.inner = C.TRUE
	}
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
		s.watch = s.win.NotifyProperty("focus-widget", s.focusChanged)
	}
}

func (s *headingSkipper) detach() {
	if s.win != nil {
		s.win.HandlerDisconnect(s.watch)
	}
	s.win, s.inside, s.skipped, s.turned = nil, false, false, false
}

// focusedRow is the address of the child of the list holding the
// window's focus (0 = the focus is elsewhere). It names the row for the
// C helpers and for comparison only.
func (s *headingSkipper) focusedRow() uintptr {
	return rowAddress(s.list, s.win)
}

func (s *headingSkipper) isHeading(row uintptr) bool {
	return C.w4l_row_has_class(C.uintptr_t(row), s.class, s.inner) != 0
}

func (s *headingSkipper) top(row uintptr) float32 {
	return float32(C.w4l_row_top(C.uintptr_t(row), C.uintptr_t(nativeOf(s.list))))
}

func (s *headingSkipper) focusChanged() {
	row := s.focusedRow()
	switch {
	case row == 0:
		s.inside, s.skipped, s.turned = false, false, false
	case !s.isHeading(row):
		s.lastY, s.inside = s.top(row), true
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
	if row == 0 || !s.isHeading(row) {
		return
	}
	if !s.skipped {
		s.skipped, s.dir = true, gtk.DirDown
		if s.inside && s.top(row) < s.lastY {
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
func (s *headingSkipper) move(row uintptr) bool {
	if s.box != nil {
		if mode := s.box.SelectionMode(); mode != gtk.SelectionNone {
			s.box.SetSelectionMode(gtk.SelectionNone)
			defer s.box.SetSelectionMode(mode)
		}
	}
	s.list.ChildFocus(s.dir)
	return s.focusedRow() != row
}

// focusAddress is the address of the widget with the keyboard focus in
// win (0 = none), without a Go wrapper for it.
func focusAddress(win *gtk.Window) uintptr {
	if win == nil {
		return 0
	}
	return uintptr(C.w4l_focus_widget(C.uintptr_t(nativeOf(win))))
}

// rowFocusState is, for the content widget of a list view's row (the
// child its factory set): 0 = the row does not have the focus, 1 = it
// has and is on screen, 2 = it has and is out of view. The row itself is
// not wrapped.
func rowFocusState(content gtk.Widgetter) int {
	return int(C.w4l_row_focus_state(C.uintptr_t(nativeOf(content))))
}

// hasWrapper reports whether Go holds a wrapper of the GObject at addr
// (the tests of the rule above ask).
func hasWrapper(addr uintptr) bool {
	return addr != 0 && intern.TryGet(unsafe.Pointer(C.w4l_address(C.uintptr_t(addr)))) != nil
}

// rowAddress is the address of the child of list that holds win's
// keyboard focus (0 = the focus is not in list), without a Go wrapper
// for it.
func rowAddress(list gtk.Widgetter, win *gtk.Window) uintptr {
	if list == nil || win == nil {
		return 0
	}
	return uintptr(C.w4l_focus_row(C.uintptr_t(nativeOf(list)), C.uintptr_t(nativeOf(win))))
}
