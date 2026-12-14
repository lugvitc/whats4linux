package gtkui

// gotk4 (v0.3.1, v0.4.1) has no constructor for GtkAlertDialog (GTK 4.10+):
// gtk_alert_dialog_new is variadic (printf-style), which cgo cannot call.

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
//
// static gpointer w4l_alert_dialog_new(const char *message) {
// 	return gtk_alert_dialog_new("%s", message);
// }
import "C"

import (
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// newAlertDialog creates a GtkAlertDialog showing message (taken
// literally, never as a format). Main thread.
func newAlertDialog(message string) *gtk.AlertDialog {
	cmsg := C.CString(message)
	defer C.free(unsafe.Pointer(cmsg))
	obj := coreglib.AssumeOwnership(unsafe.Pointer(C.w4l_alert_dialog_new(cmsg)))
	return &gtk.AlertDialog{Object: obj}
}
