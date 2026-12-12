package gtkui

// Accessibility of the poll and contact-share widgets: accessible labels
// for icon-only buttons, the pressed state of poll options (toggle
// buttons), and widgets created with a role (dialog cards, option toggle
// buttons). gtk_accessible_update_* and g_object_new are variadic, which
// cgo cannot call, hence the C wrappers.

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
// #include <stdint.h>
// #include <stdlib.h>
//
// static void w4l_poll_a11y_label(uintptr_t w, const char *label) {
// 	gtk_accessible_update_property(GTK_ACCESSIBLE((gpointer)w), GTK_ACCESSIBLE_PROPERTY_LABEL, label, -1);
// }
// static void w4l_poll_a11y_pressed(uintptr_t w, int on) {
// 	gtk_accessible_update_state(GTK_ACCESSIBLE((gpointer)w), GTK_ACCESSIBLE_STATE_PRESSED,
// 		on ? GTK_ACCESSIBLE_TRISTATE_TRUE : GTK_ACCESSIBLE_TRISTATE_FALSE, -1);
// }
// static gpointer w4l_poll_dialog_box(void) {
// 	return g_object_new(GTK_TYPE_BOX, "orientation", GTK_ORIENTATION_VERTICAL,
// 		"accessible-role", GTK_ACCESSIBLE_ROLE_DIALOG, NULL);
// }
// static gpointer w4l_poll_toggle_button(void) {
// 	return g_object_new(GTK_TYPE_BUTTON, "accessible-role", GTK_ACCESSIBLE_ROLE_TOGGLE_BUTTON, NULL);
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
	pollA11yLabel   = pollA11yLabelC
	pollA11yPressed = pollA11yPressedC
)

// pollA11yLabelC sets w's accessible label. Main thread.
func pollA11yLabelC(w gtk.Widgetter, label string) {
	obj := coreglib.InternObject(gtk.BaseWidget(w))
	cs := C.CString(label)
	defer C.free(unsafe.Pointer(cs))
	C.w4l_poll_a11y_label(C.uintptr_t(obj.Native()), cs)
	runtime.KeepAlive(obj)
}

// pollA11yPressedC sets w's accessible pressed state. Main thread.
func pollA11yPressedC(w gtk.Widgetter, on bool) {
	obj := coreglib.InternObject(gtk.BaseWidget(w))
	v := C.int(0)
	if on {
		v = 1
	}
	C.w4l_poll_a11y_pressed(C.uintptr_t(obj.Native()), v)
	runtime.KeepAlive(obj)
}

// pollNewDialogBox is a vertical box with the dialog accessible role (the
// role is construct-only).
func pollNewDialogBox() *gtk.Box {
	obj := coreglib.Take(unsafe.Pointer(C.w4l_poll_dialog_box()))
	if b, ok := obj.Cast().(*gtk.Box); ok {
		return b
	}
	return gtk.NewBox(gtk.OrientationVertical, 0) // unreachable: GtkBox always wraps
}

// pollNewToggleButton is a button with the toggle-button accessible role,
// so its pressed state reads as "checked" to assistive technologies.
func pollNewToggleButton() *gtk.Button {
	obj := coreglib.Take(unsafe.Pointer(C.w4l_poll_toggle_button()))
	if b, ok := obj.Cast().(*gtk.Button); ok {
		return b
	}
	return gtk.NewButton()
}
