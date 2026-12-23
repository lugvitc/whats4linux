package gtkui

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// /* Focuses r's widget or, when that is gone from the screen or does not
//    take the focus, its nearest ancestor that is mapped and takes it (a
//    menu button for one of its menu's items; a container hands it to its
//    first focusable child). Ancestors from stop upwards are not tried,
//    nor is anything in avoid. The walk ends at a list or a scrolled area:
//    those take the focus themselves and show nothing for it, and what is
//    above them is no nearer to where the user was than anything else. */
// static gboolean w4l_weak_focus_near(GWeakRef *r, uintptr_t stop, uintptr_t avoid) {
// 	GtkWidget *w = g_weak_ref_get(r);
// 	GtkWidget *end = GTK_WIDGET((gpointer)stop), *skip = GTK_WIDGET((gpointer)avoid);
// 	gboolean ok = FALSE;
// 	if (w == NULL) return FALSE;
// 	for (GtkWidget *c = w; c != NULL && c != end && !ok; c = gtk_widget_get_parent(c)) {
// 		if (c != w && (GTK_IS_LIST_VIEW(c) || GTK_IS_GRID_VIEW(c) || GTK_IS_COLUMN_VIEW(c) ||
// 		    GTK_IS_LIST_BOX(c) || GTK_IS_SCROLLED_WINDOW(c))) break;
// 		if (c == skip || gtk_widget_is_ancestor(c, skip)) continue;
// 		if (gtk_widget_get_mapped(c)) ok = gtk_widget_grab_focus(c);
// 	}
// 	g_object_unref(w);
// 	return ok;
// }
import "C"

import (
	"runtime"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The keyboard focus of full pages. A full page covers the window, so
// while one is shown nothing under it may take the focus: Tab (and the
// arrow keys) would otherwise walk on through the covered controls,
// where Space and Enter act unseen. The page host makes every other
// child of the window overlay unfocusable for as long as it has a page,
// and when a page closes it gives the focus back to the widget that had
// it when the page opened. Main thread only.

// trap makes the layer's siblings unfocusable (idempotent). Siblings
// that already cannot take the focus (another trap's, a modal's) are
// left to their owner.
func (h *pageHost) trap() {
	if h.blocked != nil {
		return
	}
	ov := h.layer.Parent()
	if ov == nil {
		return
	}
	for c := gtk.BaseWidget(ov).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		w := gtk.BaseWidget(c)
		if sameObject(w, h.layer) || !w.CanFocus() {
			continue
		}
		w.SetCanFocus(false)
		h.blocked = append(h.blocked, w)
	}
}

// untrap undoes trap.
func (h *pageHost) untrap() {
	for _, w := range h.blocked {
		w.SetCanFocus(true)
	}
	h.blocked = nil
}

// focusBefore is the widget to give the focus back to when a page about
// to open closes again: the window's focus widget (nil = none).
func (h *pageHost) focusBefore() *lastFocus {
	win := windowOf(h.layer)
	if win == nil {
		return nil
	}
	f := win.Focus()
	if f == nil {
		return nil
	}
	return newLastFocus(f)
}

// returnFocus moves the keyboard focus off the closed page body (its
// OnClose did not move it; keys must not reach a page sliding out). It
// goes back to prev, the widget that had it when the page opened, or to
// the nearest ancestor of prev still shown that takes it: a menu item's
// popover is gone by now, its button is not. When neither can take it
// (the message a dialog was about is gone), refocus puts it somewhere
// useful; without one the focus is left on nothing, as when a focused
// widget is removed. A focus the page's OnClose put elsewhere stays.
func (h *pageHost) returnFocus(body gtk.Widgetter, prev *lastFocus) {
	win := windowOf(h.layer)
	if win == nil {
		return
	}
	if f := win.Focus(); f != nil && !sameObject(f, body) && !gtk.BaseWidget(f).IsAncestor(body) {
		return
	}
	if stop := h.layer.Parent(); stop != nil && prev != nil {
		ok := C.w4l_weak_focus_near(prev.ref, C.uintptr_t(nativeOf(stop)), C.uintptr_t(nativeOf(body))) != 0
		runtime.KeepAlive(prev) // its cleanup frees the reference
		if ok {
			return
		}
	}
	win.SetFocus(nil)
	if h.refocus != nil && prev != nil && len(h.pages) == 0 {
		h.refocus()
	}
}
