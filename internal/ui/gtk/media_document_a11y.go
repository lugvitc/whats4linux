package gtkui

// The document card is activatable (click, Enter, Space), so it is a box
// created with the button accessible role (construct-only; g_object_new is
// variadic, hence the C wrapper).

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
//
// static gpointer w4l_doc_button_box(int spacing) {
// 	return g_object_new(GTK_TYPE_BOX, "orientation", GTK_ORIENTATION_HORIZONTAL,
// 		"spacing", spacing, "accessible-role", GTK_ACCESSIBLE_ROLE_BUTTON, NULL);
// }
import "C"

import (
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// newDocCardBox is a horizontal box with the button accessible role.
func newDocCardBox(spacing int) *gtk.Box {
	obj := coreglib.Take(unsafe.Pointer(C.w4l_doc_button_box(C.int(spacing))))
	if b, ok := obj.Cast().(*gtk.Box); ok {
		return b
	}
	return gtk.NewBox(gtk.OrientationHorizontal, spacing) // unreachable: GtkBox always wraps
}
