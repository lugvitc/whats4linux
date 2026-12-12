package gtkui

// gotk4's MediaStream.Error (v0.3.1, still in v0.4.1: gerror.Take) takes
// ownership of the GError that gtk_media_stream_get_error returns
// (transfer none) and frees it, so a second call reads freed memory. This
// helper copies the message instead.
//
// w4l_media_file_clear works around a GStreamer bug (GstPlay ≤ 1.28.8;
// upstream b8b17c94 "play: solve crash during dispose" fixes only part of
// it) that GTK's GStreamer media file triggers when it is closed
// (gtk_media_file_clear, or dispose): GTK disposes its signal adapter
// (which sets GstPlay's API bus flushing), asks the GstPlay to stop and
// drops its reference at once. That is the last reference only when no
// other thread holds a transient one at that moment, but the GstPlay
// thread holds one for every API-bus message it builds (preroll, position
// ticks, the stop GTK just requested) and streaming threads take one in
// GstPlay's property getters (pulsesink's notify::mute calls
// gst_play_get_mute). Whoever drops the last reference runs
// gst_play_dispose, which joins the GstPlay thread:
//   - on the GstPlay thread itself (a message dropped by the flushing bus)
//     it does not join, and gst_play_finalize clears the mutex that thread
//     still holds: "g_mutex_clear() called on uninitialised or locked
//     mutex", abort (or a use-after-free, SIGSEGV);
//   - on a streaming thread it joins the GstPlay thread, which is waiting
//     for that streaming thread to stop: deadlock, the pipeline leaks.
//
// The helper keeps its own reference across the close and turns flushing
// off again (the GstPlay thread then queues messages instead of dropping
// them; a main-context watch drains them). It drops its reference on the
// main thread only once the GstPlay is quiet: the pipeline has stopped
// (READY or NULL, no state change pending, so no streaming thread is
// left), the bus is empty and nobody else holds a reference. Then the
// last reference is dropped on the main thread, where dispose joins an
// idle GstPlay thread. A pipeline that never stops (a GStreamer deadlock)
// is left alone after w4l_play_patience_polls instead of freezing the UI.
//
// GtkGstMediaFile keeps its GstPlay private: it is the first field after
// the public GtkMediaFile instance (GTK 4.24.1 gtk/media/gtkgstmediafile.c).
// The pointer is used only when the media file's type is GtkGstMediaFile
// (GtkGstMediaFileBuiltin when built into libgtk, as in 4.24) and the
// field holds a GstPlay instance; the gst functions are looked up at run
// time (GTK already loaded them), so nothing new is linked. Anything else
// falls back to a plain gtk_media_file_clear.

// #cgo pkg-config: gtk4
// #include <dlfcn.h>
// #include <stdint.h>
// #include <gtk/gtk.h>
//
// static char *w4l_media_stream_error(uintptr_t stream_ptr) {
// 	const GError *err = gtk_media_stream_get_error(GTK_MEDIA_STREAM((gpointer)stream_ptr));
// 	if (err == NULL) return NULL;
// 	return g_strdup(err->message ? err->message : "media stream error");
// }
//
// // GStreamer (enum values from gstelement.h).
// enum { W4L_GST_STATE_READY = 2, W4L_GST_STATE_CHANGE_SUCCESS = 1 };
// static gpointer (*w4l_gst_play_get_message_bus)(gpointer play);
// static gpointer (*w4l_gst_play_get_pipeline)(gpointer play);
// static void (*w4l_gst_bus_set_flushing)(gpointer bus, gboolean flushing);
// static gboolean (*w4l_gst_bus_have_pending)(gpointer bus);
// static GSource *(*w4l_gst_bus_create_watch)(gpointer bus);
// static int (*w4l_gst_element_get_state)(gpointer element, int *state, int *pending, guint64 timeout);
//
// static gboolean w4l_gst_resolved(void) {
// 	static gboolean done, ok;
// 	if (!done) {
// 		done = TRUE;
// 		w4l_gst_play_get_message_bus = dlsym(RTLD_DEFAULT, "gst_play_get_message_bus");
// 		w4l_gst_play_get_pipeline = dlsym(RTLD_DEFAULT, "gst_play_get_pipeline");
// 		w4l_gst_bus_set_flushing = dlsym(RTLD_DEFAULT, "gst_bus_set_flushing");
// 		w4l_gst_bus_have_pending = dlsym(RTLD_DEFAULT, "gst_bus_have_pending");
// 		w4l_gst_bus_create_watch = dlsym(RTLD_DEFAULT, "gst_bus_create_watch");
// 		w4l_gst_element_get_state = dlsym(RTLD_DEFAULT, "gst_element_get_state");
// 		ok = w4l_gst_play_get_message_bus && w4l_gst_play_get_pipeline && w4l_gst_bus_set_flushing &&
// 			w4l_gst_bus_have_pending && w4l_gst_bus_create_watch && w4l_gst_element_get_state;
// 	}
// 	return ok;
// }
//
// // The GstPlay of an open GtkGstMediaFile, else NULL.
// static gpointer w4l_media_file_play(GtkMediaFile *mf) {
// 	GType play_type = g_type_from_name("GstPlay");
// 	const char *name = G_OBJECT_TYPE_NAME(mf);
// 	if (play_type == 0 || (g_strcmp0(name, "GtkGstMediaFile") != 0 && g_strcmp0(name, "GtkGstMediaFileBuiltin") != 0)) return NULL;
// 	gpointer play = *(gpointer *)((guint8 *)mf + sizeof(GtkMediaFile));
// 	if (play == NULL || !G_TYPE_CHECK_INSTANCE_TYPE(play, play_type)) return NULL;
// 	return play;
// }
//
// enum {
// 	w4l_play_poll_ms = 25,
// 	w4l_play_patience_polls = 60 * 1000 / w4l_play_poll_ms, // a minute
// };
//
// static int w4l_play_drains;         // guarded GstPlays not finalized yet
// static int w4l_play_offthread_gone; // finalized outside the main context
// static int w4l_play_abandoned;      // never stopped: left alone
// static GList *w4l_drain_list;       // pending drains (main thread)
//
// typedef struct {
// 	gpointer play; // our reference, until the GstPlay is quiet
// 	gpointer bus;
// 	GSource *watch;
// 	guint polls;
// } w4l_play_drain;
//
// // GstBusFunc: the source unrefs the message (and so its GstPlay
// // reference) on the main context.
// static gboolean w4l_drop_play_message(gpointer bus, gpointer message, gpointer data) {
// 	return G_SOURCE_CONTINUE;
// }
//
// static void w4l_play_gone(gpointer data, GObject *play) {
// 	w4l_play_drain *d = data;
// 	// The main thread finalizes it from the poll or the drain watch, both
// 	// dispatched by the default main context (which it then owns).
// 	if (!g_main_context_is_owner(g_main_context_default())) g_atomic_int_inc(&w4l_play_offthread_gone);
// 	g_atomic_int_add(&w4l_play_drains, -1);
// 	w4l_drain_list = g_list_remove(w4l_drain_list, d);
// 	g_source_destroy(d->watch);
// 	g_source_unref(d->watch);
// 	g_object_unref(d->bus);
// 	g_free(d);
// }
//
// // The pipeline has stopped, nothing is queued and ours is the only
// // reference: no other thread can drop the last one.
// static gboolean w4l_play_quiet(w4l_play_drain *d) {
// 	gpointer pipeline = w4l_gst_play_get_pipeline(d->play);
// 	if (pipeline != NULL) {
// 		int state = 0, pending = 0;
// 		int ret = w4l_gst_element_get_state(pipeline, &state, &pending, 0);
// 		g_object_unref(pipeline); // the GstPlay keeps its own
// 		if (ret != W4L_GST_STATE_CHANGE_SUCCESS || state > W4L_GST_STATE_READY || pending != 0) return FALSE;
// 	}
// 	return !w4l_gst_bus_have_pending(d->bus) && g_atomic_int_get(&G_OBJECT(d->play)->ref_count) == 1;
// }
//
// static gboolean w4l_play_poll(gpointer data) {
// 	w4l_play_drain *d = data;
// 	if (!w4l_play_quiet(d)) {
// 		if (++d->polls < w4l_play_patience_polls) return G_SOURCE_CONTINUE;
// 		g_atomic_int_inc(&w4l_play_abandoned);
// 		g_message("GStreamer pipeline did not stop: leaving it alone");
// 		return G_SOURCE_REMOVE;
// 	}
// 	gpointer play = d->play;
// 	d->play = NULL;
// 	g_object_unref(play); // may finalize it (w4l_play_gone frees d)
// 	return G_SOURCE_REMOVE;
// }
//
// static int w4l_media_file_guardable(uintptr_t mf_ptr) {
// 	return w4l_gst_resolved() && w4l_media_file_play(GTK_MEDIA_FILE((gpointer)mf_ptr)) != NULL;
// }
//
// // Closes mf; 1 when its GstPlay was guarded. Main thread only.
// static int w4l_media_file_clear(uintptr_t mf_ptr) {
// 	GtkMediaFile *mf = GTK_MEDIA_FILE((gpointer)mf_ptr);
// 	gpointer play = w4l_gst_resolved() ? w4l_media_file_play(mf) : NULL;
// 	gpointer bus = play ? w4l_gst_play_get_message_bus(play) : NULL;
// 	if (bus == NULL) {
// 		gtk_media_file_clear(mf);
// 		return 0;
// 	}
// 	w4l_play_drain *d = g_new0(w4l_play_drain, 1);
// 	d->play = g_object_ref(play);
// 	d->bus = bus;
// 	gtk_media_file_clear(mf);
// 	w4l_gst_bus_set_flushing(bus, FALSE);
// 	d->watch = w4l_gst_bus_create_watch(bus);
// 	g_source_set_callback(d->watch, (GSourceFunc)w4l_drop_play_message, NULL, NULL);
// 	g_source_attach(d->watch, NULL);
// 	g_atomic_int_inc(&w4l_play_drains);
// 	w4l_drain_list = g_list_prepend(w4l_drain_list, d);
// 	g_object_weak_ref(G_OBJECT(play), w4l_play_gone, d);
// 	g_timeout_add(w4l_play_poll_ms, w4l_play_poll, d);
// 	return 1;
// }
//
// static int w4l_play_drains_pending(void) { return g_atomic_int_get(&w4l_play_drains); }
// static int w4l_play_offthread_disposals(void) { return g_atomic_int_get(&w4l_play_offthread_gone); }
// static int w4l_play_abandoned_count(void) { return g_atomic_int_get(&w4l_play_abandoned); }
//
// // Pending drains: settling (released, or stopping for less than
// // stuck_polls), stuck (still stopping) and stuck but quiet (a bug: the
// // poll would have released it). Tests; main thread.
// static void w4l_play_drain_states(guint stuck_polls, int *settling, int *stuck, int *quiet) {
// 	*settling = *stuck = *quiet = 0;
// 	for (GList *l = w4l_drain_list; l != NULL; l = l->next) {
// 		w4l_play_drain *d = l->data;
// 		if (d->play == NULL || d->polls < stuck_polls) {
// 			(*settling)++;
// 		} else {
// 			(*stuck)++;
// 			if (w4l_play_quiet(d)) (*quiet)++;
// 		}
// 	}
// }
import "C"

import (
	"errors"
	"runtime"
	"time"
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

// clearMediaFile closes mf (gtk_media_file_clear) so that its GstPlay is
// finalized on the main thread once it has stopped (see the top of this
// file); guarded reports whether the GstPlay could be protected. Main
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

// gstPlayDrains reports the guarded GstPlays not finalized yet (pending),
// those finalized outside the main context (offThread: on a GStreamer
// thread, the crash or deadlock this guards against) and those left alone because their
// pipeline never stopped (abandoned). Tests.
func gstPlayDrains() (pending, offThread, abandoned int) {
	return int(C.w4l_play_drains_pending()), int(C.w4l_play_offthread_disposals()), int(C.w4l_play_abandoned_count())
}

// gstPlayDrainStates splits the pending guarded GstPlays: settling (still
// stopping for less than stuckAfter, or released and being finalized),
// stuck (still stopping after stuckAfter: a GStreamer deadlock inside the
// pipeline) and quietStuck (stuck ones that are in fact quiet: a bug of
// the guard). Tests.
func gstPlayDrainStates(stuckAfter time.Duration) (settling, stuck, quietStuck int) {
	var se, st, qu C.int
	C.w4l_play_drain_states(C.guint(stuckAfter/(C.w4l_play_poll_ms*time.Millisecond)), &se, &st, &qu)
	return int(se), int(st), int(qu)
}
