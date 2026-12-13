package gtkui

// Screen reader announcements of the message search panel: the result
// count (or "No messages found") is spoken when a search finishes,
// through gtk_accessible_announce (GTK 4.14; gotk4 v0.4.1 has no
// binding). The status label also has the status role.

// #cgo pkg-config: gtk4
// #include <gtk/gtk.h>
//
// #include <stdint.h>
// #include <stdlib.h>
//
// static void w4l_a11y_announce(uintptr_t w, const char *msg) {
// #if GTK_CHECK_VERSION(4, 14, 0)
// 	gtk_accessible_announce(GTK_ACCESSIBLE((gpointer)w), msg, GTK_ACCESSIBLE_ANNOUNCEMENT_PRIORITY_MEDIUM);
// #endif
// }
import "C"

import (
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// msgSearchAnnounce is the announcement seam (tests record the calls).
var msgSearchAnnounce = announceC

// announceC asks assistive technologies to speak msg for w. Main thread.
func announceC(w gtk.Widgetter, msg string) {
	obj := coreglib.InternObject(gtk.BaseWidget(w))
	cs := C.CString(msg)
	defer C.free(unsafe.Pointer(cs))
	C.w4l_a11y_announce(C.uintptr_t(obj.Native()), cs)
	runtime.KeepAlive(obj)
}
