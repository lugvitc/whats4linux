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
// Popovers are skipped (with everything inside them). A popover parented
// in the tree may be shared, not the tree's: the Host's reaction picker
// moves one content box (quick bar, tray, emoji grid) between popovers
// parented to the row it opens on, and releasing it would break reacting
// for the session. Owners of shared popovers detach them before the walk
// (timelineRow.dropHostPopovers); a row's own popover must not capture
// the row (rowMenu.detach).
//
// Not reached either: other callbacks gotk4 keeps in its global registry
// (tick callbacks, GtkCallbackAction) and handlers on objects outside the
// widget tree (the actions of an inserted action group). Their owners must
// not capture the tree, or must drop what they capture at teardown
// (rowMenu.detach). Tick callbacks stop on unmap or unbind anyway (idle
// CPU).
//
// This relies on low-level gotk4 v0.4.1 API (pinned in go.mod):
// intern.TryGet, (*intern.Box).Closures and
// (*closure.Registry).RangeSignals/Delete, the registry gotk4's own
// glib.Destroy empties. A gotk4 upgrade must re-check it
// (TestReleaseGoHandlersBreaksCycles, TestTimelineRowsReleased).
// keepWithWidget adds (*closure.Registry).Register to that list
// (TestKeepWithWidget, TestScaledWidgetsReleased).

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// static GtkWidget *w4l_widget(uintptr_t p) { return GTK_WIDGET((gpointer)p); }
//
// static gboolean w4l_is_popover(GtkWidget *w) { return GTK_IS_POPOVER(w); }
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
	"runtime"
	"unsafe"

	"github.com/diamondburned/gotk4/pkg/core/closure"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/core/intern"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// releaseGoHandlers disconnects the Go signal handlers of root, its
// descendants and all their event controllers; popovers parented in the
// tree are left alone (see above). Main thread only; root may be a nil
// interface (not a typed nil widget).
func releaseGoHandlers(root gtk.Widgetter) {
	if root == nil {
		return
	}
	w := gtk.BaseWidget(root)
	releaseWidgetHandlers(C.w4l_widget(C.uintptr_t(coreglib.InternObject(w).Native())))
}

func releaseWidgetHandlers(w *C.GtkWidget) {
	if C.w4l_is_popover(w) != C.FALSE {
		return // maybe shared; see the file comment
	}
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

// widgetKeep is one keepWithWidget entry; its address is the entry's key.
type widgetKeep struct{ v any }

// keepWithWidget makes w's Go state hold v: v stays reachable for as long as
// gotk4 keeps w's Go handlers (C holds w, say in a window, or Go holds its
// wrapper) and is collected with them. It reports false when w has no live
// Go state to hold v (its wrapper was destroyed).
//
// It does what a signal handler capturing v would do, without the signal:
// nothing is connected to w, so nothing runs when w is disposed (gotk4 logs
// a warning for every Go "destroy" handler of an object it finalizes) and
// releaseGoHandlers leaves v alone. Like a handler, v may refer to w itself
// but to nothing that owns w in C (see the file comment).
//
// The entry sits in the object's closure registry under the address of a
// Go value instead of a GClosure's. That address stays taken for as long as
// the entry holds the value, so no GClosure can have it. Main thread only.
func keepWithWidget(w gtk.Widgetter, v any) bool {
	obj := C.w4l_widget(C.uintptr_t(coreglib.InternObject(gtk.BaseWidget(w)).Native()))
	box := intern.TryGet(unsafe.Pointer(obj))
	runtime.KeepAlive(w)
	if box == nil {
		return false
	}
	k := &widgetKeep{v: v}
	box.Closures().Register(unsafe.Pointer(k), &closure.FuncStack{Func: func() *widgetKeep { return k }})
	return true
}
