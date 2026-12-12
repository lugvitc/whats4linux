package gtkui

// gotk4's MediaStream.Error (v0.3.1, still in v0.4.1: gerror.Take) takes
// ownership of the GError that gtk_media_stream_get_error returns
// (transfer none) and frees it, so a second call reads freed memory. This
// helper copies the message instead.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// static char *w4l_media_stream_error(uintptr_t stream_ptr) {
// 	const GError *err = gtk_media_stream_get_error(GTK_MEDIA_STREAM((gpointer)stream_ptr));
// 	if (err == NULL) return NULL;
// 	return g_strdup(err->message ? err->message : "media stream error");
// }
import "C"

import (
	"errors"
	"runtime"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// mediaStreamError is the stream's error, nil while it is fine.
func mediaStreamError(mf *gtk.MediaFile) error {
	ptr := coreglib.InternObject(mf).Native()
	msg := C.w4l_media_stream_error(C.uintptr_t(ptr))
	runtime.KeepAlive(mf)
	if msg == nil {
		return nil
	}
	defer C.g_free(C.gpointer(unsafe.Pointer(msg)))
	return errors.New(C.GoString(msg))
}
