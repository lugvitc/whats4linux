package gtkui

// Accessibility of the settings page: an accessible label for icon-only
// controls and "labelled by" relations from switches and dropdowns to
// their title labels. gtk_accessible_update_property/_relation are
// variadic, which cgo cannot call, hence the C wrappers.

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
//
// #include <stdint.h>
// #include <stdlib.h>
//
// static void w4l_a11y_label(uintptr_t w, const char *label) {
// 	gtk_accessible_update_property(GTK_ACCESSIBLE((gpointer)w), GTK_ACCESSIBLE_PROPERTY_LABEL, label, -1);
// }
// static void w4l_a11y_labelled_by(uintptr_t w, uintptr_t label) {
// 	gtk_accessible_update_relation(GTK_ACCESSIBLE((gpointer)w), GTK_ACCESSIBLE_RELATION_LABELLED_BY, (gpointer)label, NULL, -1);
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
	settingsA11yLabel      = settingsA11yLabelC
	settingsA11yLabelledBy = settingsA11yLabelledByC
)

// settingsA11yLabelC sets w's accessible label. Main thread.
func settingsA11yLabelC(w gtk.Widgetter, label string) {
	obj := coreglib.InternObject(gtk.BaseWidget(w))
	cs := C.CString(label)
	defer C.free(unsafe.Pointer(cs))
	C.w4l_a11y_label(C.uintptr_t(obj.Native()), cs)
	runtime.KeepAlive(obj)
}

// settingsA11yLabelledByC makes label the accessible label of w. Main
// thread.
func settingsA11yLabelledByC(w gtk.Widgetter, label gtk.Widgetter) {
	obj := coreglib.InternObject(gtk.BaseWidget(w))
	lab := coreglib.InternObject(gtk.BaseWidget(label))
	C.w4l_a11y_labelled_by(C.uintptr_t(obj.Native()), C.uintptr_t(lab.Native()))
	runtime.KeepAlive(obj)
	runtime.KeepAlive(lab)
}
