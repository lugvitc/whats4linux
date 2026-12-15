package gtkui

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
// #include <stdint.h>
//
// extern void w4lInputType(uintptr_t data, int kind);
//
// static gboolean w4l_input_event(GtkEventControllerLegacy *controller, GdkEvent *ev, gpointer data) {
//     w4lInputType((uintptr_t)data, gdk_event_get_event_type(ev));
//     return GDK_EVENT_PROPAGATE;
// }
//
// static gpointer w4l_input_callback(void) { return (gpointer)w4l_input_event; }
//
// static uintptr_t w4l_event_surface(uintptr_t controller) {
//     GdkEvent *ev = gtk_event_controller_get_current_event((GtkEventController *)controller);
//     return ev ? (uintptr_t)gdk_event_get_surface(ev) : 0;
// }
import "C"

import (
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// GdkEvent is a borrowed, immutable value. gotk4 v0.4.1's ConnectEvent
// and CurrentEvent wrap it as a GObject and try to install a toggle ref.
// Read only the needed fields in C while the event is valid. The closure
// still belongs to the controller and is released like other Go handlers.
func captureInput(w gtk.Widgetter, f func(gdk.EventType)) {
	ctl := gtk.NewEventControllerLegacy()
	ctl.SetPropagationPhase(gtk.PhaseCapture)
	coreglib.ConnectGeneratedClosure(ctl, "event", false, unsafe.Pointer(C.w4l_input_callback()), f)
	gtk.BaseWidget(w).AddController(ctl)
}

//export w4lInputType
func w4lInputType(data C.uintptr_t, kind C.int) {
	if !selectingInput(gdk.EventType(kind)) {
		return
	}
	if c := coreglib.ConnectedGeneratedClosure(uintptr(data)); c != nil {
		defer c.TryRepanic()
		c.Func.(func(gdk.EventType))(gdk.EventType(kind))
	}
}

// Motion, crossing and scrolling must not toggle list selection.
func selectingInput(kind gdk.EventType) bool {
	switch kind {
	case gdk.ButtonPress, gdk.ButtonRelease, gdk.KeyPress, gdk.KeyRelease,
		gdk.TouchBegin, gdk.TouchUpdate, gdk.TouchEnd, gdk.TouchCancel:
		return true
	}
	return false
}

func currentEventSurface(ctl gtk.EventControllerer) uintptr {
	surface := C.w4l_event_surface(C.uintptr_t(coreglib.InternObject(gtk.BaseEventController(ctl)).Native()))
	runtime.KeepAlive(ctl)
	return uintptr(surface)
}
