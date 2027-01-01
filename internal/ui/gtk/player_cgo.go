package gtkui

// gotk4's MediaStream.Error (v0.3.1, still in v0.4.1: gerror.Take) takes
// ownership of the GError that gtk_media_stream_get_error returns
// (transfer none) and frees it, so a second call reads freed memory. This
// helper copies the message instead.
//
// clearMediaFile closes GTK's GStreamer media files without aborting the
// process (a GStreamer bug): see media_teardown.c.

// #cgo pkg-config: gtk4
// #include <stdint.h>
// #include <gtk/gtk.h>
// #include "media_teardown.h"
//
// static gpointer w4l_object_ref(uintptr_t p) { return g_object_ref((gpointer)p); }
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
	"time"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// refMediaFile takes a C reference to mf and returns its pointer (for
// mediaStream: see there).
func refMediaFile(mf *gtk.MediaFile) unsafe.Pointer {
	p := C.w4l_object_ref(C.uintptr_t(coreglib.InternObject(mf).Native()))
	runtime.KeepAlive(mf)
	return unsafe.Pointer(p)
}

// unrefMediaFile drops a reference taken by refMediaFile (main thread).
func unrefMediaFile(p unsafe.Pointer) { C.g_object_unref(C.gpointer(p)) }

// mediaFileFromNative wraps a media file still referenced by C (gotk4 then
// holds its own reference, as for any wrapper).
func mediaFileFromNative(p unsafe.Pointer) *gtk.MediaFile {
	obj := coreglib.Take(p)
	return &gtk.MediaFile{MediaStream: gtk.MediaStream{Object: obj, Paintable: gdk.Paintable{Object: obj}}}
}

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

// clearMediaFile closes mf (gtk_media_file_clear) so that its GstPlay is
// finalized on the main thread once it has stopped (media_teardown.c); guarded reports whether the GstPlay could be protected. Main
// thread only.
func clearMediaFile(mf *gtk.MediaFile) (guarded bool) {
	ptr := coreglib.InternObject(mf).Native()
	guarded = C.w4l_media_file_clear(C.uintptr_t(ptr)) != 0
	runtime.KeepAlive(mf)
	return guarded
}

// mediaFileGuardable reports whether clearMediaFile would protect mf's
// GstPlay now (an open GtkGstMediaFile and the gst functions found).
func mediaFileGuardable(mf *gtk.MediaFile) bool {
	ptr := coreglib.InternObject(mf).Native()
	ok := C.w4l_media_file_guardable(C.uintptr_t(ptr)) != 0
	runtime.KeepAlive(mf)
	return ok
}

func mediaFileSetRate(mf *gtk.MediaFile, rate float64) bool {
	ptr := coreglib.InternObject(mf).Native()
	ok := C.w4l_media_file_set_rate(C.uintptr_t(ptr), C.double(rate)) != 0
	runtime.KeepAlive(mf)
	return ok
}

func mediaFileRate(mf *gtk.MediaFile) float64 {
	ptr := coreglib.InternObject(mf).Native()
	rate := float64(C.w4l_media_file_get_rate(C.uintptr_t(ptr)))
	runtime.KeepAlive(mf)
	return rate
}

// mediaFileSilence sends the sound of a just opened mf nowhere, false when
// GStreamer cannot be reached.
func mediaFileSilence(mf *gtk.MediaFile) bool {
	ok := C.w4l_media_file_silence(C.uintptr_t(coreglib.InternObject(mf).Native())) != 0
	runtime.KeepAlive(mf)
	return ok
}

// mediaFileSound reports whether mf's sound can reach the sound server
// (tests).
func mediaFileSound(mf *gtk.MediaFile) bool {
	on := C.w4l_media_file_sound(C.uintptr_t(coreglib.InternObject(mf).Native())) != 0
	runtime.KeepAlive(mf)
	return on
}

// mediaFileServerMuted reports whether the sound server plays mf muted
// (mf.Muted is only what GTK asked for).
func mediaFileServerMuted(mf *gtk.MediaFile) bool {
	muted := C.w4l_media_file_server_muted(C.uintptr_t(coreglib.InternObject(mf).Native())) != 0
	runtime.KeepAlive(mf)
	return muted
}

// mediaFileServerVolume is mf's volume in the sound server as a factor, 0
// when unknown.
func mediaFileServerVolume(mf *gtk.MediaFile) float64 {
	v := float64(C.w4l_media_file_server_volume(C.uintptr_t(coreglib.InternObject(mf).Native())))
	runtime.KeepAlive(mf)
	return v
}

// mediaFileServerRepair unmutes mf in the sound server and sets its volume
// there (0: stays as it is).
func mediaFileServerRepair(mf *gtk.MediaFile, volume float64) {
	C.w4l_media_file_server_repair(C.uintptr_t(coreglib.InternObject(mf).Native()), C.double(volume))
	runtime.KeepAlive(mf)
}

// gstPlayDrains reports the guarded GstPlays not finalized yet (pending),
// those finalized outside the main context (offThread: on a GStreamer
// thread, the crash or deadlock this guards against) and those left alone
// because their pipeline never stopped (abandoned). Tests.
func gstPlayDrains() (pending, offThread, abandoned int) {
	return int(C.w4l_play_drains_pending()), int(C.w4l_play_offthread_disposals()), int(C.w4l_play_abandoned_count())
}

// gstPlayGuarded is the number of guarded closes so far (tests).
func gstPlayGuarded() int { return int(C.w4l_play_guarded_count()) }

// gstPlayDrainStates splits the pending guarded GstPlays: settling (still
// stopping for less than stuckAfter, or released and being finalized),
// stuck (still stopping after stuckAfter: a GStreamer deadlock inside the
// pipeline) and quietStuck (stuck ones that are in fact quiet: a bug of
// the guard). Tests.
func gstPlayDrainStates(stuckAfter time.Duration) (settling, stuck, quietStuck int) {
	var se, st, qu C.int
	C.w4l_play_drain_states(C.guint(stuckAfter/(C.W4L_PLAY_POLL_MS*time.Millisecond)), &se, &st, &qu)
	return int(se), int(st), int(qu)
}

// gstLookup is where the GStreamer functions were found.
type gstLookup int

const (
	gstUnresolved gstLookup = C.W4L_GST_UNRESOLVED
	gstGlobal     gstLookup = C.W4L_GST_GLOBAL    // GTK links GStreamer
	gstLibraries  gstLookup = C.W4L_GST_LIBRARIES // a local GTK media module
)

// gstLookupMode restricts the lookup (tests).
type gstLookupMode int

const (
	lookupNormal   gstLookupMode = C.W4L_LOOKUP_NORMAL
	lookupNoGlobal gstLookupMode = C.W4L_LOOKUP_NO_GLOBAL // as with a local module
	lookupNone     gstLookupMode = C.W4L_LOOKUP_NONE      // GStreamer not found
)

// resetGstLookup forgets the lookup and the log-once flag; layoutSkew
// offsets the expected GtkGstMediaFile instance size (tests).
func resetGstLookup(mode gstLookupMode, layoutSkew int) {
	C.w4l_gst_lookup_reset(C.int(mode), C.int(layoutSkew))
}

// gstLookupState is where the GStreamer functions were found and how many
// times the unguarded close was logged since the last reset (tests).
func gstLookupState() (gstLookup, int) {
	return gstLookup(C.w4l_gst_lookup_path()), int(C.w4l_unguarded_logs())
}
