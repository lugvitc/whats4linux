package gtkui

// Accessible values set in C: gtk_accessible_update_property is variadic,
// which cgo cannot call, and gotk4 (v0.3.1, v0.4.1) has no binding for it.

// #include <stdint.h>
// #include <stdlib.h>
// #include <gtk/gtk.h>
//
// static void w4l_accessible_value(uintptr_t w, double now, const char *text) {
// 	gtk_accessible_update_property(GTK_ACCESSIBLE((gpointer)w),
// 		GTK_ACCESSIBLE_PROPERTY_VALUE_MIN, 0.0,
// 		GTK_ACCESSIBLE_PROPERTY_VALUE_MAX, 100.0,
// 		GTK_ACCESSIBLE_PROPERTY_VALUE_NOW, now,
// 		GTK_ACCESSIBLE_PROPERTY_VALUE_TEXT, text,
// 		-1);
// }
import "C"

import (
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// setAccessibleValue sets w's accessible range value (0..100) and its
// spoken text (screen readers read "Downloading, 40 %").
func setAccessibleValue(w gtk.Widgetter, now int, text string) {
	ctext := C.CString(text)
	defer C.free(unsafe.Pointer(ctext))
	C.w4l_accessible_value(C.uintptr_t(coreglib.InternObject(w).Native()), C.double(now), ctext)
	runtime.KeepAlive(w)
}
