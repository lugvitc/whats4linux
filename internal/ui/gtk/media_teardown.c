/* Closing GTK's GStreamer media files without aborting the process.
 *
 * w4l_media_file_clear works around a GStreamer bug (GstPlay <= 1.28.8;
 * upstream b8b17c94 "play: solve crash during dispose" fixes only part of
 * it) that GTK's GStreamer media file triggers when it is closed
 * (gtk_media_file_clear, or dispose): GTK disposes its signal adapter
 * (which sets GstPlay's API bus flushing), asks the GstPlay to stop and
 * drops its reference at once. That is the last reference only when no
 * other thread holds a transient one at that moment, but the GstPlay
 * thread holds one for every API-bus message it builds (preroll, position
 * ticks, the stop GTK just requested) and streaming threads take one in
 * GstPlay's property getters (pulsesink's notify::mute calls
 * gst_play_get_mute). Whoever drops the last reference runs
 * gst_play_dispose, which joins the GstPlay thread:
 *   - on the GstPlay thread itself (a message dropped by the flushing bus)
 *     it does not join, and gst_play_finalize clears the mutex that thread
 *     still holds: "g_mutex_clear() called on uninitialised or locked
 *     mutex", abort (or a use-after-free, SIGSEGV);
 *   - on a streaming thread it joins the GstPlay thread, which is waiting
 *     for that streaming thread to stop: deadlock, the pipeline leaks.
 *
 * The helper keeps its own reference across the close and turns flushing
 * off again (the GstPlay thread then queues messages instead of dropping
 * them; a main-context watch drains them). It drops its reference on the
 * main thread only once the GstPlay is quiet: the pipeline has stopped
 * (READY or NULL, no state change pending, so no streaming thread is
 * left), the bus is empty and nobody else holds a reference. Then the
 * last reference is dropped on the main thread, where dispose joins an
 * idle GstPlay thread. A pipeline that never stops (a GStreamer deadlock)
 * is left alone after W4L_PLAY_PATIENCE_POLLS instead of freezing the UI.
 *
 * GtkGstMediaFile keeps its GstPlay private: it is the first of five
 * pointers after the public GtkMediaFile instance (GTK 4.24.1
 * gtk/media/gtkgstmediafile.c: play, play_adapter, paintable, playbin,
 * src). The pointer is read only when the media file's type is
 * GtkGstMediaFile (GtkGstMediaFileBuiltin when built into libgtk, as in
 * 4.24), its instance size is that layout's and the field holds a GstPlay
 * instance. The gst functions are looked up at run time, so nothing new is
 * linked: in the global namespace when GTK links GStreamer (Arch's
 * libgtk-4), else in the already loaded GStreamer libraries (a GTK media
 * module opened with G_MODULE_BIND_LOCAL, as Debian's
 * libgtk-4-media-gstreamer; it loads late, so the lookup is retried on
 * every GtkGstMediaFile until it succeeds). Anything else falls back to a
 * plain gtk_media_file_clear, logged once.
 */

#define _GNU_SOURCE
#ifdef _WIN32
#include <windows.h>
#else
#include <dlfcn.h>
#endif
#include <gtk/gtk.h>

#include "media_teardown.h"

/* GStreamer (enum values from gstelement.h). */
enum { W4L_GST_STATE_READY = 2, W4L_GST_STATE_CHANGE_SUCCESS = 1 };

enum { W4L_PLAY_PATIENCE_POLLS = 60 * 1000 / W4L_PLAY_POLL_MS }; /* a minute */

/* GtkGstMediaFile (GTK 4.24.1): GtkMediaFile + five pointers. */
enum { W4L_GST_MEDIA_FILE_POINTERS = 5 };

static gpointer (*w4l_gst_play_get_message_bus)(gpointer play);
static gpointer (*w4l_gst_play_get_pipeline)(gpointer play);
static void (*w4l_gst_play_set_rate)(gpointer play, double rate);
static double (*w4l_gst_play_get_rate)(gpointer play);
static void (*w4l_gst_play_set_mute)(gpointer play, gboolean mute);
static gboolean (*w4l_gst_play_get_mute)(gpointer play);
static void (*w4l_gst_play_set_volume)(gpointer play, double volume);
static double (*w4l_gst_play_get_volume)(gpointer play);
static gpointer (*w4l_gst_element_factory_make)(const char *factory, const char *name);
static void (*w4l_gst_bus_set_flushing)(gpointer bus, gboolean flushing);
static gboolean (*w4l_gst_bus_have_pending)(gpointer bus);
static GSource *(*w4l_gst_bus_create_watch)(gpointer bus);
static int (*w4l_gst_element_get_state)(gpointer element, int *state, int *pending, guint64 timeout);

static int w4l_lookup_mode = W4L_LOOKUP_NORMAL;
static void *w4l_play_lib, *w4l_gst_lib; /* open handles (W4L_GST_LIBRARIES) */
static int w4l_lookup_path = W4L_GST_UNRESOLVED;
static int w4l_layout_skew; /* tests: added to the expected instance size */
static gboolean w4l_unguarded_logged;
static int w4l_unguarded_log_count;

/* Resolve only libraries already loaded by the GTK media backend. */
#ifdef _WIN32
static void *w4l_loaded(const char *name) {
	HMODULE module = NULL;
	return GetModuleHandleExA(0, name, &module) ? module : NULL;
}
#define w4l_symbol(handle, name) ((gpointer)GetProcAddress((HMODULE)(handle), name))
#define w4l_close(handle) FreeLibrary((HMODULE)(handle))
#else
#define w4l_symbol dlsym
#define w4l_close dlclose
#endif

/* Assigns the gst functions found through play_lib (libgstplay) and
 * gst_lib (libgstreamer); all or nothing. */
static gboolean w4l_gst_resolve_with(void *play_lib, void *gst_lib) {
	gpointer get_bus = w4l_symbol(play_lib, "gst_play_get_message_bus");
	gpointer get_pipeline = w4l_symbol(play_lib, "gst_play_get_pipeline");
	gpointer set_rate = w4l_symbol(play_lib, "gst_play_set_rate");
	gpointer get_rate = w4l_symbol(play_lib, "gst_play_get_rate");
	gpointer set_mute = w4l_symbol(play_lib, "gst_play_set_mute");
	gpointer get_mute = w4l_symbol(play_lib, "gst_play_get_mute");
	gpointer set_volume = w4l_symbol(play_lib, "gst_play_set_volume");
	gpointer get_volume = w4l_symbol(play_lib, "gst_play_get_volume");
	gpointer make = w4l_symbol(gst_lib, "gst_element_factory_make");
	gpointer set_flushing = w4l_symbol(gst_lib, "gst_bus_set_flushing");
	gpointer have_pending = w4l_symbol(gst_lib, "gst_bus_have_pending");
	gpointer create_watch = w4l_symbol(gst_lib, "gst_bus_create_watch");
	gpointer get_state = w4l_symbol(gst_lib, "gst_element_get_state");
	if (!get_bus || !get_pipeline || !set_flushing || !have_pending || !create_watch || !get_state) return FALSE;
	w4l_gst_play_get_message_bus = get_bus;
	w4l_gst_play_get_pipeline = get_pipeline;
	w4l_gst_play_set_rate = set_rate;
	w4l_gst_play_get_rate = get_rate;
	w4l_gst_play_set_mute = set_mute;
	w4l_gst_play_get_mute = get_mute;
	w4l_gst_play_set_volume = set_volume;
	w4l_gst_play_get_volume = get_volume;
	w4l_gst_element_factory_make = make;
	w4l_gst_bus_set_flushing = set_flushing;
	w4l_gst_bus_have_pending = have_pending;
	w4l_gst_bus_create_watch = create_watch;
	w4l_gst_element_get_state = get_state;
	return TRUE;
}

/* Finds the gst functions (retried until it succeeds: the GStreamer
 * libraries may be loaded later, with the GTK media module). */
static gboolean w4l_gst_resolved(void) {
	if (w4l_lookup_path != W4L_GST_UNRESOLVED) return TRUE;
	if (w4l_lookup_mode == W4L_LOOKUP_NONE) return FALSE;
#ifdef _WIN32
	void *play_lib = w4l_loaded("libgstplay-1.0-0.dll");
	void *gst_lib = w4l_loaded("libgstreamer-1.0-0.dll");
#else
	if (w4l_lookup_mode == W4L_LOOKUP_NORMAL && w4l_gst_resolve_with(RTLD_DEFAULT, RTLD_DEFAULT)) {
		w4l_lookup_path = W4L_GST_GLOBAL;
		return TRUE;
	}
#ifdef __APPLE__
	void *play_lib = dlopen("libgstplay-1.0.0.dylib", RTLD_NOLOAD | RTLD_LAZY);
	void *gst_lib = dlopen("libgstreamer-1.0.0.dylib", RTLD_NOLOAD | RTLD_LAZY);
#else
	void *play_lib = dlopen("libgstplay-1.0.so.0", RTLD_NOLOAD | RTLD_LAZY);
	void *gst_lib = dlopen("libgstreamer-1.0.so.0", RTLD_NOLOAD | RTLD_LAZY);
#endif
#endif
	if (play_lib && gst_lib && w4l_gst_resolve_with(play_lib, gst_lib)) {
		w4l_lookup_path = W4L_GST_LIBRARIES; /* the handles stay open */
		w4l_play_lib = play_lib;
		w4l_gst_lib = gst_lib;
		return TRUE;
	}
	if (play_lib) w4l_close(play_lib);
	if (gst_lib) w4l_close(gst_lib);
	return FALSE;
}

static void w4l_log_unguarded(const char *why) {
	if (w4l_unguarded_logged) return;
	w4l_unguarded_logged = TRUE;
	w4l_unguarded_log_count++;
	g_message("media: closing GStreamer media files unguarded (%s); a GStreamer bug may abort the app", why);
}

static gboolean w4l_is_gst_media_file(GtkMediaFile *mf) {
	const char *name = G_OBJECT_TYPE_NAME(mf);
	return g_strcmp0(name, "GtkGstMediaFile") == 0 || g_strcmp0(name, "GtkGstMediaFileBuiltin") == 0;
}

/* The GstPlay of an open GtkGstMediaFile that can be guarded, else NULL
 * (logged once when a GtkGstMediaFile cannot be guarded). */
static gpointer w4l_media_file_play(GtkMediaFile *mf) {
	if (!w4l_is_gst_media_file(mf)) return NULL;
	GTypeQuery q;
	g_type_query(G_OBJECT_TYPE(mf), &q);
	if (q.instance_size != sizeof(GtkMediaFile) + W4L_GST_MEDIA_FILE_POINTERS * sizeof(gpointer) + w4l_layout_skew) {
		w4l_log_unguarded("unknown GtkGstMediaFile layout");
		return NULL;
	}
	if (!w4l_gst_resolved()) {
		w4l_log_unguarded("GStreamer functions not found");
		return NULL;
	}
	gpointer play = *(gpointer *)((guint8 *)mf + sizeof(GtkMediaFile));
	if (play == NULL) return NULL; /* not open */
	GType play_type = g_type_from_name("GstPlay");
	if (play_type == 0 || !G_TYPE_CHECK_INSTANCE_TYPE(play, play_type)) {
		w4l_log_unguarded("no GstPlay where expected");
		return NULL;
	}
	return play;
}

static int w4l_play_drains;         /* guarded GstPlays not cleaned up yet */
static int w4l_play_offthread_gone; /* finalized outside the main context */
static int w4l_play_abandoned;      /* never stopped: left alone */
static int w4l_play_guarded;        /* guarded closes, ever */
static GList *w4l_drain_list;       /* pending drains (main thread) */

typedef struct {
	gpointer play; /* our reference, until the GstPlay is quiet */
	gpointer bus;
	GSource *watch; /* NULL: the bus could not be watched, it stays flushing */
	guint polls;
} w4l_play_drain;

/* GstBusFunc: the source unrefs the message (and so its GstPlay
 * reference) on the main context. */
static gboolean w4l_drop_play_message(gpointer bus, gpointer message, gpointer data) {
	return G_SOURCE_CONTINUE;
}

/* Frees d; main thread. */
static gboolean w4l_play_cleanup(gpointer data) {
	w4l_play_drain *d = data;
	w4l_drain_list = g_list_remove(w4l_drain_list, d);
	if (d->watch != NULL) {
		g_source_destroy(d->watch);
		g_source_unref(d->watch);
	}
	g_object_unref(d->bus);
	g_free(d);
	g_atomic_int_add(&w4l_play_drains, -1);
	return G_SOURCE_REMOVE;
}

/* Weak notify: the GstPlay is being disposed. The main thread does that
 * from the poll or the drain watch, both dispatched by the default main
 * context (which it then owns); anywhere else is the bug this guards
 * against: counted, and the cleanup is left to the main context. */
static void w4l_play_gone(gpointer data, GObject *play) {
	if (g_main_context_is_owner(g_main_context_default())) {
		w4l_play_cleanup(data);
		return;
	}
	g_atomic_int_inc(&w4l_play_offthread_gone);
	g_idle_add_full(G_PRIORITY_DEFAULT, w4l_play_cleanup, data, NULL);
}

/* The pipeline has stopped, nothing is queued and ours is the only
 * reference: no other thread can drop the last one. */
static gboolean w4l_play_quiet(w4l_play_drain *d) {
	gpointer pipeline = w4l_gst_play_get_pipeline(d->play);
	if (pipeline != NULL) {
		int state = 0, pending = 0;
		int ret = w4l_gst_element_get_state(pipeline, &state, &pending, 0);
		g_object_unref(pipeline); /* the GstPlay keeps its own */
		if (ret != W4L_GST_STATE_CHANGE_SUCCESS || state > W4L_GST_STATE_READY || pending != 0) return FALSE;
	}
	return !w4l_gst_bus_have_pending(d->bus) && g_atomic_int_get(&G_OBJECT(d->play)->ref_count) == 1;
}

static gboolean w4l_play_poll(gpointer data) {
	w4l_play_drain *d = data;
	if (!w4l_play_quiet(d)) {
		if (++d->polls < W4L_PLAY_PATIENCE_POLLS) return G_SOURCE_CONTINUE;
		g_atomic_int_inc(&w4l_play_abandoned);
		g_message("media: a GStreamer pipeline did not stop; leaving it alone");
		return G_SOURCE_REMOVE;
	}
	gpointer play = d->play;
	d->play = NULL;
	g_object_unref(play); /* may finalize it (w4l_play_gone frees d) */
	return G_SOURCE_REMOVE;
}

int w4l_media_file_guardable(uintptr_t mf_ptr) {
	return w4l_media_file_play(GTK_MEDIA_FILE((gpointer)mf_ptr)) != NULL;
}

/* shortcut: speed needs GTK's known GstPlay layout, upgrade when GTK exposes playback rate. */
int w4l_media_file_set_rate(uintptr_t mf_ptr, double rate) {
	gpointer play = w4l_media_file_play(GTK_MEDIA_FILE((gpointer)mf_ptr));
	if (!play || !w4l_gst_play_set_rate) return 0;
	w4l_gst_play_set_rate(play, rate);
	return 1;
}

double w4l_media_file_get_rate(uintptr_t mf_ptr) {
	gpointer play = w4l_media_file_play(GTK_MEDIA_FILE((gpointer)mf_ptr));
	return play && w4l_gst_play_get_rate ? w4l_gst_play_get_rate(play) : 0;
}

/* Sends the sound of a just opened mf nowhere, in step with its clock (a
 * file with nothing but sound still plays), so that the sound server never
 * sees it. 0: its GstPlay or GStreamer's fakesink cannot be reached. */
int w4l_media_file_silence(uintptr_t mf_ptr) {
	gpointer play = w4l_media_file_play(GTK_MEDIA_FILE((gpointer)mf_ptr));
	if (!play || !w4l_gst_element_factory_make) return 0;
	gpointer pipeline = w4l_gst_play_get_pipeline(play);
	gpointer sink = pipeline ? w4l_gst_element_factory_make("fakesink", NULL) : NULL;
	if (sink != NULL) {
		g_object_set(sink, "sync", TRUE, NULL);
		g_object_set(pipeline, "audio-sink", sink, NULL); /* takes the floating reference */
	}
	if (pipeline != NULL) g_object_unref(pipeline);
	return sink != NULL;
}

/* Whether mf's sound can reach the sound server (tests). */
int w4l_media_file_sound(uintptr_t mf_ptr) {
	gpointer play = w4l_media_file_play(GTK_MEDIA_FILE((gpointer)mf_ptr));
	gpointer pipeline = play ? w4l_gst_play_get_pipeline(play) : NULL;
	gpointer sink = NULL;
	if (pipeline == NULL) return 0;
	g_object_get(pipeline, "audio-sink", &sink, NULL);
	g_object_unref(pipeline);
	if (sink == NULL) return 1; /* the default one */
	int sound = g_strcmp0(G_OBJECT_TYPE_NAME(sink), "GstFakeSink") != 0;
	g_object_unref(sink);
	return sound;
}

/* How the sound server plays mf, whatever GTK's own state. */
int w4l_media_file_server_muted(uintptr_t mf_ptr) {
	gpointer play = w4l_media_file_play(GTK_MEDIA_FILE((gpointer)mf_ptr));
	return play && w4l_gst_play_get_mute && w4l_gst_play_get_mute(play);
}

double w4l_media_file_server_volume(uintptr_t mf_ptr) {
	gpointer play = w4l_media_file_play(GTK_MEDIA_FILE((gpointer)mf_ptr));
	return play && w4l_gst_play_get_volume ? w4l_gst_play_get_volume(play) : 0;
}

/* Unmutes mf in the sound server; volume 0: that stays as it is. */
void w4l_media_file_server_repair(uintptr_t mf_ptr, double volume) {
	gpointer play = w4l_media_file_play(GTK_MEDIA_FILE((gpointer)mf_ptr));
	if (!play || !w4l_gst_play_set_mute || !w4l_gst_play_set_volume) return;
	if (volume > 0) w4l_gst_play_set_volume(play, volume);
	w4l_gst_play_set_mute(play, FALSE);
}

/* Closes mf; 1 when its GstPlay was guarded. Main thread only. */
int w4l_media_file_clear(uintptr_t mf_ptr) {
	GtkMediaFile *mf = GTK_MEDIA_FILE((gpointer)mf_ptr);
	gpointer play = w4l_media_file_play(mf);
	gpointer bus = play ? w4l_gst_play_get_message_bus(play) : NULL;
	if (bus == NULL) {
		gtk_media_file_clear(mf);
		return 0;
	}
	w4l_play_drain *d = g_new0(w4l_play_drain, 1);
	d->play = g_object_ref(play);
	d->bus = bus;
	gtk_media_file_clear(mf);
	d->watch = w4l_gst_bus_create_watch(bus);
	if (d->watch != NULL) {
		/* Only with a watch to drain it: a flushing bus stays empty. */
		w4l_gst_bus_set_flushing(bus, FALSE);
		g_source_set_callback(d->watch, (GSourceFunc)w4l_drop_play_message, NULL, NULL);
		g_source_attach(d->watch, NULL);
	}
	g_atomic_int_inc(&w4l_play_drains);
	g_atomic_int_inc(&w4l_play_guarded);
	w4l_drain_list = g_list_prepend(w4l_drain_list, d);
	g_object_weak_ref(G_OBJECT(play), w4l_play_gone, d);
	g_timeout_add(W4L_PLAY_POLL_MS, w4l_play_poll, d);
	return 1;
}

int w4l_play_drains_pending(void) { return g_atomic_int_get(&w4l_play_drains); }
int w4l_play_offthread_disposals(void) { return g_atomic_int_get(&w4l_play_offthread_gone); }
int w4l_play_abandoned_count(void) { return g_atomic_int_get(&w4l_play_abandoned); }
int w4l_play_guarded_count(void) { return g_atomic_int_get(&w4l_play_guarded); }

/* Pending drains: settling (released, or stopping for less than
 * stuck_polls), stuck (still stopping) and stuck but quiet (a bug: the
 * poll would have released it). Tests; main thread. */
void w4l_play_drain_states(guint stuck_polls, int *settling, int *stuck, int *quiet) {
	*settling = *stuck = *quiet = 0;
	for (GList *l = w4l_drain_list; l != NULL; l = l->next) {
		w4l_play_drain *d = l->data;
		if (d->play == NULL || d->polls < stuck_polls) {
			(*settling)++;
		} else {
			(*stuck)++;
			if (w4l_play_quiet(d)) (*quiet)++;
		}
	}
}

/* Tests: forget the lookup and the log-once flag; mode restricts where
 * the gst functions are looked up, layout_skew offsets the expected
 * GtkGstMediaFile instance size. */
void w4l_gst_lookup_reset(int mode, int layout_skew) {
	if (w4l_play_lib) w4l_close(w4l_play_lib);
	if (w4l_gst_lib) w4l_close(w4l_gst_lib);
	w4l_play_lib = w4l_gst_lib = NULL;
	w4l_lookup_mode = mode;
	w4l_lookup_path = W4L_GST_UNRESOLVED;
	w4l_layout_skew = layout_skew;
	w4l_unguarded_logged = FALSE;
	w4l_unguarded_log_count = 0;
}

int w4l_gst_lookup_path(void) { return w4l_lookup_path; }
int w4l_unguarded_logs(void) { return w4l_unguarded_log_count; }
