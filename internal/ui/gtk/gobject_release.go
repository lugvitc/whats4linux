package gtkui

// Releasing dropped widget trees under gotk4 v0.4.1.
//
// gotk4 keeps a Go wrapper's state (its "box", which holds the object's
// Go signal closures) strongly reachable while C holds a reference to the
// object besides gotk4's own toggle reference. A widget inside a parent,
// or an event controller on a widget, is held by C, so the Go closures
// connected to it are GC roots for as long as that holds. When such a
// closure captures (directly, or through a Go struct) a wrapper of an
// object that owns it in C, such as the widget a controller sits on or
// any ancestor of a child widget, the cycle runs through C and Go's GC
// cannot break it: the ancestor's wrapper stays reachable, so its toggle
// reference is never dropped, so it never finalizes, so it never releases
// the child holding the closure. Timeline rows (with their bubble parts)
// and sidebar chat rows are built that way, so none was ever freed; the
// gallery's cells are not (their callbacks capture only their own widget,
// TestGalleryCellsFreed).
//
// releaseGoHandlers breaks those cycles when a widget tree is dropped for
// good (a list factory's teardown): it disconnects every Go signal handler
// connected to the widgets of the tree and to their event controllers, and
// clears the draw funcs of its drawing areas (gotk4 keeps those in a global
// registry until GTK drops them). Nothing is destroyed and no wrapper is
// invalidated, so a late call through a stale Go reference is still safe;
// the objects are freed by the normal path once Go no longer reaches them.
//
// Not reached: other callbacks gotk4 keeps in its global registry (tick
// callbacks, GtkCallbackAction) and handlers on objects outside the widget
// tree (the actions of an inserted action group). Their owners must not
// capture the tree, or must drop what they capture at teardown
// (rowMenu.detach). Tick callbacks stop on unmap or unbind anyway (idle
// CPU).

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// static GtkWidget *w4l_widget(uintptr_t p) { return GTK_WIDGET((gpointer)p); }
//
// static void w4l_clear_draw_func(GtkWidget *w) {
// 	if (GTK_IS_DRAWING_AREA(w))
// 		gtk_drawing_area_set_draw_func(GTK_DRAWING_AREA(w), NULL, NULL, NULL);
// }
//
// static void w4l_disconnect_closure(gpointer obj, gpointer closure) {
// 	g_signal_handlers_disconnect_matched(obj, G_SIGNAL_MATCH_CLOSURE, 0, 0, (GClosure *)closure, NULL, NULL);
// }
import "C"

import (
	"unsafe"

	"github.com/diamondburned/gotk4/pkg/core/closure"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/core/intern"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// releaseGoHandlers disconnects the Go signal handlers of root, its
// descendants (popovers included: they are children of their parent) and
// all their event controllers. Main thread only; root may be a nil
// interface (not a typed nil widget).
func releaseGoHandlers(root gtk.Widgetter) {
	if root == nil {
		return
	}
	w := gtk.BaseWidget(root)
	releaseWidgetHandlers(C.w4l_widget(C.uintptr_t(coreglib.InternObject(w).Native())))
}

func releaseWidgetHandlers(w *C.GtkWidget) {
	disconnectGoClosures(unsafe.Pointer(w))
	// gotk4 keeps a draw func in its global registry until GTK drops it:
	// replacing it frees the Go func (and what it captures) now.
	C.w4l_clear_draw_func(w)
	// The controller list model is the only public way to enumerate a
	// widget's controllers; GTK's extra bookkeeping for it ends when the
	// model is freed (right below).
	ctrls := C.gtk_widget_observe_controllers(w)
	for i := C.guint(0); i < C.g_list_model_get_n_items(ctrls); i++ {
		c := C.g_list_model_get_item(ctrls, i)
		disconnectGoClosures(unsafe.Pointer(c))
		C.g_object_unref(C.gpointer(c))
	}
	C.g_object_unref(C.gpointer(ctrls))
	for c := C.gtk_widget_get_first_child(w); c != nil; c = C.gtk_widget_get_next_sibling(c) {
		releaseWidgetHandlers(c)
	}
}

// disconnectGoClosures disconnects the Go signal closures gotk4 has
// registered on obj (none when obj never had a Go wrapper) and drops them
// from gotk4's registry, so they no longer keep their captures alive.
func disconnectGoClosures(obj unsafe.Pointer) {
	box := intern.TryGet(obj)
	if box == nil {
		return
	}
	reg := box.Closures()
	reg.RangeSignals(func(gclosure unsafe.Pointer, _ *closure.FuncStack) bool {
		C.w4l_disconnect_closure(C.gpointer(obj), C.gpointer(gclosure))
		reg.Delete(gclosure)
		return true
	})
}
