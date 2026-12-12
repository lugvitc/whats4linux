package gtkui

// Accessibility of the call overlay: the overlay is a labelled group,
// device entries are radio buttons whose checked state follows the
// selection, the device chevron reports whether the lists are expanded,
// and an incoming call is announced (gtk_accessible_announce, GTK 4.14).
// Roles are construct-only and the state setters are variadic, which cgo
// cannot call, hence the C wrappers (like poll_a11y.go).

// #cgo pkg-config: gtk4
// #include <stdlib.h>
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// static void w4l_call_a11y_checked(uintptr_t w, int on) {
// 	gtk_accessible_update_state(GTK_ACCESSIBLE((gpointer)w), GTK_ACCESSIBLE_STATE_CHECKED,
// 		on ? GTK_ACCESSIBLE_TRISTATE_TRUE : GTK_ACCESSIBLE_TRISTATE_FALSE, -1);
// }
// static void w4l_call_a11y_expanded(uintptr_t w, int on) {
// 	gtk_accessible_update_state(GTK_ACCESSIBLE((gpointer)w), GTK_ACCESSIBLE_STATE_EXPANDED, on ? TRUE : FALSE, -1);
// }
// static void w4l_call_a11y_announce(uintptr_t w, const char *msg) {
// 	gtk_accessible_announce(GTK_ACCESSIBLE((gpointer)w), msg, GTK_ACCESSIBLE_ANNOUNCEMENT_PRIORITY_HIGH);
// }
// static gpointer w4l_call_group_box(void) {
// 	return g_object_new(GTK_TYPE_BOX, "orientation", GTK_ORIENTATION_VERTICAL,
// 		"accessible-role", GTK_ACCESSIBLE_ROLE_GROUP, NULL);
// }
// static gpointer w4l_call_radio_button(void) {
// 	return g_object_new(GTK_TYPE_BUTTON, "accessible-role", GTK_ACCESSIBLE_ROLE_RADIO, NULL);
// }
import "C"

import (
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Seams (tests record the calls).
var (
	callA11yChecked  = callA11yCheckedC
	callA11yExpanded = callA11yExpandedC
	callA11yAnnounce = callA11yAnnounceC
)

// callA11yAnnounceC asks assistive technologies to read msg now (high
// priority). Main thread.
func callA11yAnnounceC(w gtk.Widgetter, msg string) {
	obj, p := callA11yNative(w)
	cs := C.CString(msg)
	defer C.free(unsafe.Pointer(cs))
	C.w4l_call_a11y_announce(p, cs)
	runtime.KeepAlive(obj)
}

func callA11yNative(w gtk.Widgetter) (*coreglib.Object, C.uintptr_t) {
	obj := coreglib.InternObject(gtk.BaseWidget(w))
	return obj, C.uintptr_t(obj.Native())
}

// callA11yCheckedC sets w's accessible checked state. Main thread.
func callA11yCheckedC(w gtk.Widgetter, on bool) {
	obj, p := callA11yNative(w)
	v := C.int(0)
	if on {
		v = 1
	}
	C.w4l_call_a11y_checked(p, v)
	runtime.KeepAlive(obj)
}

// callA11yExpandedC sets w's accessible expanded state. Main thread.
func callA11yExpandedC(w gtk.Widgetter, on bool) {
	obj, p := callA11yNative(w)
	v := C.int(0)
	if on {
		v = 1
	}
	C.w4l_call_a11y_expanded(p, v)
	runtime.KeepAlive(obj)
}

// callNewGroupBox is a vertical box with the group accessible role.
func callNewGroupBox() *gtk.Box {
	obj := coreglib.Take(unsafe.Pointer(C.w4l_call_group_box()))
	if b, ok := obj.Cast().(*gtk.Box); ok {
		return b
	}
	return gtk.NewBox(gtk.OrientationVertical, 0) // unreachable: GtkBox always wraps
}

// callNewRadioButton is a button with the radio accessible role (one of a
// device list's mutually exclusive entries).
func callNewRadioButton() *gtk.Button {
	obj := coreglib.Take(unsafe.Pointer(C.w4l_call_radio_button()))
	if b, ok := obj.Cast().(*gtk.Button); ok {
		return b
	}
	return gtk.NewButton()
}
